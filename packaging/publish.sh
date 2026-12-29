#!/bin/sh
set -eu

repo=narasaka/universal-clipboard
key=${UCLIP_SIGNING_KEY:-$HOME/.local/share/uclip-release/signing-key.pem}
tag=${1:-}

fail() {
  printf 'error: %s\n' "$*" >&2
  exit 1
}

[ -n "$tag" ] || fail "usage: packaging/publish.sh v1.2.3"
[ -f "$key" ] || fail "no signing key at $key. Set UCLIP_SIGNING_KEY to its path"
cd "$(dirname "$0")/.."
trusted=$(sed -n 's/^signing_key=//p' website/public/install.sh)
[ "$(openssl pkey -in "$key" -pubout | sed '1d;$d')" = "$trusted" ] || fail "$key is not the key UClip trusts"

git fetch --quiet origin main "refs/tags/$tag:refs/tags/$tag"
commit=$(git rev-parse "$tag^{commit}")
[ -z "$(git diff --name-only "origin/main...$commit" -- . ':!internal/sync/version.go')" ] ||
  fail "$tag changes more than the version on top of main"

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
gh release download "$tag" --repo "$repo" --dir "$work" --pattern '*.tar.gz'
cd "$work"
for arch in amd64 arm64; do
  gh attestation verify "uclip-$tag-linux-$arch.tar.gz" --repo "$repo" \
    --signer-workflow "$repo/.github/workflows/release.yml" --source-ref "refs/tags/$tag" --source-digest "$commit" ||
    fail "GitHub did not build uclip-$tag-linux-$arch.tar.gz from $tag"
done

sha256sum "uclip-$tag-linux-amd64.tar.gz" "uclip-$tag-linux-arm64.tar.gz" >SHA256SUMS
openssl pkeyutl -sign -rawin -inkey "$key" -in SHA256SUMS -out SHA256SUMS.sig

gh release upload "$tag" --repo "$repo" SHA256SUMS SHA256SUMS.sig
gh release edit "$tag" --repo "$repo" --draft=false --latest
