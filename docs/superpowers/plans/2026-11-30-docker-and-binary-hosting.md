# Docker, Synology and Binary Hosting Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Synology and Linux users (amd64 and arm64, including a Raspberry Pi 4/5) can run Yomi with Docker Compose or as a plain binary under systemd.

**Architecture:** The release workflow builds the image natively per architecture and merges the results into one manifest list. Separate jobs build release tarballs with `deploy/package.sh` and attach them to the GitHub release. New files under `deploy/`: the user compose file, the systemd unit and the env example. The README gets one install section per route. Server code does not change.

**Tech Stack:** GitHub Actions (docker/build-push-action, ARM runner `ubuntu-24.04-arm`), Docker Buildx, Go 1.27, Node 24, systemd, jellyfin-ffmpeg7.

**Spec:** `docs/superpowers/specs/2026-11-30-docker-and-binary-hosting-design.md`

## Global Constraints

- Image name and tags stay the same: `ghcr.io/yomiwatch/yomi-server:<version>`, plus `:latest` only for non-prereleases. The Unraid template is not changed (except one Overview sentence, Task 5).
- Architectures: `linux/amd64` and `linux/arm64` only. No armv7, Windows or macOS.
- arm64 or tarball failures never block the amd64 image or its tags. The run is then marked failed.
- Release trigger stays `release: published`. "Immutable releases" must stay off (document it).
- The binary never runs as root. `YOMI_TRANSCODE_DIR` always points at a folder used only by Yomi (`/var/lib/yomi/transcode`).
- systemd hardening is conservative. Do not use `PrivateDevices`, `DevicePolicy`, `DeviceAllow` or `SystemCallFilter`.
- ffmpeg for the binary: `jellyfin-ffmpeg7` from `https://repo.jellyfin.org`. Paths: `/usr/lib/jellyfin-ffmpeg/ffmpeg` and `/usr/lib/jellyfin-ffmpeg/ffprobe`.
- Pin new GitHub Actions to a commit SHA with a `# vX.Y.Z` comment, like the existing ones.
- No changes under `internal/` or `cmd/`.
- Commit directly on `main`.

## Review Focus

1. **Media folders the server cannot read.** A Synology user keeps `PUID=99`, so the server cannot read `/volume1/video`. The compose comment and the Synology section must say how to find your own uid (`id`) and to use gid 100. Task 2 checks that the text is there.
2. **A transcode folder the user cares about.** `YOMI_TRANSCODE_DIR` points at an existing folder that gets emptied. The env example and the unit must point at `/var/lib/yomi/transcode`, and the README must warn about it. Task 3 greps for it.
3. **Only amd64 succeeds.** The merge job must still tag amd64 and leave the run red. Task 1 checks the `if:` condition and the merge step by reading them, and runs `actionlint`.
4. **A re-run of a failed release.** Re-running the failed jobs must give both architectures under the same tags. The merge job takes every digest artifact that exists, not a fixed list. Task 1 covers this.
5. **A binary without the web UIs.** A tarball whose binary has the placeholder UI instead of the real admin screen. Task 4's package test checks that the real UI is embedded.

---

### Task 1: Multi-arch image in the release workflow

**Files:**
- Modify: `.github/workflows/release.yml` (job `image` → `image` matrix + `merge`; update the header comment)
- Modify: `README.md` section "Releasing" (lines ~91–121)

**Interfaces:**
- Produces: the job names `image` (matrix over `amd64`/`arm64`) and `merge`. Task 4 adds `tarball` jobs next to them, and those do not depend on `image`/`merge`.

- [ ] **Step 1: Restructure `image` into a matrix job.**
  - Matrix entries: `{arch: amd64, runner: ubuntu-latest}` and `{arch: arm64, runner: ubuntu-24.04-arm}`. Set `fail-fast: false`.
  - Each entry builds `platforms: linux/${{ matrix.arch }}`, with the same build-args and labels as today.
  - Push by digest only: `outputs: type=image,name=${{ env.IMAGE }},push-by-digest=true,name-canonical=true,push=true`, and no `tags`.
  - Write the digest to a file and upload it as artifact `digest-${{ matrix.arch }}`, following the docker/build-push-action multi-platform example. Use actions/upload-artifact pinned by SHA.
  - The tag computation moves to the `merge` job.

