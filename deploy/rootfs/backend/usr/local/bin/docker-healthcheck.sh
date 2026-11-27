#!/bin/sh
set -eu

test -f /var/log/kvmd/current

# KVMD answers 401 when auth is enabled and 200 when it is disabled.
# Readiness does not need a password and must reject e.g. HTTP 500.
status=$(curl -sS --max-time 3 --unix-socket /run/kvmd/kvmd.sock \
    --output /dev/null --write-out '%{http_code}' 'http://localhost/info?legacy=0&fields=auth')
case "$status" in
    200|401) ;;
    *) printf 'kvmd readiness returned HTTP %s\n' "$status" >&2; exit 1 ;;
esac

curl -fsS --max-time 3 --unix-socket /run/kvmd/ustreamer.sock --output /dev/null http://localhost/state
curl -fsS --max-time 3 --unix-socket /run/kvmd/media.sock --output /dev/null http://localhost/
