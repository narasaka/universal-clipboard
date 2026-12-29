package android

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/narasaka/universal-clipboard/internal/phone"
)

// fakeDaemon serves the two endpoints the bridge uses.
type fakeDaemon struct {
	events chan map[string]string // sent on the stream
	pushed chan string            // received from the phone
}

func newFakeDaemon(t *testing.T) (*fakeDaemon, string) {
	d := &fakeDaemon{events: make(chan map[string]string), pushed: make(chan string, 4)}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/android/stream", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, ": connected\n\n")
		w.(http.Flusher).Flush()
		for {
			select {
			case <-r.Context().Done():
				return
			case event := <-d.events:
				data, _ := json.Marshal(event)
				fmt.Fprintf(w, "event: clip\ndata: %s\n\n", data)
				w.(http.Flusher).Flush()
			}
		}
	})
	mux.HandleFunc("POST /v1/android/push", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") != "text/plain;charset=utf-8" {
			http.Error(w, "expected plain text", http.StatusUnsupportedMediaType)
			return
		}
		body, _ := io.ReadAll(r.Body)
		d.pushed <- string(body)
		w.WriteHeader(http.StatusNoContent)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return d, srv.URL
}

func TestSyncBothWays(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	daemon, url := newFakeDaemon(t)
	toPhone := make(chan string, 4)
	fromPhone := make(chan string)
	send := func(line string) error { toPhone <- line; return nil }
	done := make(chan error, 1)
	go func() { done <- syncText(ctx, send, fromPhone, url, 1024, "USB", nil) }()

	// Desktop copies reach the phone, except the phone's own and oversized ones.
	for _, event := range []map[string]string{
		{"origin": origin, "text": "echo of a phone copy"},
		{"origin": "linux", "text": strings.Repeat("x", 1025)},
		{"origin": "iPhone (CoreDevice)", "text": "héllo from the iPhone"},
	} {
		select {
		case daemon.events <- event:
		case <-ctx.Done():
			t.Fatal("bridge did not subscribe")
		}
	}
	select {
	case line := <-toPhone:
		want := "SET " + base64.StdEncoding.EncodeToString([]byte("héllo from the iPhone"))
		if line != want {
			t.Fatalf("sent %q, want %q", line, want)
		}
	case <-ctx.Done():
		t.Fatal("desktop copy never reached the phone")
	}

	// Phone copies reach the daemon; malformed lines are ignored.
	fromPhone <- "CLIP not base64!"
	fromPhone <- "ERR write IllegalStateException"
	fromPhone <- "ERR read IllegalStateException"
	fromPhone <- "CLIP " + base64.StdEncoding.EncodeToString([]byte("from the phone"))
	select {
	case got := <-daemon.pushed:
		if got != "from the phone" {
			t.Fatalf("pushed %q", got)
		}
	case <-ctx.Done():
		t.Fatal("phone copy never reached the daemon")
	}

	close(fromPhone)
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "phone disconnected") {
			t.Fatalf("want disconnect error, got %v", err)
		}
	case <-ctx.Done():
		t.Fatal("bridge kept running after the phone disconnected")
	}
	if len(toPhone) != 0 {
		t.Fatalf("unexpected lines to phone: %q", <-toPhone)
	}
}

func TestSyncNeedsDaemonStream(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	err := syncText(context.Background(), func(string) error { return nil }, nil, srv.URL, 1024, "USB", nil)
	if err == nil || !strings.Contains(err.Error(), "live clipboard stream") {
		t.Fatalf("want stream error, got %v", err)
	}
}

func TestHelperStartup(t *testing.T) {
	for line, want := range map[string]string{"READY": "", "ERR NoSuchMethodException": "unavailable", "ERR SecurityException": "denied", "CLIP private": "failed"} {
		lines := make(chan string, 3)
		lines <- "framework diagnostics"
		lines <- line
		close(lines)
		err := awaitHelper(t.Context(), lines)
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "private")) {
			t.Errorf("%s: %v", line, err)
		}
	}
}