- [ ] **Step 2: Add job `merge`.**
  - `needs: image`.
  - `if: always() && needs.test.result == 'success'`. Add `test` to `needs` as well.
  - Download every `digest-*` artifact (`pattern: digest-*`, `merge-multiple: true`).
  - Fail with `::error::` when the amd64 digest is missing.
  - Run `docker buildx imagetools create` with the tags (`:<version>`, plus `:latest` when not a prerelease) over all digests found.
  - Attest provenance for the manifest-list digest (`docker buildx imagetools inspect --format '{{json .Manifest}}'` → digest).
  - Last step: when an arm64 digest is missing, print `::error::arm64 image missing; re-run failed jobs` and `exit 1`, so the run is red after amd64 is tagged.
  - `permissions` as the old `image` job.

- [ ] **Step 3: Check locally that the arm64 image builds.** On the Apple silicon Mac this is a native build. Run from the folder above yomi-server:
  ```
  docker buildx build --platform linux/arm64 -f yomi-server/Dockerfile -t yomi-server:arm64-test --load .
  docker run --rm --entrypoint /usr/lib/jellyfin-ffmpeg/ffmpeg yomi-server:arm64-test -hide_banner -version
  ```
  Expected: the build succeeds, and the output starts with `ffmpeg version 7.` and mentions `Jellyfin`.

- [ ] **Step 4: Lint the workflow.** Run `actionlint .github/workflows/release.yml` (install with `brew install actionlint` if it is missing). Expected: no output, exit 0.

- [ ] **Step 5: Update the README "Releasing" section and the workflow header.** Cover:
  - amd64 + arm64, built natively;
  - an arm64 failure still tags amd64, and you re-run the failed jobs;
  - the tarballs (Task 4 fills in the details);
  - "immutable releases" must stay off.

  Remove the QEMU remark.

- [ ] **Step 6: Commit** `release.yml` and `README.md` with the message "Release: multi-arch image (amd64 + arm64), built natively".

### Task 2: User compose file, Docker Compose and Synology sections

**Files:**
- Create: `deploy/compose.yaml`
- Modify: `README.md` (new sections "Installing with Docker Compose" and "Installing on Synology", after "Installing on Unraid")

- [ ] **Step 1: Write `deploy/compose.yaml`.** Project name `yomi`, service `yomi-server`, with:
  - `image: ghcr.io/yomiwatch/yomi-server:latest`, `network_mode: host`, `restart: unless-stopped`;
  - `environment`: `PUID: "1000"` and `PGID: "100"`, with a comment that says to use the output of `id` for your own user (on Synology often 1026, group 100 = users) so the server can read the media;
  - `YOMI_ADVERTISE_IP`, `YOMI_PORT` and `YOMI_MAX_TRANSCODES` commented out, one line of explanation each;
  - volumes `./config:/config`, `./transcode:/transcode` and `/path/to/media:/media:ro`;
  - a commented second mount `# - /path/to/series:/media/series:ro`;
  - `devices: [/dev/dri:/dev/dri]` commented out ("Intel/AMD GPU; remove on a Raspberry Pi or without a GPU");
  - an NVIDIA example commented out (`runtime: nvidia` plus `NVIDIA_VISIBLE_DEVICES=all`).

  A header comment says this is the user file, and the root `compose.yaml` is for development.

- [ ] **Step 2: Validate it.** Run `docker compose -f deploy/compose.yaml config`. Expected: exit 0, and the output shows `network_mode: host` and the image `ghcr.io/yomiwatch/yomi-server:latest`.

- [ ] **Step 3: Write the two README sections.**
  - **Docker Compose:**
    1. Download the file: `curl -O https://raw.githubusercontent.com/yomiwatch/yomi-server/main/deploy/compose.yaml`.
    2. Set the media path and PUID/PGID.
    3. Run `docker compose up -d`.
    4. Open `http://<server-ip>:8098/admin/`.
    5. Updating: `docker compose pull && docker compose up -d`.
  - **Synology:**
    - Container Manager → Project → Create, folder `/volume1/docker/yomi`, then paste the compose.
    - PUID/PGID via SSH `id`, or the uid shown in the Control Panel.
    - Media path `/volume1/video`.
    - `/dev/dri` only on models with an Intel processor (the Plus series), not on ARM/Realtek models.
    - The network must stay host for pairing.
  - Both sections link to "Why a fixed IP" (Task 5).

