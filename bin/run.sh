#!/bin/sh
set -eu
umask 077
dir=${RPKG_RUNTIME_DIR:?}/cache
mkdir -p "$dir"
dst=$dir/smart-qos
src=${RPKG_PKG_DIR:?}/bin/smart-qos.xz
tmp=$dst.$$
trap 'rm -f "$tmp"' EXIT
unpack() {
 xzcat "$src" >"$tmp" 2>/dev/null ||
 xz -dc "$src" >"$tmp" 2>/dev/null ||
 unxz -c "$src" >"$tmp" 2>/dev/null ||
 busybox xzcat "$src" >"$tmp" 2>/dev/null ||
 /lxc/lxclower/bin/busybox xzcat "$src" >"$tmp" 2>/dev/null ||
 /bin/busybox xzcat "$src" >"$tmp"
}
expected=$(cat "$src.cksum")
check() { [ "$(cksum <"$1")" = "$expected" ]; }
if ! command -v cksum >/dev/null; then
 unpack
elif [ ! -x "$dst" ] || ! check "$dst"; then
 unpack
 check "$tmp" || { echo "校验失败" >&2; exit 1; }
fi
if [ -f "$tmp" ]; then
 test -s "$tmp"
 chmod 700 "$tmp"
 mv -f "$tmp" "$dst"
fi
export GOMEMLIMIT=20MiB GOMAXPROCS=1
exec "$dst"
