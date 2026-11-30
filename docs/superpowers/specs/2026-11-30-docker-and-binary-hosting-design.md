# Hosting Yomi outside Unraid: Docker, Synology and a plain binary

## Intent

Unraid stays the main platform, but reasonably technical home users with a
Synology NAS or a Linux server (including a Raspberry Pi 4/5) must be able to
run Yomi without trouble: either with Docker (Compose, Synology Container
Manager) or as a plain Go binary under systemd, without a container.

## Current state

- One image, `ghcr.io/yomiwatch/yomi-server`, **linux/amd64 only**
  (`.github/workflows/release.yml`). The last Dockerfile stage installs
  jellyfin-ffmpeg 7 with apt, which is why arm64 was skipped (QEMU is slow).
- `compose.yaml` is for development: it builds from the three sibling checkouts
  (yomi-server, yomi-connect, yomi-tv; the last two are private).
- No binary is released. Building it yourself needs the private repos.
- Defaults are container paths: `/config`, `/media`, `/transcode`
  (`internal/config/config.go`). `/transcode` is **emptied at every start**.
- The binary is static (`CGO_ENABLED=0`), so it runs on any Linux distro. It
  needs ffmpeg/ffprobe ≥ 6.1 (`YOMI_FFMPEG`/`YOMI_FFPROBE`, default from `PATH`).
- The README is organized around Unraid.

## Goals

1. A **multi-arch image** (linux/amd64 + linux/arm64) under the same name and tags.
2. A **ready-to-use `compose.yaml` for users** that pulls the published image.
   It also works when pasted as a Synology Container Manager project.
3. **Release tarballs** for linux/amd64 and linux/arm64, with the binary
   (admin UI and web version embedded), a systemd unit and an example env file.
4. **README**: alongside Unraid, separate sections for Docker Compose, Synology
   and the binary (Debian/Ubuntu/Raspberry Pi OS). Each says to give the server
   a fixed IP or a DHCP reservation in the router (see "Why a fixed IP" below).
5. Be honest about the Raspberry Pi: remux and audio-only work fine; video
   transcoding runs on the CPU (the Pi 5 has no hardware encoder; Yomi does not
   support the Pi 4 V4L2 encoder). A Pi 5 might just manage 1080p, 4K does not
   work. Advise `YOMI_MAX_TRANSCODES=1`.

## Non-goals

- 32-bit ARM (armv7/armhf), Pi 3 and older with a 32-bit OS.
- Windows and macOS binaries (macOS stays a development setup via `compose.yaml`).
- .deb/.rpm packages, an apt repo, or a static ffmpeg bundled in the tarball
  (approaches B and C below; B can be added later).
- Hardware acceleration on the Raspberry Pi (V4L2/rkmpp).
- Changes to server behavior. Defaults stay as they are; the systemd unit and
  the env file set the paths.

## Anti-goals

- A binary setup where a wrong `YOMI_TRANSCODE_DIR` empties a folder the user
  cares about. The unit and the example must point at a folder that is only for Yomi.
- A slower or bigger Unraid image, or a different image name or tags: the Unraid
  template must keep working unchanged.
- Running the binary as root.

## Approaches (for the binary)

- **A. Tarball + systemd unit; ffmpeg from Jellyfin's apt repo (chosen).** Low
  maintenance and works on any distro. Users take a few steps themselves, which
  suits the audience. jellyfin-ffmpeg is the same ffmpeg as in the image and is
  available for arm64 on Debian, Ubuntu and Raspberry Pi OS.
- B. .deb packages that depend on jellyfin-ffmpeg7. Smoother on Debian/Ubuntu,
  but other distros are left out and the install scripts and an apt repo need
  maintenance.
- C. Tarball with a static ffmpeg. One download, but large; VAAPI is less
  reliable, and we would distribute ffmpeg ourselves (GPL obligations).

## Design

### Multi-arch image

