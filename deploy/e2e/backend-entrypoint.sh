#!/bin/sh
set -eu

mkdir -p /etc/kvmd/override.d /run/e2e
install -m 0644 /fixtures/override.yaml /etc/kvmd/override.d/99-e2e.yaml

# The PTY must exist before the normal entrypoint checks device permissions.
rm -f "$HID_DEVICE_PATH"
python3 /tmp/fake_ch9329.py --link "$HID_DEVICE_PATH" --log /run/kvmd/ch9329.bin &
emulator=$!
for attempt in $(seq 50); do
    if [ -c "$HID_DEVICE_PATH" ]; then
        # Give kvmd access to the PTY while the emulator holds its master.
        chown kvmd:kvmd "$HID_DEVICE_PATH"
        chown -h kvmd:kvmd "$HID_DEVICE_PATH"
        chmod 0660 "$HID_DEVICE_PATH"
        exec /usr/local/bin/docker-entrypoint.sh "$@"
    fi
    kill -0 "$emulator" || break
    sleep 0.1
done
echo "CH9329 emulator did not create $HID_DEVICE_PATH" >&2
exit 1
