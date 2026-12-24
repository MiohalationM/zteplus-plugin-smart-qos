#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
export GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local GOWORK=off
root=${ZTEPLUS_ROOT:-../zteplus}
root=$(cd "$root" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir -p dist "$tmp/pkg"
cp -R bin scripts manifest.json "$tmp/pkg/"
out=dist/smart-qos-arm64.rpkg
(cd "$root/src/zteplus" && go build -trimpath -o "$tmp/rpkg" ./cmd/rpkg)
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -buildvcs=false -ldflags="-s -w -buildid=" -o "$tmp/app" ./cmd/smart-qos
dest="$tmp/pkg/bin/smart-qos.xz"
xz -T1 -9e --lzma2=dict=2MiB --check=crc32 -c "$tmp/app" >"$dest"
cksum <"$tmp/app" >"$dest.cksum"
key=(); pub=(); py=()
if [[ -n ${RPKG_SIGN_KEY:-} || -n ${RPKG_PUB_KEY:-} ]]; then
 key=(-key "${RPKG_SIGN_KEY:?}"); pub=(-pub "${RPKG_PUB_KEY:?}"); py=(--pub "$RPKG_PUB_KEY")
fi
"$tmp/rpkg" lint -dir "$tmp/pkg" -format tar
"$tmp/rpkg" pack -dir "$tmp/pkg" -format tar -out "$out" ${key[@]+"${key[@]}"}
"$tmp/rpkg" verify -in "$out" ${pub[@]+"${pub[@]}"}
python3 -B "$root/tools/verify_rpkg.py" --in "$out" ${py[@]+"${py[@]}"}
shasum -a 256 "$out"
