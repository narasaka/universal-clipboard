package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/urfave/cli/v3"
)

func unitFileState(unit string) (string, error) {
	out, err := exec.Command("systemctl", "--user", "show", "--property=UnitFileState", "--value", unit).Output()
	if err != nil {
		return "", fmt.Errorf("check %s: %w", unit, err)
	}
	return strings.TrimSpace(string(out)), nil
}

func restoreSessionEntry() error {
	dir, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	entry := filepath.Join(dir, "autostart", "uclip-session.desktop")
	if _, err := os.Lstat(entry); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return installFile(entry, []byte(sessionAutostart))
}

func runAutostart(_ context.Context, c *cli.Command) error {
	choice := c.Args().First()
	if c.NArg() > 1 || (c.NArg() == 1 && choice != "on" && choice != "off") {
		return errors.New("usage: uclip autostart [on|off]")
	}
	if err := checkService(); errors.Is(err, errNoService) {
		return fmt.Errorf("%w. Run uclip setup first", err)
	} else if err != nil {
		return err
	}
	switch choice {
	case "on":
		if err := restoreSessionEntry(); err != nil {
			return err
		}
		if err := runCommand("systemctl", "--user", "enable", "--quiet", "uclip.service"); err != nil {
			return err
		}
		fmt.Println(successTitle("Sync starts when you log in."))
	case "off":
		if err := runCommand("systemctl", "--user", "disable", "--quiet", "uclip.service"); err != nil {
			return err
		}
		fmt.Println(successTitle("Sync no longer starts when you log in."))
		fmt.Println("  After you log in, start it with uclip start.")
	default:
		state, err := unitFileState("uclip.service")
		if err != nil {
			return err
		}
		if state == "enabled" {
			fmt.Println("Sync starts when you log in.")
		} else {
			fmt.Println("Sync does not start when you log in.")
		}
	}
	return nil
}
