#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
export GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local GOWORK=off

variant="both"
out_dir="dist"
while [[ $# -gt 0 ]]; do
  case "$1" in
    --variant) variant="${2:?missing --variant value}"; shift 2 ;;
    --out-dir) out_dir="${2:?missing --out-dir value}"; shift 2 ;;
    *) echo "pack.sh: unknown argument: $1" >&2; exit 2 ;;
  esac
done
case "$variant" in
  standalone|shared|both) ;;
  *) echo "pack.sh: unsupported variant '$variant' (expected: standalone, shared, or both)" >&2; exit 2 ;;
esac

root=${ZTEPLUS_ROOT:-../zteplus}
root=$(cd "$root" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir -p "$out_dir"
ver=$(python3 -c 'import json; print(json.load(open("manifest.json", encoding="utf-8"))["version"])')
(cd "$root/src/zteplus" && go build -trimpath -o "$tmp/rpkg" ./cmd/rpkg)

key=(); pub=(); py=()
if [[ -n ${RPKG_SIGN_KEY:-} || -n ${RPKG_PUB_KEY:-} ]]; then
  key=(-key "${RPKG_SIGN_KEY:?}"); pub=(-pub "${RPKG_PUB_KEY:?}"); py=(--pub "$RPKG_PUB_KEY")
fi

verify_and_print() {
  local pkg_dir="$1" out="$2"
  "$tmp/rpkg" lint -dir "$pkg_dir" -format tar
  "$tmp/rpkg" pack -dir "$pkg_dir" -format tar -out "$out" ${key[@]+"${key[@]}"}
  "$tmp/rpkg" verify -in "$out" ${pub[@]+"${pub[@]}"}
  python3 -B "$root/tools/verify_rpkg.py" --in "$out" ${py[@]+"${py[@]}"}
  printf '%s (%s B)\n' "$out" "$(wc -c <"$out" | tr -d ' ')"
  shasum -a 256 "$out"
}

if [[ "$variant" == "standalone" || "$variant" == "both" ]]; then
  mkdir -p "$tmp/pkg"
  cp -R bin scripts manifest.json "$tmp/pkg/"
  CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -buildvcs=false -ldflags="-s -w -buildid=" -o "$tmp/app" ./cmd/smart-qos
  dest="$tmp/pkg/bin/smart-qos.xz"
  xz -T1 -9e --lzma2=dict=2MiB --check=crc32 -c "$tmp/app" >"$dest"
  cksum <"$tmp/app" >"$dest.cksum"
  verify_and_print "$tmp/pkg" "$out_dir/smart-qos-arm64.rpkg"
fi

if [[ "$variant" == "shared" || "$variant" == "both" ]]; then
  mkdir -p "$tmp/pkg-shared"
  cp -R bin scripts "$tmp/pkg-shared/"
  python3 - manifest.json "$tmp/pkg-shared/manifest.json" <<'PY'
import json, sys
with open(sys.argv[1], encoding="utf-8") as f:
    m = json.load(f)
m["min_host_version"] = "2.1.0"
m["requires_pkg"] = {
    "id": "zteplus-box",
    "min_version": "2.1.0",
    "repo": "MiohalationM/zteplus-plugin-box",
    "optional": False,
}
with open(sys.argv[2], "w", encoding="utf-8") as f:
    json.dump(m, f, indent=2, ensure_ascii=False)
    f.write("\n")
PY
  verify_and_print "$tmp/pkg-shared" "$out_dir/smart-qos-${ver}-arm64-shared.rpkg"
fi
