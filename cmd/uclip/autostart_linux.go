package main

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/urfave/cli/v3"
)

func unitFileState(unit string) string {
	out, err := exec.Command("systemctl", "--user", "show", "--property=UnitFileState", "--value", unit).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func runAutostart(_ context.Context, c *cli.Command) error {
	choice := c.Args().First()
	if c.NArg() > 1 || (c.NArg() == 1 && choice != "on" && choice != "off") {
		return errors.New("usage: uclip autostart [on|off]")
	}
	if err := checkService(); err != nil {
		return err
	}
	switch choice {
	case "on":
		if err := runCommand("systemctl", "--user", "enable", "--quiet", "uclip.service"); err != nil {
			return err
		}
		fmt.Println(successTitle("Sync starts when you log in."))
	case "off":
		if err := runCommand("systemctl", "--user", "disable", "--quiet", "uclip.service"); err != nil {
			return err
		}
		fmt.Println(successTitle("Sync no longer starts when you log in."))
		fmt.Println("  Start it with uclip start.")
	default:
		if unitFileState("uclip.service") == "enabled" {
			fmt.Println("Sync starts when you log in.")
		} else {
			fmt.Println("Sync does not start when you log in.")
		}
	}
	return nil
}
