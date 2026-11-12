#!/usr/bin/env bash
# Live VNC acceptance harness for the Go kvmd-vnc daemon.
#
# It starts an isolated stack (its own sockets and VNC port), so it never
# touches /etc/kvmd or the system kvmd service:
#
#   ffmpeg testsrc2 -> v4l2loopback -> ustreamer -> Go kvmd -> Go kvmd-vnc
#                                              \-> PTY-прокси -> CH9329
#
# TigerVNC runs on a private Xvfb display and produces screenshots.
set -euo pipefail

REPO_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
GO_BIN=${GO_BIN:-go}
KVMD_BIN=${KVMD_BIN:-$REPO_DIR/bin/kvmd}
USTREAMER_BIN=${USTREAMER_BIN:-ustreamer}
VIDEO_DEVICE=${VIDEO_DEVICE:-/dev/video10}
HID_DEVICE=${HID_DEVICE:-/dev/ttyUSB0}
# fake: PTY responder (default, works without a target); real: /dev/ttyUSB0.
HID_MODE=${HID_MODE:-fake}
VNC_HOST=${VNC_HOST:-127.0.0.1}
VNC_PORT=${VNC_PORT:-15900}
VNC_ADDR=${VNC_ADDR:-$VNC_HOST:$VNC_PORT}
TIGER_ADDR=${TIGER_ADDR:-$VNC_HOST::$VNC_PORT}
AUTH_USER=${AUTH_USER:-admin}
AUTH_PASS=${AUTH_PASS:-secret}
VNC_PASS=${VNC_PASS:-secret}
PHASES=${VNC_PHASES:-base,auth,input,fallback,http,h264}
KEEP_RUN_DIR=${KEEP_RUN_DIR:-0}
TIGERVNC=${TIGERVNC:-1}

STAMP=$(date +%Y%m%d-%H%M%S)
RUN_DIR=${RUN_DIR:-/tmp/pikvmgo-vnc-accept-$STAMP}
ARTIFACTS_DIR=${ARTIFACTS_DIR:-$REPO_DIR/artifacts/vnc-acceptance/$STAMP}
mkdir -p "$RUN_DIR" "$ARTIFACTS_DIR"

KVMD_SOCK=$RUN_DIR/kvmd.sock
USTREAMER_SOCK=$RUN_DIR/ustreamer.sock
HID_PTY=$RUN_DIR/ttyCH9329
CERT=$RUN_DIR/server.crt
KEY=$RUN_DIR/server.key
VNC_PASS_FILE=$RUN_DIR/vncpasswd
HTPASSWD_FILE=$RUN_DIR/htpasswd
TIGER_PASS_FILE=$RUN_DIR/tigerpasswd

KVMD_PID=
VNC_PID=
FFMPEG_PID=
USTREAMER_PID=
SOCAT_PID=
XVFB_PID=
VNCVIEWER_PID=
H264_PID=

log() { printf '\n==> %s\n' "$*"; }
die() { printf '\nERROR: %s\n' "$*" >&2; exit 1; }

cleanup() {
	stop_pid VNCVIEWER_PID
	stop_pid VNC_PID
	stop_pid KVMD_PID
	stop_pid SOCAT_PID
	stop_pid USTREAMER_PID
	stop_pid H264_PID
	stop_pid FFMPEG_PID
	if [[ -n ${XVFB_PID:-} ]]; then
		stop_pid XVFB_PID
	fi
	if [[ $KEEP_RUN_DIR -eq 0 ]]; then
		rm -rf "$RUN_DIR"
	fi
}
trap cleanup EXIT INT TERM

stop_pid() {
	local name=$1
	local pid
	eval "pid=\${$name:-}"
	if [[ -n ${pid:-} ]] && kill -0 "$pid" 2>/dev/null; then
		kill "$pid" 2>/dev/null || true
		for _ in $(seq 1 30); do
			kill -0 "$pid" 2>/dev/null || break
			sleep 0.1
		done
		kill -9 "$pid" 2>/dev/null || true
	fi
	eval "$name="
}

