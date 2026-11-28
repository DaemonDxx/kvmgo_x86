#!/usr/bin/env bash
# Build and exercise the production Compose stack with hardware emulators.
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."
mkdir -p artifacts
artifacts=$(mktemp -d "$PWD/artifacts/docker-e2e.XXXXXX")
project=$(basename "$artifacts" | tr '[:upper:].' '[:lower:]-')
export KVMD_USER=admin KVMD_PASSWORD=e2e-web-password VNC_PASSWORD=e2e-vnc
export PIKVM_BACKEND_IMAGE="$project-backend:local"
export PIKVM_WEB_IMAGE="$project-web:local"

compose() {
    docker compose --env-file /dev/null -p "$project" \
        -f deploy/compose.yaml -f deploy/compose.e2e.yaml --profile e2e "$@" </dev/null
}

cleanup() {
    local status=$?
    if (( status != 0 )); then
        compose ps --all > "$artifacts/compose-ps.txt" 2>&1 || true
        compose logs --no-color > "$artifacts/compose.log" 2>&1 || true
        compose cp pikvm:/run/kvmd/ch9329.bin "$artifacts/ch9329.bin" 2>/dev/null || true
        printf 'Compose E2E diagnostics: %s\n' "$artifacts" >&2
    fi
    compose down --volumes --rmi all || {
        if (( status == 0 )); then
            status=1
        fi
    }
    exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

compose config --quiet
compose build pikvm web test
compose up --detach --no-build --wait --wait-timeout 120 pikvm web
compose run --rm --no-deps -T test 2>&1 | tee "$artifacts/test.log"
