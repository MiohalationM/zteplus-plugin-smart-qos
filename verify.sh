#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
unset RPKG_SIGN_KEY RPKG_PUB_KEY RPKG_NOTIFY_TOKEN RPKG_NOTIFY_URL RPKG_HOST_API RPKG_HOST_TOKEN RPKG_DEP_BIN RPKG_BUILTIN_BOX RPKG_SHARED_BOX RPKG_ADMIN_PORT
export GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local GOWORK=off
for f in bin/*.sh scripts/*.sh; do sh -n "$f"; done
for f in *.sh; do bash -n "$f"; done
node --check applet/web/app.js
test -z "$(gofmt -l .)"
go vet ./...
CGO_ENABLED=1 go test -race -count=1 ./...
test "$(go run ./cmd/smart-qos --limits-api)" = 1
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
export RPKG_RUNTIME_DIR="$tmp/run" RPKG_DATA_DIR="$tmp/data" RPKG_PKG_DIR="$tmp/pkg"
mkdir -p "$tmp/data" "$tmp/pkg/bin"
src=$tmp/pkg/bin/smart-qos.xz
dst=$tmp/run/cache/smart-qos
printf '%s\n' '#!/bin/sh' 'test "$GOMEMLIMIT/$GOMAXPROCS" = 20MiB/1' 'test "$1/$2" = "--listen/127.0.0.1:9120"' >"$tmp/stub"
xz -c "$tmp/stub" >"$src"
cksum <"$tmp/stub" >"$src.cksum"
sh bin/run.sh
cmp "$dst" "$tmp/stub"
# An older box can know the applet name but lack the per-device API.
printf '%s\n' '#!/bin/sh' 'test "$1" = "--has"' > "$tmp/old-box"
chmod 755 "$tmp/old-box"
RPKG_DEP_BIN="$tmp/old-box" sh bin/run.sh
mv "$src" "$src.saved"
sh bin/run.sh
mv "$src.saved" "$src"
echo broken >"$dst"
sh bin/run.sh
cmp "$dst" "$tmp/stub"
echo bad >"$src.cksum"
if sh bin/run.sh 2>"$tmp/rejected"; then exit 1; fi
grep -q 校验失败 "$tmp/rejected"

# Verify tri-mode dispatch priority: RPKG_DEP_BIN -> RPKG_BUILTIN_BOX -> RPKG_SHARED_BOX
make_box() {
  local path="$1" tag="$2"
  cat >"$path" <<SH
#!/bin/sh
if [ "\${1:-}" = "--has" ] && [ "\${2:-}" = "smart-qos" ]; then exit 0; fi
if [ "\${1:-}" = "--applet" ] && [ "\${2:-}" = "--has" ] && [ "\${3:-}" = "smart-qos" ]; then exit 0; fi
case "\$*" in 'smart-qos --limits-api'|'--applet smart-qos --limits-api') echo 1; exit 0;; esac
printf '%s:%s\n' "$tag" "\$*" >"$tmp/dispatch.out"
SH
  chmod 755 "$path"
}
make_box "$tmp/dep-box" dep
make_box "$tmp/builtin-box" builtin
make_box "$tmp/shared-box" shared
RPKG_ADMIN_PORT=19120 RPKG_DEP_BIN="$tmp/dep-box" RPKG_BUILTIN_BOX="$tmp/builtin-box" RPKG_SHARED_BOX="$tmp/shared-box" sh bin/run.sh
grep -q '^dep:smart-qos --listen 127.0.0.1:19120' "$tmp/dispatch.out"
RPKG_ADMIN_PORT=19120 RPKG_BUILTIN_BOX="$tmp/builtin-box" RPKG_SHARED_BOX="$tmp/shared-box" sh bin/run.sh
grep -q '^builtin:--applet smart-qos --listen 127.0.0.1:19120' "$tmp/dispatch.out"
RPKG_ADMIN_PORT=19120 RPKG_SHARED_BOX="$tmp/shared-box" sh bin/run.sh
grep -q '^shared:smart-qos --listen 127.0.0.1:19120' "$tmp/dispatch.out"
RPKG_DEP_BIN="$tmp/old-box" RPKG_SHARED_BOX="$tmp/shared-box" sh scripts/stop.sh
grep -q '^shared:smart-qos --flush' "$tmp/dispatch.out"
test -z "$(ls -A "$tmp/data")"

ver=$(python3 -c 'import json; print(json.load(open("manifest.json", encoding="utf-8"))["version"])')
out1="$tmp/out1"
out2="$tmp/out2"
bash pack.sh --out-dir "$out1"
tar -xOf "$out1/smart-qos-arm64.rpkg" bin/smart-qos.xz | xz -dc > "$tmp/elf"
file "$tmp/elf" | grep -E 'ARM aarch64.*statically linked'
tar -xOf "$out1/smart-qos-arm64.rpkg" bin/smart-qos.xz.cksum | cmp - <(cksum <"$tmp/elf")
if tar -tf "$out1/smart-qos-${ver}-arm64-shared.rpkg" | grep -q 'smart-qos\.xz'; then
  echo "shared thin shell must not embed smart-qos.xz" >&2
  exit 1
fi
bash pack.sh --out-dir "$out2"
cmp "$out1/smart-qos-arm64.rpkg" "$out2/smart-qos-arm64.rpkg"
cmp "$out1/smart-qos-${ver}-arm64-shared.rpkg" "$out2/smart-qos-${ver}-arm64-shared.rpkg"
echo "离线验证及重复构建通过"
