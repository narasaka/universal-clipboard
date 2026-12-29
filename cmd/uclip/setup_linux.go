package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/urfave/cli/v3"

	"github.com/narasaka/universal-clipboard/internal/clipboard"
	"github.com/narasaka/universal-clipboard/internal/config"
)

func setupFlags() []cli.Flag {
	return append(phoneSetupFlags(), &cli.StringFlag{Name: "relay", Usage: "set up only the relay at host:port (e.g. :8377)"})
}

func addPlatformCommands(cmd *cli.Command) {
	addPhoneCommands(cmd)
	cmd.Commands = append(cmd.Commands, &cli.Command{
		Name: "autostart", Usage: "Choose whether sync starts at login", ArgsUsage: "[on|off]", Action: runAutostart,
	}, &cli.Command{
		Name: "auto-upgrade", Usage: "Turn daily automatic upgrades on or off", ArgsUsage: "[on|off]", Action: runAutoUpgrade,
	})
}

const sessionStartupURL = "https://github.com/narasaka/universal-clipboard/blob/main/docs/ubuntu-fedora.md#session-startup"

func runSetup(ctx context.Context, c *cli.Command) error {
	useIPhone, useAndroid := c.Bool("iphone"), c.Bool("android")
	wifi, reuse, relay := c.Bool("wifi"), c.Bool("reuse"), c.String("relay")
	hasPhone := useIPhone || useAndroid
	if c.NArg() != 0 || (useIPhone && useAndroid) || (!hasPhone && (wifi || reuse)) || (hasPhone && relay != "") {
		return fmt.Errorf("usage: uclip setup [--iphone | --android] [--wifi] [--reuse] | uclip setup --relay host:port")
	}
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		return fmt.Errorf("setup requires systemd user services: %w", err)
	}
	if relay != "" {
		if _, err := net.ResolveTCPAddr("tcp", relay); err != nil {
			return fmt.Errorf("relay address: %w", err)
		}
		if err := installUnit("uclip-relay", `[Unit]
Description=UClip encrypted clipboard relay
After=network-online.target

[Service]
ExecStart=:`+unitArg(bin)+" relay --listen "+unitArg(relay)+`
Restart=always
RestartSec=2

[Install]
WantedBy=default.target
`, false); err != nil {
			return err
		}
		setupComplete("Relay configured on "+relay+".", "Status  systemctl --user status uclip-relay")
		return nil
	}
	if os.Getenv("WAYLAND_DISPLAY") == "" && os.Getenv("DISPLAY") == "" {
		return fmt.Errorf("run uclip setup in your Wayland or X11 session")
	}
	backend, err := openClipboard(clipboard.Options{})
	if err != nil {
		return err
	}
	backend.Close()
	cfg, err := config.Load(config.DefaultPath())
	if err != nil {
		return err
	}
	if useIPhone && reuse {
		if _, err := savedPhone(); err != nil {
			return err
		}
	}
	if err := checkForeground(ctx, cfg.Port); err != nil {
		return err
	}

	if useIPhone {
		if err := setupIPhone(ctx, wifi, reuse); err != nil {
			return err
		}
	}
	if useAndroid {
		if err := setupAndroid(ctx, wifi, reuse); err != nil {
			return err
		}
	}
	// Inherit the user manager's current display and runtime environment.
	// Mutter creates a new XWayland authority file on every login.
	env := unitEnv("XDG_CONFIG_HOME", "TS_SOCKET")
	if _, err := loadAndroidPairing(); err == nil {
		env += unitEnv("ADB_SERVER_SOCKET", "ANDROID_ADB_SERVER_ADDRESS", "ANDROID_ADB_SERVER_PORT")
	}
	if err := installUnit("uclip", desktopUnit(bin, env), useIPhone); err != nil {
		return err
	}
	warnSharedPairing()
	// Xfce and standalone window managers can both leave this target
	// inactive. Only the former necessarily runs XDG autostart entries.
	if exec.CommandContext(ctx, "systemctl", "--user", "is-active", "--quiet", "graphical-session.target").Run() != nil {
		fmt.Println("If your window manager skips XDG autostart, add UClip to your session startup. See", sessionStartupURL)
	}
	if !hasPhone {
		setupComplete("Desktop sync is running.", "Status  uclip status")
		return nil
	}
	return phoneSetupComplete(cfg, useIPhone, useAndroid, wifi, reuse, "Logs    journalctl --user -u uclip -f")
}

func desktopUnit(bin, env string) string {
	// default.target also starts for SSH and lingering users, before any
	// display exists. Tie the service to the graphical login instead.
	return `[Unit]
Description=UClip desktop clipboard sync
After=graphical-session.target
PartOf=graphical-session.target
StartLimitIntervalSec=30s
StartLimitBurst=8

[Service]
Type=notify
ExecStart=:` + unitArg(bin) + ` up
Restart=always
RestartSec=3
TimeoutStopSec=8
` + env + `
[Install]
WantedBy=graphical-session.target
`
}

