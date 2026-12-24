#!/bin/sh
set -eu
if [ -n "${RPKG_DEP_BIN:-}" ] && [ -x "$RPKG_DEP_BIN" ] && "$RPKG_DEP_BIN" --has smart-qos >/dev/null 2>&1; then
  exec "$RPKG_DEP_BIN" smart-qos --status
fi
if [ -n "${RPKG_BUILTIN_BOX:-}" ] && [ -x "$RPKG_BUILTIN_BOX" ] && "$RPKG_BUILTIN_BOX" --applet --has smart-qos >/dev/null 2>&1; then
  exec "$RPKG_BUILTIN_BOX" --applet smart-qos --status
fi
if [ -n "${RPKG_SHARED_BOX:-}" ] && [ -x "$RPKG_SHARED_BOX" ] && "$RPKG_SHARED_BOX" --has smart-qos >/dev/null 2>&1; then
  exec "$RPKG_SHARED_BOX" smart-qos --status
fi
BIN="${RPKG_RUNTIME_DIR:-}/cache/smart-qos"
[ -n "${RPKG_RUNTIME_DIR:-}" ] && [ -x "$BIN" ] || { echo 服务未运行; exit 0; }
exec "$BIN" --status
