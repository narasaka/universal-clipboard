<img src="assets/icon.svg" width="64" height="64" alt="">

# UClip

UClip syncs your system clipboard across Linux, iPhone, Android, macOS, and Windows without installing an app on your phone.

Other phone clipboard tools require a companion app or a custom keyboard. UClip does not install an app on iOS or Android. On iPhone, UClip connects to Apple's pasteboard service over `usbmuxd` and a local tunnel. On Android, UClip implements the Android debugging protocol and runs a temporary clipboard helper while the phone is connected. You copy and paste with the native system clipboard over USB or local Wi-Fi. Phone sync needs no cloud account, Mac, or Tailscale.

- Pair both an iPhone and an Android phone to Linux or Windows to sync copied text between the two phones.
- Sync Linux, macOS, and Windows desktops over Tailscale or a self-hosted encrypted relay.
- On Linux, one `uclip` background service syncs the Wayland or X11 clipboard, including XWayland, and runs both phone bridges.

## Install

### Linux

```bash
curl -fsSL https://www.aurumsquared.com/uclip/install.sh | sh
```

Open **UClip** from your app launcher. The app walks you through setup, tests the first copy with your phone, and then shows your devices. To use the terminal instead, continue with [Setup](#setup). Both run the same `uclip` commands, so you can switch at any time. To preview setup without changing anything, run `uclip-gui --demo`.

The installer needs an x86_64 or arm64 computer with glibc 2.35 or newer, such as Ubuntu 22.04, Debian 12, Fedora or Arch, and a graphical session with systemd user services. It puts `uclip` and `uclip-gui` in `~/.local/bin`. It asks for your password once if it needs to install `usbmuxd` for iPhone or allow USB access for Android.

UClip then checks for a new release every day, verifies its signature, installs it and restarts sync if it was running. Paused sync stays paused. Run `uclip upgrade` to upgrade right away, or `uclip auto-upgrade off` to turn off the daily check. The app has the same options in **Settings**, along with its version and whether sync starts when you log in.

If you installed UClip with Go or `make install`, run the same command to switch. Your settings and phone pairings stay in place.

To remove UClip:

```bash
systemctl --user disable --now uclip-upgrade.timer
systemctl --user stop uclip-upgrade.service
systemctl --user disable --now uclip.service
rm -f ~/.local/bin/uclip ~/.local/bin/uclip-gui ~/.local/share/applications/uclip-gui.desktop ~/.local/share/icons/hicolor/scalable/apps/uclip-gui.svg
rm -f ~/.config/systemd/user/uclip.service ~/.config/systemd/user/uclip-upgrade.* ~/.config/autostart/uclip-session.desktop
systemctl --user daemon-reload
```

If you have `uclip-relay.service` or an older `uclip-iphone.service`, disable and delete it the same way. If nobody else on this computer uses Android over USB, also run `sudo rm /etc/udev/rules.d/70-uclip-android.rules`. Your settings and pairings stay in `~/.config/uclip` until you delete that folder.

See the [Ubuntu and Fedora guide](docs/ubuntu-fedora.md) for GNOME/Wayland notes and firewall configuration.

### macOS, Windows and other Linux systems

These use Go 1.26 or newer. Install the prerequisites for your platform first:

| Platform | Requirements |
| --- | --- |
| macOS | Xcode Command Line Tools. |
| Windows | Windows 10 version 1809 or newer. Install Go with `winget install GoLang.Go`. |
| Windows and iPhone | The Apple Devices app from the Microsoft Store, which provides `usbmuxd`. |
| Windows and Android | Android 10 or newer. Windows loads its WinUSB driver for most phones. If setup finds no phone, install the Google USB Driver or your phone maker's driver. |
| Linux | `usbmuxd` for iPhone and [USB access](docs/ubuntu-fedora.md#android) for Android. |

In PowerShell, install UClip and add Go's binary directory to the current session.

```powershell
go install github.com/narasaka/universal-clipboard/cmd/uclip@latest
$bin = go env GOBIN
if (-not $bin) { $bin = Join-Path ((go env GOPATH).Split(';')[0]) 'bin' }
$env:Path = "$bin;$env:Path"
```

In Bash or Zsh, install UClip and add Go's default binary directory to your `PATH`. Add the export to your shell configuration for future terminals.

```bash
go install github.com/narasaka/universal-clipboard/cmd/uclip@latest
export PATH="$HOME/go/bin:$PATH"
```

### Build from source

Install Go, Git and Make first. On Arch or Omarchy, use `sudo pacman -S --needed go git make`. In a desktop terminal, run the following commands.

```bash
git clone https://github.com/narasaka/universal-clipboard.git
cd universal-clipboard
make install
export PATH="$HOME/.local/bin:$PATH"
uclip status
```

`make install` runs setup automatically. Pass `SETUP_FLAGS="--iphone --wifi"` or `SETUP_FLAGS="--android --wifi"` to include phone setup. To build the Linux app as well, install [Rust](https://rustup.rs) and run `make install-gui`. Source builds don't upgrade themselves.

If new terminals don't find `uclip`, add the `export PATH` line to `~/.bashrc` for Bash or `~/.zshrc` for Zsh. Use your custom `BINDIR` in place of `~/.local/bin` if you set one.

## Setup

The Linux app covers the steps below. To use the terminal, follow the section for your device.

### iPhone with Linux or Windows

Only pair with a computer you trust. Pairing grants access to device services beyond the clipboard, and copied text may reach your configured UClip peers.

```bash
uclip setup --iphone --wifi
```

Omit `--wifi` for USB only. First-time pairing requires a USB data cable.

1. Connect one unlocked iPhone by USB and tap **Trust** if the phone asks.
2. If setup asks for Developer Mode, open **Settings**, then **Privacy and Security**, and turn on **Developer Mode**. Restart the phone, unlock it, and press **Enter** in the terminal.
3. Wait for setup to exit, then unplug the phone for Wi-Fi sync. Keep both devices on the same network with Bonjour discovery available.

Follow the log with `journalctl --user -u uclip -f` on Linux or `Get-Content -Wait $env:LOCALAPPDATA\uclip\uclip.log` on Windows, and wait for `Ready for native text copy and paste`. To disable wireless access, reconnect the phone by USB and run `uclip iphone disable-wifi`.

### Android with Linux or Windows

Only enable USB debugging on a computer you trust. UClip implements the Android debugging protocol, so you do not need to install `adb`.

```bash
uclip setup --android --wifi
```

Omit `--wifi` for USB only. Use `--wifi` only on trusted networks, because it enables adb over TCP until the phone reboots. After a reboot, run `uclip stop`, reconnect USB, and rerun `uclip setup --android --wifi`.

1. On the phone, open **Settings**, then **Developer options**, and turn on **USB debugging**.
2. Connect the phone by USB data cable and unlock it. Tap **Allow**, and check **Always allow from this computer**.
3. Wait for setup to exit, then unplug the phone for Wi-Fi sync. Keep both devices on the same network.

Follow the log with `journalctl --user -u uclip -f` on Linux or `Get-Content -Wait $env:LOCALAPPDATA\uclip\uclip.log` on Windows, and wait for `android: connected via USB` or Wi-Fi.

- **Sharing an adb server.** To use UClip alongside Android Studio, scrcpy, or Wireless debugging on Android 11 or newer, run `uclip stop`. Start your `adb` server, run `adb pair` and `adb connect` for Wireless debugging, and then run `uclip start`.
- **Android 12 clipboard notice.** On Android 12 or newer, the phone shows a "Shell pasted from your clipboard" notice on each synced copy. To hide it for all apps, open **Settings**, then **Privacy**, and turn off **Show clipboard access**.
- **Xiaomi, Redmi, and POCO phones.** On HyperOS and MIUI, setup grants shell clipboard permission 10053 so phone copies sync to the computer.

### Linux, macOS, and Windows desktops

Sign in to Tailscale with the same account on each desktop, then run:

```bash
uclip setup
uclip status
```

Setup installs and starts a systemd user service on Linux, a LaunchAgent on macOS, or a scheduled task on Windows. Either phone setup above includes desktop sync.

On Windows, if setup stops after registering the login task, run `uclip stop` and repeat `uclip setup` from the intended installation and profile. If an interrupted upgrade leaves `uclip.exe` missing, repeat the PowerShell install above and run `uclip setup` again. This works even when the old executable is unavailable.

On Linux, run initial setup in your desktop session. After an upgrade, UClip automatically updates older desktop services that saved display settings at login. Your configuration and phone pairings stay in place. See [Linux upgrade details](docs/ubuntu-fedora.md#session-startup) if the old updater asks you to run setup again.

If setup says it left an inactive `uclip-iphone.service` in place, run `uclip setup --iphone --reuse` to move iPhone sync into the desktop service. Add `--wifi` if you use Wi-Fi sync.

#### Optional encrypted relay

Run a relay on a Linux server with `uclip setup --relay :8377`. Generate a shared secret once with `uclip keygen`. Add the secret and relay URL to `~/.config/uclip/config.json` on each desktop, then rerun `uclip setup`:

```json
{
  "mode": "hybrid",
  "relay_url": "http://your-relay-host:8377",
  "secret": "your-generated-secret"
}
```

Set `mode` to `"relay"` for relay-only sync, or `"hybrid"` to keep Tailscale discovery.

## Usage

| Command | Action |
| --- | --- |
| `uclip status` | Show service health, peers, and sync counts. |
| `uclip start` | Resume the background service. Add `--iphone` or `--android` to enable one phone. |
| `uclip stop` | Stop the background service. Add `--iphone` or `--android` to pause one phone across logins. |
| `uclip autostart` | Show whether sync starts when you log in to Linux. Add `on` or `off` to change it. |
| `uclip upgrade` | Install the latest stable release. Add `--check` to check without installing. |
| `uclip auto-upgrade` | Show whether the daily upgrade is on. Add `on` or `off` to change it. Needs the Linux installer. |
| `uclip up` | Run sync in the foreground. Add `--images --files` to enable experimental desktop media sync. |
| `uclip copy "hello"` | Write text to the local clipboard. |
| `uclip paste` | Print the local clipboard. |
| `uclip peers` | List discovered Tailscale peers. |
| `uclip doctor` | Check the clipboard backend and Tailscale. |
| `uclip version` | Print the installed version. |

On Linux, follow live logs with `journalctl --user -u uclip -f` and check service status with `systemctl --user status uclip`. On Windows, follow logs with `Get-Content -Wait $env:LOCALAPPDATA\uclip\uclip.log`. Run `uclip setup --help` to list all setup flags.

## Troubleshooting

- **Linux setup fails or sync is off after login.** If `uclip doctor` works in a terminal but the service cannot reach the display or never starts, check the [session startup instructions](docs/ubuntu-fedora.md#session-startup). These also apply to Arch and custom window managers.
- **Command not found.** Add `~/.local/bin` to your `PATH` when you use the Linux installer or `make install`, or add `~/go/bin` when you use `go install`. If you use mise shims, run `mise reshim`.
- **Waiting for a paired phone.** Unlock the phone and check the USB data cable and USB permissions. For Wi-Fi, keep both devices on the same network. iPhone Wi-Fi requires Bonjour discovery. Android Wi-Fi requires running `uclip stop`, reconnecting USB, and rerunning `uclip setup --android --wifi` after a phone reboot.
- **Missed copy.** Phone sync transfers new plain text only, and does not sync text copied while the phone is disconnected. On Android, phone sync transfers text up to 256 KiB and skips items that Android apps mark sensitive.
- **Missing iPhone pasteboard service.** UClip downloads and mounts a verified Developer Disk Image on first run, which requires internet access.
- **Revoking phone access.** On Android, run `uclip stop --android`, delete `~/.config/uclip/android.json`, and revoke USB debugging on the phone. On iPhone, reset trusted computers on the phone. To turn off wireless access only, run `uclip iphone disable-wifi` over USB. This does not remove computer trust or USB access.

## Development

- `make build` compiles `dist/uclip`, or `dist/uclip.exe` on Windows.
- `make build-all` cross-compiles Linux, macOS, and Windows binaries for amd64 and arm64 into `dist/`, such as `dist/uclip-windows-arm64.exe`. Releases only include Linux packages. Elsewhere, `go install` and `uclip upgrade` build UClip from source.
- `make test` runs the Go test suite with race detection. Run `make test-iphone` or `make test-android` to test one phone bridge with simulated devices.
- `make build-gui` compiles the Linux app to `dist/uclip-gui`. `make demo-gui` runs it with simulated devices, and `make test-gui` runs its tests. Debug builds can render any screen without a display, for example `uclip-gui --demo --scene trust --snap trust.png`. List the screens with `--list-scenes`.
- `make package VERSION=v1.2.3` builds the Linux release archive in Docker. `packaging/test.sh <archive> <image>` installs and upgrades it inside a distro container. See [Releasing](docs/releasing.md).
- `make android-server` rebuilds `internal/android/uclip-server.dex`. This target requires JDK 17, Android SDK platform 36, and build-tools 36.0.0.

## License

UClip uses the [MIT License](LICENSE).
