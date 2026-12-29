package main

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/narasaka/universal-clipboard/internal/clipboard"
	"github.com/narasaka/universal-clipboard/internal/config"
)

type testClipboard struct{ clipboard.Backend }

func (testClipboard) Close() error { return nil }

func setupHome(t *testing.T) string {
	t.Helper()
	old := openClipboard
	openClipboard = func(clipboard.Options) (clipboard.Backend, error) { return testClipboard{}, nil }
	t.Cleanup(func() { openClipboard = old })
	home := filepath.Join(t.TempDir(), "home space")
	bin := filepath.Join(home, "bin")
	if err := os.MkdirAll(bin, 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_RUNTIME_DIR", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("PATH", bin)
	t.Setenv("WAYLAND_DISPLAY", "wayland-1")
	t.Setenv("DISPLAY", "")
	for _, tool := range []string{"systemctl", "wl-copy", "wl-paste"} {
		if err := os.WriteFile(filepath.Join(bin, tool), []byte("#!/bin/sh\necho \"$0 $@\" >> \"$HOME/calls\"\n"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

func TestSetupUsesCurrentGraphicalSession(t *testing.T) {
	home := setupHome(t)
	t.Setenv("DISPLAY", ":1")
	t.Setenv("XAUTHORITY", filepath.Join(home, ".mutter-Xwaylandauth.temporary"))
	t.Setenv("TS_SOCKET", filepath.Join(home, "tailscale.sock"))
	path := filepath.Join(home, "config/systemd/user/uclip.service")
	if err := installFile(path, []byte("[Service]\nEnvironment=XAUTHORITY=/old/login\n")); err != nil {
		t.Fatal(err)
	}
	if err := runCLI("setup"); err != nil {
		t.Fatal(err)
	}
	unit, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"DISPLAY", "WAYLAND_DISPLAY", "XAUTHORITY", "XDG_RUNTIME_DIR"} {
		if strings.Contains(string(unit), key+"=") {
			t.Errorf("unit pins %s to the setup session:\n%s", key, unit)
		}
	}
	for _, want := range []string{
		unitArg("TS_SOCKET=" + os.Getenv("TS_SOCKET")),
		unitArg("XDG_CONFIG_HOME=" + os.Getenv("XDG_CONFIG_HOME")),
		"Type=notify", "After=graphical-session.target", "PartOf=graphical-session.target",
		"WantedBy=graphical-session.target", "StartLimitIntervalSec=30s", "StartLimitBurst=8",
	} {
		if !strings.Contains(string(unit), want) {
			t.Errorf("missing %q in unit:\n%s", want, unit)
		}
	}
	calls, err := os.ReadFile(filepath.Join(home, "calls"))
	ctl := filepath.Join(home, "bin", "systemctl") + " --user "
	want := ctl + "show --property=UnitFileState --value uclip.service\n" +
		ctl + "daemon-reload\n" +
		ctl + "reenable --quiet uclip.service\n" +
		ctl + "restart uclip.service\n" +
		ctl + "is-active --quiet graphical-session.target\n"
	if err != nil || string(calls) != want {
		t.Fatalf("unexpected service migration: %s (%v)", calls, err)
	}
}

func captureSetupOutput(t *testing.T, run func() error) string {
	t.Helper()
	out, err := os.CreateTemp(t.TempDir(), "output")
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	old := os.Stdout
	os.Stdout = out
	defer func() { os.Stdout = old }()
	if err := run(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(out.Name())
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestSetupExplainsSessionStartup(t *testing.T) {
	home := setupHome(t)
	const stub = `#!/bin/sh
if [ "$*" = "--user is-active --quiet graphical-session.target" ]; then exit "$TARGET_STATUS"; fi
`
	if err := os.WriteFile(filepath.Join(home, "bin", "systemctl"), []byte(stub), 0755); err != nil {
		t.Fatal(err)
	}
	for status, wantHint := range map[string]bool{"0": false, "3": true} {
		t.Setenv("TARGET_STATUS", status)
		output := captureSetupOutput(t, func() error { return runCLI("setup") })
		if strings.Contains(output, sessionStartupURL) != wantHint || strings.Contains(output, "starts automatically") {
			t.Fatalf("unexpected startup advice for target status %s: %s", status, output)
		}
	}
}

func TestUpgradeExplainsPinnedDisplay(t *testing.T) {
	home := setupHome(t)
	path := filepath.Join(home, "config/systemd/user/uclip.service")
	for env, wantHint := range map[string]bool{"DISPLAY=:0": true, "WAYLAND_DISPLAY=wayland-1": true, "TS_SOCKET=/tmp/ts": false} {
		unit := "[Service]\nExecStart=:\"/bin/uclip\" up\nEnvironment=" + unitArg(env) + "\n"
		if err := installFile(path, []byte(unit)); err != nil {
			t.Fatal(err)
		}
		output := captureSetupOutput(t, func() error { return restartUpgradedServices("/bin/uclip") })
		if strings.Contains(output, "Run uclip setup once") != wantHint {
			t.Fatalf("unexpected upgrade advice for %s: %s", env, output)
		}
	}
}

func TestDiagnosticsAfterLegacyUpgrade(t *testing.T) {
	home := setupHome(t)
	t.Setenv("TS_SOCKET", filepath.Join(home, "absent"))
	openClipboard = func(clipboard.Options) (clipboard.Backend, error) { return nil, os.ErrNotExist }
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, "config/systemd/user/uclip.service")
	for _, tc := range []struct {
		bin      string
		args     []string
		wantErr  string
		wantHint bool
	}{
		{bin, []string{"status", "--port", "0"}, "daemon not reachable", true},
		{bin, []string{"status", "--port", "0", "--json"}, "daemon not reachable", false},
		{"/other/uclip", []string{"status", "--port", "0"}, "daemon not reachable", false},
		{bin, []string{"doctor"}, "", true},
		{bin, []string{"up"}, "init clipboard backend", true},
		{bin, []string{"up", "--port", "12345"}, "init clipboard backend", false},
	} {
		unit := "[Service]\nExecStart=:" + unitArg(tc.bin) + " up\nEnvironment=\"DISPLAY=:0\"\n"
		if err := installFile(path, []byte(unit)); err != nil {
			t.Fatal(err)
		}
		output := captureSetupOutput(t, func() error {
			err := runCLI(tc.args...)
			if tc.wantErr == "" {
				return err
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("unexpected result for %v: %v", tc.args, err)
			}
			return nil
		})
		if strings.Contains(output, "Run uclip setup once") != tc.wantHint {
			t.Errorf("unexpected output for %+v: %q", tc, output)
		}
	}
}

func TestSessionAutostartRespectsDisabledService(t *testing.T) {
	home := setupHome(t)
	if err := runCLI("setup"); err != nil {
		t.Fatal(err)
	}
	entry, err := os.ReadFile(filepath.Join(home, "config/autostart/uclip-session.desktop"))
	if err != nil {
		t.Fatal(err)
	}
	_, command, ok := strings.Cut(string(entry), "Exec=sh -c ")
	if !ok {
		t.Fatalf("missing autostart command: %s", entry)
	}
	line, _, _ := strings.Cut(command, "\n")
	script, err := strconv.Unquote(line)
	if err != nil {
		t.Fatal(err)
	}
	const stub = `#!/bin/sh
case "$*" in
  "--user is-enabled --quiet uclip.service") exit "$ENABLED_STATUS" ;;
  "--user --no-block restart uclip.service") test "$ENABLED_STATUS" = 0 && echo restarted ;;
  *) exit 2 ;;
esac
`
	if err := os.WriteFile(filepath.Join(home, "bin", "systemctl"), []byte(stub), 0755); err != nil {
		t.Fatal(err)
	}
	for status, want := range map[string]string{"1": "", "0": "restarted\n"} {
		t.Setenv("ENABLED_STATUS", status)
		if got, err := exec.Command("/bin/sh", "-c", script).CombinedOutput(); err != nil || string(got) != want {
			t.Fatalf("is-enabled exit %s: got %q (%v), want %q", status, got, err, want)
		}
	}
}

func TestNotifyReady(t *testing.T) {
	t.Setenv("NOTIFY_SOCKET", "")
	if err := notifyReady(); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(t.TempDir(), "notify")
	listener, err := net.ListenPacket("unixgram", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	t.Setenv("NOTIFY_SOCKET", socket)
	if err := notifyReady(); err != nil {
		t.Fatal(err)
	}
	if err := listener.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	var msg [128]byte
	n, _, err := listener.ReadFrom(msg[:])
	if err != nil || string(msg[:n]) != "READY=1" {
		t.Fatalf("notification %q (%v)", msg[:n], err)
	}
}

func TestSetupIPhone(t *testing.T) {
	home := setupHome(t)
	if err := installFile(pairingPath(), []byte("saved\n")); err != nil {
		t.Fatal(err)
	}
	if err := runCLI("setup", "--iphone", "--reuse", "--wifi"); err != nil {
		t.Fatal(err)
	}
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	unit, err := os.ReadFile(filepath.Join(home, "config/systemd/user/uclip.service"))
	if err != nil || !strings.Contains(string(unit), unitArg(bin)+" up") {
		t.Fatalf("unexpected uclip unit: %s (%v)", unit, err)
	}
	if _, err := os.Stat(filepath.Join(home, "config/systemd/user/uclip-iphone.service")); !os.IsNotExist(err) {
		t.Fatalf("iPhone sync should run inside the daemon, not its own unit: %v", err)
	}
	if settings, err := os.ReadFile(iphoneSettingsPath()); err != nil || !strings.Contains(string(settings), `"wifi":true`) {
		t.Fatalf("unexpected iPhone settings: %s (%v)", settings, err)
	}
	calls, err := os.ReadFile(filepath.Join(home, "calls"))
	if err != nil || !strings.Contains(string(calls), "--user restart uclip.service") {
		t.Fatalf("unexpected setup commands: %s (%v)", calls, err)
	}
}

func TestSetupRetiresIPhoneUnit(t *testing.T) {
	home := setupHome(t)
	if err := installFile(pairingPath(), []byte("saved\n")); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(home, "config/systemd/user/uclip-iphone.service")
	if err := installFile(old, []byte("[Service]\n")); err != nil {
		t.Fatal(err)
	}
	if err := runCLI("setup", "--iphone", "--reuse"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("old iPhone unit kept: %v", err)
	}
	calls, err := os.ReadFile(filepath.Join(home, "calls"))
	if err != nil || !strings.Contains(string(calls), "disable --now --quiet uclip-iphone.service") {
		t.Fatalf("old iPhone service not stopped: %s (%v)", calls, err)
	}
}

// Upgrading from the separate iPhone service must keep its Wi-Fi choice,
// whichever setup removes the old unit.
func TestSetupKeepsOldIPhoneWifi(t *testing.T) {
	for _, tc := range []struct {
		name, execStart string
		args            []string
		want            string
	}{
		{"desktop setup keeps Wi-Fi", `"/home/maya/go/bin/uclip" iphone --wifi`, []string{"setup"}, `"wifi":true`},
		{"desktop setup keeps USB only", `"/home/maya/go/bin/uclip" iphone`, []string{"setup"}, `"wifi":false`},
		{"iPhone setup choice wins", `"/home/maya/go/bin/uclip" iphone --wifi`, []string{"setup", "--iphone", "--reuse"}, `"wifi":false`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := setupHome(t)
			if err := installFile(pairingPath(), []byte("saved\n")); err != nil {
				t.Fatal(err)
			}
			old := filepath.Join(home, "config/systemd/user/uclip-iphone.service")
			if err := installFile(old, []byte("[Service]\nExecStart=:"+tc.execStart+"\nRestart=always\n")); err != nil {
				t.Fatal(err)
			}
			if err := runCLI(tc.args...); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(old); !os.IsNotExist(err) {
				t.Fatalf("old iPhone unit kept: %v", err)
			}
			settings, err := os.ReadFile(iphoneSettingsPath())
			if err != nil || !strings.Contains(string(settings), tc.want) {
				t.Fatalf("iphone.json = %s (%v), want %s", settings, err, tc.want)
			}
		})
	}
}

func TestSetupRejectsInvalidOptionsBeforeStartingServices(t *testing.T) {
	home := setupHome(t)
	for _, args := range [][]string{{"--wifi"}, {"--iphone", "--relay", ":8377"}, {"--iphone", "--reuse"}, {"--relay", "bad"}} {
		if err := runCLI(append([]string{"setup"}, args...)...); err == nil {
			t.Fatalf("expected error for %v", args)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "calls")); !os.IsNotExist(err) {
		t.Fatal("unexpected external command")
	}
}

func TestSetupHeadlessRelay(t *testing.T) {
	home := setupHome(t)
	t.Setenv("WAYLAND_DISPLAY", "")
	if err := runCLI("setup", "--relay", ":8378"); err != nil {
		t.Fatal(err)
	}
	unit, err := os.ReadFile(filepath.Join(home, "config/systemd/user/uclip-relay.service"))
	if err != nil || !strings.Contains(string(unit), `relay --listen ":8378"`) {
		t.Fatalf("unexpected relay unit: %s (%v)", unit, err)
	}
}

func TestCanceledPairingPreservesSavedPhone(t *testing.T) {
	home := setupHome(t)
	t.Setenv("USBMUXD_SOCKET_ADDRESS", filepath.Join(home, "absent"))
	if err := installFile(pairingPath(), []byte("previous\n")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := command().Run(ctx, []string{"uclip", "setup", "--iphone"}); err == nil {
		t.Fatal("expected pairing failure")
	}
	if id, err := savedPhone(); err != nil || id != "previous" {
		t.Fatalf("pairing changed: %q (%v)", id, err)
	}
	if _, err := os.Stat(filepath.Join(home, "calls")); !os.IsNotExist(err) {
		t.Fatal("unexpected external command")
	}
}

func runCLI(args ...string) error {
	return command().Run(context.Background(), append([]string{"uclip"}, args...))
}

func TestBackgroundSyncControls(t *testing.T) {
	home := setupHome(t)
	ctl := `#!/bin/sh
case "$2" in
  show) echo "$LOAD_STATE" ;;
  is-enabled) test "$PHONE_ENABLED" = yes ;;
  start|stop) echo "$@" >> "$HOME/actions" ;;
  *) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(home, "bin", "systemctl"), []byte(ctl), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LOAD_STATE", "not-found")
	if err := runCLI("stop"); err != nil {
		t.Fatal(err)
	}
	if err := runCLI("start"); err == nil || !strings.Contains(err.Error(), "uclip setup") {
		t.Fatalf("expected setup guidance, got %v", err)
	}
	t.Setenv("LOAD_STATE", "loaded")
	t.Setenv("PHONE_ENABLED", "yes")
	for _, action := range []string{"stop", "stop", "start", "start"} {
		if err := runCLI(action); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PHONE_ENABLED", "no")
	if err := runCLI("start"); err != nil {
		t.Fatal(err)
	}
	if err := runCLI("stop", "unexpected"); err == nil {
		t.Fatal("unexpected arguments should prevent a stop")
	}
	want := `--user stop uclip.service
--user stop uclip.service
--user start uclip.service uclip-iphone.service
--user start uclip.service uclip-iphone.service
--user start uclip.service
`
	if got, err := os.ReadFile(filepath.Join(home, "actions")); err != nil || string(got) != want {
		t.Fatalf("unexpected systemctl actions: %s (%v)", got, err)
	}
}

func TestCopyPreservesFlagLikeText(t *testing.T) {
	home := setupHome(t)
	if err := os.WriteFile(filepath.Join(home, "bin", "wl-copy"), []byte("#!/bin/sh\n/bin/cat > \"$HOME/copied\"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := runCLI("copy", "--help", "🍏", "-v"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		got, err := os.ReadFile(filepath.Join(home, "copied"))
		if err == nil && string(got) == "--help 🍏 -v" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("copy: %q (%v)", got, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestUpgradeRestartsMatchingServices(t *testing.T) {
	home := setupHome(t)
	dir := filepath.Join(home, "config", "systemd", "user")
	for name, cmd := range map[string]string{"uclip": "up", "uclip-iphone": "iphone --wifi", "uclip-relay": "relay"} {
		bin := "/home/user name/uc%lip"
		if name == "uclip-relay" {
			bin = "/other/uclip"
		}
		if err := installFile(filepath.Join(dir, name+".service"), []byte("[Service]\nExecStart=:"+unitArg(bin)+" "+cmd+"\n")); err != nil {
			t.Fatal(err)
		}
	}
	if err := restartUpgradedServices("/home/user name/uc%lip"); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(home, "calls"))
	if err != nil || !strings.HasSuffix(string(got), "--user try-restart uclip.service uclip-iphone.service\n") {
		t.Fatalf("restarts: %q, %v", got, err)
	}
}

func TestUpgradeLeavesOtherPhoneServiceAlone(t *testing.T) {
	home := setupHome(t)
	dir := filepath.Join(home, "config", "systemd", "user")
	for name, cmd := range map[string]string{"uclip": `"/current/uclip" up`, "uclip-iphone": `"/other/uclip" iphone --wifi`} {
		if err := installFile(filepath.Join(dir, name+".service"), []byte("[Service]\nExecStart=:"+cmd+"\n")); err != nil {
			t.Fatal(err)
		}
	}
	if err := restartUpgradedServices("/current/uclip"); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(home, "calls"))
	if err != nil || !strings.HasSuffix(string(got), "--user try-restart uclip.service --job-mode=ignore-dependencies\n") || strings.Contains(string(got), "uclip-iphone") {
		t.Fatalf("unexpected action: %q, %v", got, err)
	}
}

func TestUpgradeRevivesCrashedServiceOnly(t *testing.T) {
	home := setupHome(t)
	unit := filepath.Join(home, "config", "systemd", "user", "uclip.service")
	if err := installFile(unit, []byte("[Service]\nExecStart=:\"/bin/uclip\" up\n")); err != nil {
		t.Fatal(err)
	}
	ctl := "#!/bin/sh\n[ \"$2\" != show ] || { echo \"$STATE\"; exit; }\necho \"$2 $3\" >> \"$HOME/calls\"\n"
	if err := os.WriteFile(filepath.Join(home, "bin", "systemctl"), []byte(ctl), 0755); err != nil {
		t.Fatal(err)
	}
	for state, want := range map[string]string{
		"failed":   "try-restart uclip.service\nreset-failed uclip.service\nrestart uclip.service\n",
		"inactive": "try-restart uclip.service\n",
	} {
		t.Setenv("STATE", state)
		os.Remove(filepath.Join(home, "calls"))
		if err := restartUpgradedServices("/bin/uclip"); err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(filepath.Join(home, "calls")); err != nil || string(got) != want {
			t.Fatalf("%s service: %q, %v", state, got, err)
		}
	}
}

func TestPauseIPhone(t *testing.T) {
	home := setupHome(t)
	if err := installFile(pairingPath(), []byte("saved\n")); err != nil {
		t.Fatal(err)
	}
	if err := installFile(iphoneSettingsPath(), []byte(`{"wifi":true}`)); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, "config/uclip/config.json")
	if err := os.Symlink(filepath.Join(home, "settings.json"), path); err != nil {
		t.Fatal(err)
	}
	if err := installFile(filepath.Join(home, "settings.json"), []byte(`{"custom":"keep","device_id":"unchanged"}`)); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"stop", "start"} {
		if err := runCLI(action, "--iphone"); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Readlink(path); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(path)
		if err != nil || !strings.Contains(string(got), `"custom": "keep"`) || !strings.Contains(string(got), `"device_id": "unchanged"`) || !strings.Contains(string(got), `"iphone_enabled": `+strconv.FormatBool(action == "start")) {
			t.Fatalf("unexpected config after %s: %s (%v)", action, got, err)
		}
	}
	got, err := os.ReadFile(filepath.Join(home, "calls"))
	if err != nil || !strings.Contains(string(got), "--user try-restart uclip.service") || !strings.Contains(string(got), "--user restart uclip.service") {
		t.Fatalf("unexpected calls: %s (%v)", got, err)
	}
}

func TestFailedSetupKeepsLegacyUnit(t *testing.T) {
	home := setupHome(t)
	if err := installFile(legacyIPhoneUnit(), []byte("[Service]\nExecStart=:\"/bin/uclip\" iphone --wifi\n")); err != nil {
		t.Fatal(err)
	}
	if err := installFile(pairingPath(), []byte("saved\n")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "bin", "systemctl"), []byte("#!/bin/sh\n[ \"$2\" != reenable ]\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := installUnit("uclip", "[Service]\n", false); err == nil {
		t.Fatal("wanted enable failure")
	}
	if !hasLegacyIPhoneUnit() {
		t.Fatal("setup removed the previous service before enabling its replacement")
	}
}

func TestSetupAndroidReuse(t *testing.T) {
	t.Setenv("ANDROID_ADB_SERVER_PORT", "15041")
	home := setupHome(t)
	if err := runCLI("setup", "--android", "--reuse"); err == nil || !strings.Contains(err.Error(), "no saved pairing") {
		t.Fatalf("want missing pairing error, got %v", err)
	}
	if err := installFile(androidPairingPath(), []byte(`{"serial":"R5CT0000000"}`)); err != nil {
		t.Fatal(err)
	}
	if err := runCLI("setup", "--android", "--wifi", "--reuse"); err == nil || !strings.Contains(err.Error(), "omit --reuse") {
		t.Fatalf("Wi-Fi was never configured: %v", err)
	}
	if err := runCLI("setup", "--android", "--reuse"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, "config/systemd/user/uclip-android.service")); !os.IsNotExist(err) {
		t.Fatalf("Android sync should run inside the daemon, not its own unit: %v", err)
	}
	unit, err := os.ReadFile(filepath.Join(home, "config/systemd/user/uclip.service"))
	if err != nil || strings.Contains(string(unit), "UCLIP_ADB=") {
		t.Fatalf("unexpected adb executable in unit: %s (%v)", unit, err)
	}
	if !strings.Contains(string(unit), unitArg("ANDROID_ADB_SERVER_PORT=15041")) {
		t.Fatal("custom adb port lost")
	}
	calls, err := os.ReadFile(filepath.Join(home, "calls"))
	if err != nil || strings.Contains(string(calls), "adb") || !strings.Contains(string(calls), "--user restart uclip.service") {
		t.Fatalf("unexpected setup commands: %s (%v)", calls, err)
	}
}

func TestSetupRejectsBothPhones(t *testing.T) {
	setupHome(t)
	if err := runCLI("setup", "--iphone", "--android"); err == nil || !strings.Contains(err.Error(), "usage") {
		t.Fatalf("want usage error, got %v", err)
	}
}

func TestPausePhones(t *testing.T) {
	home := setupHome(t)
	if err := installFile(pairingPath(), []byte("paired\n")); err != nil {
		t.Fatal(err)
	}
	if err := installFile(iphoneSettingsPath(), []byte(`{"wifi":true}`)); err != nil {
		t.Fatal(err)
	}
	if err := installFile(androidPairingPath(), []byte(`{"serial":"paired"}`)); err != nil {
		t.Fatal(err)
	}
	ctl := `#!/bin/sh
case "$2" in
  show) echo "$LOAD_STATE" ;;
  is-enabled) test "$PHONE_ENABLED" = yes ;;
  is-active) exit 0 ;;
  *) echo "$@" >> "$HOME/actions" ;;
esac
`
	if err := os.WriteFile(filepath.Join(home, "bin", "systemctl"), []byte(ctl), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LOAD_STATE", "loaded")
	t.Setenv("PHONE_ENABLED", "no")
	enabled := func() (bool, bool) {
		t.Helper()
		cfg, err := config.Load(config.DefaultPath())
		if err != nil {
			t.Fatal(err)
		}
		return cfg.IPhoneEnabled, cfg.AndroidEnabled
	}

	if err := runCLI("stop", "--android"); err != nil {
		t.Fatal(err)
	}
	if phone, droid := enabled(); !phone || droid {
		t.Fatalf("after stop --android: iphone=%v android=%v", phone, droid)
	}
	if err := runCLI("stop", "--iphone", "--android"); err != nil {
		t.Fatal(err)
	}
	if phone, droid := enabled(); phone || droid {
		t.Fatalf("after stop --iphone --android: iphone=%v android=%v", phone, droid)
	}
	if err := runCLI("start", "--iphone"); err != nil {
		t.Fatal(err)
	}
	if phone, droid := enabled(); !phone || droid {
		t.Fatalf("after start --iphone: iphone=%v android=%v", phone, droid)
	}
	// Stopping a phone must not start a stopped service; starting one may.
	want := `--user try-restart uclip.service
--user try-restart uclip.service
--user restart uclip.service
`
	if got, err := os.ReadFile(filepath.Join(home, "actions")); err != nil || string(got) != want {
		t.Fatalf("unexpected systemctl actions: %s (%v)", got, err)
	}

	// The old separate iPhone service ignores the setting, so refuse.
	if err := installFile(legacyIPhoneUnit(), []byte("[Service]\n")); err != nil {
		t.Fatal(err)
	}
	if err := runCLI("stop", "--iphone"); err == nil || !strings.Contains(err.Error(), "uclip setup --iphone --reuse") {
		t.Fatalf("want migration hint, got %v", err)
	}
	if phone, _ := enabled(); !phone {
		t.Fatal("refused pause still changed the setting")
	}

	// Without a service, only the setting changes.
	t.Setenv("PHONE_ENABLED", "no")
	t.Setenv("LOAD_STATE", "not-found")
	if err := runCLI("start", "--android"); err != nil {
		t.Fatal(err)
	}
	if _, droid := enabled(); !droid {
		t.Fatal("start --android without a service did not save the setting")
	}
	if got, _ := os.ReadFile(filepath.Join(home, "actions")); string(got) != want {
		t.Fatalf("systemctl called without a service: %s", got)
	}
}

func TestIPhoneControlsRequireSetup(t *testing.T) {
	home := setupHome(t)
	for _, paired := range []bool{false, true} {
		if paired {
			if err := installFile(pairingPath(), []byte("saved\n")); err != nil {
				t.Fatal(err)
			}
		}
		for _, action := range []string{"start", "stop"} {
			if err := runCLI(action, "--iphone"); err == nil || !strings.Contains(err.Error(), "uclip setup --iphone") {
				t.Fatalf("missing setup hint: %v", err)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(home, "calls")); !os.IsNotExist(err) {
		t.Fatal("unpaired start changed service state")
	}
}

func TestMigrateWhilePaused(t *testing.T) {
	home := setupHome(t)
	path := filepath.Join(home, "config/uclip/config.json")
	if err := installFile(path, []byte(`{"iphone_enabled":false}`)); err != nil {
		t.Fatal(err)
	}
	if err := installFile(pairingPath(), []byte("saved\n")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(legacyIPhoneUnit()), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "missing"), legacyIPhoneUnit()); err != nil {
		t.Fatal(err)
	}
	if err := runCLI("setup", "--iphone", "--reuse", "--wifi"); err != nil {
		t.Fatal(err)
	}
	if hasLegacyIPhoneUnit() {
		t.Fatal("dangling unit blocks migration")
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != `{"iphone_enabled":false}` {
		t.Fatalf("lost pause: %s (%v)", got, err)
	}
	if err := runCLI("start", "--iphone"); err != nil {
		t.Fatal(err)
	}
}

func TestSetupRetiresLinkedIPhoneUnit(t *testing.T) {
	home := setupHome(t)
	target := filepath.Join(home, "external.service")
	if err := installFile(target, []byte("[Service]\n")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(legacyIPhoneUnit()), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, legacyIPhoneUnit()); err != nil {
		t.Fatal(err)
	}
	if err := installFile(pairingPath(), []byte("saved\n")); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
echo "$@" >> "$HOME/calls"
if [ "$2" = disable ]; then
  /bin/rm "$XDG_CONFIG_HOME/systemd/user/uclip-iphone.service"
fi
`
	if err := os.WriteFile(filepath.Join(home, "bin", "systemctl"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	if err := runCLI("setup", "--iphone", "--reuse"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatal(err)
	}
	calls, err := os.ReadFile(filepath.Join(home, "calls"))
	if err != nil || !strings.Contains(string(calls), "--user daemon-reload\n--user restart uclip.service\n") {
		t.Fatalf("replacement service not started: %s (%v)", calls, err)
	}
}