// Quote each systemd value and escape specifiers. ExecStart uses the ':'
// prefix so dollar signs in executable paths are literal as well.
func unitArg(value string) string {
	return strconv.Quote(strings.ReplaceAll(value, "%", "%%"))
}

func unitEnv(keys ...string) string {
	var env strings.Builder
	for _, key := range keys {
		if value := os.Getenv(key); value != "" {
			fmt.Fprintln(&env, "Environment="+unitArg(key+"="+value))
		}
	}
	return env.String()
}

// A service restart cannot replace a foreground daemon on this port.
// Partial configs generate a different device ID on each load, so check
// for any UClip listener before changing settings or retiring a helper.
func checkForeground(ctx context.Context, port int) error {
	health := daemonHealth(ctx, fmt.Sprintf("127.0.0.1:%d", port))
	if health.DeviceID == "" {
		return nil
	}
	// The service can still be running on the old port after a config edit.
	if health.PID > 0 {
		pid, err := exec.CommandContext(ctx, "systemctl", "--user", "show", "--property=MainPID", "--value", "uclip.service").Output()
		if err == nil && strings.TrimSpace(string(pid)) == strconv.Itoa(health.PID) {
			return nil
		}
	} else if exec.CommandContext(ctx, "systemctl", "--user", "is-active", "--quiet", "uclip.service").Run() == nil {
		// Older daemons don't report a PID. Allow setup to upgrade them.
		return nil
	}
	return errors.New("stop the foreground uclip up with Ctrl+C before changing sync settings")
}

func checkService() error {
	state, err := exec.Command("systemctl", "--user", "show", "--property=LoadState", "--value", "uclip.service").Output()
	if err != nil {
		return fmt.Errorf("check UClip user service: %w", err)
	}
	if strings.TrimSpace(string(state)) == "not-found" {
		return errNoService
	}

	return nil
}

func useServiceEnv() (func() error, error) { return checkService, nil }

func lockService() (func(), error) { return func() {}, nil }

func restartService(start bool) error {
	action := "try-restart"
	if start {
		action = "restart"
	}
	return runCommand("systemctl", "--user", action, "uclip.service")
}

func manageService(action string) error {
	if err := checkService(); err != nil {
		return err
	}
	// PartOf=uclip.service propagates stops to the iPhone helper, but starts
	// must explicitly include the helper when the user has enabled it.
	args := []string{"--user", action, "uclip.service"}
	if action == "start" && exec.Command("systemctl", "--user", "is-enabled", "--quiet", "uclip-iphone.service").Run() == nil {
		args = append(args, "uclip-iphone.service")
	}
	return runCommand("systemctl", args...)
}

const sessionAutostart = `[Desktop Entry]
Type=Application
Name=UClip
Exec=sh -c "if systemctl --user is-enabled --quiet uclip.service; then systemctl --user --no-block restart uclip.service; fi"
`

func installUnit(name, content string, explicitIPhone bool) error {
	dir, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	enable := "enable"
	if name == "uclip" {
		// Replace the old default.target link. Xfce uses XDG autostart
		// without graphical-session.target. Restart even on the way back
		// to GNOME if the user manager kept the old X11 process alive.
		enable = "reenable"
		if err := installFile(filepath.Join(dir, "autostart", "uclip-session.desktop"), []byte(sessionAutostart)); err != nil {
			return err
		}
	}
	file := name + ".service"
	path := filepath.Join(dir, "systemd", "user", file)
	_, err = os.Lstat(path)
	firstTime := os.IsNotExist(err)
	keepDisabled := false
	if name == "uclip" && !firstTime {
		state, err := unitFileState(file)
		if err != nil {
			return err
		}
		keepDisabled = state == "disabled"
	}
	_, releaseSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer releaseSignals()
	if err := installFile(path, []byte(content)); err != nil {
		return err
	}
	err = runCommand("systemctl", "--user", "daemon-reload")
	if err == nil && !keepDisabled {
		err = runCommand("systemctl", "--user", enable, "--quiet", file)
	}
	if err != nil {
		if firstTime {
			os.Remove(path)
		}
		return err
	}
	if keepDisabled {
		fmt.Println("Sync still won't start at login. Run uclip autostart on to change that.")
	}
	// Keep the previous helper until the replacement unit is installed.
	if name == "uclip" {
		if err := removeIPhoneUnit(explicitIPhone); err != nil {
			return err
		}
	}
	err = runCommand("systemctl", "--user", "restart", file)
	if err != nil && name == "uclip" {
		return fmt.Errorf("%w. Check journalctl --user -u uclip and ensure your desktop exports its display settings to systemd. See %s", err, sessionStartupURL)
	}
	return err
}

