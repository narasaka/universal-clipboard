package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const statefulSystemctl = `#!/bin/sh
echo "$2" >> "$HOME/calls"
unit="$XDG_CONFIG_HOME/systemd/user/uclip.service"
case "$2 $3" in
  "show --property=LoadState") test -e "$unit" && echo loaded || echo not-found ;;
  "show --property=UnitFileState") test ! -e "$unit" || { test -e "$HOME/enabled" && echo enabled || echo disabled; } ;;
  enable*|reenable*) test -z "$FAIL_ENABLE" || exit 1; : > "$HOME/enabled" ;;
  disable*) rm -f "$HOME/enabled" ;;
esac
`

func startsAtLogin(home string) bool {
	_, err := os.Stat(filepath.Join(home, "enabled"))
	return err == nil
}

func systemctlHome(t *testing.T) string {
	t.Helper()
	home := setupHome(t)
	t.Setenv("PATH", filepath.Join(home, "bin")+":/usr/bin:/bin")
	if err := os.WriteFile(filepath.Join(home, "bin", "systemctl"), []byte(statefulSystemctl), 0755); err != nil {
		t.Fatal(err)
	}
	return home
}

func TestSetupKeepsAutostartOff(t *testing.T) {
	home := systemctlHome(t)
	for _, step := range []struct {
		args []string
		want bool
	}{
		{[]string{"setup"}, true},
		{[]string{"autostart", "off"}, false},
		{[]string{"setup"}, false},
		{[]string{"autostart", "on"}, true},
		{[]string{"setup"}, true},
	} {
		if err := runCLI(step.args...); err != nil {
			t.Fatal(err)
		}
		if got := startsAtLogin(home); got != step.want {
			t.Fatalf("after uclip %s, starts at login = %v", strings.Join(step.args, " "), got)
		}
	}
	calls, err := os.ReadFile(filepath.Join(home, "calls"))
	if err != nil || strings.Count(string(calls), "restart\n") != 3 || strings.Contains(string(calls), "stop\n") {
		t.Fatalf("changing autostart should leave running sync alone: %s (%v)", calls, err)
	}
}

func TestAutostartOnRestoresAMissingSessionEntry(t *testing.T) {
	home := systemctlHome(t)
	if err := runCLI("setup"); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(home, "config", "autostart", "uclip-session.desktop")
	if err := os.Remove(entry); err != nil {
		t.Fatal(err)
	}
	if err := runCLI("autostart", "on"); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(entry); err != nil || string(got) != sessionAutostart {
		t.Fatalf("desktops without graphical-session.target cannot start sync at login: %q (%v)", got, err)
	}
	const custom = "[Desktop Entry]\nHidden=true\n"
	if err := os.WriteFile(entry, []byte(custom), 0644); err != nil {
		t.Fatal(err)
	}
	if err := runCLI("autostart", "on"); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(entry); err != nil || string(got) != custom {
		t.Fatalf("autostart replaced a customized entry: %q (%v)", got, err)
	}
}

func TestSetupEnablesAutostartAfterAFailedFirstRun(t *testing.T) {
	home := systemctlHome(t)
	blocked := filepath.Join(home, "config", "autostart")
	if err := installFile(blocked, nil); err != nil {
		t.Fatal(err)
	}
	if err := runCLI("setup"); err == nil {
		t.Fatal("wanted an autostart entry failure")
	}
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}
	if err := runCLI("setup"); err != nil {
		t.Fatal(err)
	}
	if !startsAtLogin(home) {
		t.Fatal("a blocked autostart entry left autostart off")
	}
	for _, leftover := range []string{"enabled", "config/systemd/user/uclip.service"} {
		if err := os.Remove(filepath.Join(home, leftover)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("FAIL_ENABLE", "1")
	if err := installUnit("uclip", desktopUnit("/bin/uclip", ""), false); err == nil {
		t.Fatal("wanted enable failure")
	}
	t.Setenv("FAIL_ENABLE", "")
	if err := runCLI("setup"); err != nil {
		t.Fatal(err)
	}
	if !startsAtLogin(home) {
		t.Fatal("the failed setup left autostart off")
	}
}
