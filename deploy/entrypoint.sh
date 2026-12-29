#!/bin/sh
set -eu

BIN=/usr/local/bin/mingyu-server
CONFIG="${MINGYU_CONFIG:-/config/config.toml}"

if ! command -v ffmpeg >/dev/null 2>&1 || ! command -v curl >/dev/null 2>&1 || ! command -v su-exec >/dev/null 2>&1 || [ ! -f /usr/share/fonts/noto/NotoSansCJK-Regular.ttc ]; then
  apk add --no-cache ca-certificates curl ffmpeg font-noto-cjk su-exec >/dev/null
fi

if [ -f "$CONFIG" ]; then
  set -- -config "$CONFIG" "$@"
fi

if [ "$(id -u)" = "0" ]; then
  mkdir -p /data
  chown 10001:10001 /data 2>/dev/null || true
  exec su-exec 10001:10001 "$BIN" "$@"
fi
exec "$BIN" "$@"