wait_socket() {
	local path=$1
	local timeout=${2:-10}
	for _ in $(seq 1 $((timeout * 10))); do
		if [[ -S $path ]]; then
			return 0
		fi
		sleep 0.1
	done
	die "socket did not appear: $path"
}

wait_tcp() {
	local host=$1
	local port=$2
	local timeout=${3:-10}
	for _ in $(seq 1 $((timeout * 10))); do
		if (exec 3<>"/dev/tcp/$host/$port") 2>/dev/null; then
			exec 3>&- 3<&-
			return 0
		fi
		sleep 0.1
	done
	die "TCP port did not open: $host:$port"
}

require_tools() {
	command -v "$GO_BIN" >/dev/null || die "go not found (set GO_BIN)"
	command -v "$USTREAMER_BIN" >/dev/null || die "ustreamer not found"
	command -v ffmpeg >/dev/null || die "ffmpeg not found"
	command -v v4l2-ctl >/dev/null || die "v4l2-ctl not found"
	[[ -x $KVMD_BIN ]] || die "kvmd binary not found: $KVMD_BIN (run make build)"
	if [[ $TIGERVNC -eq 1 ]]; then
		command -v vncviewer >/dev/null || die "vncviewer not found"
		command -v Xvfb >/dev/null || die "Xvfb not found"
		command -v xdotool >/dev/null || die "xdotool not found"
		command -v import >/dev/null || die "ImageMagick import not found"
		command -v convert >/dev/null || die "ImageMagick convert not found"
		command -v compare >/dev/null || die "ImageMagick compare not found"
	fi
}

build_binaries() {
	log "building kvmd"
	(
		cd "$REPO_DIR"
		GO_BIN="$GO_BIN" make build
	)
}

write_passwords() {
	printf '%s\n' "$VNC_PASS" >"$VNC_PASS_FILE"
	chmod 600 "$VNC_PASS_FILE"
	local sha
	sha=$(printf '%s' "$AUTH_PASS" | openssl dgst -sha1 -binary | base64)
	printf '%s:{SHA}%s\n' "$AUTH_USER" "$sha" >"$HTPASSWD_FILE"
	chmod 600 "$HTPASSWD_FILE"
	if [[ $TIGERVNC -eq 1 ]]; then
		local vncpasswd_bin
		vncpasswd_bin=$(command -v tigervncpasswd || command -v vncpasswd || true)
		if [[ -z $vncpasswd_bin ]]; then
			log "tigervncpasswd is missing; downloading tigervnc-tools locally"
			(
				cd "$RUN_DIR"
				apt-get download tigervnc-tools >/dev/null 2>&1
				rm -rf tigervnc-tools
				dpkg-deb -x tigervnc-tools_*.deb tigervnc-tools
			)
			vncpasswd_bin=$RUN_DIR/tigervnc-tools/usr/bin/tigervncpasswd
		fi
		[[ -x $vncpasswd_bin ]] || die "tigervncpasswd is not available"
		printf '%s\n' "$VNC_PASS" | "$vncpasswd_bin" -f >"$TIGER_PASS_FILE"
		chmod 600 "$TIGER_PASS_FILE"
	fi
}

write_certificate() {
	openssl req -x509 -newkey rsa:2048 -nodes \
		-keyout "$KEY" -out "$CERT" -days 2 \
		-subj '/CN=127.0.0.1' \
		-addext 'subjectAltName=IP:127.0.0.1,DNS:localhost' >/dev/null 2>&1
	chmod 600 "$KEY"
}

