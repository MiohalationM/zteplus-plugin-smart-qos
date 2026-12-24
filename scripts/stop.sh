#!/bin/sh
BIN="${RPKG_RUNTIME_DIR:-}/cache/smart-qos"
[ -n "${RPKG_RUNTIME_DIR:-}" ] && [ -x "$BIN" ] || exit 0
export QOS_STOP=1
exec "$BIN" --flush
