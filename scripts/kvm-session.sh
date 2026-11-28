#!/usr/bin/env bash
# Run the PiKVM Compose stack for the lifetime of an SSH session.
#
# The script blocks while the stack is running. Ctrl+C, SIGTERM or an SSH
# disconnect (SIGHUP) stops the containers and network, but keeps the named
# pikvm-config and pikvm-run volumes.
set -euo pipefail

SCRIPT_NAME=${0##*/}
DEPLOY_DIR=${PIKVM_DEPLOY_DIR:-/docker/pikmgo/deploy}
PROJECT=${PIKVM_COMPOSE_PROJECT:-pikmgo}
WAIT_TIMEOUT=${PIKVM_WAIT_TIMEOUT:-180}
LOCK_FILE=${PIKVM_LOCK_FILE:-/tmp/pikvm-session.lock}
KEEP_ENV=0
LOGS_PID=

usage() {
	cat <<EOF
Usage: $SCRIPT_NAME [--keep-env] [--deploy-dir DIR]

Starts the PiKVM Compose stack with the VAAPI H.264 overlay and blocks until
INT/TERM/HUP. On exit it runs "docker compose down --remove-orphans", keeping
the named pikvm-config and pikvm-run volumes.

By default KVMD_PASSWORD and VNC_PASSWORD are generated for this session and
printed once. Use --keep-env to use the values from deploy/.env instead.

  --keep-env        use KVMD_PASSWORD/VNC_PASSWORD from deploy/.env
  --deploy-dir DIR  deploy directory (default: $DEPLOY_DIR)

Environment:
  PIKVM_DEPLOY_DIR, PIKVM_COMPOSE_PROJECT, PIKVM_WAIT_TIMEOUT,
  PIKVM_LOCK_FILE, PIKVM_VAAPI_DEVICE
EOF
}

die() { printf 'ERROR: %s\n' "$*" >&2; exit 1; }
log() { printf '\n==> %s\n' "$*"; }

gen_hex() {
	local bytes=$1
	if command -v openssl >/dev/null 2>&1; then
		openssl rand -hex "$bytes"
	else
		od -An -N "$bytes" -tx1 /dev/urandom | tr -d ' \n'
	fi
}

env_get() {
	sed -n "s/^$1=//p" "$ENV_FILE" | tail -n 1
}

while (($#)); do
	case $1 in
		--keep-env) KEEP_ENV=1 ;;
		--deploy-dir)
			(($# >= 2)) || die "--deploy-dir requires a value"
			DEPLOY_DIR=$2
			shift
			;;
		-h|--help) usage; exit 0 ;;
		*) die "unknown option: $1" ;;
	esac
	shift
done

command -v docker >/dev/null 2>&1 || die "docker is required"
command -v flock >/dev/null 2>&1 || die "flock is required (util-linux)"
[[ -d $DEPLOY_DIR ]] || die "deploy directory not found: $DEPLOY_DIR"
cd "$DEPLOY_DIR"

ENV_FILE=$DEPLOY_DIR/.env
[[ -f $ENV_FILE ]] || die "missing $ENV_FILE"
[[ -f compose.yaml ]] || die "missing $DEPLOY_DIR/compose.yaml"
[[ -f compose.vaapi.yaml ]] || die "missing $DEPLOY_DIR/compose.vaapi.yaml"
[[ -f compose.session.yaml ]] || die "missing $DEPLOY_DIR/compose.session.yaml"

VAAPI_DEVICE=${PIKVM_VAAPI_DEVICE:-$(env_get VAAPI_DEVICE)}
VAAPI_DEVICE=${VAAPI_DEVICE:-/dev/dri/renderD128}
[[ -e $VAAPI_DEVICE ]] || die "VAAPI device not found: $VAAPI_DEVICE"

COMPOSE_FILES=(-f compose.yaml -f compose.vaapi.yaml -f compose.session.yaml)
compose() {
	docker compose -p "$PROJECT" --env-file "$ENV_FILE" "${COMPOSE_FILES[@]}" "$@"
}

compose config --quiet || die "docker compose config failed"

backend_image=$(env_get PIKVM_VAAPI_IMAGE)
backend_image=${backend_image:-pikvmgo-backend:vaapi}
web_image=$(env_get PIKVM_WEB_IMAGE)
web_image=${web_image:-pikvmgo-web:local}
docker image inspect "$backend_image" >/dev/null 2>&1 || \
	die "image not found: $backend_image (build/deploy it first)"
docker image inspect "$web_image" >/dev/null 2>&1 || \
	die "image not found: $web_image (build/deploy it first)"

KVMD_USER=${KVMD_USER:-$(env_get KVMD_USER)}
KVMD_USER=${KVMD_USER:-admin}
HTTP_PORT=$(env_get HTTP_PORT)
HTTP_PORT=${HTTP_PORT:-80}
VNC_PORT=$(env_get VNC_PORT)
VNC_PORT=${VNC_PORT:-5900}

if [[ $KEEP_ENV -eq 1 ]]; then
	KVMD_PASSWORD=$(env_get KVMD_PASSWORD)
	VNC_PASSWORD=$(env_get VNC_PASSWORD)
	[[ -n $KVMD_PASSWORD && -n $VNC_PASSWORD ]] || \
		die "KVMD_PASSWORD/VNC_PASSWORD are empty in $ENV_FILE"
else
	# VNCAuth uses the first eight bytes of the password.
	KVMD_PASSWORD=$(gen_hex 8)
	VNC_PASSWORD=$(gen_hex 4)
fi
export KVMD_PASSWORD VNC_PASSWORD KVMD_USER

exec 9>"$LOCK_FILE"
flock -n 9 || die "another PiKVM session is already running (lock: $LOCK_FILE)"

cleanup() {
	local status=$?
	trap - INT TERM HUP EXIT
	log "stopping the PiKVM stack"
	compose down --remove-orphans --timeout 20 >/dev/null 2>&1 || true
	if [[ -n ${LOGS_PID:-} ]]; then
		kill "$LOGS_PID" 2>/dev/null || true
	fi
	exit "$status"
}
trap cleanup INT TERM HUP EXIT

log "starting the PiKVM stack"
compose up -d --no-build --wait --wait-timeout "$WAIT_TIMEOUT"

http_port=${HTTP_PORT##*:}
vnc_port=${VNC_PORT##*:}
server_addr=
if [[ -n ${SSH_CONNECTION:-} ]]; then
	read -r _ _ server_addr _ <<<"$SSH_CONNECTION" || true
fi
if [[ -z ${server_addr:-} ]]; then
	server_addr=$(hostname -I 2>/dev/null | awk '{print $1}') || true
fi
server_addr=${server_addr:-<server>}
ssh_user=${USER:-$(id -un)}

cat <<EOF

====================================================================
PiKVM session is running

  Web:   http://127.0.0.1:${http_port}
  User:  ${KVMD_USER}
  Pass:  ${KVMD_PASSWORD}

  VNC:   ${VNC_PORT}
  VNC password: ${VNC_PASSWORD}

From your machine:
  ssh -N -L ${http_port}:127.0.0.1:${http_port} ${ssh_user}@${server_addr}

Press Ctrl+C or close this SSH session to stop the stack.
These passwords are valid only for this session.
====================================================================

EOF

compose logs -f --tail=100 --no-color &
LOGS_PID=$!
wait "$LOGS_PID"