kvmd_config() {
	local path=$1
	local enabled=$2
	local hid_device=$3
	cat >"$path" <<YAML
kvmd:
  auth:
    enabled: $enabled
    internal:
      type: htpasswd
      file: $HTPASSWD_FILE
    usc:
      users: ["${USER:-server}"]
      groups: []
      kvmd_users: ["root"]
      kvmd_groups: ["kvmd-selfauth"]
    totp:
      secret:
        file: ""
  hid:
    type: ch9329
    device: $hid_device
    speed: 9600
  atx:
    type: disabled
  msd:
    type: disabled
  log_reader:
    enabled: false
  streamer:
    unix: $USTREAMER_SOCK
    forever: false
    cmd: ["/bin/sleep", "3600"]
  server:
    unix: $KVMD_SOCK
vnc:
  keymap: /usr/share/kvmd/keymaps/en-us
  server:
    host: $VNC_HOST
    port: $VNC_PORT
    tls:
      ciphers: "ALL:@SECLEVEL=0"
      timeout: 5.0
      x509:
        cert: $CERT
        key: $KEY
  auth:
    vncauth:
      enabled: $( [[ $enabled == true ]] && echo true || echo false )
      file: $VNC_PASS_FILE
    vencrypt:
      enabled: true
  memsink:
    jpeg:
      sink: "kvmd::ustreamer::jpeg"
YAML
}

vnc_config() {
	local path=$1
	local enabled=$2
	local sinks=$3
	kvmd_config "$path" "$enabled" "$HID_PTY"
	case "$sinks" in
	none)
		python3 - "$path" <<'PY'
import sys
path = sys.argv[1]
text = open(path).read()
text = text.replace('  memsink:\n    jpeg:\n      sink: "kvmd::ustreamer::jpeg"\n', '')
open(path, 'w').write(text)
PY
		;;
	h264)
		python3 - "$path" <<'PY'
import sys
path = sys.argv[1]
text = open(path).read()
text = text.replace('  memsink:\n    jpeg:\n      sink: "kvmd::ustreamer::jpeg"\n',
                    '  memsink:\n    h264:\n      sink: "kvmd::ustreamer::h264"\n')
open(path, 'w').write(text)
PY
		;;
	h264jpeg)
		python3 - "$path" <<'PY'
import sys
path = sys.argv[1]
text = open(path).read()
text = text.replace('  memsink:\n    jpeg:\n      sink: "kvmd::ustreamer::jpeg"\n',
                    '  memsink:\n    h264:\n      sink: "kvmd::ustreamer::h264"\n    jpeg:\n      sink: "kvmd::ustreamer::jpeg"\n')
open(path, 'w').write(text)
PY
		;;
	jpeg) ;;
	*) die "unknown sink profile: $sinks" ;;
	esac
}

start_ffmpeg() {
	log "starting synthetic video on $VIDEO_DEVICE"
	pkill -f "ffmpeg.*$VIDEO_DEVICE" 2>/dev/null || true
	ffmpeg -hide_banner -loglevel warning -re \
		-f lavfi -i testsrc2=size=1280x720:rate=30 \
		-pix_fmt yuyv422 -f v4l2 "$VIDEO_DEVICE" \
		>"$RUN_DIR/ffmpeg.log" 2>&1 &
	FFMPEG_PID=$!
	for _ in $(seq 1 30); do
		local fmt
		fmt=$(v4l2-ctl -d "$VIDEO_DEVICE" --get-fmt-video 2>/dev/null | grep -o "1280/720" || true)
		if [[ -n $fmt ]]; then
			return 0
		fi
		sleep 0.2
	done
	die "synthetic video did not start; see $RUN_DIR/ffmpeg.log"
}

start_ustreamer() {
	local with_h264=$1
	local args=(
		--device="$VIDEO_DEVICE" --format=YUYV --resolution=1280x720
		--desired-fps=30 --persistent --drop-same-frames=30 --last-as-blank=0
		--unix="$USTREAMER_SOCK" --unix-rm --unix-mode=0660
		--jpeg-sink=kvmd::ustreamer::jpeg --jpeg-sink-mode=0660
		--jpeg-sink-client-ttl=2
		--no-log-colors
	)
	if [[ $with_h264 -eq 1 ]]; then
		args+=(
			--h264-sink=kvmd::ustreamer::h264 --h264-sink-mode=0660
			--h264-bitrate=5000 --h264-gop=30
		)
	fi
	log "starting ustreamer (h264=$with_h264)"
	"$USTREAMER_BIN" "${args[@]}" >"$RUN_DIR/ustreamer.log" 2>&1 &
	USTREAMER_PID=$!
	wait_socket "$USTREAMER_SOCK" 10
}

