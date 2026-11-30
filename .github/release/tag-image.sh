#!/bin/sh
# Tags the release image (the merge job in .github/workflows/release.yml).
# Reads digests/amd64 and digests/arm64 (written by the image jobs) and puts
# one manifest list under $IMAGE:<version>, and under $IMAGE:latest when this
# release is not a prerelease AND is still GitHub's latest release, so a
# re-run of an older release never moves :latest back. amd64 is required;
# arm64 is added when present. Writes digest=<manifest list digest> to
# $GITHUB_OUTPUT.
#
# Environment: TAG (v1.2.3), IMAGE, PRERELEASE (true/false),
# GITHUB_REPOSITORY, GITHUB_OUTPUT, GH_TOKEN (for gh).
set -eu

if [ ! -s digests/amd64 ]; then
	echo "::error::amd64 image missing; nothing is tagged"
	exit 1
fi
version="${TAG#v}"
set -- --tag "$IMAGE:$version"
if [ "$PRERELEASE" != "true" ]; then
	latest="$(gh api "repos/$GITHUB_REPOSITORY/releases/latest" --jq .tag_name)"
	if [ "$latest" = "$TAG" ]; then
		set -- "$@" --tag "$IMAGE:latest"
	else
		echo "::notice::$latest is the latest release; :latest is left alone"
	fi
fi
for arch in amd64 arm64; do
	if [ -s "digests/$arch" ]; then
		set -- "$@" "$IMAGE@$(cat "digests/$arch")"
	fi
done
docker buildx imagetools create "$@"
digest="$(docker buildx imagetools inspect "$IMAGE:$version" --format '{{json .Manifest}}' | jq -r .digest)"
echo "digest=$digest" >> "$GITHUB_OUTPUT"
