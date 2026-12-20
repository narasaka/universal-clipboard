package android

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"regexp"
	"strings"
	"time"
)

type device struct {
	transport string
	state     string
	usb       *usbInterface
	shared    *sharedServer
}

func (d device) network() bool {
	return d.usb == nil && (strings.Contains(d.transport, ":") || strings.Contains(d.transport, "._adb-tls-connect."))
}

// A connection is either an exclusive link to the paired phone or a
// selector on an existing adb server. Only fixed UClip operations use it.
type connection interface {
	open(context.Context, string) (io.ReadWriteCloser, error)
	Close() error
}

func devices(ctx context.Context) ([]device, *sharedServer, error) {
	s, err := serverEndpoint()
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	list, err := s.devices(ctx)
	if err == nil {
		return list, &s, nil
	}
	if !errors.Is(err, errRefused) && !errors.Is(err, os.ErrNotExist) {
		return nil, nil, fmt.Errorf("query adb server: %w", err)
	}
	return usbDevices("/sys/bus/usb/devices"), nil, nil
}

func (d device) connect(ctx context.Context, pair bool) (connection, error) {
	if d.shared != nil {
		return sharedPhone{*d.shared, d.transport}, nil
	}
	if !pair {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
	}
	var raw io.ReadWriteCloser
	var err error
	if d.usb != nil {
		raw, err = d.usb.open()
	} else {
		raw, err = (&net.Dialer{KeepAlive: -1}).DialContext(ctx, "tcp", d.transport)
	}
	if err != nil {
		return nil, err
	}
	c := newDirect(raw)
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	if err := c.handshake(pair && d.usb != nil); err != nil {
		c.Close()
		return nil, fmt.Errorf("connect to phone: %w", err)
	}
	return c, nil
}

func query(ctx context.Context, c connection, service string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	stream, err := c.open(ctx, service)
	if err != nil {
		return "", err
	}
	defer stream.Close()
	stop := context.AfterFunc(ctx, func() { stream.Close() })
	defer stop()
	out, err := io.ReadAll(io.LimitReader(stream, 8193))
	if len(out) > 8192 {
		return "", errors.New("phone response too large")
	}
	return strings.TrimSpace(string(out)), err
}

func shell(ctx context.Context, c connection, command string) (string, error) {
	// exec: is raw and has no separate exit status. Require a success marker.
	out, err := query(ctx, c, "exec:"+command+" && echo UCLIP_OK")
	if err != nil {
		return "", err
	}
	if !strings.HasSuffix(out, "UCLIP_OK") {
		return "", errors.New("Android operation failed")
	}
	return strings.TrimSpace(strings.TrimSuffix(out, "UCLIP_OK")), nil
}

// HyperOS and MIUI require an extra clipboard permission for adb.
const xiaomiClipboardOp = "10053"

func xiaomi(ctx context.Context, c connection) bool {
	for _, prop := range []string{"ro.mi.os.version.name", "ro.miui.ui.version.name"} {
		if v, err := shell(ctx, c, "getprop "+prop); err == nil && v != "" {
			return true
		}
	}
	return false
}

var inetAddr = regexp.MustCompile(`inet (\d+\.\d+\.\d+\.\d+)/`)

func enableWifi(ctx context.Context, c connection) (string, error) {
	out, _ := shell(ctx, c, "ip -f inet addr show wlan0")
	m := inetAddr.FindStringSubmatch(out)
	if m == nil {
		return "", errors.New("connect the phone to Wi-Fi and rerun setup")
	}
	result, err := query(ctx, c, "tcpip:5555")
	// adbd restarts immediately and the USB endpoint can disappear
	// before the stream closes. Only a complete confirmation counts.
	if result != "restarting in TCP mode port: 5555" {
		if err != nil {
			return "", err
		}
		return "", errors.New("phone declined adb Wi-Fi mode")
	}
	return m[1] + ":5555", nil
}
