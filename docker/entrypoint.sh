#!/bin/sh
# Start yomi-server als PUID:PGID (standaard 99:100, nobody:users op Unraid).
# De container start als root zodat bind mounts die Docker als root:root
# aanmaakte (bijv. een nieuwe map onder /mnt/user/appdata) eerst de juiste
# eigenaar krijgen. Groepen van /dev/dri gaan mee voor hardwareversnelling.
set -eu

PUID="${PUID:-99}"
PGID="${PGID:-100}"

case "$PUID$PGID" in
	*[!0-9]*)
		echo "PUID en PGID moeten getallen zijn (kreeg PUID=$PUID PGID=$PGID)" >&2
		exit 1
		;;
esac

if [ "$(id -u)" != "0" ]; then
	# Al als gewone gebruiker gestart (bijv. --user): niets te regelen.
	exec /usr/local/bin/yomi-server "$@"
fi

for dir in /config /transcode; do
	mkdir -p "$dir"
	owner="$(stat -c %u "$dir")"
	if [ "$dir" = /config ] && [ "$owner" != "$PUID" ]; then
		# Nieuwe of overgenomen configuratiemap: alles overdragen.
		chown -R "$PUID:$PGID" "$dir"
	else
		# /transcode wordt bij het starten toch leeggemaakt.
		chown "$PUID:$PGID" "$dir"
	fi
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
