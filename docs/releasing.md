# Releasing yomi-server

## Making a release

1. Create a GitHub release with the tag `vMAJOR.MINOR.PATCH` or `vMAJOR.MINOR.PATCH-suffix`
   (e.g. `v0.2.0`, `v0.3.0-rc.1`). Leave the description empty: Claude writes the notes.
2. Approve the `sign` job (environment `release-signing`).
3. Done. The image, the tarballs, the signature and `versions.json` on the website all follow
   automatically.

Unraid users get the update through *Check for updates* → *Apply update*. A prerelease is only
available under its own tag.

## What the workflow does

The workflow is `.github/workflows/release.yml`.

| Job | Does |
|-----|------|
| `test` | `go vet`, `go test ./...` and a check that the secret `YOMI_OPENSUBTITLES_KEY` is set |
| `image`, `merge` | builds `ghcr.io/yomiwatch/yomi-server:<version>` for amd64 and arm64, each on its own runner, with a provenance attestation. `:latest` only moves for a release that is not a prerelease and is still GitHub's latest release |
| `tarball`, `checksums` | `yomi-server_<version>_linux_{amd64,arm64}.tar.gz` (`deploy/package.sh`) plus `SHA256SUMS`. Each tarball holds `SCHEMA_VERSION` |
| `sign` | signs `SHA256SUMS` into `SHA256SUMS.sig` (ed25519, base64). Waits for approval |
| `notes` | fills an empty description with `scripts/release-notes.sh --claude`: Claude writes the notes from the commits since the previous release (see below). Without `ANTHROPIC_API_KEY`, or when the call fails, the commits grouped by their `Area:` prefix |
| `announce` | sends `server-released` to `yomiwatch/website`, which updates `versions.json` |

## When something fails

| Symptom | Fix |
|---------|-----|
| Red run with "arm64 image missing" | *Re-run failed jobs*. The tags already point to amd64, so Unraid keeps working |
| `announce` failed | fix the cause, then *Re-run failed jobs*. The release itself is fine |
| `notes` fails on the first release without a `-suffix` | there is no earlier release to start from, so write the notes yourself: `scripts/release-notes.sh --from v0.1.0-rc.2 --tag v0.1.0` |
| Tarballs not attached | GitHub's *immutable releases* setting must stay **off** (Settings → General) |
| Unraid cannot pull the image | the package must be **public** (package settings → Danger Zone) |

To write the notes beforehand:
`scripts/release-notes.sh --claude --tag v0.2.0 > notes.md && gh release create v0.2.0 --notes-file notes.md`.

## Release notes

Claude (`claude-opus-5-5`) gets each commit's subject and body and writes the notes for users:

| Section | Holds |
|---------|-------|
| `## New Features` | what is new, under `### <topic>` (Subtitles, Web app, …) |
| `## Changes & Improvements` | what works differently or better |
| `## Bug Fixes` | "Fixed …" |
| `## Security` | security changes |

- Only sections with content; one sentence per change, where to find it when that helps.
- Left out: tests, refactoring, CI, tooling, internal docs.
- **Upgrading:** in bold when a user must act after updating.
- Ends with the *Full Changelog* link.
- The prompt is in `scripts/release-notes.sh`. Good commit bodies make good notes: say there what
  changes for the user.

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
| `YOMI_TMDB_KEY` | optional: the built-in TMDB key. CI uses it too |
| `YOMI_OPENSUBTITLES_KEY` | required for a release: the built-in OpenSubtitles API key |
| `ANTHROPIC_API_KEY` | optional: a Claude API key (console.anthropic.com) for the release notes. Without it the notes are the grouped commits |

**Signing keys.** `yomi-server update` only installs a release whose `SHA256SUMS` is signed with
a key that is built into the binary. Until there is one, the update command refuses with "this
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
3. Put both `public:` values in `PublicKeys` in `internal/selfupdate/keys.go`.

**Changing keys:** add the new public key in one release. Sign with it only from a later release
on, then remove the old key.