start_fake_ch9329() {
	log "starting fake CH9329 PTY (log: $RUN_DIR/hid-down.bin)"
	rm -f "$HID_PTY" "$RUN_DIR/hid-down.bin"
	python3 "$REPO_DIR/scripts/fake_ch9329.py" \
		--link "$HID_PTY" --log "$RUN_DIR/hid-down.bin" \
		>"$RUN_DIR/fake-ch9329.log" 2>&1 &
	SOCAT_PID=$!
	for _ in $(seq 1 30); do
		if [[ -e $HID_PTY ]]; then
			sleep 0.2
			return 0
		fi
		sleep 0.1
	done
	die "fake CH9329 did not create $HID_PTY; see $RUN_DIR/fake-ch9329.log"
}

start_real_ch9329() {
	log "proxying real CH9329 ($HID_DEVICE) via PTY (log: $RUN_DIR/hid-down.bin)"
	rm -f "$HID_PTY" "$RUN_DIR/hid-down.bin" "$RUN_DIR/hid-up.bin"
	python3 "$REPO_DIR/scripts/ch9329_proxy.py" \
		--device "$HID_DEVICE" --link "$HID_PTY" \
		--down "$RUN_DIR/hid-down.bin" --up "$RUN_DIR/hid-up.bin" \
		>"$RUN_DIR/ch9329-proxy.log" 2>&1 &
	SOCAT_PID=$!
	for _ in $(seq 1 30); do
		if [[ -e $HID_PTY ]]; then
			sleep 0.2
			return 0
		fi
		sleep 0.1
	done
	die "CH9329 proxy did not create $HID_PTY; see $RUN_DIR/ch9329-proxy.log"
}

start_kvmd() {
	local config=$1
	local name=$2
	log "starting kvmd ($name)"
	rm -f "$KVMD_SOCK"
	"$KVMD_BIN" --main-config "$config" \
		--legacy-auth-config /nonexistent --override-dir /nonexistent \
		--override-config /nonexistent --run \
		>"$RUN_DIR/kvmd-$name.log" 2>&1 &
	KVMD_PID=$!
	wait_socket "$KVMD_SOCK" 10
}

stop_kvmd() {
	stop_pid KVMD_PID
	rm -f "$KVMD_SOCK"
}

start_vnc() {
	local config=$1
	local name=$2
	log "starting kvmd-vnc ($name)"
	"$KVMD_BIN" vnc --main-config "$config" \
		--legacy-auth-config /nonexistent --override-dir /nonexistent \
		--override-config /nonexistent --run \
		>"$RUN_DIR/vnc-$name.log" 2>&1 &
	VNC_PID=$!
	wait_tcp "$VNC_HOST" "$VNC_PORT" 10
}

stop_vnc() {
	stop_pid VNC_PID
}

stop_streaming() {
	stop_pid USTREAMER_PID
	stop_pid H264_PID
	stop_pid FFMPEG_PID
}

start_h264_writer() {
	local stream=$1
	log "starting synthetic H264 memsink writer"
	(
		cd "$REPO_DIR"
		"$GO_BIN" build -o "$RUN_DIR/h264sink" ./internal/apps/vnc/testdata/h264sink
	)
	rm -f /dev/shm/kvmd::ustreamer::h264
	"$RUN_DIR/h264sink" \
		--file "$stream" --width 1280 --height 720 --fps 30 --abi 8 \
		>"$RUN_DIR/h264sink.log" 2>&1 &
	H264_PID=$!
	for _ in $(seq 1 50); do
		if [[ -e /dev/shm/kvmd::ustreamer::h264 ]]; then
			sleep 0.5
			return 0
		fi
		sleep 0.1
	done
	die "H264 sink did not appear; see $RUN_DIR/h264sink.log"
}

