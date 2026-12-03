# Releasing yomi-server

**Step 0, once, before the first signed release.** `yomi-server update` only installs a release
whose `SHA256SUMS` is signed with a key built into the running binary. Make two ed25519 key pairs:
one for the release workflow and a backup kept offline (a password manager or a printout, never
in the repository):

```sh
go run ./tools/releasesign -genkey   # the CI key
go run ./tools/releasesign -genkey   # the backup key; store its private line offline
```

On GitHub: yomi-server → Settings → Environments → New environment `release-signing`, with the
secret `RELEASE_SIGNING_KEY` = the `private:` value of the CI key, required reviewers (yourself),
and deployment branches and tags limited to the tag rule `v*`. Then put both `public:` values in
`internal/selfupdate/keys.go` (`PublicKeys`) and release. Until then `PublicKeys` is empty and
`yomi-server update` refuses with "this build cannot verify updates". To change keys later: add
the new public key in one release, sign with it only in a later one (servers must have the new
key before they see a release signed with it), and remove the old key after that.

Publishing a GitHub release builds and pushes the image `ghcr.io/yomiwatch/yomi-server`
(`.github/workflows/release.yml`):

1. Create a release on GitHub with a tag `vMAJOR.MINOR.PATCH` or `vMAJOR.MINOR.PATCH-suffix`
   (for example `v0.1.0`, `v0.2.0-rc.1`). Any other tag format fails the run.
2. The workflow runs `go vet` and `go test ./...`, then builds the image for `linux/amd64` and
   `linux/arm64`, each natively on its own runner (GitHub's ARM runner for arm64, no
   emulation), and merges both into one image with the tag `:<version>` (tag without the `v`).
   `:latest` is only moved for releases that are not marked as prerelease. A provenance
   attestation is attached to the image.
3. When only arm64 fails, the tags still get the amd64 image (Unraid keeps working) and the run
   ends red with "arm64 image missing". Use *Re-run failed jobs*: arm64 is built again, from the
   same commit and SDK versions as the first attempt, and the tags then point at both
   architectures. Until then arm64 users (Raspberry Pi, ARM Synology) cannot pull the new
   version. `:latest` only moves when the release is still GitHub's latest release, so re-running
   an older release never moves it back. A cancelled run tags nothing.
4. Separately from the image, the workflow builds `yomi-server_<version>_linux_amd64.tar.gz` and
   `..._linux_arm64.tar.gz` (`deploy/package.sh`, see
   [Installing the Linux binary](https://yomi.watch/docs/linux)) and attaches them and
   `SHA256SUMS` to the release. That only works on a published release when GitHub's
   *immutable releases* setting is **off** for this repository (Settings, General): keep it off.
5. The `sign` job, in the protected environment `release-signing` (it waits for a required
   reviewer's approval), signs `SHA256SUMS` with `go run ./tools/releasesign -sign` and attaches
   `SHA256SUMS.sig`: the base64 of the raw ed25519 signature over the exact bytes of
   `SHA256SUMS`. Each tarball holds `SCHEMA_VERSION`, the database schema version the release
   migrates to, so `yomi-server update --version` can refuse an older release that cannot open the
   database.
6. The last job, `announce`, runs when the image tags and the signature are both done. It sends a
   `server-released` event with the tag to `yomiwatch/website`, whose workflow then updates
   `versions.json` (the update check). A failed or skipped `announce` does not affect the
   release; use *Re-run failed jobs* once the cause is fixed.

GitHub's "Generate release notes" lists merged pull requests only, and this repository commits to
`main` directly, so the release workflow drafts them from the commits instead: publish a release
with an empty description and its `notes` job fills it in with the output of
`scripts/release-notes.sh` (Markdown, grouped by the `Area:` prefix of the commit subjects, since
the previous release tag; prereleases do not count as one). Edit the description afterwards if you
like. A description you wrote yourself is left alone; to start from the draft, run
`scripts/release-notes.sh --tag v0.2.0 > notes.md` locally and publish with
`gh release create v0.2.0 --notes-file notes.md`. The first release without a `-suffix` has no
earlier release to start from: its `notes` job fails (nothing else does), so give that one a
description, for example from `scripts/release-notes.sh --from v0.1.0-rc.2 --tag v0.1.0`.

The build checks out `yomi-server` at the release commit; the SDKs come in at the versions in
`go.mod` and the web package-locks. To build against a new SDK version, update it here first
(`go get github.com/yomiwatch/yomi-connect-sdk-go@vX.Y.Z`; in `web/app` and `web/admin`
`npm install @yomiwatch/sdk@github:yomiwatch/yomi-sdk-typescript#vX.Y.Z`).

Settings in the repository (Settings, Secrets and variables, Actions):

- Secret `WEBSITE_DISPATCH_TOKEN` (required for `announce`): a fine-grained personal access token
  with `Contents: read and write` on `yomiwatch/website` (sending a repository dispatch needs
  write access to Contents).
- Secret `YOMI_TMDB_KEY` (optional): the built-in TMDB key (see [TMDB](https://yomi.watch/docs/configuration#tmdb)).

The first push creates the package as private. Open the package settings on GitHub (the
`yomi-server` package of the `yomiwatch` account, Package settings, Danger Zone) and change its
visibility to public. Otherwise Unraid cannot pull it without a `docker login ghcr.io`.

Unraid pulls `:latest` (see `unraid/yomi.xml`): after a release, use "Check for updates" and
"Apply update" on the Docker tab. Prereleases are only available by their own tag.

`.github/workflows/ci.yml` runs the Go and web tests on every push to `main`, with the same
secret.
