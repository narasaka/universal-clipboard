package android

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestServerSocketOverridesFallbackAddress(t *testing.T) {
	t.Setenv("ANDROID_ADB_SERVER_ADDRESS", "192.0.2.8")
	t.Setenv("ANDROID_ADB_SERVER_PORT", "4000")
	for socket, want := range map[string]sharedServer{
		"":                    {"tcp", "192.0.2.8:4000"},
		"local:/tmp/adb.sock": {"unix", "/tmp/adb.sock"},
		"tcp:5037":            {"tcp", "127.0.0.1:5037"},
		"tcp:192.0.2.5:8888":  {"tcp", "192.0.2.5:8888"},
	} {
		t.Setenv("ADB_SERVER_SOCKET", socket)
		if got, err := serverEndpoint(); err != nil || got != want {
			t.Errorf("%q: got %v, %v, want %v", socket, got, err, want)
		}
	}
}

func TestNetworkTransport(t *testing.T) {
	for transport, want := range map[string]bool{
		"R5CT0000000":       false,
		"emulator-5554":     false,
		"192.168.1.20:5555": true,
		"adb-R5CT0000000-AbCdEf._adb-tls-connect._tcp": true,
	} {
		if got := (device{transport: transport}).network(); got != want {
			t.Errorf("%s: got %v, want %v", transport, got, want)
		}
	}
}

// Speak the existing server's smart socket protocol. No adb executable,
// USB device or developer server is needed to run the tests.
func fakeServer(t *testing.T, reply func(string, string) string) sharedServer {
	t.Helper()
	t.Setenv("PATH", "")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ADB_SERVER_SOCKET", "tcp:"+ln.Addr().String())
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			func() {
				defer c.Close()
				c.SetDeadline(time.Now().Add(5 * time.Second))
				read := func() string {
					var size [4]byte
					if _, err := io.ReadFull(c, size[:]); err != nil {
						t.Error(err)
						return ""
					}
					n, err := strconv.ParseUint(string(size[:]), 16, 16)
					if err != nil {
						t.Error(err)
						return ""
					}
					b := make([]byte, n)
					if _, err := io.ReadFull(c, b); err != nil {
						t.Error(err)
					}
					return string(b)
				}
				cmd := read()
				if strings.HasPrefix(cmd, "host:transport:") {
					io.WriteString(c, "OKAY")
					body := reply(strings.TrimPrefix(cmd, "host:transport:"), read())
					io.WriteString(c, "OKAY"+body)
					return
				}
				body := reply("", cmd)
				fmt.Fprintf(c, "OKAY%04x%s", len(body), body)
			}()
		}
	})
	t.Cleanup(func() { ln.Close(); wg.Wait() })
	return sharedServer{"tcp", ln.Addr().String()}
}

func TestFindRechecksReusedAddress(t *testing.T) {
	for _, serial := range []string{"other", "paired", "other"} {
		t.Run(serial, func(t *testing.T) {
			fakeServer(t, func(id, cmd string) string {
				if cmd == "host:devices" {
					return "192.0.2.8:5555\tdevice\n"
				}
				return serial + "\nUCLIP_OK"
			})
			f := finder{pairing: Pairing{Serial: "paired"}}
			c, _, err := f.find(t.Context())
			if err != nil || (c != nil) != (serial == "paired") {
				t.Fatalf("found %v, error %v", c, err)
			}
		})
	}
}

func TestPairUSBWithWirelessDebugging(t *testing.T) {
	fakeServer(t, func(id, cmd string) string {
		if cmd == "host:devices" {
			return "192.0.2.8:5555\tdevice\nemulator-5554\tdevice\nusbphone\tdevice\n"
		}
		if id != "usbphone" {
			t.Errorf("selected %s", id)
		}
		if strings.Contains(cmd, "ro.product.model") || strings.Contains(cmd, "ro.build.version.release") {
			t.Error("optional metadata request during pairing")
		}
		if cmd == "tcpip:5555" {
			return "restarting in TCP mode port: 5555"
		}
		prop := strings.TrimSuffix(strings.TrimPrefix(cmd, "exec:"), " && echo UCLIP_OK")
		return map[string]string{"getprop ro.serialno": "paired", "getprop ro.build.version.sdk": "36", "ip -f inet addr show wlan0": "inet 192.0.2.4/24"}[prop] + "\nUCLIP_OK"
	})
	p, err := Pair(t.Context(), true)
	if err != nil || p.Serial != "paired" || p.Address != "192.0.2.4:5555" || p.USBSerial != "usbphone" {
		t.Fatalf("pair USB: %+v, %v", p, err)
	}
}

