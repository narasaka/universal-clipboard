package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// This is the on-disk format written by v0.3.1, including systemd escaping.
func legacyDesktopUnit(bin string) string {
	return `[Unit]
Description=UClip desktop clipboard sync
After=graphical-session.target network-online.target
PartOf=graphical-session.target

[Service]
ExecStart=:` + unitArg(bin) + ` up
Restart=always
RestartSec=2
TimeoutStopSec=8
Environment="WAYLAND_DISPLAY=wayland-1"
Environment="DISPLAY=:1"
Environment="XAUTHORITY=/expired"
Environment="XDG_RUNTIME_DIR=/run/user/999"
` + savedEnvironment + `
[Install]
WantedBy=default.target
`
}

const savedEnvironment = `Environment="XDG_CONFIG_HOME=/home/tester/my config"
Environment="TS_SOCKET=/tmp/test%%socket"
Environment="ADB_SERVER_SOCKET=tcp:localhost:5038"
`

func TestMigrateGeneratedDesktopUnit(t *testing.T) {
	const bin = "/home/a user/%%/uclip"
	old := legacyDesktopUnit(bin)
	early := strings.ReplaceAll(old, "TimeoutStopSec=8\n", "")
	early = strings.ReplaceAll(early, "Environment=\"XAUTHORITY=/expired\"\n", "")
	for _, src := range []string{old, early} {
		if got := migratedDesktopUnit(bin, src); got != desktopUnit(bin, savedEnvironment) {
			t.Errorf("unexpected migration:\n%s", got)
		}
	}
	for _, src := range []string{
		desktopUnit(bin, savedEnvironment),
		legacyDesktopUnit("/different/uclip"),
		strings.Replace(old, " up\n", " up --images\n", 1),
		strings.Replace(old, "RestartSec=2", "RestartSec=15", 1),
		strings.Replace(old, "[Install]", "ExecStartPost=/bin/true\n[Install]", 1),
		strings.Replace(old, `DISPLAY=:1"`, `DISPLAY=:1" "CUSTOM=keep"`, 1),
	} {
		if migratedDesktopUnit(bin, src) != "" {
			t.Errorf("unexpected rewrite of %s", src)
		}
	}
}

func migrationHome(t *testing.T) (bin, path, entry string) {
	t.Helper()
	home := setupHome(t)
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(home, "config/systemd/user/uclip.service")
	entry = filepath.Join(home, "config/autostart/uclip-session.desktop")
	if err := installFile(path, []byte(legacyDesktopUnit(bin))); err != nil {
		t.Fatal(err)
	}
	t.Setenv("INVOCATION_ID", "test")
	t.Setenv("SERVICE_PID", strconv.Itoa(os.Getpid()))
	t.Setenv("SERVICE_FILE", path)
	t.Setenv("UNIT_STATE", "enabled")
	t.Setenv("RELOAD_STATUS", "0")
	const ctl = `#!/bin/sh
echo "$*" >> "$HOME/calls"
case "$2" in
show) printf 'MainPID=%s\nFragmentPath=%s\nUnitFileState=%s\n' "$SERVICE_PID" "$SERVICE_FILE" "$UNIT_STATE";;
reenable|daemon-reload) exit "$RELOAD_STATUS";;
esac
`
	if err := os.WriteFile(filepath.Join(home, "bin/systemctl"), []byte(ctl), 0755); err != nil {
		t.Fatal(err)
	}
	return bin, path, entry
}

func migrationFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestOldUpdaterRestartsIntoMigration(t *testing.T) {
	bin, path, entry := migrationHome(t)
	t.Setenv("SERVICE_PID", "0")
	if migrateOnServiceStart() {
		t.Fatal("foreground daemon migrated a service")
	}
	t.Setenv("SERVICE_PID", strconv.Itoa(os.Getpid()))
	if got := migrationFile(t, path); got != legacyDesktopUnit(bin) {
		t.Fatal("foreground daemon changed the unit")
	}
	// An old updater runs the new binary as 'up' under the stale unit.
	// Migration must finish before the daemon even tries the clipboard.
	openClipboard = nil
	if err := runCLI("up"); err != nil {
		t.Fatal(err)
	}
	if migrationFile(t, path) != desktopUnit(bin, savedEnvironment) || migrationFile(t, entry) != sessionAutostart {
		t.Fatal("incorrect service or autostart entry")
	}
	if migrateOnServiceStart() {
		t.Fatal("migrated twice")
	}
	calls := migrationFile(t, filepath.Join(os.Getenv("HOME"), "calls"))
	if !strings.HasSuffix(calls, "--user reenable --quiet uclip.service\n--user --no-block --job-mode=ignore-dependencies try-restart uclip.service\n") {
		t.Fatalf("expected one asynchronous restart, got %s", calls)
	}
}

func TestUpgradeMigratesDisabledUnitWithoutStartingIt(t *testing.T) {
	bin, path, entry := migrationHome(t)
	t.Setenv("UNIT_STATE", "disabled")
	t.Setenv("SERVICE_PID", "0")
	if err := installFile(entry, []byte("Hidden=true\n")); err != nil {
		t.Fatal(err)
	}
	out := captureSetupOutput(t, func() error { return restartUpgradedServices(bin) })
	if strings.Contains(out, "Run uclip setup") || migrationFile(t, path) != desktopUnit(bin, savedEnvironment) {
		t.Fatalf("migration failed: %s", out)
	}
	calls := migrationFile(t, filepath.Join(os.Getenv("HOME"), "calls"))
	if strings.Contains(calls, "enable") || !strings.Contains(calls, "--user daemon-reload\n") || !strings.HasSuffix(calls, "--user try-restart uclip.service\n") {
		t.Fatalf("unexpected service changes: %s", calls)
	}
	if migrationFile(t, entry) != "Hidden=true\n" {
		t.Fatal("overwrote customized autostart entry")
	}
}

func TestFailedDesktopMigrationCanRetry(t *testing.T) {
	bin, path, entry := migrationHome(t)
	t.Setenv("RELOAD_STATUS", "1")
	if err := restartUpgradedServices(bin); err == nil {
		t.Fatal("expected reenable error")
	}
	if migrationFile(t, path) != legacyDesktopUnit(bin) {
		t.Fatal("failed migration did not restore the unit")
	}
	if _, err := os.Stat(entry); !os.IsNotExist(err) {
		t.Fatal("failed migration left a new autostart entry")
	}
	t.Setenv("RELOAD_STATUS", "0")
	if err := restartUpgradedServices(bin); err != nil {
		t.Fatal(err)
	}
	if migrationFile(t, path) != desktopUnit(bin, savedEnvironment) {
		t.Fatal("retry failed")
	}
}

func TestMigrationLeavesUnmanagedUnitsAlone(t *testing.T) {
	bin, path, entry := migrationHome(t)
	t.Setenv("SERVICE_FILE", "/etc/systemd/user/uclip.service")
	if migrateOnServiceStart() {
		t.Fatal("migrated a different loaded service")
	}
	t.Setenv("SERVICE_FILE", path)
	target := path + ".managed"
	if err := os.Rename(path, target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	if err := restartUpgradedServices(bin); err != nil {
		t.Fatal(err)
	}
	if link, err := os.Readlink(path); err != nil || link != target || migrationFile(t, target) != legacyDesktopUnit(bin) {
		t.Fatal("replaced a symlinked service")
	}
	if _, err := os.Stat(entry); !os.IsNotExist(err) {
		t.Fatal("unexpected autostart entry")
	}
}
