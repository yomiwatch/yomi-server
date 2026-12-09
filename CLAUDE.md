# yomi-server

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