- [ ] **Step 4: Check the Review Focus 1 text.** Run `grep -n "id" deploy/compose.yaml`, then `grep -n "1026" README.md deploy/compose.yaml`. Expected: both files explain the uid.

- [ ] **Step 5: Commit** with the message "Compose file for users; README: Docker Compose and Synology".

### Task 3: systemd unit and env example

**Files:**
- Create: `deploy/systemd/yomi-server.service`
- Create: `deploy/systemd/yomi.env.example`

**Interfaces:**
- Produces: these two files at these paths. Task 4 copies them into the tarball, and the README (Task 4) installs them to `/etc/systemd/system/yomi-server.service` and `/etc/yomi/yomi.env`.

- [ ] **Step 1: Write the unit.**
  - `[Unit]`: `Description=Yomi media server`, `After=network-online.target`, `Wants=network-online.target`.
  - `[Service]`:
    - `Type=simple`, `User=yomi`, `Group=yomi`, `SupplementaryGroups=render video`
    - `EnvironmentFile=/etc/yomi/yomi.env`
    - `ExecStart=/usr/local/bin/yomi-server`
    - `StateDirectory=yomi`, `StateDirectoryMode=0700`, `UMask=0077`
    - `Restart=on-failure`, `RestartSec=5`
    - `NoNewPrivileges=yes`, `ProtectSystem=strict`, `ProtectHome=read-only`, `PrivateTmp=yes`
    - `ReadWritePaths=/var/lib/yomi`
  - `[Install]`: `WantedBy=multi-user.target`.
  - Comment at the top: the hardening deliberately leaves out device restrictions, so `/dev/dri` keeps working.

- [ ] **Step 2: Write the env example.**
  - Set:
    - `YOMI_CONFIG_DIR=/var/lib/yomi/config`
    - `YOMI_TRANSCODE_DIR=/var/lib/yomi/transcode`, with the comment "emptied at every start: only for Yomi"
    - `YOMI_MEDIA_DIR=/srv/media`, with a comment about bind mounts for other disks and not using `/` or `/mnt`
    - `YOMI_FFMPEG=/usr/lib/jellyfin-ffmpeg/ffmpeg`
    - `YOMI_FFPROBE=/usr/lib/jellyfin-ffmpeg/ffprobe`
  - Commented out, one line each: `YOMI_PORT`, `YOMI_ADVERTISE_IP`, `YOMI_MAX_TRANSCODES` ("1 on a Raspberry Pi"), `YOMI_CUSTOM_URL`, `YOMI_ADMIN_HOSTS`, `YOMI_TRUSTED_PROXIES`.

- [ ] **Step 3: Verify the unit in a Debian container.**
  ```
  docker run --rm -v "$PWD/deploy/systemd:/s:ro" debian:bookworm sh -c 'apt-get update -qq && apt-get install -y -qq systemd >/dev/null && useradd -r yomi && touch /usr/local/bin/yomi-server && chmod +x /usr/local/bin/yomi-server && mkdir -p /etc/yomi && cp /s/yomi.env.example /etc/yomi/yomi.env && systemd-analyze verify /s/yomi-server.service'
  ```
  Expected: exit 0, with no errors about unknown keys. A warning that the unit is not enabled is fine.

- [ ] **Step 4: Check Review Focus 2.** Run `grep -n "TRANSCODE" deploy/systemd/*`. Expected: only `/var/lib/yomi/transcode`, with the warning comment.

- [ ] **Step 5: Commit** with the message "systemd unit and env example for the binary".

### Task 4: Release tarballs and the Linux binary section

**Files:**
- Create: `deploy/package.sh`
- Modify: `.github/workflows/release.yml` (new job `tarball`)
- Modify: `README.md` (new section "Installing the Linux binary", plus the tarball line in "Releasing")

**Interfaces:**
- Consumes: `deploy/systemd/yomi-server.service` and `deploy/systemd/yomi.env.example` (Task 3).
- Produces: `deploy/package.sh <version> <arch> <outdir>`, run from the yomi-server folder with `../yomi-tv` next to it. It writes `<outdir>/yomi-server_<version>_linux_<arch>.tar.gz`. The archive has one top-level folder `yomi-server_<version>_linux_<arch>/` containing `yomi-server`, `yomi-server.service`, `yomi.env.example` and `README.txt`.

