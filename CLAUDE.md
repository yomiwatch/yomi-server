# yomi-server

## SDK first

The web apps (`web/app`, `web/admin`) talk to the server through `@yomiwatch/sdk` (repo
`../yomi-sdk-typescript`), which the TV app uses too; Yomi Connect goes through
`github.com/yomiwatch/yomi-connect-sdk-go` (repo `../yomi-connect-sdk-go`), which yomi-connect uses too.
Before you build a new feature, check whether part of it belongs in an SDK, and do that part there
first:

- **A new or changed `/api/v1` route or JSON field** (not `/api/v1/web/…`): add it to the
  TypeScript SDK as well (client call and types, with its changelog entry and a new version tag),
  so every client uses the same code. A Connect protocol change goes into the Go SDK.
- **Never a local copy** in the web apps of a route, a type or a cast for a field that the SDK has or
  should have. Found one? Move it into the SDK.
- **Here:** only what is the server's or one web app's own: storage, scanning, transcoding, the
  admin routes (`/admin/api/v1/…`) and the web app's own routes (`/api/v1/web/…`), pages.

## Changelog

`CHANGELOG.md` is the source of the release notes (`docs/releasing.md`). Keep it current while
working:

- **Every change a user can notice** gets an entry under `## [Unreleased]`, **in the same commit**
  as the change. Not for tests, refactoring, CI, tooling or internal docs.
- **Sections**, in this order, only when they have entries: `### New Features`,
  `### Changes & Improvements`, `### Bug Fixes`, `### Security`. With more than a few entries in a
  section, group them under `#### <topic>` (Subtitles, Web app, Admin screen, Playback, …).
- **One entry** = `- **One-line summary.** One or two sentences for users: what changes and where
  to find it (Admin → Settings → Subtitles).` Bug fixes start with "Fixed". Write for the people
  who run Yomi, not for developers: no package names, no schema versions.
- **Upgrading:** in bold inside the entry when a user must act after updating.
- **One line per entry**, not hard-wrapped: a GitHub release description shows line breaks.
- **Update, don't stack:** a later change to something still under `[Unreleased]` edits that
  entry; a fix of something new in this release is not a separate bug fix.
- Never edit the section of a released version; the release workflow rolls `[Unreleased]`.

## User documentation

The user documentation lives in its own repo, `../docs` (shown on yomi.watch/docs). When a change
makes it wrong or incomplete, update it as part of the same work: a renamed button, menu item or
page, a setting that is added, moved or removed, a changed message in the log or the admin
screen, new or changed behavior a user can notice.

- **Names:** use the exact English labels the UI shows, and follow `../docs/readme.md`
  (structure, anchors, style).
- **Already released** (also text that is wrong today): commit on the oldest docs branch it
  applies to (now `0.x`), then merge that branch upwards into `main`.
- **Not released yet** (still under `[Unreleased]`): commit on `main` of the docs only; it goes
  live with the release.
- Not needed for internal changes (tests, refactoring, CI, tooling, developer docs).
