# Ubuntu and Fedora Guide

This guide covers installing prerequisites, configuring USB and firewall permissions, and running UClip on Ubuntu and Fedora. The [installer](../README.md#linux) already covers prerequisites, USB access and updates, so after using it you only need the firewall and session sections. Follow the Go and phone steps below when you install with `go install`. After that, the pairing and daily commands are the same as in the [README](../README.md).

## Desktop Environment Compatibility

UClip runs as a systemd user service and needs a graphical Wayland or X11 session.

| Desktop environment | Clipboard backend | Notes |
| --- | --- | --- |
| KDE Plasma, Sway, Hyprland, COSMIC, Niri | `linux (native Wayland)` | Uses `ext-data-control` or `wlr-data-control` directly. Support depends on the compositor version. |
| X11 sessions (for example, Xfce on Ubuntu or Fedora) | `linux (native X11)` | Works directly over X11. |
| GNOME on Wayland (default on Ubuntu Desktop and Fedora Workstation) | `linux (native X11)` via XWayland | GNOME's Mutter compositor does not expose `ext-data-control` or `wlr-data-control`, so UClip falls back to X11 through XWayland when `DISPLAY` is set. Because GNOME isolates unfocused XWayland clients, background clipboard reads from native Wayland apps can be unreliable or missed. |

Run `uclip doctor` after installing to see which backend UClip detected. If you launch Sway, Hyprland or an X11 window manager without a session manager, check [session startup](#session-startup) before logging out.

## Ubuntu

These steps apply to Ubuntu 24.04 LTS, Ubuntu 26.04 LTS, and newer releases.

### 1. Install Go 1.26 or newer

UClip requires Go 1.26 or newer.

- **APT (recommended):**

  ```bash
  sudo apt update
  sudo apt install -y golang-go
  ```

  Ubuntu 26.04 LTS and newer ship Go 1.26 directly. Ubuntu 24.04 LTS ships Go 1.22, which defaults to `GOTOOLCHAIN=auto` and automatically downloads Go 1.26 when you run `go install`. If `go env GOTOOLCHAIN` prints `local`, run `go env -w GOTOOLCHAIN=auto`.

- **Alternatives:** You can also install the latest Go via Snap (`sudo snap install go --classic`) or from the official tarball at [go.dev/dl](https://go.dev/dl/).

### 2. Install phone prerequisites (optional)

Install only the prerequisites for the phone platforms you plan to sync.

#### iPhone

```bash
sudo apt update
sudo apt install -y usbmuxd
```

`usbmuxd` is activated automatically by `udev` when you connect an iPhone by USB and stops when you unplug it. (On Ubuntu Desktop it may already be installed.)

#### Android

UClip implements the Android debugging protocol directly, so you do **not** need to install `adb`. You only need USB device permissions (`udev` rules).

- **Option A — Universal `uaccess` rule (recommended):** Grants USB access to your active desktop session for any Android phone exposing an ADB interface (`ff`/`42`/`01`), with no group changes or logout required:

  ```bash
  echo 'SUBSYSTEM=="usb", ENV{DEVTYPE}=="usb_device", ENV{ID_USB_INTERFACES}=="*:ff4201:*", TAG+="uaccess"' | sudo tee /etc/udev/rules.d/70-uclip-android.rules
  sudo udevadm control --reload-rules
  sudo udevadm trigger --subsystem-match=usb
  ```

  Unplug and reconnect your phone after running these commands.

- **Option B — Ubuntu package:**

  ```bash
  sudo apt update
  sudo apt install -y android-sdk-platform-tools-common
  sudo usermod -aG plugdev "$USER"
  sudo udevadm control --reload-rules
  sudo udevadm trigger
  ```

  On Ubuntu 26.04 LTS and newer, `android-udev-rules` is also available. If `id -nG` did not already list `plugdev`, log out and back in, then reconnect your phone.

### 3. Configure `ufw` (if enabled)

Ubuntu Desktop disables `ufw` by default. If you have enabled it, allow the ports for the features you use:

```bash
# iPhone Wi-Fi discovery (Bonjour / mDNS)
sudo ufw allow 5353/udp

# Desktop sync over Tailscale
sudo ufw allow in on tailscale0 to any port 8377 proto tcp

# Only if hosting a UClip relay on this machine
sudo ufw allow 8377/tcp
```

## Fedora

These steps apply to Fedora Workstation, Fedora KDE Plasma Desktop, Fedora Spins, and Fedora Server.

### 1. Install Go 1.26 or newer

```bash
sudo dnf install golang
```

Check `go version`. Fedora can ship Go updates within a release. If your compiler is older than Go 1.26 and `go env GOTOOLCHAIN` prints `local`, enable automatic toolchain downloads for `go install` and `uclip upgrade`.

```bash
go env -w GOTOOLCHAIN=auto
```

Alternatively, install the official Go 1.26+ tarball from [go.dev/dl](https://go.dev/dl/).

### 2. Install phone prerequisites (optional)

Install only the prerequisites for the phone platforms you plan to sync.

#### iPhone

```bash
sudo dnf install usbmuxd
```

On Fedora, `usbmuxd.service` is a `static` systemd unit triggered automatically by `udev` when you plug in an iPhone. You do not need to run `systemctl enable usbmuxd`.

#### Android

UClip implements the Android debugging protocol directly, so you do **not** need to install `adb`. Add a `uaccess` udev rule matching any Android phone exposing an ADB USB interface (`ff`/`42`/`01`), which grants USB access to your active desktop session without creating groups or logging out:

```bash
echo 'SUBSYSTEM=="usb", ENV{DEVTYPE}=="usb_device", ENV{ID_USB_INTERFACES}=="*:ff4201:*", TAG+="uaccess"' | sudo tee /etc/udev/rules.d/70-uclip-android.rules
sudo udevadm control --reload-rules
sudo udevadm trigger --subsystem-match=usb
```

Unplug and reconnect your phone after running these commands.

### 3. Configure `firewalld` (if using a strict zone)

Fedora Workstation and Fedora KDE Plasma Desktop default to the `FedoraWorkstation` zone, which allows TCP and UDP ports 1025–65535. That range includes mDNS (UDP 5353) and UClip (TCP 8377).

If your network interface is assigned to a stricter zone (such as `public` or Fedora Server), check which zone is active for that interface first:

```bash
sudo firewall-cmd --get-active-zones
```

Run only the rules you need. Replace each placeholder with the zone for the indicated interface. A zone rule affects **every interface in that zone**.

For desktop sync, [set up Tailscale](#desktop-sync-and-self-hosted-relay) before checking which zone contains `tailscale0`. Skip the TCP rule if the zone already allows the traffic.

If the zone blocks TCP 8377 and also contains other interfaces, you can create a dedicated zone for `tailscale0`. Moving the interface changes the rules for **all** tailnet services. From a local terminal, check which services you still need (including SSH) and allow those in the new zone before reloading.

```bash
sudo firewall-cmd --permanent --new-zone=uclip-tailnet
sudo firewall-cmd --permanent --zone=uclip-tailnet --change-interface=tailscale0
```

Use `uclip-tailnet` for `<tailscale-zone>` below if you created that zone. Otherwise use the existing dedicated zone.

```bash
# iPhone Wi-Fi discovery (Bonjour / mDNS)
sudo firewall-cmd --permanent --zone="<lan-zone>" --add-service=mdns

# Desktop sync over Tailscale, only in a dedicated zone for tailscale0
sudo firewall-cmd --permanent --zone="<tailscale-zone>" --add-port=8377/tcp

# Only if hosting a relay, in the zone that should accept relay clients
sudo firewall-cmd --permanent --zone="<relay-zone>" --add-port=8377/tcp

sudo firewall-cmd --reload
```

## Install UClip

Install UClip with Go:

```bash
go install github.com/narasaka/universal-clipboard/cmd/uclip@latest
```

Neither Ubuntu nor Fedora adds `~/go/bin` to `PATH` by default. Add it to your shell configuration:

```bash
# Bash (default on Ubuntu and Fedora)
echo 'export PATH="$HOME/go/bin:$PATH"' >> ~/.bashrc
source ~/.bashrc
```

If you use Zsh, add that line to `~/.zshrc`. If you use Fish, run `fish_add_path "$HOME/go/bin"`.

### Building from a local checkout (optional)

Install Go as described above, then install `git` and `make` with `sudo apt install -y git make` on Ubuntu or `sudo dnf install git make` on Fedora. Open a terminal in your graphical session. If you need a checkout, run `git clone https://github.com/narasaka/universal-clipboard.git && cd universal-clipboard`. Run the following commands from the repository root.

```bash
make install
export PATH="$HOME/.local/bin:$PATH"
uclip status
```

`make install` runs setup automatically. Use your custom `BINDIR` in place of `~/.local/bin` if you set one. On Ubuntu, your login profile normally adds `~/.local/bin` at the next login. To make it available in new terminals immediately, add the export to `~/.bashrc` for Bash or `~/.zshrc` for Zsh.

## Set Up and Verify

Run these commands from a terminal inside your graphical desktop session (not over a headless SSH session):

1. Check that UClip detects your clipboard backend:

   ```bash
   uclip doctor
   ```

2. Run setup for the devices you want to sync:

   ```bash
   # Desktop sync only
   uclip setup

   # Desktop + iPhone (omit --wifi for USB only)
   uclip setup --iphone --wifi

   # Desktop + Android (omit --wifi for USB only)
   uclip setup --android --wifi
   ```

   To sync both an iPhone and an Android phone on the same Linux machine, run the `--iphone` and `--android` setup commands one after the other. Both bridges run inside the single `uclip.service` user service.

   Follow the on-device pairing prompts described in the [README](../README.md#setup).

3. Verify the background service and live logs:

   ```bash
   uclip status
   systemctl --user status uclip
   journalctl --user -u uclip -f
   ```

## Desktop Sync and Self-Hosted Relay

- **Tailscale** connects desktops signed in to the same tailnet. If `curl` is missing, run `sudo apt install -y curl` on Ubuntu or `sudo dnf install curl` on Fedora. Then run these commands in Bash.

  ```bash
  (set -o pipefail && curl -fsSL https://tailscale.com/install.sh | sh) && sudo tailscale up && tailscale status
  ```

  Follow [Linux and macOS desktops](../README.md#linux-and-macos-desktops). Use `uclip peers` to check Tailscale visibility and `uclip status` to verify UClip connectivity.
- **Self-hosted relay on a headless Ubuntu or Fedora server:** Follow [Optional encrypted relay](../README.md#optional-encrypted-relay) for relay and client configuration. Because `uclip setup --relay :8377` installs a systemd **user** service (`uclip-relay.service`), enable lingering on headless servers so it survives SSH logout and starts at boot:

  ```bash
  sudo loginctl enable-linger "$USER"
  systemctl --user status uclip-relay
  ```

  Open TCP port `8377` in `ufw` (Ubuntu) or the active `firewalld` zone (Fedora), plus your cloud provider's security group if applicable.

## Troubleshooting

- **`go: module requires go >= 1.26.0 ... GOTOOLCHAIN=local`**
  Run `go env -w GOTOOLCHAIN=auto` and rerun `go install` or `uclip upgrade`.

- **`run uclip setup in your Wayland or X11 session` or `connect to Wayland data-control or X11`**
  Run `uclip setup` from a terminal inside your graphical desktop session. On GNOME Wayland, confirm XWayland is active (`echo "$DISPLAY"` is non-empty) and run `uclip doctor`.

- **Setup fails to start the service, or sync stops after login or a switch between X11 and Wayland**
  Check [session startup](#session-startup) and run `journalctl --user -u uclip -n 20`.

- **`adb cannot access the USB device. Check Android udev rules and reconnect the phone`**
  Confirm your rule exists in `/etc/udev/rules.d/` with a filename numbered below `73` (such as `70-uclip-android.rules`) so systemd's `73-seat-late.rules` applies `uaccess`. Reload rules with `sudo udevadm control --reload-rules && sudo udevadm trigger --subsystem-match=usb`, then unplug and reconnect the phone. If you installed Ubuntu's `android-sdk-platform-tools-common` package (`GROUP="plugdev"`), check `id -nG` and log out and back in if `plugdev` is not listed.

- **`no iPhone detected` or `pairing record unavailable` over Wi-Fi**
  While the iPhone is plugged in via USB, check `systemctl status usbmuxd`. When you unplug the phone for Wi-Fi sync, `usbmuxd` stops and UClip falls back to reading `<udid>.plist` from `/var/lib/lockdown` or `~/.local/share/pymobiledevice3`. Because pairing records contain private keys for iPhone sessions, do not make `/var/lib/lockdown` world-readable; if your user cannot read `/var/lib/lockdown`, either grant access only to your user (for example via group/ACL or a `0600` user-owned copy in `~/.local/share/pymobiledevice3/<udid>.plist`) or keep `usbmuxd` running.

  On Fedora, if SELinux is blocking `usbmuxd` access to `/var/lib/lockdown`, restore its context:

  ```bash
  sudo restorecon -Rv /var/lib/lockdown
  ```

- **`start uclip first, or install wl-clipboard or xclip for standalone copy`**
  `uclip copy` talks to the running UClip background service over `$XDG_RUNTIME_DIR/uclip-copy.sock`. Start the service with `uclip start`, or install `wl-clipboard` (Wayland) or `xclip` (X11) via `apt` or `dnf` if you want `uclip copy` to work while the service is stopped.

## Session startup

UClip starts through `graphical-session.target` on desktops such as GNOME and through XDG autostart on desktops such as Xfce. If either works, you can skip the manual startup script below.

**Upgrading an older Linux service?** Run the [installer](../README.md#linux) or `uclip upgrade`. Services installed by v0.2.1 through v0.3.1 saved display settings that expire at logout. UClip updates the generated service automatically and keeps your configuration and phone pairings. A stopped service stays stopped. Older updaters leave the migration to the next service start.

The v0.3.2 updater may still print a one-time setup instruction. Give the service a few seconds to restart, then run `uclip status`. If it reports a running service without that instruction, you're done. If you paused sync, run `uclip start` when you want to resume. If the instruction persists, check for custom changes in `~/.config/systemd/user/uclip.service` before running `uclip setup` to regenerate it.

If setup leaves an enabled but inactive `uclip-iphone.service` in place, run `uclip setup --iphone --reuse` to migrate iPhone sync. Add `--wifi` if you use Wi-Fi sync.

### Window managers without automatic startup

Run `systemctl --user is-active graphical-session.target`. If it reports `inactive` and your window manager skips XDG autostart, configure it to run the script below once per login. You may also need it if `uclip doctor` succeeds in a terminal but the service cannot reach your display. Compare your terminal's display settings with `systemctl --user show-environment`.

Save this script as `~/.local/bin/uclip-session` (create the directory with `mkdir -p ~/.local/bin` if needed). It clears settings left over from the previous session, such as `WAYLAND_DISPLAY` when switching to X11.

```bash
#!/bin/bash
if [[ -z ${DISPLAY:-} && -z ${WAYLAND_DISPLAY:-} ]]; then
  exit 0
fi
for var in DISPLAY WAYLAND_DISPLAY XAUTHORITY; do
  if [[ -n ${!var:-} ]]; then
    systemctl --user import-environment "$var"
  else
    systemctl --user unset-environment "$var"
  fi
done
if systemctl --user is-enabled --quiet uclip.service; then
  if systemctl --user is-failed --quiet uclip; then
    systemctl --user reset-failed uclip
  fi
  systemctl --user restart uclip
fi
```

Run `chmod +x ~/.local/bin/uclip-session`. Add the script to your window manager's startup commands after the display is ready. For example, in Sway or i3 add `exec ~/.local/bin/uclip-session` to the config. For `startx`, put `~/.local/bin/uclip-session &` in `~/.xinitrc` before the final `exec` so the window manager can start while UClip connects.

If setup failed, run `~/.local/bin/uclip-session` from a desktop terminal now, then rerun `uclip setup` and check `uclip status`.

To turn off automatic startup, turn off **Start sync when you log in** in the app's settings, or run `uclip autostart off`. Sync that is already running keeps running. Startup commands you added yourself also respect this if they check `is-enabled` like the script above.
