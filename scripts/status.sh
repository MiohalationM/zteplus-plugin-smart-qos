#!/bin/sh
BIN="${RPKG_RUNTIME_DIR:-}/cache/smart-qos"
[ -n "${RPKG_RUNTIME_DIR:-}" ] && [ -x "$BIN" ] || { echo 服务未运行; exit 0; }
exec "$BIN" --status
