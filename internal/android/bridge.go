package android

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"strings"
	"time"

	"github.com/narasaka/universal-clipboard/internal/phone"
)

// server is the on-phone clipboard helper. Its source is in server/;
// rebuild it with make android-server.
//
//go:embed uclip-server.dex
var server []byte

const (
	// Leave room for UTF-16 and metadata in Android Binder transactions.
	maxTextBytes = 256 << 10
	serverMain   = "dev.uclip.Server"
	serverPath   = "/data/local/tmp/uclip-server.dex"
	origin       = "Android (ADB)"

	awakePing      = 20 * time.Second
	asleepPing     = 5 * time.Minute
	resendDeadline = 2 * time.Minute
)

var (
	errNoClipboardAPI = errors.New("Android clipboard API unavailable on this device")
	errAccessDenied   = errors.New("Android denied clipboard access")
)

type undeliveredCopy struct {
	text     string
	copiedAt time.Time
	cause    error
}

func (u *undeliveredCopy) Error() string { return fmt.Sprintf("write to phone: %v", u.cause) }
func (u *undeliveredCopy) Unwrap() error { return u.cause }

// Run waits for the paired phone, then syncs text with the local UClip
// daemon on port until the connection drops. Callers restart it.
func Run(ctx context.Context, p Pairing, port, limit int) error {
	f := finder{pairing: p}
	const poll = 3 * time.Second
	var backoff retryDelay
	waiting := false
	var resend *undeliveredCopy
	for {
		transport, link, err := f.find(ctx)
		if transport != nil {
			var ready bool
			ready, err = session(ctx, transport, f.diagnostic, p.Serial, link, fmt.Sprintf("http://127.0.0.1:%d", port), limit, resend)
			transport.Close()
			var failed *undeliveredCopy
			if ready && ctx.Err() == nil && errors.As(err, &failed) {
				log.Printf("android: %v, reconnecting to send the copy again", err)
				resend = failed
				f = finder{pairing: p}
				err = nil
			} else if ready {
				// Established sessions reconnect promptly after a disconnect.
				return err
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		delay := poll
		if err != nil {
			delay = backoff.failure(time.Now(), err)
			log.Printf("android: %v, retrying in %s", err, delay)
			waiting = false
		} else if !waiting {
			log.Print("android: waiting for the paired phone")
			waiting = true
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
}

// A brief recovery must not erase repeated failures. Exclude the retry
// sleep itself from the minute of healthy polling needed to reset.
type retryDelay struct {
	next       time.Duration
	resetAfter time.Time
}

func (r *retryDelay) failure(now time.Time, err error) time.Duration {
	delay := 3 * time.Second
	if now.Before(r.resetAfter) {
		delay = r.next
	}
	if errors.Is(err, errNoClipboardAPI) || errors.Is(err, errAccessDenied) {
		delay = time.Minute
	}
	r.next = min(2*delay, time.Minute)
	r.resetAfter = now.Add(delay + time.Minute)
	return delay
}

type finder struct {
	pairing     Pairing
	lastConnect time.Time
	diagnostic  connection
}

// find returns the adb transport of the paired phone, preferring USB.
func (f *finder) find(ctx context.Context) (connection, string, error) {
	f.diagnostic = nil
	list, shared, err := devices(ctx)
	if err != nil {
		return nil, "", err
	}
	var lastErr error
	// Check USB first, including when another application owns the interface.
	for _, network := range []bool{false, true} {
		for _, d := range list {
			if d.state != "device" || d.network() != network {
				continue
			}
			if network && d.shared != nil && f.pairing.Address != "" && d.transport == f.pairing.Address && HasDirectKey() && time.Since(f.lastConnect) >= 15*time.Second {
				f.diagnostic = sharedPhone{*d.shared, d.transport}
				continue
			}
			if d.usb != nil && (d.transport == "" || d.transport != f.pairing.Serial && d.transport != f.pairing.USBSerial) {
				continue
			}
			c, err := f.match(ctx, d)
			if err != nil {
				lastErr = err
				continue
			}
			if c != nil {
				if network {
					return c, "Wi-Fi", nil
				}
				return c, "USB", nil
			}
		}
	}
	// Use the same host identity that the user approved during pairing.
	// Only reconnect the saved address and leave unrelated transports alone.
	if f.pairing.Address != "" && time.Since(f.lastConnect) >= 15*time.Second {
		f.lastConnect = time.Now()
		// Try the direct identity first. Asking a newly started server to
		// connect first can trigger a second debugging prompt on the phone.
		directTrusted := HasDirectKey()
		if shared == nil || directTrusted {
			c, err := f.match(ctx, device{transport: f.pairing.Address})
			if c != nil {
				return c, "Wi-Fi", nil
			}
			if errors.Is(err, errTrust) {
				lastErr = err
				directTrusted = false
			}
		}
		if directTrusted && f.diagnostic != nil {
			c, err := f.match(ctx, device{transport: f.pairing.Address, shared: shared})
			if c != nil {
				return c, "Wi-Fi", nil
			}
			if err != nil && lastErr == nil {
				lastErr = err
			}
		}
		if shared != nil && !directTrusted {
			reconnect, cancel := context.WithTimeout(ctx, 8*time.Second)
			defer cancel()
			for _, d := range list {
				if d.transport == f.pairing.Address && d.state == "offline" {
					_, _ = shared.query(reconnect, "host:disconnect:"+d.transport)
				}
			}
			if _, err := shared.query(reconnect, "host:connect:"+f.pairing.Address); err == nil {
				c, err := f.match(reconnect, device{transport: f.pairing.Address, shared: shared})
				if c != nil {
					return c, "Wi-Fi", nil
				}
				if err != nil && lastErr == nil && f.diagnostic != nil {
					lastErr = err
				}
			}
		}
	}
	return nil, "", lastErr
}

func (f *finder) match(ctx context.Context, d device) (connection, error) {
	c, err := d.connect(ctx, false)
	if err != nil {
		return nil, err
	}
	serial, err := shell(ctx, c, "getprop ro.serialno")
	if err == nil && serial == f.pairing.Serial {
		return c, nil
	}
	c.Close()
	return nil, err
}

// session copies the helper to the phone, runs it as the adb shell user
// and syncs until either side stops.
func session(ctx context.Context, transport, diagnostic connection, serial, link, url string, limit int, resend *undeliveredCopy) (ready bool, err error) {
	helperLimit := min(limit, maxTextBytes)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	// Check identity on the actual stream, before writing the helper.
	// head reads exactly the DEX bytes. The rest of this same duplex stream
	// carries clipboard frames, with no shell or pipe process on Linux.
	quoted := "'" + strings.ReplaceAll(serial, "'", "'\\''") + "'"
	guard := `[ "$(getprop ro.serialno)" = ` + quoted + " ] && "
	// A failed diagnostic can invalidate a direct USB/TCP connection.
	// Only shared servers provide a fresh transport for each query.
	if shared, ok := transport.(sharedPhone); ok {
		diagnostic = shared
	}
	if diagnostic != nil && xiaomi(ctx, diagnostic) {
		if mode, err := shell(ctx, diagnostic, guard+"appops get com.android.shell "+xiaomiClipboardOp); err == nil && !strings.Contains(mode, "allow") {
			log.Print("android: this Xiaomi phone hides its copies from adb. Rerun uclip setup --android to allow it")
		}
	}
	install := fmt.Sprintf("rm -f %[1]s.tmp && head -c %[2]d > %[1]s.tmp && chmod 444 %[1]s.tmp && mv -f %[1]s.tmp %[1]s", serverPath, len(server))
	command := guard + "getprop ro.serialno && " + install + fmt.Sprintf(" && CLASSPATH=%s exec app_process / %s %d", serverPath, serverMain, helperLimit)
	openCtx, stopOpen := context.WithTimeout(ctx, 15*time.Second)
	stream, err := transport.open(openCtx, "exec:"+command)
	stopOpen()
	if err != nil {
		return false, fmt.Errorf("start phone helper: %w", err)
	}
	defer stream.Close()
	stop := context.AfterFunc(ctx, func() { stream.Close() })
	defer stop()

	lines := make(chan string)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(stream)
		// Base64 grows text by a third; allow the payload limit plus headroom.
		sc.Buffer(make([]byte, 64<<10), helperLimit*4/3+1024)
		for sc.Scan() {
			select {
			case lines <- strings.TrimRight(sc.Text(), "\r"):
			case <-ctx.Done():
				return
			}
		}
	}()

	timedOut := make(chan struct{})
	startup := time.AfterFunc(20*time.Second, func() { close(timedOut); cancel() })
	defer func() {
		startup.Stop()
		select {
		case <-timedOut:
			err = errors.New("phone helper did not start within 20 seconds")
		default:
		}
	}()
	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case id, ok := <-lines:
		if !ok || id != serial {
			return false, errors.New("phone identity changed during startup")
		}
	}
	if _, err := stream.Write(server); err != nil {
		return false, fmt.Errorf("copy helper to phone: %w", err)
	}
	if err := awaitHelper(ctx, lines); err != nil {
		return false, err
	}
	startup.Stop()
	send := func(line string) error { return writeLine(stream, line, cancel) }
	return true, syncText(ctx, send, lines, url, limit, link, resend)
}

// A direct link needs one round trip per packet. Limit time without
// progress, so a slow but responsive phone can receive the largest clip.
func writeLine(w io.Writer, line string, cancel context.CancelFunc) error {
	data := []byte(line + "\n")
	timer := time.AfterFunc(15*time.Second, cancel)
	defer timer.Stop()
	for len(data) > 0 {
		n, err := w.Write(data[:min(len(data), writeChunk)])
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
		timer.Reset(15 * time.Second)
	}
	return nil
}

func awaitHelper(ctx context.Context, lines <-chan string) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case line, ok := <-lines:
			if !ok {
				return errors.New("phone helper exited during startup")
			}
			// app_process can print diagnostics before it calls main. Never
			// include raw stdout or clipboard frames in error messages.
			switch line {
			case "READY":
				return nil
			case "ERR NoSuchMethodException", "ERR ClassNotFoundException":
				return errNoClipboardAPI
			case "ERR SecurityException":
				return errAccessDenied
			}
			if strings.HasPrefix(line, "ERR ") || strings.HasPrefix(line, "CLIP ") {
				return errors.New("phone helper failed during startup")
			}
		}
	}
}

