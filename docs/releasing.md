# Releasing yomi-server

## Making a release

1. Create a GitHub release with the tag `vMAJOR.MINOR.PATCH` or `vMAJOR.MINOR.PATCH-suffix`
   (e.g. `v0.2.0`, `v0.3.0-rc.1`). Leave the description empty: the notes come from `CHANGELOG.md`.
2. Approve the `sign` job (environment `release-signing`).
3. The image, the tarballs, the signature and `versions.json` on the website all follow
   automatically. So does the documentation of a release that is not a prerelease: the `docs` job
   merges `main` of the docs repo (`yomiwatch/docs`, the docs of what is new) into `0.x` (commit
   `Merge main into 0.x: server X.Y.Z`), and that push deploys it to yomi.watch.
4. The first release of a new major version: first create its docs branch (`1.x`, from `main` of
   the docs repo) and add it to the website's docs `versions.json`; the `docs` job then merges
   into that branch.

Unraid users get the update through *Check for updates* → *Apply update*. A prerelease is only
available under its own tag.

## What the workflow does

The workflow is `.github/workflows/release.yml`.

| Job | Does |
|-----|------|
| `test` | `go vet`, `go test ./...` and a check that the secret `YOMI_OPENSUBTITLES_KEY` is set |
| `image`, `merge` | builds `ghcr.io/yomiwatch/yomi-server:<version>` for amd64 and arm64, each on its own runner, with a provenance attestation. `:latest` only moves for a release that is not a prerelease and is still GitHub's latest release |
| `tarball`, `checksums` | `yomi-server_<version>_linux_{amd64,arm64}.tar.gz` (`deploy/package.sh`, built without write access) plus `SHA256SUMS`, which `checksums` attaches. Each tarball holds `SCHEMA_VERSION` |
| `sign` | signs the `SHA256SUMS` that `checksums` computed over the built tarballs into `SHA256SUMS.sig` (ed25519, base64), after checking the release's assets match it. Waits for approval |
| `notes` | fills an empty description from `CHANGELOG.md` (see [Release notes](#release-notes)); then, for a release that is not a prerelease, commits `Changelog: vX.Y.Z` to main |
| `announce` | sends `server-released` to `yomiwatch/website`, which updates `versions.json` |
| `docs` | for a release that is not a prerelease, merges `main` of `yomiwatch/docs` into the branch of the major version (`0.x`) and pushes, which deploys the documentation |

## When something fails

| Symptom | Fix |
|---------|-----|
| Red run with "arm64 image missing" | *Re-run failed jobs*. The tags already point to amd64, so Unraid keeps working |
| `announce` failed | fix the cause, then *Re-run failed jobs*. The release itself is fine |
| `docs` failed: "does not merge cleanly" | in the docs repo, merge `main` into `0.x` by hand (keep the text that is true for this release), commit `Merge main into 0.x: server X.Y.Z` and push. The release itself is fine |
| `docs` failed: "has no branch" | the first release of a new major version: create the branch (step 4), then *Re-run failed jobs* |
| `docs` failed on authentication | the secret `DOCS_PUSH_TOKEN` is missing or expired: renew it, then *Re-run failed jobs* |
| `notes` fails on the first release without a `-suffix` | there is no earlier release to start from, so write the notes yourself: `scripts/release-notes.sh --from v0.1.0-rc.2 --tag v0.1.0` |
| Tarballs not attached | GitHub's *immutable releases* setting must stay **off** (Settings → General) |
| Unraid cannot pull the image | the package must be **public** (package settings → Danger Zone) |
| `notes` warns "could not push the changelog" | run `scripts/changelog.sh release vX.Y.Z` on main and commit `CHANGELOG.md` |

## Release notes

`CHANGELOG.md` holds them, written while working: each change a user notices gets an entry under
`## [Unreleased]` in the same commit (rules in `CLAUDE.md`).

| Step | What happens |
|------|--------------|
| While working | entries under `[Unreleased]`: New Features, Changes & Improvements, Bug Fixes, Security |
| Release published, description empty | `scripts/changelog.sh notes vX.Y.Z` becomes the description (headings one level up), plus the *Full Changelog* link |
| Release (not a prerelease) | `scripts/changelog.sh release vX.Y.Z` moves `[Unreleased]` under `[X.Y.Z] - date` on main |
| No entries | `scripts/release-notes.sh` drafts the notes from the commits, as before |

A prerelease (`-rc.1`) shows the `[Unreleased]` entries and leaves them there for the release.

## New SDK version

The release builds against the versions pinned in `go.mod` and the package-locks. To use a new
SDK version, update it here first:

```sh
go get github.com/yomiwatch/yomi-connect-sdk-go@vX.Y.Z
# in web/app and web/admin:
npm install @yomiwatch/sdk@github:yomiwatch/yomi-sdk-typescript#vX.Y.Z
```

## One-time setup

**Repository secrets** (Settings → Secrets and variables → Actions):

| Secret | |
|--------|-|
| `WEBSITE_DISPATCH_TOKEN` | required for `announce`: a fine-grained token with `Contents: read and write` on `yomiwatch/website` |
| `DOCS_PUSH_TOKEN` | required for `docs`: a fine-grained token with `Contents: read and write` on `yomiwatch/docs` |
| `YOMI_TMDB_KEY` | optional: the built-in TMDB key. CI uses it too |
| `YOMI_OPENSUBTITLES_KEY` | required for a release: the built-in OpenSubtitles API key |

**Signing keys.** `yomi-server update` and `deploy/install.sh` only install a release whose
`SHA256SUMS` is signed with a key that is built into the binary (`install.sh`: in `SIGNING_KEYS`). Until there is one, the update command refuses with "this
build cannot verify updates".

1. Generate two key pairs: one for CI, and a backup that you keep offline (never in the
   repository):
   ```sh
   go run ./tools/releasesign -genkey   # CI
   go run ./tools/releasesign -genkey   # backup
   ```
2. On GitHub, create the environment `release-signing` with:
   - the secret `RELEASE_SIGNING_KEY` = the CI key's `private:` value
   - yourself as required reviewer
   - deployments limited to tags matching `v*`
3. Put both `public:` values in `PublicKeys` in `internal/selfupdate/keys.go`, and the same keys as
   PEM in `SIGNING_KEYS` in `deploy/install.sh` (`TestInstallScriptHasTheReleaseKeys` checks this).

**Changing keys:** add the new public key in one release. Sign with it only from a later release
on, then remove the old key.
