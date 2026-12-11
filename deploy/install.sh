#!/bin/sh
# Installs Yomi Server as a systemd service on Debian, Ubuntu or Raspberry Pi
# OS (64-bit): the steps of https://yomi.watch/docs/linux in one script.
#
#   curl -fsSL https://yomi.watch/install.sh | sudo sh
#   curl -fsSL https://yomi.watch/install.sh | sudo sh -s -- --media-dir /data/media --version 1.2.3
#
# Options:
#   --media-dir DIR   your media folder (default /srv/media, created when missing)
#   --version X.Y.Z   a specific version instead of the latest release
#
# yomi.watch/install.sh redirects to this file on main (the website's
# Caddyfile), so it is live as soon as it is pushed: a change that needs a
# new tarball goes in with the release that brings it. Installs once:
# when yomi-server is already there it stops and points at "yomi-server update".
# Everything is inside main(), so a download cut off halfway runs nothing.
set -eu

REPO="https://github.com/yomiwatch/yomi-server"
BIN=/usr/local/bin/yomi-server
UNIT=/etc/systemd/system/yomi-server.service
ENV_FILE=/etc/yomi/yomi.env
# The ed25519 keys that sign a release's SHA256SUMS (internal/selfupdate/keys.go),
# as the base64 of their PEM public key; a test keeps the two lists equal.
SIGNING_KEYS="MCowBQYDK2VwAyEAIhQbDVN4Nv4W0GuyGA3xsaaeR5mqfg+SdS7zspUcsUo=
MCowBQYDK2VwAyEAMsf1HqgCG1Ncn5TR9Ihmvx2DoMtQDwBvPAJh/F/kvpg="

say() { printf '\033[1m==> %s\033[0m\n' "$*"; }
die() {
	printf 'error: %s\n' "$*" >&2
	exit 1
}

usage() {
	cat <<'EOF'
usage: install.sh [--media-dir DIR] [--version X.Y.Z]
  --media-dir DIR   your media folder (default /srv/media, created when missing)
  --version X.Y.Z   a specific version instead of the latest release
EOF
	exit "${1:-0}"
}

# Jellyfin's ffmpeg: the one Debian and Ubuntu ship is too old.
install_ffmpeg() {
	if dpkg-query -W -f '${Status}' jellyfin-ffmpeg7 2>/dev/null | grep -q 'ok installed'; then
		say "jellyfin-ffmpeg7 is already installed"
		return
	fi
	say "Installing ffmpeg from Jellyfin's repository"
	# shellcheck disable=SC1091
	. /etc/os-release
	id="$ID" codename="${VERSION_CODENAME:-}"
	# Derivatives (Linux Mint, Pop!_OS, ...) report their own ID and codename:
	# use the base they name in ID_LIKE.
	case " $ID ${ID_LIKE:-} " in
		*" ubuntu "*) id=ubuntu codename="${UBUNTU_CODENAME:-$codename}" ;;
		*" debian "*) id=debian codename="${DEBIAN_CODENAME:-$codename}" ;;
	esac
	case "$id" in
		debian | ubuntu) ;;
		*) die "unsupported distribution '$ID': this script needs Debian, Ubuntu or a derivative of them" ;;
	esac
	[ -n "$codename" ] || die "cannot tell which $id release this is (no VERSION_CODENAME in /etc/os-release)"
	install -d -m 0755 /etc/apt/keyrings
	curl -fsSL https://repo.jellyfin.org/jellyfin_team.gpg.key -o /etc/apt/keyrings/jellyfin.asc
	printf 'Types: deb\nURIs: https://repo.jellyfin.org/%s\nSuites: %s\nComponents: main\nArchitectures: %s\nSigned-By: /etc/apt/keyrings/jellyfin.asc\n' \
		"$id" "$codename" "$(dpkg --print-architecture)" >/etc/apt/sources.list.d/jellyfin.sources
	apt-get update
	apt-get install -y jellyfin-ffmpeg7
}