// The old executable runs the upgrade, so also check the installed unit
// from the new CLI, even when the daemon cannot connect to the display.
func checkDisplayMigration() {
	dir, err := os.UserConfigDir()
	if err != nil {
		return
	}
	bin, err := os.Executable()
	if err != nil {
		return
	}
	data, err := os.ReadFile(filepath.Join(dir, "systemd", "user", "uclip.service"))
	if err == nil && strings.Contains(string(data), "\nExecStart=:"+unitArg(bin)+" up\n") {
		if migratedDesktopUnit(bin, string(data)) != "" {
			fmt.Println("UClip updates the old display settings at service startup. If sync is paused, run uclip start. If the update fails, run uclip setup in your desktop session.")
			return
		}
		warnPinnedDisplay(string(data))
	}
}

func warnPinnedDisplay(unit string) {
	if strings.Contains(unit, `Environment="DISPLAY=`) || strings.Contains(unit, `Environment="WAYLAND_DISPLAY=`) {
		fmt.Println("Run uclip setup once in your desktop session to update the service's display settings.")
	}
}

// Keep paused services stopped and leave other installations alone.
func restartUpgradedServices(bin string) error {
	dir, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	args := []string{"--user", "try-restart"}
	otherPhone := false
	for _, unit := range []string{"uclip.service", "uclip-iphone.service", "uclip-relay.service"} {
		data, err := os.ReadFile(filepath.Join(dir, "systemd", "user", unit))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		content := string(data)
		if strings.Contains(content, "\nExecStart=:"+unitArg(bin)+" ") {
			if unit == "uclip.service" {
				migrated, err := migrateDesktopUnit(dir, bin, content, false)
				if err != nil {
					return fmt.Errorf("update desktop service: %w", err)
				}
				if !migrated {
					warnPinnedDisplay(content)
				}
			}
			args = append(args, unit)
		} else if unit == "uclip-iphone.service" {
			otherPhone = true
		}
	}
	if len(args) == 2 {
		return nil
	}
	if otherPhone && args[2] == "uclip.service" {
		// Otherwise PartOf=uclip.service also restarts the unrelated helper.
		args = append(args, "--job-mode=ignore-dependencies")
	}
	units := args[2:]
	failed := failedUnits(units)
	if err := runCommand("systemctl", args...); err != nil || len(failed) == 0 {
		return err
	}
	if err := runCommand("systemctl", append([]string{"--user", "reset-failed"}, failed...)...); err != nil {
		return err
	}
	restart := append([]string{"--user", "restart"}, failed...)
	if last := units[len(units)-1]; strings.HasPrefix(last, "--job-mode") {
		restart = append(restart, last)
	}
	return runCommand("systemctl", restart...)
}

func failedUnits(units []string) []string {
	var failed []string
	for _, unit := range units {
		if !strings.HasSuffix(unit, ".service") {
			continue
		}
		state, err := exec.Command("systemctl", "--user", "show", "--property=ActiveState", "--value", unit).Output()
		if err == nil && strings.TrimSpace(string(state)) == "failed" {
			failed = append(failed, unit)
		}
	}
	return failed
}

// removeIPhoneUnit retires the separate iPhone service that earlier setups
// installed. The daemon now runs iPhone sync itself.
func removeIPhoneUnit(explicit bool) error {
	unit := legacyIPhoneUnit()
	data, err := os.ReadFile(unit)
	if os.IsNotExist(err) {
		if explicit && hasLegacyIPhoneUnit() {
			// A dangling symlink must not block an explicit migration.
			if err := os.Remove(unit); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			return runCommand("systemctl", "--user", "daemon-reload")
		}
		return nil
	}
	if err != nil {
		return err
	}
	if !explicit {
		wifi, managed := legacyIPhoneWifi(string(data))
		if !managed {
			// Leave custom units and pre-Go helpers to explicit iPhone setup.
			return nil
		}
		// Desktop setup must not turn a disabled bridge back on.
		if exec.Command("systemctl", "--user", "is-enabled", "--quiet", "uclip-iphone.service").Run() != nil {
			return nil
		}
		if exec.Command("systemctl", "--user", "is-active", "--quiet", "uclip-iphone.service").Run() != nil {
			fmt.Println("Leaving the inactive iPhone service in place. Run uclip setup --iphone --reuse (add --wifi if needed) to migrate it.")
			return nil
		}
		if _, err := savedPhone(); err != nil {
			return nil
		}
		settings, err := json.Marshal(iphoneSettings{WiFi: wifi})
		if err != nil {
			return err
		}
		if err := installFile(iphoneSettingsPath(), append(settings, '\n')); err != nil {
			return err
		}
	}
	if err := runCommand("systemctl", "--user", "disable", "--now", "--quiet", "uclip-iphone.service"); err != nil {
		return err
	}
	if err := os.Remove(unit); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return runCommand("systemctl", "--user", "daemon-reload")
}

// Recognize the two ExecStart forms written by v0.3.0.
func legacyIPhoneWifi(unit string) (wifi, managed bool) {
	for _, line := range strings.Split(unit, "\n") {
		if !strings.HasPrefix(line, `ExecStart=:"`) {
			continue
		}
		switch {
		case strings.HasSuffix(line, `" iphone --wifi`):
			return true, true
		case strings.HasSuffix(line, `" iphone`):
			return false, true
		}
	}
	return false, false
}
