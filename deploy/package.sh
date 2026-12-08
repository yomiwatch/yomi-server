#!/bin/sh
# Builds the release tarball for the Linux binary:
#
#   deploy/package.sh <version> <amd64|arm64> <outdir>
#
# Run from the yomi-server folder. Needs Go and Node 24 (the shared code
# comes from the SDKs, through go.mod and the web package-locks). Writes
# <outdir>/yomi-server_<version>_linux_<arch>.tar.gz with one folder holding
# yomi-server (admin UI and web version embedded), yomi-server.service,
# yomi.env.example, SCHEMA_VERSION and README.txt. The built UIs are removed again
# afterwards, so the working tree keeps its placeholders.
# YOMI_TMDB_KEY and YOMI_OPENSUBTITLES_KEY, when set, become the built-in TMDB
# and OpenSubtitles keys (as in the Dockerfile).
set -eu

if [ "$#" -ne 3 ]; then
	echo "usage: deploy/package.sh <version> <amd64|arm64> <outdir>" >&2
	exit 2
fi
version="$1" arch="$2" outdir="$3"
case "$arch" in
	amd64 | arm64) ;;
	*)
		echo "arch must be amd64 or arm64 (got $arch)" >&2
		exit 2
		;;
esac
if [ ! -f go.mod ] || [ ! -f deploy/systemd/yomi-server.service ]; then
	echo "run from the yomi-server folder" >&2
	exit 2
fi

name="yomi-server_${version}_linux_${arch}"
work="$(mktemp -d)"
restore() {
	# Back to the committed placeholders; the built files are git-ignored.
	git checkout -- internal/adminui/dist/index.html internal/webapp/dist/index.html
	git clean -fdqX -- internal/adminui/dist internal/webapp/dist
	rm -rf "$work"
}
trap restore EXIT

(cd web/admin && npm ci && npm run build)
(cd web/app && npm ci && npm run build)
# The committed placeholders are plain HTML without scripts: a built index.html
# loads its bundle from assets/. Stop rather than ship a server without UI.
for dist in internal/adminui/dist internal/webapp/dist; do
	if ! grep -q 'src="[^"]*assets/' "$dist/index.html" || [ -z "$(ls -A "$dist/assets" 2>/dev/null)" ]; then
		echo "UI build missing in $dist" >&2
		exit 1
	fi
done

mkdir -p "$work/$name"
CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath \
	-ldflags "-s -w -X main.version=${version} -X main.builtinTMDBKey=${YOMI_TMDB_KEY:-} -X main.builtinOpenSubtitlesKey=${YOMI_OPENSUBTITLES_KEY:-}" \
	-o "$work/$name/yomi-server" ./cmd/yomi-server
cp deploy/systemd/yomi-server.service deploy/systemd/yomi.env.example "$work/$name/"
# The schema version this build migrates the database to: "yomi-server
# update" reads it to refuse a version that cannot open the database.
go run ./tools/schemaversion >"$work/$name/SCHEMA_VERSION"
cat >"$work/$name/README.txt" <<EOF
Yomi Server ${version} for Linux (${arch}).
Installation, updating and settings:
https://yomi.watch/docs/linux
EOF

mkdir -p "$outdir"
outdir="$(cd "$outdir" && pwd)"
tar -C "$work" -czf "$outdir/$name.tar.gz" "$name"
echo "$outdir/$name.tar.gz"
