package main

import (
	"bytes"
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/narasaka/universal-clipboard/internal/config"
)

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestStartIPhoneRetriesBridge(t *testing.T) {
	setupHome(t)
	if err := installFile(pairingPath(), []byte("saved\n")); err != nil {
		t.Fatal(err)
	}
	if err := installFile(iphoneSettingsPath(), []byte(`{"wifi":true}`)); err != nil {
		t.Fatal(err)
	}
	type call struct {
		id   string
		wifi bool
	}
	calls := make(chan call, 8)
	oldRun, oldDelay := runIPhoneBridge, bridgeRestartDelay
	runIPhoneBridge = func(_ context.Context, id string, wifi bool, _, _ int, _ bool) error {
		calls <- call{id, wifi}
		return errors.New("phone asleep")
	}
	bridgeRestartDelay = time.Millisecond
	t.Cleanup(func() { runIPhoneBridge, bridgeRestartDelay = oldRun, oldDelay })

	var out syncBuffer
	var wg sync.WaitGroup
	ctx, cancel := context.WithCancel(context.Background())
	startIPhone(ctx, config.Default(), log.New(&out, "", 0), &wg)
	for range 2 {
		select {
		case c := <-calls:
			if c != (call{"saved", true}) {
				t.Fatalf("unexpected bridge call: %+v", c)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("bridge not retried; log:\n%s", out.String())
		}
	}
	cancel()
	wg.Wait()
	if got := out.String(); !bytes.Contains([]byte(got), []byte("iphone: sync interrupted: phone asleep")) {
		t.Fatalf("unexpected log:\n%s", got)
	}
}

func TestStartIPhoneDefersToOldService(t *testing.T) {
	setupHome(t)
	if err := installFile(legacyIPhoneUnit(), []byte("[Service]\n")); err != nil {
		t.Fatal(err)
	}
	if err := installFile(iphoneSettingsPath(), []byte(`{"wifi":true}`)); err != nil {
		t.Fatal(err)
	}
	if err := installFile(pairingPath(), []byte("saved\n")); err != nil {
		t.Fatal(err)
	}
	called := false
	oldRun := runIPhoneBridge
	runIPhoneBridge = func(context.Context, string, bool, int, int, bool) error { called = true; return nil }
	t.Cleanup(func() { runIPhoneBridge = oldRun })
	var out syncBuffer
	var wg sync.WaitGroup
	startIPhone(context.Background(), config.Default(), log.New(&out, "", 0), &wg)
	wg.Wait()
	if called || !bytes.Contains([]byte(out.String()), []byte("separate uclip-iphone service")) {
		t.Fatalf("expected to defer to the old service (called=%v):\n%s", called, out.String())
	}
}

func TestStartIPhoneWithoutPairingDoesNothing(t *testing.T) {
	setupHome(t)
	called := false
	oldRun := runIPhoneBridge
	runIPhoneBridge = func(context.Context, string, bool, int, int, bool) error { called = true; return nil }
	t.Cleanup(func() { runIPhoneBridge = oldRun })
	var wg sync.WaitGroup
	startIPhone(context.Background(), config.Default(), log.New(&syncBuffer{}, "", 0), &wg)
	wg.Wait()
	if called {
		t.Fatal("bridge started without a pairing")
	}
}

func TestUpgradeDoesNotResumeDisabledIPhone(t *testing.T) {
	for _, check := range []string{"is-enabled", "is-active"} {
		t.Run(check, func(t *testing.T) { testLegacyPause(t, check) })
	}
}

func testLegacyPause(t *testing.T, check string) {
	home := setupHome(t)
	if err := os.WriteFile(filepath.Join(home, "bin", "systemctl"), []byte("#!/bin/sh\n[ \"$4\" != uclip-iphone.service ] || [ \"$2\" != "+check+" ]\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := installFile(pairingPath(), []byte("saved\n")); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(home, "config/systemd/user/uclip-iphone.service")
	if err := installFile(old, []byte("[Service]\nExecStart=:\"/bin/uclip\" iphone --wifi\n")); err != nil {
		t.Fatal(err)
	}
	oldRun := runIPhoneBridge
	defer func() { runIPhoneBridge = oldRun }()
	for _, step := range []string{"upgrade", "desktop setup"} {
		if step == "desktop setup" {
			if err := runCLI("setup"); err != nil {
				t.Fatal(err)
			}
		}
		ctx, cancel := context.WithCancel(context.Background())
		called := false
		runIPhoneBridge = func(context.Context, string, bool, int, int, bool) error { called = true; cancel(); return nil }
		var wg sync.WaitGroup
		startIPhone(ctx, config.Default(), log.New(&syncBuffer{}, "", 0), &wg)
		wg.Wait()
		cancel()
		if called {
			t.Errorf("%s resumed a disabled phone", step)
		}
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatal("disabled unit was removed")
	}
}
