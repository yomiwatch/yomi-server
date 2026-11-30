#!/bin/sh
# Tests tag-image.sh with stub docker and gh: sh .github/release/tag-image_test.sh
set -u
script="$(cd "$(dirname "$0")" && pwd)/tag-image.sh"
t=$(mktemp -d); mkdir -p $t/bin $t/digests
cat > $t/bin/docker <<'S'
#!/bin/sh
echo "docker $*" >> "$LOG"
case "$*" in *inspect*) echo '{"digest":"sha256:list"}';; esac
S
cat > $t/bin/gh <<'S'
#!/bin/sh
echo "$LATEST"
S
chmod +x $t/bin/*
fail=0
run() { # name latest prerelease expect-latest-tag
  rm -f $t/log; : > $t/out
  ( cd $t && LOG=$t/log LATEST=$2 PRERELEASE=$3 TAG=v1.2.0 IMAGE=img GITHUB_OUTPUT=$t/out GITHUB_REPOSITORY=o/r PATH=$t/bin:$PATH sh $script ) >/dev/null 2>&1
  rc=$?
  has=no; grep -q -- "--tag img:latest" $t/log 2>/dev/null && has=yes
  if [ "$has" != "$4" ] || [ $rc -ne 0 ]; then echo "FAIL $1 (latest-tag=$has rc=$rc)"; fail=1; else echo "ok $1"; fi
}
echo sha256:a > $t/digests/amd64; echo sha256:b > $t/digests/arm64
run "newest release gets latest" v1.2.0 false yes
run "re-run of an older release keeps latest" v1.3.0 false no
run "prerelease never gets latest" v1.2.0 true no
grep -q "img@sha256:b" $t/log || { echo "FAIL arm64 digest not included"; fail=1; }
rm $t/digests/amd64
( cd $t && LOG=$t/log LATEST=v1.2.0 PRERELEASE=false TAG=v1.2.0 IMAGE=img GITHUB_OUTPUT=$t/out PATH=$t/bin:$PATH sh $script ) >/dev/null 2>&1 && { echo "FAIL missing amd64 must fail"; fail=1; } || echo "ok missing amd64 fails"
exit $fail
