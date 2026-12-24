#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
unset RPKG_SIGN_KEY RPKG_PUB_KEY RPKG_NOTIFY_TOKEN RPKG_NOTIFY_URL
export GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local GOWORK=off
for f in bin/*.sh scripts/*.sh; do sh -n "$f"; done
for f in *.sh; do bash -n "$f"; done
node --check cmd/smart-qos/web/app.js
test -z "$(gofmt -l cmd)"
go vet ./...
CGO_ENABLED=1 go test -race -count=1 ./...
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
export RPKG_RUNTIME_DIR="$tmp/run" RPKG_DATA_DIR="$tmp/data" RPKG_PKG_DIR="$tmp/pkg"
mkdir -p "$tmp/data" "$tmp/pkg/bin"
src=$tmp/pkg/bin/smart-qos.xz
dst=$tmp/run/cache/smart-qos
printf '%s\n' '#!/bin/sh' 'test "$GOMEMLIMIT/$GOMAXPROCS" = 20MiB/1' >"$tmp/stub"
xz -c "$tmp/stub" >"$src"
cksum <"$tmp/stub" >"$src.cksum"
sh bin/run.sh
cmp "$dst" "$tmp/stub"
mv "$src" "$src.saved"
sh bin/run.sh
mv "$src.saved" "$src"
echo broken >"$dst"
sh bin/run.sh
cmp "$dst" "$tmp/stub"
echo bad >"$src.cksum"
if sh bin/run.sh 2>"$tmp/rejected"; then exit 1; fi
grep -q 校验失败 "$tmp/rejected"
test -z "$(ls -A "$tmp/data")"
out=dist/smart-qos-arm64.rpkg
bash pack.sh
cp "$out" "$tmp/first"
tar -xOf "$out" bin/smart-qos.xz | xz -dc > "$tmp/elf"
file "$tmp/elf" | grep -E 'ARM aarch64.*statically linked'
tar -xOf "$out" bin/smart-qos.xz.cksum | cmp - <(cksum <"$tmp/elf")
bash pack.sh
cmp "$out" "$tmp/first"
echo "离线验证及重复构建通过"
