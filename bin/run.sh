#!/bin/sh
set -eu
umask 077
export GOMEMLIMIT="${GOMEMLIMIT:-20MiB}" GOMAXPROCS="${GOMAXPROCS:-1}"
PORT="${RPKG_ADMIN_PORT:-9120}"
LISTEN="127.0.0.1:${PORT}"

# Require the limits API, not just the presence of an older smart-qos applet.
# 1. Prefer RPKG v1.1 requires_pkg: zteplus-box runtime binary.
if [ -n "${RPKG_DEP_BIN:-}" ] && [ -x "$RPKG_DEP_BIN" ] && [ "$("$RPKG_DEP_BIN" smart-qos --limits-api 2>/dev/null)" = 1 ]; then
  exec "$RPKG_DEP_BIN" smart-qos --listen "$LISTEN" "$@"
fi
# 2. Prefer compact host binary with built-in pure-stdlib applets.
if [ -n "${RPKG_BUILTIN_BOX:-}" ] && [ -x "$RPKG_BUILTIN_BOX" ] && [ "$("$RPKG_BUILTIN_BOX" --applet smart-qos --limits-api 2>/dev/null)" = 1 ]; then
  exec "$RPKG_BUILTIN_BOX" --applet smart-qos --listen "$LISTEN" "$@"
fi
# 3. Prefer host-provided shared multi-call binary.
if [ -n "${RPKG_SHARED_BOX:-}" ] && [ -x "$RPKG_SHARED_BOX" ] && [ "$("$RPKG_SHARED_BOX" smart-qos --limits-api 2>/dev/null)" = 1 ]; then
  exec "$RPKG_SHARED_BOX" smart-qos --listen "$LISTEN" "$@"
fi
# 4. Fallback to standalone bin/smart-qos.xz decompression.
dir=${RPKG_RUNTIME_DIR:?}/cache
mkdir -p "$dir"
dst=$dir/smart-qos
src=${RPKG_PKG_DIR:?}/bin/smart-qos.xz
if [ ! -f "$src.cksum" ] || { [ ! -f "$src" ] && [ ! -x "$dst" ]; }; then
  echo "smart-qos: 请更新支持设备上限的共享运行时，或使用独立版插件" >&2
  exit 1
fi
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
stamp_file=$dir/smart-qos.stamp
calc_stamp() {
  for sum in sha256sum md5sum; do
    if line=$("$sum" <"$1" 2>/dev/null) && [ -n "$line" ]; then
      printf '%s\n' "${line%% *}"
      return 0
    fi
  done
  return 1
}
expected=$(cat "$src.cksum")
check() { [ "$(cksum <"$1")" = "$expected" ]; }
pkg_stamp=
if ! command -v cksum >/dev/null 2>&1; then
  pkg_stamp=$(calc_stamp "$src" || true)
  if [ ! -x "$dst" ] || [ ! -s "$dst" ] || [ -z "$pkg_stamp" ] || [ ! -f "$stamp_file" ] || [ "$(cat "$stamp_file" 2>/dev/null || true)" != "$pkg_stamp" ]; then
    unpack
  fi
elif [ ! -x "$dst" ] || ! check "$dst"; then
  unpack
  check "$tmp" || { echo "校验失败" >&2; exit 1; }
fi
if [ -f "$tmp" ]; then
  test -s "$tmp"
  chmod 700 "$tmp"
  mv -f "$tmp" "$dst"
  if ! command -v cksum >/dev/null 2>&1; then
    if [ -n "$pkg_stamp" ]; then
      printf '%s\n' "$pkg_stamp" >"$stamp_file"
    else
      rm -f "$stamp_file"
    fi
  fi
fi
exec "$dst" --listen "$LISTEN" "$@"