run_live() {
	local auth=$1
	shift
	local tests=$1
	shift
	log "go test -tags live ($auth): $tests"
	(
		cd "$REPO_DIR"
		PIKVMGO_VNC_LIVE=1 \
		PIKVMGO_LIVE_VNC_ADDR="$VNC_ADDR" \
		PIKVMGO_LIVE_AUTH="$auth" \
		PIKVMGO_LIVE_USER="$AUTH_USER" \
		PIKVMGO_LIVE_PASS="$AUTH_PASS" \
		PIKVMGO_LIVE_VNCAUTH_PASS="$VNC_PASS" \
		PIKVMGO_LIVE_H264="${PIKVMGO_LIVE_H264:-}" \
		PIKVMGO_LIVE_EXPECT_LEDS="${PIKVMGO_LIVE_EXPECT_LEDS:-}" \
		PIKVMGO_LIVE_USTREAMER_SOCK="$USTREAMER_SOCK" \
		PIKVMGO_LIVE_KVMD_SOCK="$KVMD_SOCK" \
		GO_BIN="$GO_BIN" \
		"$GO_BIN" test -tags live -count=1 -run "$tests" ./internal/apps/vnc "$@"
	)
}

ensure_xvfb() {
	if [[ -n ${XVFB_PID:-} ]] && kill -0 "$XVFB_PID" 2>/dev/null; then
		return
	fi
	if DISPLAY=:97 xdotool getdisplaygeometry >/dev/null 2>&1; then
		return
	fi
	log "starting Xvfb :97"
	Xvfb :97 -screen 0 1600x1200x24 -nolisten tcp >"$RUN_DIR/xvfb.log" 2>&1 &
	XVFB_PID=$!
	for _ in $(seq 1 50); do
		if DISPLAY=:97 xdotool getdisplaygeometry >/dev/null 2>&1; then
			return
		fi
		sleep 0.1
	done
	die "Xvfb did not start"
}

tiger_smoke() {
	local name=$1
	local screenshot=$2
	shift 2
	if [[ $TIGERVNC -ne 1 ]]; then
		return
	fi
	ensure_xvfb
	stop_pid VNCVIEWER_PID
	log "TigerVNC smoke: $name"
	rm -f "$RUN_DIR"/tiger-*.png
	DISPLAY=:97 VNC_USERNAME="$AUTH_USER" VNC_PASSWORD="$AUTH_PASS" \
		vncviewer -Shared "$@" "$TIGER_ADDR" >"$RUN_DIR/vncviewer-$name.log" 2>&1 &
	VNCVIEWER_PID=$!
	local wid=
	for _ in $(seq 1 100); do
		wid=$(DISPLAY=:97 xdotool search --name 'PiKVM' 2>/dev/null | head -1 || true)
		if [[ -n $wid ]]; then
			break
		fi
		if ! kill -0 "$VNCVIEWER_PID" 2>/dev/null; then
			die "TigerVNC exited early; see $RUN_DIR/vncviewer-$name.log"
		fi
		sleep 0.1
	done
	[[ -n $wid ]] || die "TigerVNC window did not appear; see $RUN_DIR/vncviewer-$name.log"
	local title mean diff ok=0
	title=$(DISPLAY=:97 xdotool getwindowname "$wid" 2>/dev/null || true)
	for _ in $(seq 1 20); do
		sleep 0.5
		DISPLAY=:97 import -window "$wid" "$RUN_DIR/tiger-a.png"
		sleep 0.5
		DISPLAY=:97 import -window "$wid" "$RUN_DIR/tiger-b.png"
		mean=$(convert "$RUN_DIR/tiger-a.png" -format '%[fx:mean]' info: 2>/dev/null || echo 0)
		diff=$(compare -metric AE "$RUN_DIR/tiger-a.png" "$RUN_DIR/tiger-b.png" null: 2>&1 || true)
		if python3 - "$mean" "$diff" <<'PY'
import sys
mean = float(sys.argv[1])
try:
    diff = float(sys.argv[2])
except ValueError:
    diff = 0.0
raise SystemExit(0 if mean >= 0.03 and diff >= 100 else 1)
PY
		then
			ok=1
			break
		fi
	done
	cp "$RUN_DIR/tiger-a.png" "$ARTIFACTS_DIR/$screenshot"
	printf 'TigerVNC %s: title=%q mean=%s changed_pixels=%s\n' "$name" "$title" "$mean" "$diff" | tee -a "$ARTIFACTS_DIR/SUMMARY.txt"
	if [[ $ok -ne 1 ]]; then
		if ! python3 - "$mean" <<'PY'
import sys
raise SystemExit(0 if float(sys.argv[1]) >= 0.03 else 1)
PY
		then
			die "TigerVNC screenshot is still black"
		fi
		die "TigerVNC screenshots did not change; stream may be static/dead"
	fi
	stop_pid VNCVIEWER_PID
}

