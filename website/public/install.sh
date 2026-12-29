#!/bin/sh
set -eu

releases=https://github.com/narasaka/universal-clipboard/releases
signing_key=MCowBQYDK2VwAyEA5ci7jHN6EgE52GS41rrn0mtNmwzpLoAoj0+TErSXO6g=
udev_rule='SUBSYSTEM=="usb", ENV{DEVTYPE}=="usb_device", ENV{ID_USB_INTERFACES}=="*:ff4201:*", TAG+="uaccess"'
udev_rule_file=/etc/udev/rules.d/70-uclip-android.rules
from_source='To build UClip from source instead, see https://github.com/narasaka/universal-clipboard#install'

say() {
  printf '%s\n' "$*"
}

fail() {
  printf 'error: %s\n' "$*" >&2
  exit 1
}

has() {
  command -v "$1" >/dev/null 2>&1
}

fetch() {
  curl -fsSL --proto '=https' --retry 3 -o "$2" "$1"
}

install_packages() {
  if has apt-get; then
    sudo apt-get update -qq && sudo apt-get install -y -qq "$@"
  elif has dnf; then
    sudo dnf install -y -q "$@"
  elif has pacman; then
    sudo pacman -S --needed --noconfirm "$@"
  elif has zypper; then
    sudo zypper --non-interactive install "$@"
  else
    return 1
  fi </dev/null
}

allow_android_usb() {
  printf '%s\n' "$udev_rule" | sudo install -Dm 644 /dev/stdin "$udev_rule_file" || return 1
  sudo udevadm control --reload-rules && sudo udevadm trigger --subsystem-match=usb || true
}

prepare_system() {
  packages=
  has usbmuxd || [ -x /usr/sbin/usbmuxd ] || packages=usbmuxd
  has openssl || packages="$packages openssl"
  needs_rule=
  [ -e "$udev_rule_file" ] || [ -e /usr/lib/udev/rules.d/51-android.rules ] || needs_rule=1
  [ -n "$packages$needs_rule" ] || return 0

  say "UClip needs your password once to:"
  [ -z "$packages" ] || say "  - install" $packages
  [ -z "$needs_rule" ] || say "  - let your account use an Android phone over USB"
  if [ -n "$packages" ] && ! install_packages $packages; then
    say "Could not install" $packages". Install it with your package manager to finish."
  fi
  if [ -n "$needs_rule" ] && ! allow_android_usb; then
    say "Could not add $udev_rule_file. Android phones need it over USB."
  fi
}

verify_signature() {
  printf -- '-----BEGIN PUBLIC KEY-----\n%s\n-----END PUBLIC KEY-----\n' "$signing_key" >"$stage/key.pem"
  openssl pkeyutl -verify -pubin -inkey "$stage/key.pem" -rawin \
    -in "$stage/SHA256SUMS" -sigfile "$stage/SHA256SUMS.sig" >/dev/null 2>&1
}

download() {
  fetch "$releases/latest/download/SHA256SUMS" "$stage/SHA256SUMS" ||
    fail "could not find the latest UClip release at $releases"
  archive=$(sed -n "s/^[0-9a-f]\{64\}  \(uclip-v[0-9.]*-linux-$arch\.tar\.gz\)\$/\1/p" "$stage/SHA256SUMS")
  version=${archive#uclip-}
  version=${version%-linux-*}
  [ -n "$version" ] || fail "the latest UClip release has no Linux $arch build"
  fetch "$releases/download/$version/SHA256SUMS.sig" "$stage/SHA256SUMS.sig" ||
    fail "could not download the signature for UClip $version"
  verify_signature || fail "could not verify the signature for UClip $version with $(openssl version). It needs OpenSSL 3 or newer. Nothing was installed"
  say "Downloading UClip $version..."
  fetch "$releases/download/$version/$archive" "$stage/$archive" || fail "could not download $archive"
  (cd "$stage" && grep -F "  $archive" SHA256SUMS | sha256sum -c >/dev/null 2>&1) ||
    fail "$archive does not match its signed checksum. Nothing was installed"
  tar -xzf "$stage/$archive" -C "$stage"
  "$stage/uclip" version >/dev/null 2>&1 && "$stage/uclip-gui" --version >/dev/null 2>&1 ||
    fail "UClip $version does not run on this Linux version. $from_source"
}

install_files() {
  mkdir -p "$data/applications" "$data/icons/hicolor/scalable/apps"
  mv -f "$stage/uclip-gui" "$bin/uclip-gui"
  mv -f "$stage/uclip" "$bin/uclip"
  cp "$stage/icon.svg" "$data/icons/hicolor/scalable/apps/uclip-gui.svg"
  sed "s|@BINDIR@|$bin|" "$stage/uclip-gui.desktop.in" >"$data/applications/uclip-gui.desktop"
}

start_services() {
  has systemctl || return 0
  if [ ! -e "$units/uclip-upgrade.timer" ] && ! "$bin/uclip" auto-upgrade on; then
    say "Automatic upgrades are off. Run uclip auto-upgrade on in your desktop session."
  fi
  for service in uclip uclip-iphone uclip-relay; do
    [ ! -f "$units/$service.service" ] || run_this_copy "$service.service"
  done
}

run_this_copy() {
  unit=$units/$1
  command="ExecStart=:\"$bin/uclip\" "
  if ! grep -qF "$command" "$unit"; then
    sed "s|^ExecStart=:\"[^\"]*/uclip\" |$command|" "$unit" >"$stage/unit"
    if [ -L "$unit" ] || ! grep -qF "$command" "$stage/unit"; then
      say "$unit runs another copy of UClip. Point it at $bin/uclip to keep it up to date."
      return
    fi
    cat "$stage/unit" >"$unit"
    systemctl --user daemon-reload || true
  fi
  if systemctl --user is-failed --quiet "$1"; then
    systemctl --user reset-failed "$1" && systemctl --user restart "$1"
  else
    systemctl --user try-restart "$1"
  fi || say "Could not restart $1. Log out and back in to finish."
}

main() {
  [ "$(uname -s)" = Linux ] || fail "this installer is for Linux. $from_source"
  [ "$(id -u)" -ne 0 ] || fail "run this as your own user, without sudo"
  case $(uname -m) in
    x86_64) arch=amd64 ;;
    aarch64 | arm64) arch=arm64 ;;
    *) fail "UClip has no build for $(uname -m). $from_source" ;;
  esac
  for tool in curl tar gzip sha256sum; do
    has "$tool" || fail "install $tool and run this again"
  done

  has openssl || prepare_system
  has openssl || fail "install openssl and run this again"

  mkdir -p "$HOME/.local/bin"
  bin=$(cd "$HOME/.local/bin" && pwd -P)
  data=${XDG_DATA_HOME:-$HOME/.local/share}
  units=${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user
  stage=$(mktemp -d "$bin/.uclip-install.XXXXXX")
  trap 'rm -rf "$stage"' EXIT
  trap 'exit 1' HUP INT TERM

  download
  prepare_system
  install_files
  start_services

  say
  say "UClip $version is installed. Open UClip from your app launcher, or run uclip-gui."
  case ":$PATH:" in
    *":$HOME/.local/bin:"* | *":$bin:"*) ;;
    *) say "To use uclip in a terminal, add ~/.local/bin to your PATH." ;;
  esac
  other=$(command -v uclip || true)
  case $other in
    "" | "$HOME/.local/bin/uclip" | "$bin/uclip") ;;
    *) say "Your terminal still finds an older copy at $other. Remove it to use this one." ;;
  esac
}

main "$@"
