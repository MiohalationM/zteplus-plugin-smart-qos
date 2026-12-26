#!/bin/sh
set -eu
export QOS_STOP=1
if [ -n "${RPKG_DEP_BIN:-}" ] && [ -x "$RPKG_DEP_BIN" ] && [ "$("$RPKG_DEP_BIN" smart-qos --limits-api 2>/dev/null)" = 1 ]; then
  exec "$RPKG_DEP_BIN" smart-qos --flush
fi
if [ -n "${RPKG_BUILTIN_BOX:-}" ] && [ -x "$RPKG_BUILTIN_BOX" ] && [ "$("$RPKG_BUILTIN_BOX" --applet smart-qos --limits-api 2>/dev/null)" = 1 ]; then
  exec "$RPKG_BUILTIN_BOX" --applet smart-qos --flush
fi
if [ -n "${RPKG_SHARED_BOX:-}" ] && [ -x "$RPKG_SHARED_BOX" ] && [ "$("$RPKG_SHARED_BOX" smart-qos --limits-api 2>/dev/null)" = 1 ]; then
  exec "$RPKG_SHARED_BOX" smart-qos --flush
fi
BIN="${RPKG_RUNTIME_DIR:-}/cache/smart-qos"
[ -n "${RPKG_RUNTIME_DIR:-}" ] && [ -x "$BIN" ] || exit 0
exec "$BIN" --flush