check_ch9329() {
	log "checking CH9329 frames"
	python3 "$REPO_DIR/scripts/check_ch9329.py" "$RUN_DIR/hid-down.bin" | tee -a "$ARTIFACTS_DIR/SUMMARY.txt"
}

phase_base() {
	log "phase: base (JPEG memsink, None auth)"
	start_ffmpeg
	start_ustreamer 0
	kvmd_config "$RUN_DIR/kvmd-none.yaml" false "$RUN_DIR/no-hid"
	vnc_config "$RUN_DIR/vnc-base.yaml" false jpeg
	start_kvmd "$RUN_DIR/kvmd-none.yaml" none
	start_vnc "$RUN_DIR/vnc-base.yaml" base
	local fds_before fds_after
	fds_before=$(ls "/proc/$VNC_PID/fd" | wc -l)
	run_live none 'TestLiveVideoTight|TestLiveVideoJPEG|TestLiveUI|TestLiveNoResize|TestLiveLifecycle|TestLiveRejectWithoutJPEG|TestLiveSetEncodingsTimeout'
	sleep 2
	fds_after=$(ls "/proc/$VNC_PID/fd" | wc -l)
	printf 'VNC fd count: before=%s after=%s\n' "$fds_before" "$fds_after" | tee -a "$ARTIFACTS_DIR/SUMMARY.txt"
	if (( fds_after > fds_before + 8 )); then
		die "possible fd leak in kvmd-vnc: before=$fds_before after=$fds_after"
	fi
	tiger_smoke none tiger-none.png -SecurityTypes None
	stop_vnc
	stop_kvmd
	stop_streaming
}

phase_auth() {
	log "phase: auth (VNCAuth/VeNCrypt/X509)"
	start_ffmpeg
	start_ustreamer 0
	kvmd_config "$RUN_DIR/kvmd-auth.yaml" true "$RUN_DIR/no-hid"
	vnc_config "$RUN_DIR/vnc-auth.yaml" true jpeg
	start_kvmd "$RUN_DIR/kvmd-auth.yaml" auth
	start_vnc "$RUN_DIR/vnc-auth.yaml" auth
	run_live vncauth 'TestLiveAuth|TestLiveVideoTight'
	run_live vencrypt 'TestLiveAuth'
	run_live x509 'TestLiveAuth'
	if [[ $TIGERVNC -eq 1 ]]; then
		tiger_smoke vncauth tiger-vncauth.png -SecurityTypes VncAuth -PasswordFile "$TIGER_PASS_FILE"
		tiger_smoke vencrypt tiger-vencrypt.png -SecurityTypes Plain
		tiger_smoke x509 tiger-x509.png -SecurityTypes X509Plain -X509CA "$CERT"
	fi
	stop_vnc
	stop_kvmd
	stop_streaming
}

phase_input() {
	log "phase: input (CH9329 frames, HID_MODE=$HID_MODE)"
	start_ffmpeg
	start_ustreamer 0
	if [[ $HID_MODE == real ]]; then
		start_real_ch9329
	else
		start_fake_ch9329
	fi
	kvmd_config "$RUN_DIR/kvmd-auth.yaml" true "$HID_PTY"
	vnc_config "$RUN_DIR/vnc-auth.yaml" true jpeg
	start_kvmd "$RUN_DIR/kvmd-auth.yaml" input
	start_vnc "$RUN_DIR/vnc-auth.yaml" input
	export PIKVMGO_LIVE_EXPECT_LEDS=1
	run_live vncauth 'TestLiveLEDs'
	unset PIKVMGO_LIVE_EXPECT_LEDS
	run_live vncauth 'TestLiveInput'
	check_ch9329
	cp "$RUN_DIR/hid-down.bin" "$ARTIFACTS_DIR/hid-down.bin" 2>/dev/null || true
	stop_vnc
	stop_kvmd
	stop_pid SOCAT_PID
	stop_streaming
}