create_user() {
	if id yomi >/dev/null 2>&1; then
		say "User yomi already exists"
	else
		say "Creating the yomi user"
		useradd --system --user-group --home-dir /var/lib/yomi --shell /usr/sbin/nologin yomi
	fi
	# /dev/dri access for hardware acceleration, where these groups exist.
	for g in render video; do
		if getent group "$g" >/dev/null; then usermod -aG "$g" yomi; fi
	done
}

# verify_signature DIR: DIR/SHA256SUMS.sig (base64 of a raw ed25519
# signature) signs DIR/SHA256SUMS with one of SIGNING_KEYS.
verify_signature() {
	base64 -d <"$1/SHA256SUMS.sig" >"$1/sig.bin" 2>/dev/null || return 1
	for key in $SIGNING_KEYS; do
		printf -- '-----BEGIN PUBLIC KEY-----\n%s\n-----END PUBLIC KEY-----\n' "$key" >"$1/key.pem"
		if openssl pkeyutl -verify -pubin -inkey "$1/key.pem" -rawin \
			-in "$1/SHA256SUMS" -sigfile "$1/sig.bin" >/dev/null 2>&1; then
			return 0
		fi
	done
	return 1
}

latest_version() {
	# releases/latest redirects to .../releases/tag/v1.2.3.
	url=$(curl -fsSLI -o /dev/null -w '%{url_effective}' "$REPO/releases/latest") ||
		die "cannot reach GitHub to find the latest version"
	case "$url" in
		*/tag/v*) printf '%s\n' "${url##*/tag/v}" ;;
		*) die "no release found at $REPO/releases" ;;
	esac
}