func TestPairRejectsUnsupportedDevices(t *testing.T) {
	for list, want := range map[string]string{"one\tdevice\ntwo\tdevice": "only one", "one\tno permissions (missing udev rules)": "udev", "one\tdevice": "Android 10"} {
		t.Run(want, func(t *testing.T) {
			fakeServer(t, func(id, cmd string) string {
				if cmd == "host:devices" {
					return list
				}
				return "28\nUCLIP_OK"
			})
			if _, err := Pair(t.Context(), false); err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("%s: %v", list, err)
			}
		})
	}
}

func TestSessionRejectsWrongPhoneAndEarlyClipboard(t *testing.T) {
	for _, serial := range []string{"other", "paired"} {
		t.Run(serial, func(t *testing.T) {
			s := fakeServer(t, func(id, cmd string) string {
				if strings.Contains(cmd, "app_process") {
					if !strings.Contains(cmd, "= 'paired' ] && getprop ro.serialno &&") {
						t.Error("missing device guard")
					}
					return serial + "\nCLIP ZGF0YQ==\n"
				}
				return "UCLIP_OK"
			})
			ready, err := session(t.Context(), sharedPhone{s, "phone"}, nil, "paired", "Wi-Fi", "", 1024, nil)
			if ready || err == nil || strings.Contains(err.Error(), "ZGF0YQ") || strings.Contains(err.Error(), "other") {
				t.Fatalf("unexpected startup error: %v", err)
			}
			if strings.Contains(err.Error(), "identity") != (serial == "other") {
				t.Errorf("incorrect identity check: %v", err)
			}
		})
	}
}

func TestFindPrefersUSB(t *testing.T) {
	fakeServer(t, func(id, cmd string) string {
		if cmd == "host:devices" {
			return "192.0.2.8:5555\tdevice\nusbphone\tdevice\n"
		}
		if id != "usbphone" {
			t.Errorf("selected %s", id)
		}
		return "paired\nUCLIP_OK"
	})
	f := finder{pairing: Pairing{Serial: "paired"}}
	if got, link, err := f.find(t.Context()); err != nil || got == nil || link != "USB" {
		t.Fatalf("chose %v (%s): %v", got, link, err)
	}
}

func TestReconnectOnlySavedOfflineAddress(t *testing.T) {
	calls := make(chan string, 8)
	fakeServer(t, func(id, cmd string) string {
		if cmd == "host:devices" {
			return "192.0.2.8:5555\toffline\n192.0.2.9:5555\toffline\n"
		}
		if id != "" {
			return "paired\nUCLIP_OK"
		}
		calls <- cmd
		return ""
	})
	f := finder{pairing: Pairing{Serial: "paired", Address: "192.0.2.8:5555"}}
	if c, _, err := f.find(t.Context()); err != nil || c == nil {
		t.Fatalf("reconnect: %v, %v", c, err)
	}
	f.find(t.Context())
	if len(calls) != 2 || <-calls != "host:disconnect:192.0.2.8:5555" || <-calls != "host:connect:192.0.2.8:5555" {
		t.Error("incorrect reconnect sequence")
	}
}

func TestStartupBackoff(t *testing.T) {
	var r retryDelay
	now := time.Unix(1, 0)
	failure := errors.New("helper exited")
	for _, secs := range []int{3, 6, 12, 24, 48, 60, 60} {
		delay := r.failure(now, failure)
		if delay != time.Duration(secs)*time.Second {
			t.Fatalf("got %s, want %ds", delay, secs)
		}
		now = now.Add(delay + 3*time.Second) // one healthy poll
	}
	if got := r.failure(now.Add(time.Minute), failure); got != 3*time.Second {
		t.Fatalf("after recovery: %s", got)
	}
	if got := r.failure(now.Add(2*time.Minute), errAccessDenied); got != time.Minute {
		t.Fatalf("denied: %s", got)
	}
}

func TestDirectWiFiWithUnrelatedServer(t *testing.T) {
	for _, state := range []string{"unauthorized", "device"} {
		t.Run(state, func(t *testing.T) { testDirectWiFi(t, state) })
	}
}

