#!/bin/sh
# Starts yomi-server as PUID:PGID (default 99:100, nobody:users on Unraid).
# The container starts as root so bind mounts that Docker created as
# root:root (e.g. a new folder under /mnt/user/appdata) first get the right
# owner. The groups of /dev/dri are passed on for hardware acceleration.
set -eu

PUID="${PUID:-99}"
PGID="${PGID:-100}"

case "$PUID$PGID" in
	*[!0-9]*)
		echo "PUID and PGID must be numbers (got PUID=$PUID PGID=$PGID)" >&2
		exit 1
		;;
esac

if [ "$(id -u)" != "0" ]; then
	# Already started as an ordinary user (e.g. --user): nothing to fix.
	exec /usr/local/bin/yomi-server "$@"
fi

for dir in /config /transcode; do
	mkdir -p "$dir"
	owner="$(stat -c %u "$dir")"
	if [ "$dir" = /config ] && [ "$owner" != "$PUID" ]; then
		# New or inherited config folder: hand everything over.
		chown -R "$PUID:$PGID" "$dir"
	else
		# /transcode is emptied at startup anyway; only its top level matters.
		chown "$PUID:$PGID" "$dir"
	fi
done

# The database holds password hashes and session tokens: owner only. umask
# makes a new database (and its -wal/-shm files, which SQLite creates with
# the database's mode) start that way; chmod fixes ones made by older
# versions with 0644.
umask 077
for f in /config/yomi.db /config/yomi.db-wal /config/yomi.db-shm; do
	if [ -e "$f" ]; then chmod 600 "$f"; fi
done

groups=""
for dev in /dev/dri/renderD* /dev/dri/card*; do
	[ -e "$dev" ] || continue
	gid="$(stat -c %g "$dev")"
	[ "$gid" = "0" ] && continue
	case ",$groups," in
		*",$gid,"*) ;;
		*) groups="${groups:+$groups,}$gid" ;;
	esac
done

if [ -n "$groups" ]; then
	exec setpriv --reuid="$PUID" --regid="$PGID" --groups="$groups" --inh-caps=-all \
		/usr/local/bin/yomi-server "$@"
fi
exec setpriv --reuid="$PUID" --regid="$PGID" --clear-groups --inh-caps=-all \
	/usr/local/bin/yomi-server "$@"