- `release.yml` builds linux/amd64 and linux/arm64 **natively**: one job per
  architecture (`ubuntu-latest` and GitHub's ARM runner `ubuntu-24.04-arm`).
  Each job pushes by digest, then a merge job makes one manifest list with the
  existing tags (`:<version>`, plus `:latest` for non-prereleases). No QEMU.
- Provenance attestation stays, now for the manifest list.
- The Dockerfile already writes the Jellyfin apt source using
  `dpkg --print-architecture`, so the final stage should need no changes. The
  builder checks that jellyfin-ffmpeg7 for arm64 installs in bookworm.

### User compose.yaml

- New file `deploy/compose.yaml` (the root `compose.yaml` stays the development file):
  - `image: ghcr.io/yomiwatch/yomi-server:latest`, `network_mode: host`,
    `restart: unless-stopped`;
  - volumes `./config:/config`, `./transcode:/transcode`, and a media path
    (read-only) that the user fills in;
  - `PUID`/`PGID` with a comment: on Synology the uid of your own user (often
    1026) and gid 100 (users), so the server can read the media;
  - `/dev/dri` under `devices`, commented out with an explanation (Intel/AMD
    only); NVIDIA as a comment (`runtime: nvidia` or `deploy.resources`);
  - the optional variables commented out (`YOMI_ADVERTISE_IP`, `YOMI_PORT`,
    `YOMI_MAX_TRANSCODES`).
- Linked from the README and in the release notes/assets.

### Release tarballs

- New release job(s), next to the image, that build per architecture:
  the admin UI and the web version (Node 24, as in the Dockerfile), then
  `go build` with the same ldflags (`main.version`, `main.builtinTMDBKey`).
- Asset: `yomi-server_<version>_linux_<arch>.tar.gz` with:
  - `yomi-server`
  - `yomi-server.service`
  - `yomi.env.example`
  - `LICENSE`, if present, and a short `README.txt` that points to the README section.
- Plus `SHA256SUMS`. The assets are added to the GitHub release that triggered
  the workflow (`contents: write` for that job only).
- Source of the unit and env file: `deploy/systemd/` in the repo.

### systemd unit (`deploy/systemd/yomi-server.service`)

- Runs as the system user `yomi` (created by the user, as described in the README).
- `EnvironmentFile=/etc/yomi/yomi.env`.
- `ExecStart=/usr/local/bin/yomi-server`.
- `StateDirectory=yomi`, giving `/var/lib/yomi`. The env file sets:
  - `YOMI_CONFIG_DIR=/var/lib/yomi/config`
  - `YOMI_TRANSCODE_DIR=/var/lib/yomi/transcode`, only for Yomi
- `SupplementaryGroups=render video` for `/dev/dri`.
- `Restart=on-failure`.
- Hardening that does not get in the way of ffmpeg or /dev/dri: `NoNewPrivileges`,
  `ProtectSystem=strict` with `ReadWritePaths` limited to the state directory,
  `ProtectHome=read-only` (media can be in /home), `PrivateTmp`. The builder
  checks that VAAPI/QSV still work.
- `UMask=0077`, matching the entrypoint (the database holds password hashes).

### yomi.env.example

- The paths above, plus `YOMI_MEDIA_DIR` (the user fills it in).
- `YOMI_FFMPEG=/usr/lib/jellyfin-ffmpeg/ffmpeg` and
  `YOMI_FFPROBE=/usr/lib/jellyfin-ffmpeg/ffprobe`.
- The other variables commented out, with a one-line explanation each.

### README

- At the top: "Choose how to install". Unraid (as now), Docker Compose,
  Synology, Linux binary. Each section is short and step by step.
- **Docker Compose**: download `deploy/compose.yaml`, fill in the media path,
  `docker compose up -d`, open `http://<ip>:8098/admin/`.
- **Synology**: Container Manager → Project → paste the compose. Explain
  PUID/PGID (the uid of your own user, gid 100), where the folders go
  (`/volume1/docker/yomi/...`), and `/dev/dri` only on Intel models (the Plus
  series). Host network is required for pairing (or `YOMI_ADVERTISE_IP` with bridge).
- **Linux binary**:
  1. Add Jellyfin's apt repo and install `jellyfin-ffmpeg7` (commands for
     Debian/Raspberry Pi OS and Ubuntu).
  2. Create the `yomi` user, add it to the `render`/`video` groups.
  3. Unpack the tarball and put the files in place.
  4. `systemctl enable --now yomi-server`.
  5. Updating = replace the binary and restart.
- **Raspberry Pi**: 64-bit OS required; the transcoding caveat from goal 5.
- **Why a fixed IP**: give the server a fixed IP or a DHCP reservation. Yomi
  Connect picks up a new address within 5 minutes, but `YOMI_ADVERTISE_IP`,
  router port forwarding and bookmarks with the IP do not.
- The "Ports and paths" table: add the binary defaults from the env file.
- The `release.yml` header and the "Releasing" section: amd64 + arm64, tarballs.

## Calls made after the builder check

- **Release trigger stays `release: published`.** The tarballs and `SHA256SUMS`
  are uploaded to the published release, so GitHub's "immutable releases"
  setting must stay off for this repo. Say so in the README "Releasing" section
  and in the workflow header. If it is ever turned on, switch to draft releases.
- **arm64 and tarballs never block Unraid.** The amd64 image job, the arm64
  image job and the tarball jobs are independent. The merge job runs when amd64
  succeeded (`if: always()` and a check on the amd64 result) and adds arm64 only
  when that succeeded; the run is then marked failed so it gets noticed. Re-running
  the failed jobs re-runs the merge, and the tags then get both architectures.
  The tarball jobs do not touch the image.
- **Media in more than one place.** Server behavior does not change: libraries
  must be inside `YOMI_MEDIA_DIR` after symlinks are followed.
  - Compose and Synology: show one `/media` mount, with a commented second
    example (`/path/to/series:/media/series:ro`). Several mounts under `/media`
    work fine.
  - Binary: advise a dedicated folder such as `/srv/media`, with the other disks
    attached there as bind mounts (`/etc/fstab`, `bind`), not symlinks. Advise
    against a broad root such as `/` or `/mnt`, because the admin folder browser
    can then list everything under it.

- **Test hardware: a Raspberry Pi, no Linux machine with an Intel/AMD GPU.**
  - systemd hardening stays conservative: no `PrivateDevices`, `DevicePolicy`,
    `DeviceAllow` or `SystemCallFilter`, so `/dev/dri` stays reachable.
  - The README says hardware acceleration with the binary has not been tested.
    Docker is the tested route for VAAPI/QSV.
  - The plan ends with a manual check on the Pi (64-bit Raspberry Pi OS):
    1. Install jellyfin-ffmpeg7 and the tarball as the README describes.
    2. Start it with systemd and open the admin screen.
    3. Add a library and play one remux and one video transcode.
    4. Do the same with the arm64 image under Docker Compose.
    Every README step is followed literally, so the README itself is what gets tested.

## Left to the builder

- Exact job layout of the release workflow (matrix + merge), and whether the
  tarball build reuses the Docker UI stages or runs Node directly.
- How much systemd hardening is possible without breaking VAAPI/QSV.
- Wording and order inside the README sections.
- Whether the CI also builds the arm64 image on every push to main to catch
  regressions (nice to have, not required).
