#!/usr/bin/env bash
# Live H.264 acceptance for the VAAPI container image.
#
# Requires a Linux Docker host with a VAAPI render node. The harness uses a
# fake video device (/dev/null), so uStreamer publishes its placeholder JPEG
# and kvmd-h264 encodes it through the real GPU path. It then checks the VNC
# H.264/Tight/JPEG paths and the browser WebCodecs path with Google Chrome.
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."

VAAPI_DEVICE=${VAAPI_DEVICE:-/dev/dri/renderD128}
KVMD_PASSWORD=${KVMD_PASSWORD:-h264-acceptance}
VNC_PASSWORD=${VNC_PASSWORD:-h264-acceptance}
KVMD_USER=${KVMD_USER:-admin}
BACKEND_IMAGE=${PIKVMGO_H264_BACKEND_IMAGE:-pikvmgo-backend:h264-acceptance}
WEB_IMAGE=${PIKVMGO_H264_WEB_IMAGE:-pikvmgo-web:h264-acceptance}
CLIENT_IMAGE=${PIKVMGO_H264_CLIENT_IMAGE:-pikvmgo-client:h264-acceptance}
SKIP_BUILD=${SKIP_BUILD:-0}

backend=
web=

log() { printf '\n==> %s\n' "$*"; }
die() { printf '\nERROR: %s\n' "$*" >&2; exit 1; }

cleanup() {
	local status=$?
	if (( status != 0 )); then
		if [[ -n $backend ]]; then
			docker logs --tail 80 "$backend" >&2 || true
		fi
		if [[ -n $web ]]; then
			docker logs --tail 40 "$web" >&2 || true
		fi
	fi
	for container in "$web" "$backend"; do
		[[ -z $container ]] || docker stop -t 5 "$container" >/dev/null 2>&1 || true
	done
	exit "$status"
}
trap cleanup EXIT INT TERM

[[ -e $VAAPI_DEVICE ]] || die "VAAPI device not found: $VAAPI_DEVICE (set VAAPI_DEVICE)"
command -v docker >/dev/null || die "docker is required"

if [[ $SKIP_BUILD -eq 0 ]]; then
	log "building backend, web and client images"
	docker build --target vaapi -f deploy/docker/backend.Dockerfile -t "$BACKEND_IMAGE" .
	docker build -f deploy/docker/web.Dockerfile -t "$WEB_IMAGE" .
	docker build --build-arg INSTALL_CHROME=1 -f deploy/e2e/Dockerfile -t "$CLIENT_IMAGE" .
fi

log "starting backend"
backend=$(docker run -d --rm --network none -v /run/kvmd \
	--device /dev/null:/dev/kvmd-video \
	--device /dev/zero:/dev/kvmd-hid \
	--device "$VAAPI_DEVICE:/dev/dri/renderD128" \
	-e VAAPI_DEVICE_PATH=/dev/dri/renderD128 \
	-e KVMD_PASSWORD="$KVMD_PASSWORD" \
	-e VNC_PASSWORD="$VNC_PASSWORD" \
	"$BACKEND_IMAGE")

log "waiting for the H.264 memsink profile"
for _ in $(seq 60); do
	media=$(docker exec "$backend" curl -fsS --max-time 2 \
		--unix-socket /run/kvmd/media.sock http://localhost/ 2>/dev/null || true)
	if grep -qF 'profile_level_id' <<<"$media"; then
		printf '%s\n' "$media"
		break
	fi
	sleep 0.5
done
grep -qF 'profile_level_id' <<<"${media:-}" || die "H.264 profile did not appear; is $VAAPI_DEVICE usable?"

log "VNC H.264/Tight/JPEG live tests"
docker run --rm --network "container:$backend" \
	-e PIKVMGO_VNC_LIVE=1 \
	-e PIKVMGO_LIVE_H264=1 \
	-e PIKVMGO_LIVE_AUTH=vncauth \
	-e PIKVMGO_LIVE_VNCAUTH_PASS="$VNC_PASSWORD" \
	-e PIKVMGO_LIVE_VNC_ADDR=127.0.0.1:5900 \
	--entrypoint /e2e/vnc-live.test "$CLIENT_IMAGE" \
	-test.run '^TestLive(H264|VideoTight|VideoJPEG)$' -test.v -test.timeout 60s

log "starting web"
web=$(docker run -d --rm --network none --volumes-from "$backend:ro" "$WEB_IMAGE")
web_ready=0
for _ in $(seq 20); do
	if docker exec "$web" wget -q -O /dev/null http://127.0.0.1/login/ 2>/dev/null; then
		web_ready=1
		break
	fi
	sleep 0.5
done
(( web_ready == 1 )) || die "web did not start"

log "browser Direct H.264 (Google Chrome)"
docker run --rm --network "container:$web" \
	-e KVMD_USER="$KVMD_USER" \
	-e KVMD_PASSWORD="$KVMD_PASSWORD" \
	-e PIKVMGO_H264_BASE=http://localhost \
	--entrypoint node "$CLIENT_IMAGE" /e2e/browser-h264.mjs

log "browser MJPEG fallback (Chromium without H.264)"
docker run --rm --network "container:$web" \
	-e KVMD_USER="$KVMD_USER" \
	-e KVMD_PASSWORD="$KVMD_PASSWORD" \
	-e PIKVMGO_H264_BASE=http://localhost \
	--entrypoint node "$CLIENT_IMAGE" /e2e/browser-h264-fallback.mjs

log "H.264 acceptance passed"
