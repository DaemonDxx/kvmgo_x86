#!/bin/sh
# Prepare runtime configuration for the PiKVM-Go all-in-one backend.
#
# The container starts as root so it can fix ownership on the named volumes
# and grant the service users access to the mapped host devices. Every
# long-running process is then started by s6 with an unprivileged account.

set -eu

log() {
    printf 'pikvmgo: %s\n' "$*" >&2
}

fail() {
    log "ERROR: $*"
    exit 1
}

require_env() {
    eval "value=\${$1:-}"
    [ -n "$value" ] || fail "$1 must be set and non-empty"
}

require_env KVMD_PASSWORD
require_env VNC_PASSWORD

KVMD_USER=${KVMD_USER:-admin}
case "$KVMD_USER" in
    ""|*[!A-Za-z0-9_.-]*)
        fail "KVMD_USER contains invalid characters: $KVMD_USER"
        ;;
esac

HID_DEVICE_PATH=${HID_DEVICE_PATH:-/dev/kvmd-hid}
VIDEO_DEVICE_PATH=${VIDEO_DEVICE_PATH:-/dev/kvmd-video}
KVMD_CONFIG_DIR=/etc/kvmd
KVMD_RUN_DIR=/run/kvmd

umask 007

mkdir -p \
    "$KVMD_CONFIG_DIR/override.d" \
    "$KVMD_RUN_DIR" \
    /var/log/kvmd

# Seed user-editable files only once, so a restart does not discard changes.
[ -f "$KVMD_CONFIG_DIR/meta.yaml" ] || \
    install -m 0644 /usr/local/share/pikvmgo/defaults/meta.yaml "$KVMD_CONFIG_DIR/meta.yaml"
[ -f "$KVMD_CONFIG_DIR/web.css" ] || \
    install -m 0644 /usr/local/share/pikvmgo/defaults/web.css "$KVMD_CONFIG_DIR/web.css"
[ -f "$KVMD_CONFIG_DIR/override.yaml" ] || \
    install -m 0644 /usr/local/share/pikvmgo/defaults/override.yaml "$KVMD_CONFIG_DIR/override.yaml"

# Access to the mapped devices is granted by GID, not by name: the host may
# use different group names (video, dialout, plugdev, render, ...). s6-setuidgid
# re-initializes supplementary groups, so Docker's group_add alone is not
# enough for the service users.
add_device_group() {
    user=$1
    device=$2
    [ -e "$device" ] || return 0
    gid=$(stat -c '%g' "$device")
    group=$(getent group "$gid" 2>/dev/null | cut -d: -f1 || true)
    if [ -z "$group" ]; then
        group="hostdev-$gid"
        if ! getent group "$group" >/dev/null 2>&1; then
            groupadd -o -g "$gid" "$group"
        fi
    fi
    usermod -aG "$group" "$user"
}

grant_kvmd_device() {
    device=$1
    [ -e "$device" ] || fail "required device is missing: $device"
    [ -c "$device" ] || fail "required device is not a character device: $device"
    add_device_group kvmd "$device"
    runuser -u kvmd -- /bin/sh -c '[ -r "$1" ] && [ -w "$1" ]' device-check "$device" || \
        fail "kvmd needs read and write access to $device (check permissions on the mapped host device)"
}

for device in "$VIDEO_DEVICE_PATH" "$HID_DEVICE_PATH"; do
    grant_kvmd_device "$device"
done

if [ -n "${VAAPI_DEVICE_PATH:-}" ]; then
    grant_kvmd_device "$VAAPI_DEVICE_PATH"
    [ -x /usr/bin/kvmd-h264 ] || fail "VAAPI needs the VAAPI backend image"
    touch /etc/s6-overlay/user-bundles.d/user/contents.d/kvmd-h264
fi

# Keep the service accounts in the same groups as the PiKVM packages: both
# need access to the kvmd Unix sockets and ustreamer memsinks, while only
# kvmd-vnc authenticates to kvmd through Unix peer credentials (USC).
for user in kvmd-vnc kvmd-media; do
    usermod -aG kvmd "$user"
done
usermod -aG kvmd-selfauth kvmd-vnc

chown -R kvmd:kvmd "$KVMD_CONFIG_DIR" "$KVMD_RUN_DIR" /var/log/kvmd
chmod 0750 "$KVMD_CONFIG_DIR"
chmod 0770 "$KVMD_RUN_DIR"

# The passwords are always derived from the environment. This makes rotating
# them a simple `docker compose up -d` after editing .env.
htpasswd_file="$KVMD_CONFIG_DIR/htpasswd"
touch "$htpasswd_file"
if /usr/bin/kvmd-htpasswd list 2>/dev/null | grep -Fxq "$KVMD_USER"; then
    printf '%s\n' "$KVMD_PASSWORD" | \
        /usr/bin/kvmd-htpasswd set --read-stdin --quiet "$KVMD_USER" >/dev/null
else
    printf '%s\n' "$KVMD_PASSWORD" | \
        /usr/bin/kvmd-htpasswd add --read-stdin --quiet "$KVMD_USER" >/dev/null
fi
chown kvmd:kvmd "$htpasswd_file"
chmod 0600 "$htpasswd_file"

# VNCAuth stores plain-text passwords by protocol design. The file is only
# readable by kvmd-vnc and the kvmd group.
case "$VNC_PASSWORD" in
    \#*) fail "VNC_PASSWORD must not start with '#' (it is a comment in the VNCAuth file)" ;;
esac
vncpasswd_file="$KVMD_CONFIG_DIR/vncpasswd"
printf '%s\n' "$VNC_PASSWORD" > "$vncpasswd_file"
chown kvmd-vnc:kvmd "$vncpasswd_file"
chmod 0640 "$vncpasswd_file"
case "${#VNC_PASSWORD}" in
    0) fail "VNC_PASSWORD must not be empty" ;;
    [1-8]) : ;;
    *) log "WARNING: VNC passwords are limited to 8 characters; only the first 8 will be used" ;;
esac

# Fail before s6 starts if the config or devices cannot be initialized.
if ! /usr/bin/kvmd -M >/dev/null; then
    fail "kvmd configuration validation failed"
fi

log "configuration is ready; starting s6"
exec /init "$@"