- [ ] **Step 1: Write `deploy/package.sh`** (`#!/bin/sh`, `set -eu`).
  1. Check that arch is `amd64` or `arm64`.
  2. Run `npm ci && npm run build` in `web/admin` and in `web/app`.
  3. Run `CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -trimpath -ldflags "-s -w -X main.version=$version -X main.builtinTMDBKey=${YOMI_TMDB_KEY:-}" -o <tmp>/yomi-server ./cmd/yomi-server`. These are the same ldflags as the Dockerfile.
  4. Copy in the two systemd files.
  5. Write `README.txt`: three lines pointing at `https://github.com/yomiwatch/yomi-server#installing-the-linux-binary`.
  6. Run `tar -czf`.
  7. Restore the placeholders with `git checkout -- internal/adminui/dist internal/webapp/dist`, so the working tree stays clean.

- [ ] **Step 2: Run it locally and check the result (Review Focus 5).**
  ```
  deploy/package.sh 0.0.0-test arm64 /tmp/yomi-pkg
  tar -tzf /tmp/yomi-pkg/yomi-server_0.0.0-test_linux_arm64.tar.gz
  tar -xzf /tmp/yomi-pkg/yomi-server_0.0.0-test_linux_arm64.tar.gz -C /tmp/yomi-pkg
  file /tmp/yomi-pkg/yomi-server_0.0.0-test_linux_arm64/yomi-server
  strings /tmp/yomi-pkg/yomi-server_0.0.0-test_linux_arm64/yomi-server | grep -c 'assets/index-'
  git status --porcelain
  ```
  Expected:
  - `tar -tzf` lists 4 files under the one folder;
  - `file` says `ELF 64-bit LSB executable, ARM aarch64, statically linked`;
  - the `grep -c` count is ≥ 1, so the real Vite UI is embedded and not the placeholder;
  - `git status --porcelain` is empty.

- [ ] **Step 3: Add the job `tarball` to `release.yml`.**
  - `needs: test` only, not `image`. Matrix `arch: [amd64, arm64]` on `ubuntu-latest`; cross-compiling is fine.
  - Check out the three repos like the `image` job.
  - Set up Node 24 and Go from `go.mod`.
  - Run `deploy/package.sh "${TAG#v}" "${{ matrix.arch }}" dist` with `YOMI_TMDB_KEY` from the secret.
  - Run `gh release upload "$TAG" dist/*.tar.gz --clobber`.
  - `permissions: contents: write` on this job only.
  - Add a final job `checksums` (`needs: tarball`): download the release's tarballs with `gh release download`, write `SHA256SUMS` with `sha256sum`, and upload it with `--clobber`.

- [ ] **Step 4: Lint.** Run `actionlint .github/workflows/release.yml`. Expected: no output.

- [ ] **Step 5: Write the README section "Installing the Linux binary"**, for Debian, Ubuntu and Raspberry Pi OS 64-bit.
  1. Add the Jellyfin apt source and install `jellyfin-ffmpeg7`, using the same `.sources` lines as the Dockerfile. `Suites`: the codename from `/etc/os-release` (`VERSION_CODENAME`), with `URIs` `https://repo.jellyfin.org/debian` or `https://repo.jellyfin.org/ubuntu` depending on `ID`. Raspberry Pi OS uses `debian`.
  2. Create the user: `sudo useradd --system --home /var/lib/yomi --shell /usr/sbin/nologin yomi` and `sudo usermod -aG render,video yomi`.
  3. Download the tarball for `uname -m` (`x86_64` → `amd64`, `aarch64` → `arm64`) and check it against `SHA256SUMS`.
  4. Install the files: `install -m 0755 yomi-server /usr/local/bin/`, `install -m 0644 yomi-server.service /etc/systemd/system/`, and `install -D -m 0640 -g yomi yomi.env.example /etc/yomi/yomi.env`.
  5. Edit `YOMI_MEDIA_DIR`. Explain bind mounts in `/etc/fstab` for other disks (`/mnt/disk2/films /srv/media/films none bind,ro 0 0`) and say that symlinks do not work.
  6. Run `sudo systemctl daemon-reload && sudo systemctl enable --now yomi-server` and open `http://<ip>:8098/admin/`.
  7. Logs: `journalctl -u yomi-server -f`.
  8. Updating: replace the binary and run `systemctl restart yomi-server`.
  9. Note: hardware acceleration with the binary is not tested; Docker is the tested route for VAAPI/QSV.