func TestOversizeCopyDoesNotDropStream(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	daemon, url := newFakeDaemon(t)
	toPhone := make(chan string, 2)
	done := make(chan error, 1)
	go func() {
		done <- syncText(ctx, func(line string) error { toPhone <- line; return nil }, nil, url, 5<<20, "USB", nil)
	}()
	for _, text := range []string{strings.Repeat("x", 2<<20), "ok"} {
		select {
		case daemon.events <- map[string]string{"origin": "linux", "text": text}:
		case err := <-done:
			t.Fatalf("dropped stream: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	select {
	case line := <-toPhone:
		if line != "SET b2s=" {
			t.Fatalf("unexpected message length %d", len(line))
		}
	case err := <-done:
		t.Fatalf("dropped stream: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	cancel()
	<-done
}

type slowLink struct {
	ctx   context.Context
	delay time.Duration
	data  strings.Builder
}

func (w *slowLink) Write(b []byte) (int, error) {
	select {
	case <-w.ctx.Done():
		return 0, w.ctx.Err()
	case <-time.After(w.delay):
		return w.data.Write(b)
	}
}

func TestWriteDeadlineTracksProgress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		w := &slowLink{ctx: ctx, delay: 300 * time.Millisecond}
		line := "SET " + base64.StdEncoding.EncodeToString(make([]byte, maxTextBytes))
		start := time.Now()
		if err := writeLine(w, line, cancel); err != nil || w.data.String() != line+"\n" || time.Since(start) <= 15*time.Second {
			t.Fatalf("slow transfer after %s: %v", time.Since(start), err)
		}
		w.delay = time.Minute
		start = time.Now()
		if err := writeLine(w, "PING", cancel); err == nil || time.Since(start) != 15*time.Second {
			t.Fatalf("stalled transfer after %s: %v", time.Since(start), err)
		}
	})
}

func TestHeartbeatExcludesSlowWrites(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lines, copies := make(chan string), make(chan string)
		done := make(chan error, 1)
		pings := make(chan struct{}, 2)
		send := func(line string) error {
			if line == "PING" {
				pings <- struct{}{}
			} else {
				time.Sleep(25 * time.Second)
			}
			return nil
		}
		go func() { done <- exchange(t.Context(), phone.Client{}, send, lines, copies, 1024) }()
		<-pings
		copies <- "large copy"
		// The second tick expires during SET. Give it a chance to run before
		// delivering the phone's reply, as if select picked that tick first.
		time.Sleep(26 * time.Second)
		select {
		case lines <- "PONG":
		case err := <-done:
			t.Fatalf("slow write dropped session: %v", err)
		}
		<-pings
		if err := <-done; err == nil || !strings.Contains(err.Error(), "phone stopped responding") {
			t.Fatalf("missing heartbeat should disconnect, got %v", err)
		}
	})
}

func TestSleepingPhoneIsPingedRarelyButStillChecked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lines := make(chan string)
		done := make(chan error, 1)
		var pings atomic.Int32
		var unplugged atomic.Bool
		send := func(string) error {
			pings.Add(1)
			if !unplugged.Load() {
				go func() { lines <- "PONG" }()
			}
			return nil
		}
		go func() { done <- exchange(t.Context(), phone.Client{}, send, lines, nil, 1024) }()
		lines <- "ASLEEP"
		time.Sleep(time.Hour + time.Second)
		if got := pings.Load(); got < 1 || got > 12 {
			t.Fatalf("sent %d pings in an hour with the screen off", got)
		}
		lines <- "AWAKE"
		pings.Store(0)
		time.Sleep(time.Minute + time.Second)
		if got := pings.Load(); got != 3 {
			t.Fatalf("sent %d pings in a minute with the screen on", got)
		}
		lines <- "ASLEEP"
		synctest.Wait()
		unplugged.Store(true)
		start := time.Now()
		if err := <-done; err == nil || !strings.Contains(err.Error(), "phone stopped responding") {
			t.Fatalf("lost link: %v", err)
		}
		if waited := time.Since(start); waited > 6*time.Minute {
			t.Fatalf("noticed the lost link after %s", waited)
		}
	})
}

func TestFailedCopyIsSentAgainAfterReconnect(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	daemon, url := newFakeDaemon(t)
	done := make(chan error, 1)
	go func() {
		done <- syncText(ctx, func(string) error { return io.ErrClosedPipe }, nil, url, 1024, "Wi-Fi", nil)
	}()
	select {
	case daemon.events <- map[string]string{"origin": "linux", "text": "ok"}:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	var failed *undeliveredCopy
	if err := <-done; !errors.As(err, &failed) {
		t.Fatalf("lost the copy: %v", err)
	}

	for age, want := range map[time.Duration]int{time.Minute: 1, resendDeadline: 0} {
		lines := make(chan string)
		close(lines)
		var sent []string
		failed.copiedAt = time.Now().Add(-age)
		syncText(ctx, func(line string) error { sent = append(sent, line); return nil }, lines, url, 1024, "Wi-Fi", failed)
		if len(sent) != want || want == 1 && (!strings.HasPrefix(sent[0], "RESEND 60") || !strings.HasSuffix(sent[0], " b2s=")) {
			t.Errorf("copy from %s ago: sent %q", age, sent)
		}
	}

	failed.copiedAt = time.Now()
	err := syncText(ctx, func(string) error { return io.ErrClosedPipe }, nil, url, 1024, "Wi-Fi", failed)
	if again := (*undeliveredCopy)(nil); err == nil || errors.As(err, &again) {
		t.Fatalf("a copy that failed twice would reconnect again: %v", err)
	}
}