main() {
	media_dir=/srv/media
	version=
	while [ "$#" -gt 0 ]; do
		case "$1" in
			--media-dir) [ "$#" -ge 2 ] || usage 2; media_dir="$2"; shift 2 ;;
			--media-dir=*) media_dir="${1#*=}"; shift ;;
			--version) [ "$#" -ge 2 ] || usage 2; version="${2#v}"; shift 2 ;;
			--version=*) version="${1#*=}"; version="${version#v}"; shift ;;
			-h | --help) usage 0 ;;
			*) printf 'unknown option: %s\n' "$1" >&2; usage 2 ;;
		esac
	done

	[ "$(id -u)" -eq 0 ] || die "run as root: curl -fsSL ... | sudo sh"
	[ "$(uname -s)" = Linux ] || die "this script is for Linux"
	if ! command -v apt-get >/dev/null || ! command -v dpkg >/dev/null; then
		die "this script needs Debian, Ubuntu or Raspberry Pi OS (apt); see https://yomi.watch/docs/installation for other ways"
	fi
	if ! command -v systemctl >/dev/null || [ ! -d /run/systemd/system ]; then
		die "this script needs systemd; use Docker instead (https://yomi.watch/docs/docker)"
	fi
	if [ -e "$BIN" ]; then
		die "Yomi is already installed ($BIN). To update: sudo yomi-server update"
	fi
	case "$media_dir" in
		/*) ;;
		*) die "--media-dir must be an absolute path (got '$media_dir')" ;;
	esac
	case "${media_dir%/}" in
		"" | /mnt) die "--media-dir must not be / or /mnt: the admin screen can browse everything in it" ;;
	esac

	case "$(uname -m)" in
		x86_64 | amd64) arch=amd64 ;;
		aarch64 | arm64) arch=arm64 ;;
		*) die "unsupported architecture $(uname -m): Yomi runs on x86_64 and 64-bit ARM (a 64-bit Raspberry Pi OS)" ;;
	esac

	say "Installing the tools this script needs"
	apt-get update
	apt-get install -y curl ca-certificates openssl

	install_ffmpeg
	create_user

	if [ -z "$version" ]; then
		version=$(latest_version)
	fi
	name="yomi-server_${version}_linux_${arch}"
	say "Downloading Yomi $version ($arch)"
	work=$(mktemp -d)
	trap 'rm -rf "$work"' EXIT
	curl -fsSL -o "$work/$name.tar.gz" "$REPO/releases/download/v$version/$name.tar.gz" ||
		die "cannot download $name.tar.gz: does version $version exist? See $REPO/releases"
	curl -fsSL -o "$work/SHA256SUMS" "$REPO/releases/download/v$version/SHA256SUMS"
	curl -fsSL -o "$work/SHA256SUMS.sig" "$REPO/releases/download/v$version/SHA256SUMS.sig" ||
		die "release $version has no signature (SHA256SUMS.sig) yet; try again in a few minutes"
	verify_signature "$work" ||
		die "the signature of SHA256SUMS does not match Yomi's release keys"
	(cd "$work" && sha256sum --check --ignore-missing --quiet SHA256SUMS) ||
		die "the download does not match SHA256SUMS"
	grep -q " \*\{0,1\}$name.tar.gz\$" "$work/SHA256SUMS" ||
		die "$name.tar.gz is not listed in SHA256SUMS"
	tar -xzf "$work/$name.tar.gz" -C "$work"

	say "Installing the program and the service"
	install -m 0755 "$work/$name/yomi-server" "$BIN"
	install -m 0644 "$work/$name/yomi-server.service" "$UNIT"
	if [ -e "$ENV_FILE" ]; then
		say "Keeping your settings in $ENV_FILE"
	else
		install -D -m 0640 -g yomi "$work/$name/yomi.env.example" "$ENV_FILE"
		# | as the sed separator: the path has slashes; escape any | or & in it.
		escaped=$(printf '%s' "$media_dir" | sed 's/[|&\\]/\\&/g')
		sed -i "s|^YOMI_MEDIA_DIR=.*|YOMI_MEDIA_DIR=$escaped|" "$ENV_FILE"
	fi

	if [ ! -d "$media_dir" ]; then
		say "Creating the media folder $media_dir"
		install -d -m 0755 "$media_dir"
	fi
	if ! runuser -u yomi -- test -r "$media_dir" -a -x "$media_dir"; then
		printf 'warning: the yomi user cannot read %s. Give it read access, then: sudo systemctl restart yomi-server\n' "$media_dir" >&2
	fi

	say "Starting Yomi"
	systemctl daemon-reload
	systemctl enable --now yomi-server
	sleep 3
	if ! systemctl is-active --quiet yomi-server; then
		die "Yomi did not start. See why with: journalctl -u yomi-server -n 50"
	fi

	# On a VPS (Yomi logs its hosting mode at startup) plain http from
	# outside is refused: the first administrator comes from the setup link.
	if journalctl -u yomi-server -n 200 -o cat 2>/dev/null |
		grep '"msg":"hosting"' | tail -n 1 | grep -q '"mode":"vps"'; then
		cat <<EOF

Yomi $version is running on this VPS.

  Setup link:    in a minute or two: journalctl -u yomi-server | grep "setup link" | tail -n 1
  Settings:      $ENV_FILE (then: sudo systemctl restart yomi-server)
  Media folder:  $media_dir
  Logs:          journalctl -u yomi-server -f
  Update:        sudo yomi-server update

Do not open http://<ip>:8098 from outside: it is refused.
Next: https://yomi.watch/docs/vps
EOF
		return
	fi

	ip=$(hostname -I 2>/dev/null | awk '{print $1}')
	cat <<EOF

Yomi $version is running.

  Admin screen:  http://${ip:-<ip-of-this-server>}:8098/admin/
  Settings:      $ENV_FILE (then: sudo systemctl restart yomi-server)
  Media folder:  $media_dir
  Logs:          journalctl -u yomi-server -f
  Update:        sudo yomi-server update

Next: https://yomi.watch/docs/first-start
Give this server a fixed IP address: https://yomi.watch/docs/network#why-a-fixed-ip
EOF
}

main "$@"