- [ ] **Step 6: Commit** with the message "Release tarballs for linux/amd64 and arm64; README: Linux binary".

### Task 5: README structure, Raspberry Pi, fixed IP, reference tables

**Files:**
- Modify: `README.md` (top, new "Raspberry Pi" and "Why a fixed IP" sections, "Ports and paths", "Environment variables")
- Modify: `unraid/yomi-server.xml` (one sentence in `<Overview>`)

- [ ] **Step 1: Write the start of the README.**
  - Replace line 3 ("runs as a Docker container, for example on Unraid") with a short "Choose how to install" list. It links to Unraid, Docker Compose, Synology and Linux binary, with one line each on who it is for.
  - Move "Building it yourself", "Running it on a development machine" and "Releasing" from under "Installing on Unraid" to a separate `## Development` section, so the install sections stay short. Keep their content as it is.

- [ ] **Step 2: Add the section `## Raspberry Pi`.**
  - A 64-bit OS (Raspberry Pi OS 64-bit) is required; 32-bit and Pi 3 or older are not supported.
  - Playing directly and converting only the audio work fine.
  - Converting the video runs on the processor. The Pi 5 has no hardware encoder, and Yomi does not support the Pi 4's encoder. 1080p might just work on a Pi 5; 4K does not.
  - Set `YOMI_MAX_TRANSCODES=1`.
  - Both Docker Compose and the binary work. Remove the `/dev/dri` line.

- [ ] **Step 3: Add the section `## Why a fixed IP`.**
  - Give the server a fixed IP or a DHCP reservation in your router.
  - With the automatic address, Yomi Connect picks up a new IP within 5 minutes.
  - These do not follow a new IP: `YOMI_ADVERTISE_IP`, port forwarding in the router (with internet access), and bookmarks with the IP. Use `http://<hostname>.local:8098/admin/` instead.
  - Link to this section from every install section.

- [ ] **Step 4: Update the reference tables.**
  - "Ports and paths": add a column or note with the binary paths from `yomi.env.example`.
  - "Environment variables": mark `PUID`/`PGID` as Docker only.

- [ ] **Step 5: Update the Unraid `<Overview>`.** Add one sentence: "Give your Unraid server a fixed IP address or a DHCP reservation in your router." Check: `xmllint --noout unraid/yomi-server.xml` exits 0.

- [ ] **Step 6: Check the README links.** Every `](#...)` anchor must exist. Run
  ```
  grep -o '](#[^)]*)' README.md | sort -u
  ```
  and compare it with the headings: GitHub turns a heading into its anchor in lowercase, with spaces becoming `-` and punctuation dropped. Expected: every anchor matches a heading.

- [ ] **Step 7: Commit** with the message "README: choose an install route, Raspberry Pi, fixed IP".

### Task 6: Manual check on the Raspberry Pi

This is not code. The user does it with the executor, or the executor gives the user these steps. Use a Pi 4/5 with 64-bit Raspberry Pi OS and a prerelease (for example `v0.x.y-rc.1`), so `:latest` stays untouched.

- [ ] **Step 1: Publish a prerelease.** Expected:
  - the run is green;
  - `docker buildx imagetools inspect ghcr.io/yomiwatch/yomi-server:<version>` shows `linux/amd64` and `linux/arm64`;
  - the release has two tarballs and `SHA256SUMS`.
- [ ] **Step 2: Binary route on the Pi.** Follow the README section "Installing the Linux binary" literally. Expected:
  - `systemctl status yomi-server` shows active;
  - the admin screen opens;
  - you can add a library under `/srv/media`;
  - one file plays as remux and one with a video transcode (choose a codec the TV cannot play).

  Write down every place where the README was unclear, and fix it.
- [ ] **Step 3: Docker route on the Pi.** Stop the binary service, then follow "Installing with Docker Compose" with the prerelease tag. Expected: the same results as Step 2.
- [ ] **Step 4: Commit any README fixes** with the message "README: fixes from the Raspberry Pi check".