phase_fallback() {
	log "phase: H264 sink offline -> fallback"
	start_ffmpeg
	start_ustreamer 1
	kvmd_config "$RUN_DIR/kvmd-none.yaml" false "$RUN_DIR/no-hid"
	vnc_config "$RUN_DIR/vnc-fallback.yaml" false h264jpeg
	start_kvmd "$RUN_DIR/kvmd-none.yaml" fallback
	start_vnc "$RUN_DIR/vnc-fallback.yaml" fallback
	run_live none 'TestLiveVideoTight'
	if [[ $TIGERVNC -eq 1 ]]; then
		tiger_smoke fallback tiger-fallback.png -SecurityTypes None
	fi
	if ! grep -q 'switching to default' "$RUN_DIR/vnc-fallback.log"; then
		die "H264 fallback was not logged; see $RUN_DIR/vnc-fallback.log"
	fi
	stop_vnc
	stop_kvmd
	stop_streaming
}

phase_h264() {
	log "phase: synthetic H264 memsink"
	start_ffmpeg
	start_ustreamer 0
	local stream=$RUN_DIR/testsrc.h264
	ffmpeg -hide_banner -loglevel error -y \
		-f lavfi -i testsrc2=size=1280x720:rate=30 -t 2 \
		-c:v libx264 -preset ultrafast -tune zerolatency \
		-x264-params keyint=30:min-keyint=30:scenecut=0:aud=1 \
		-f h264 "$stream"
	start_h264_writer "$stream"
	kvmd_config "$RUN_DIR/kvmd-none.yaml" false "$RUN_DIR/no-hid"
	vnc_config "$RUN_DIR/vnc-h264.yaml" false h264
	start_kvmd "$RUN_DIR/kvmd-none.yaml" h264
	start_vnc "$RUN_DIR/vnc-h264.yaml" h264
	export PIKVMGO_LIVE_H264=1
	run_live none 'TestLiveH264'
	unset PIKVMGO_LIVE_H264
	if [[ $TIGERVNC -eq 1 ]]; then
		tiger_smoke h264 tiger-h264.png -SecurityTypes None
	fi
	if ! grep -q 'memsink(kvmd::ustreamer::h264' "$RUN_DIR/vnc-h264.log"; then
		die "TigerVNC/Go client did not select the H264 memsink"
	fi
	cp "$RUN_DIR/h264sink.log" "$ARTIFACTS_DIR/h264sink.log" 2>/dev/null || true
	stop_vnc
	stop_kvmd
	stop_streaming
}

phase_http() {
	log "phase: HTTP /stream fallback (no memsink)"
	start_ffmpeg
	start_ustreamer 0
	kvmd_config "$RUN_DIR/kvmd-none.yaml" false "$RUN_DIR/no-hid"
	vnc_config "$RUN_DIR/vnc-http.yaml" false none
	start_kvmd "$RUN_DIR/kvmd-none.yaml" http
	start_vnc "$RUN_DIR/vnc-http.yaml" http
	run_live none 'TestLiveVideoTight'
	if [[ $TIGERVNC -eq 1 ]]; then
		tiger_smoke http tiger-http.png -SecurityTypes None
	fi
	stop_vnc
	stop_kvmd
	stop_streaming
}

main() {
	require_tools
	build_binaries
	write_passwords
	write_certificate
	log "run dir: $RUN_DIR"
	log "artifacts: $ARTIFACTS_DIR"
	local phase
	IFS=',' read -r -a phases <<<"$PHASES"
	for phase in "${phases[@]}"; do
		case "$phase" in
		base) phase_base ;;
		auth) phase_auth ;;
		input) phase_input ;;
		fallback) phase_fallback ;;
		http) phase_http ;;
		h264) phase_h264 ;;
		*) die "unknown phase: $phase" ;;
		esac
	done
	log "acceptance finished; artifacts: $ARTIFACTS_DIR"
}

main "$@"
