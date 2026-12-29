# Releasing UClip

1. On top of `main`, set the version in `internal/sync/version.go`, commit it and push the tag.

   ```bash
   git commit -am "release: bump UClip to v1.2.3"
   git tag v1.2.3
   git push origin v1.2.3
   ```

2. Wait for the [Release workflow](../.github/workflows/release.yml). It builds the x86_64 and arm64 archives, installs them on each supported distro and creates a draft release.
3. Edit the draft's notes, then sign and publish it from your computer.

   ```bash
   packaging/publish.sh v1.2.3
   ```

`go install` sees the tag right away. Linux installs from the script see the release once you publish it, and upgrade within a day.

## Signing key

Linux installs only accept releases signed with the key at `~/.local/share/uclip-release/signing-key.pem`. Set `UCLIP_SIGNING_KEY` to use another path. The key never goes to GitHub, so someone who takes over the repository can't push an upgrade to existing installs.

Keep a backup somewhere offline. Without the key, existing installs can't upgrade themselves and everyone has to run the installer again. To protect it with a passphrase:

```bash
openssl pkey -aes256 -in signing-key.pem -out signing-key.encrypted.pem
```

To replace the key, publish two releases:

1. Change only `SigningKey` in `internal/release/release.go`, then publish with the old key. Existing installs accept this release and trust the new key from then on.
2. Change `signing_key` in `website/public/install.sh`, then publish with the new key. New installs fail between merging this change and publishing the release, so do both together.

Leave a few days between the two so most installs pick up the first release. Until the second one is out, `uclip upgrade` reports an invalid signature on those installs. That is expected and clears up by itself. Anyone who misses it has to run the installer again.

`publish.sh` also checks GitHub's build attestation. It refuses archives that the Release workflow did not build from the tagged commit, and tags that change more than the version on top of `main`.
