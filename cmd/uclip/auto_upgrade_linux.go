package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/urfave/cli/v3"

	usync "github.com/narasaka/universal-clipboard/internal/sync"
)

const upgradeTimer = "uclip-upgrade.timer"

const upgradeTimerUnit = `[Unit]
Description=Upgrade UClip every day

[Timer]
OnCalendar=daily
RandomizedDelaySec=30min
Persistent=true

[Install]
WantedBy=timers.target
`

func upgradeServiceUnit(bin string) string {
	return `[Unit]
Description=Upgrade UClip
StartLimitIntervalSec=4h
StartLimitBurst=5

[Service]
Type=oneshot
ExecStart=:` + unitArg(bin) + ` upgrade --automatic
Restart=on-failure
RestartSec=10min
` + unitEnv("XDG_CONFIG_HOME")
}

func runAutoUpgrade(_ context.Context, c *cli.Command) error {
	if usync.Release == "" && c.Args().First() == "on" {
		return errors.New("automatic upgrades need the packaged UClip. Install it with the command at https://www.aurumsquared.com/uclip/docs/")
	}
	switch choice := c.Args().First(); {
	case c.NArg() == 0:
		state := "off"
		if exec.Command("systemctl", "--user", "is-enabled", "--quiet", upgradeTimer).Run() == nil {
			state = "on"
		}
		fmt.Printf("Automatic upgrades are %s.\n", state)
		return nil
	case c.NArg() == 1 && choice == "on":
		return enableAutoUpgrade()
	case c.NArg() == 1 && choice == "off":
		if err := disableAutoUpgrade(); err != nil {
			return err
		}
		fmt.Println(successTitle("Automatic upgrades are off."))
		fmt.Println("  Upgrade with uclip upgrade.")
		return nil
	}
	return errors.New("usage: uclip auto-upgrade [on|off]")
}

func disableAutoUpgrade() error {
	dir, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(dir, "systemd", "user", upgradeTimer)); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err := runCommand("systemctl", "--user", "disable", "--now", "--quiet", upgradeTimer); err != nil {
		return err
	}
	return runCommand("systemctl", "--user", "stop", "uclip-upgrade.service")
}

func enableAutoUpgrade() error {
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	units := filepath.Join(dir, "systemd", "user")
	service, timer := filepath.Join(units, "uclip-upgrade.service"), filepath.Join(units, upgradeTimer)
	_, err = os.Stat(timer)
	firstTime := errors.Is(err, fs.ErrNotExist)
	if err := installFile(service, []byte(upgradeServiceUnit(bin))); err != nil {
		return err
	}
	if err := installFile(timer, []byte(upgradeTimerUnit)); err != nil {
		return err
	}
	err = runCommand("systemctl", "--user", "daemon-reload")
	if err == nil {
		err = runCommand("systemctl", "--user", "enable", "--now", "--quiet", upgradeTimer)
	}
	if err != nil {
		if firstTime {
			os.Remove(timer)
			os.Remove(service)
		}
		return err
	}
	fmt.Println(successTitle("UClip upgrades itself every day."))
	return nil
}
