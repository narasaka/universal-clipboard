#!/bin/sh
set -eu

package=$1
image=$2
engine=${ENGINE:-docker}
root=$(cd "$(dirname "$0")/.." && pwd)
module=github.com/narasaka/universal-clipboard
arch=$(go env GOARCH)
port=$(python3 -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')
url=http://127.0.0.1:$port
work=$(mktemp -d)
container=uclip-package-test-$port
server=

cleanup() {
  $engine rm -f "$container" >/dev/null 2>&1 || true
  [ -z "$server" ] || kill "$server"
  rm -rf "$work"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

fail() {
  echo "FAIL $image: $*" >&2
  exit 1
}

release() {
  version=$1
  key=$2
  dir=$work/www/download/$version
  mkdir -p "$dir"
  (cd "$root" && CGO_ENABLED=0 go build -trimpath -o "$work/unpacked/uclip" -ldflags="-s -w \
    -X $module/internal/sync.Release=$version \
    -X $module/internal/release.URL=$url \
    -X $module/internal/release.SigningKey=$signing_key" ./cmd/uclip)
  tar -C "$work/unpacked" -czf "$dir/uclip-$version-linux-$arch.tar.gz" uclip uclip-gui uclip-gui.desktop.in icon.svg
  (cd "$dir" && sha256sum -- *.tar.gz >SHA256SUMS)
  openssl pkeyutl -sign -rawin -inkey "$key" -in "$dir/SHA256SUMS" -out "$dir/SHA256SUMS.sig"
}

publish() {
  ln -sfn "../download/$1" "$work/www/latest/download"
}

as_user() {
  $engine exec -u tester -e HOME=/home/tester -w /home/tester "$container" sh -c "$1"
}

installed() {
  as_user '.local/bin/uclip version; .local/bin/uclip-gui --version'
}

expect_installed() {
  installed | grep -c " $1" | grep -qx 2 || fail "expected $1, found: $(installed)"
}

mkdir -p "$work/unpacked" "$work/www/latest"
tar -xzf "$package" -C "$work/unpacked"
mv "$work/unpacked/uclip-gui" "$work/real-app"
packaged=$(basename "$package" "-linux-$arch.tar.gz")
packaged=${packaged#uclip-}
"$work/unpacked/uclip" version | grep -qF "uclip $packaged " || fail "the packaged uclip does not report $packaged"
if HTTPS_PROXY=http://127.0.0.1:1 "$work/unpacked/uclip" upgrade --automatic 2>/dev/null; then
  fail "the packaged uclip does not upgrade from releases"
fi
openssl genpkey -algorithm ed25519 -out "$work/key.pem"
openssl genpkey -algorithm ed25519 -out "$work/other-key.pem"
signing_key=$(openssl pkey -in "$work/key.pem" -pubout | sed '1d;$d')
sed -e "s|^releases=.*|releases=$url|" -e "s|^signing_key=.*|signing_key=$signing_key|" \
  -e "s| --proto '=https'||" "$root/website/public/install.sh" >"$work/www/install.sh"

for version in v9.0.0 v9.0.1 v9.0.2 v9.0.3; do
  printf '#!/bin/sh\necho uclip-gui %s\n' "$version" >"$work/unpacked/uclip-gui"
  chmod 755 "$work/unpacked/uclip-gui"
  key=$work/key.pem
  [ "$version" != v9.0.2 ] || key=$work/other-key.pem
  release "$version" "$key"
done
echo tampered >>"$work/www/download/v9.0.3/uclip-v9.0.3-linux-$arch.tar.gz"

python3 -m http.server "$port" --bind 127.0.0.1 --directory "$work/www" >/dev/null 2>&1 &
server=$!

$engine run -d --name "$container" --network host "$image" sleep 1800 >/dev/null
$engine exec "$container" sh -c '
  if command -v apt-get; then apt-get update -qq && apt-get install -y -qq sudo curl
  elif command -v dnf; then dnf install -y -q sudo curl gzip
  elif command -v pacman; then pacman -Sy --noconfirm --needed sudo curl
  elif command -v zypper; then zypper --non-interactive install sudo curl tar gzip
  fi
  useradd -m tester
  mkdir -p /etc/sudoers.d
  echo "tester ALL=(ALL) NOPASSWD:ALL" >/etc/sudoers.d/tester' >/dev/null 2>&1

$engine cp "$work/real-app" "$container:/tmp/uclip-gui"
as_user '/tmp/uclip-gui --version' | grep -qxF "uclip-gui $packaged" || fail "the packaged app does not start and report $packaged"

publish v9.0.2
if as_user "curl -fsS $url/install.sh | sh"; then fail "installed a release signed by another key"; fi
publish v9.0.3
if as_user "curl -fsS $url/install.sh | sh"; then fail "installed an altered archive"; fi
if as_user 'ls .local/bin/uclip* .local/bin/.uclip*' 2>/dev/null; then fail "a refused install left files behind"; fi

publish v9.0.0
as_user "curl -fsS $url/install.sh | sh"
expect_installed v9.0.0
as_user 'test -s .local/share/icons/hicolor/scalable/apps/uclip-gui.svg &&
  grep -qx "Exec=\"/home/tester/.local/bin/uclip-gui\"" .local/share/applications/uclip-gui.desktop &&
  grep -q uaccess /etc/udev/rules.d/70-uclip-android.rules &&
  { command -v usbmuxd || test -x /usr/sbin/usbmuxd; }' >/dev/null || fail "desktop entry, USB rule or usbmuxd is missing"

publish v9.0.1
as_user '.local/bin/uclip upgrade --check' | grep -q 'v9.0.1 is available' || fail "did not find v9.0.1"
expect_installed v9.0.0
as_user '.local/bin/uclip upgrade'
expect_installed v9.0.1

for version in v9.0.2 v9.0.3; do
  publish "$version"
  if as_user '.local/bin/uclip upgrade'; then fail "upgraded to the untrusted $version"; fi
  expect_installed v9.0.1
done
publish v9.0.0
as_user '.local/bin/uclip upgrade' | grep -q 'up to date' || fail "went back to an older release"
expect_installed v9.0.1

echo "PASS $image"