// syncText relays between the helper and the daemon. send writes one line
// to the helper; lines carries the helper's output.
func syncText(ctx context.Context, send func(string) error, lines <-chan string, url string, limit int, link string, resend *undeliveredCopy) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	client := phone.Client{URL: url + "/v1/android", Origin: origin}
	copies, err := client.Subscribe(ctx, limit)
	if err != nil {
		return err
	}
	log.Printf("android: connected via %s, ready for copy and paste", link)

	if resend != nil && time.Since(resend.copiedAt) < resendDeadline {
		age := time.Since(resend.copiedAt).Milliseconds()
		if err := send(fmt.Sprintf("RESEND %d %s", age, base64.StdEncoding.EncodeToString([]byte(resend.text)))); err != nil {
			return fmt.Errorf("write to phone: %w", err)
		}
	}
	return exchange(ctx, client, send, lines, copies, limit)
}

func sendCopy(send func(string) error, text string, copiedAt time.Time) error {
	if err := send("SET " + base64.StdEncoding.EncodeToString([]byte(text))); err != nil {
		return &undeliveredCopy{text: text, copiedAt: copiedAt, cause: err}
	}
	return nil
}

func exchange(ctx context.Context, client phone.Client, send func(string) error, lines, copies <-chan string, limit int) error {
	// A Wi-Fi link can drop silently. Ping the helper and expect PONG.
	interval := awakePing
	ping := time.NewTicker(interval)
	defer ping.Stop()
	var pending time.Time
	setInterval := func(d time.Duration) {
		interval = d
		if pending.IsZero() {
			ping.Reset(interval)
		}
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case text, ok := <-copies:
			if !ok {
				return errors.New("UClip stream closed")
			}
			if len(text) > maxTextBytes {
				continue
			}
			started := time.Now()
			if err := sendCopy(send, text, started); err != nil {
				return err
			}
			// A PONG may already be queued while a large SET is writing.
			// Count only time spent able to receive it. writeLine separately
			// bounds the time without progress on the outgoing connection.
			if !pending.IsZero() {
				pending = pending.Add(time.Since(started))
			}
		case <-ping.C:
			if !pending.IsZero() {
				if time.Since(pending) > 15*time.Second {
					return errors.New("phone stopped responding")
				}
				continue
			}
			if err := send("PING"); err != nil {
				return fmt.Errorf("write to phone: %w", err)
			}
			pending = time.Now()
			ping.Reset(awakePing)
		case line, ok := <-lines:
			if !ok {
				return errors.New("phone disconnected")
			}
			switch {
			case line == "PONG":
				pending = time.Time{}
				ping.Reset(interval)
			case line == "AWAKE":
				setInterval(awakePing)
			case line == "ASLEEP":
				setInterval(asleepPing)
			case strings.HasPrefix(line, "CLIP "):
				text, err := base64.StdEncoding.DecodeString(line[5:])
				if err != nil || len(text) == 0 || len(text) > min(limit, maxTextBytes) {
					continue
				}
				if client.Push(ctx, string(text)) != nil {
					return errors.New("could not send phone copy to the local UClip daemon")
				}
			case strings.HasPrefix(line, "ERR write "):
				log.Print("android: phone rejected clipboard write")
			case strings.HasPrefix(line, "ERR read "):
				log.Print("android: phone helper could not read the clipboard")
			}
		}
	}
}