func testDirectWiFi(t *testing.T, state string) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	address := ln.Addr().String()
	fakeServer(t, func(id, cmd string) string {
		if cmd != "host:devices" {
			t.Errorf("unexpected shared request %s", cmd)
		}
		return address + "\t" + state + "\n"
	})
	if _, err := hostKey(true); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	f := finder{pairing: Pairing{Serial: "paired", Address: address}}
	done := make(chan error, 1)
	go func() {
		c, link, err := f.find(ctx)
		if c != nil {
			c.Close()
		}
		if err == nil && (c == nil || link != "Wi-Fi") {
			err = errors.New("no direct Wi-Fi connection")
		}
		done <- err
	}()
	ln.(*net.TCPListener).SetDeadline(time.Now().Add(5 * time.Second))
	raw, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	raw.SetDeadline(time.Now().Add(5 * time.Second))
	phone := newDirect(raw)
	expectPacket(t, phone, "CNXN")
	phone.send("CNXN", 0x01000000, 4096, nil)
	query := expectPacket(t, phone, "OPEN")
	phone.send("OKAY", 1, query.a, nil)
	phone.send("WRTE", 1, query.a, []byte("paired\nUCLIP_OK\n"))
	expectPacket(t, phone, "OKAY")
	phone.send("CLSE", 1, query.a, nil)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestSharedWiFiWhileDirectReconnectThrottled(t *testing.T) {
	fakeServer(t, func(id, cmd string) string {
		if cmd == "host:devices" {
			return "192.0.2.8:5555\tdevice\n"
		}
		if id != "192.0.2.8:5555" {
			t.Errorf("selected %s", id)
		}
		return "paired\nUCLIP_OK"
	})
	if _, err := hostKey(true); err != nil {
		t.Fatal(err)
	}
	f := finder{pairing: Pairing{Serial: "paired", Address: "192.0.2.8:5555"}, lastConnect: time.Now()}
	c, link, err := f.find(t.Context())
	if err != nil || c == nil || link != "Wi-Fi" {
		t.Fatalf("shared fallback while throttled: %v (%s): %v", c, link, err)
	}
}

func TestSharedReconnectError(t *testing.T) {
	for _, listed := range []bool{true, false} {
		t.Run(strconv.FormatBool(listed), func(t *testing.T) {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			address := ln.Addr().String()
			ln.Close()
			fakeServer(t, func(id, cmd string) string {
				if cmd == "host:devices" {
					if listed {
						return address + "\tdevice\n"
					}
					return ""
				}
				if strings.HasPrefix(cmd, "host:connect:") {
					return ""
				}
				return "garbage\n"
			})
			if _, err := hostKey(true); err != nil {
				t.Fatal(err)
			}
			f := finder{pairing: Pairing{Serial: "paired", Address: address}}
			c, _, err := f.find(t.Context())
			if c != nil || listed != (err != nil) || listed && !strings.Contains(err.Error(), "Android operation failed") {
				t.Fatalf("listed %v: %v, %v", listed, c, err)
			}
		})
	}
}

type failingConnection struct{}

func (failingConnection) open(context.Context, string) (io.ReadWriteCloser, error) {
	return nil, errors.New("direct connection failed")
}

func (failingConnection) Close() error { return nil }

func TestXiaomiDiagnosticOverSharedServer(t *testing.T) {
	s := fakeServer(t, func(id, cmd string) string {
		if id != "phone" {
			return "UCLIP_OK"
		}
		if strings.Contains(cmd, "ro.mi.os.version.name") {
			return "HyperOS\nUCLIP_OK"
		}
		if strings.Contains(cmd, "appops get") {
			return "ignore\nUCLIP_OK"
		}
		return "UCLIP_OK"
	})
	phone := sharedPhone{s, "phone"}
	for name, transports := range map[string][2]connection{
		"direct":         {failingConnection{}, phone},
		"reused-address": {phone, sharedPhone{s, "other"}},
	} {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			prev := log.Writer()
			log.SetOutput(&out)
			defer log.SetOutput(prev)
			ready, err := session(t.Context(), transports[0], transports[1], "paired", "Wi-Fi", "", 1024, nil)
			if ready || err == nil {
				t.Fatalf("unexpected session result: %v, %v", ready, err)
			}
			if !strings.Contains(out.String(), "Rerun uclip setup --android") {
				t.Fatalf("missing Xiaomi diagnostic in log: %q", out.String())
			}
		})
	}
}

func TestUnreachableDirectWiFiLeavesServerUnconnected(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := ln.Addr().String()
	ln.Close()
	fakeServer(t, func(id, cmd string) string {
		if cmd != "host:devices" {
			t.Errorf("asked the adb server for %s", cmd)
		}
		return ""
	})
	if _, err := hostKey(true); err != nil {
		t.Fatal(err)
	}
	f := finder{pairing: Pairing{Serial: "paired", Address: address}}
	if c, _, _ := f.find(t.Context()); c != nil {
		t.Fatal("connected to an unreachable phone")
	}
}
