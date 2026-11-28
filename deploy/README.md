# PiKVM-Go container deployment

This directory contains the two-service Compose stack:

- `pikvm` — all-in-one backend: `kvmd`, `kvmd-vnc`, `kvmd-media`, `ustreamer`,
  `s6-overlay`;
- `web` — nginx with the vendored PiKVM frontend v4.234.

The backend and web containers share the `pikvm-run` volume (`/run/kvmd`), so
nginx proxies to kvmd, media and ustreamer over Unix sockets. There is no
Janus/WebRTC service: the KVM page uses the MJPEG/HTTP fallback.

## Quick start (Linux host)

Use a Linux host with Docker Engine and Compose v2. Set `VIDEO_DEVICE` to the
HDMI capture device and `HID_DEVICE` to the CH9329 serial adapter. The default
paths are `/dev/video0` and `/dev/ttyUSB0`. Use persistent device paths such
as `/dev/v4l/by-id/…` or `/dev/serial/by-id/…` when available.

From the repository root:

```sh
cp deploy/.env.example deploy/.env
${EDITOR:-vi} deploy/.env   # set both passwords and check the device paths
docker compose --env-file deploy/.env -f deploy/compose.yaml up -d --build --wait
```

Open `http://<host>/`, log in as `admin` (or `KVMD_USER`) and use the KVM page.
The VNC page is available at `http://<host>/vnc/`; connect TigerVNC to
`<host>::5900` with `VNC_PASSWORD`.

To rotate credentials, update `KVMD_PASSWORD` and `VNC_PASSWORD` in
`deploy/.env` and apply it with the deployed project name.

```sh
docker compose --env-file deploy/.env -f deploy/compose.yaml up -d --no-build --wait
```

Compose recreates the backend with the new environment. Its entrypoint
updates `/etc/kvmd/htpasswd` and `/etc/kvmd/vncpasswd`. Use a private
browser window and a fresh VNC connection to check both password changes.
VNCAuth uses the first eight bytes, so change the password within those bytes.

## Devices

Compose maps host devices to stable container paths:

| Host | Container | Used by |
|---|---|---|
| `${VIDEO_DEVICE}` (`/dev/video0`) | `/dev/kvmd-video` | ustreamer |
| `${HID_DEVICE}` (`/dev/ttyUSB0`) | `/dev/kvmd-hid` | CH9329 HID |

The entrypoint detects the GIDs of both devices at startup and adds the service
users to matching groups. Therefore the host may use `video`, `dialout`,
`plugdev`, or any other group name. The user must have permission to read and
write both device nodes. If a path is missing on the Docker host, Docker
reports the missing mapping before startup. Inside the backend, the
entrypoint checks that the mapped nodes are character devices and that the
runtime `kvmd` user can read and write them.

The image does not bind-mount `/dev`, `/usr/share/kvmd`, `/etc/kvmd` or any
Python packages from the host. All userspace comes from the image; only the
device nodes and the two named volumes cross the boundary.

## Configuration

The image contains `/usr/lib/kvmd/main.yaml` for the generic x86/CH9329 case.
Runtime configuration is a named volume mounted at `/etc/kvmd`:

- `htpasswd` and `vncpasswd` are regenerated from `.env` on every start;
- `meta.yaml`, `web.css` and `override.yaml` are seeded once and then preserved;
- put custom settings in `/etc/kvmd/override.yaml` or
  `/etc/kvmd/override.d/*.yaml` inside the `pikvm-config` volume.

Example: switch ustreamer from MJPEG passthrough to CPU encoding of raw UYVY:

```yaml
kvmd:
    streamer:
        quality: 80
        cmd:
            - /usr/bin/ustreamer
            - --device=/dev/kvmd-video
            - --persistent
            - --format=uyvy
            - --encoder=cpu
            - --workers=2
            - --quality={quality}
            - --resolution={resolution}
            - --desired-fps={desired_fps}
            - --unix={unix}
            - --unix-rm
            - --unix-mode=0660
            - --exit-on-parent-death
            - --process-name-prefix={process_name_prefix}
            - --notify-parent
            - --no-log-colors
            - --jpeg-sink=kvmd::ustreamer::jpeg
            - --jpeg-sink-mode=0660
```

Then restart only the backend:

```sh
docker compose --env-file deploy/.env -f deploy/compose.yaml restart pikvm
```

## What is intentionally absent

- **Janus/WebRTC and audio** — out of scope. The frontend detects
  `features.h264=false` and falls back to MJPEG. `kvmd-media` is still running
  with the JPEG sink, but there is no H.264 memsink to decode.
- **noVNC/websockify** — VNC is a native RFB service on TCP 5900.
- **TLS** — nginx listens on plain HTTP/80. Put a TLS terminator in front if the
  device is reachable from an untrusted network. VNC uses VNCAuth with
  `VNC_PASSWORD` by default; VeNCrypt/TLS is available but disabled unless you
  enable it in `override.yaml`.
- **OTG, GPIO, MSD, IPMI, OLED** — the generic x86 image uses CH9329 and
  disables ATX/MSD. Device-specific backends remain outside this deployment.

## Health and operations

```sh
docker compose --env-file deploy/.env -f deploy/compose.yaml config --quiet
docker compose --env-file deploy/.env -f deploy/compose.yaml ps
docker compose --env-file deploy/.env -f deploy/compose.yaml logs --tail=200 pikvm web
docker compose --env-file deploy/.env -f deploy/compose.yaml exec pikvm /usr/local/bin/docker-healthcheck.sh
```

The backend health check probes the kvmd, ustreamer and media HTTP sockets.
KVMD can return HTTP 401 when authentication is enabled. The web service
waits for backend readiness and then checks that nginx serves `/login/`.

After editing files in the configuration volume, restart the services and
wait for readiness with the same project name used for deployment.

```sh
docker compose --env-file deploy/.env -f deploy/compose.yaml restart pikvm web
docker compose --env-file deploy/.env -f deploy/compose.yaml up -d --no-build --wait
```

The `pikvm-config` volume survives a restart and a recreation with
`up --force-recreate`. After either operation, open the KVM page again
and reconnect the VNC client. To run the VNC live suite, use:

```sh
make vnc-live-container VNC_ADDR=<host>:5900 VNC_PASS=<password>
```

This uses `go test -tags live` against the already running container; it does
not start the local acceptance stack.

## Compose E2E without hardware

Run the same test as GitHub Actions from the repository root on Linux with
Docker Engine and a Compose version that supports `!reset` and `up --wait`.

```sh
bash scripts/docker-e2e.sh
```

The script builds the application images and starts an isolated Compose
project without published ports. Chromium logs in through nginx, checks
`/api/log` before and after login, receives HID state over WebSocket and
displays a synthetic MJPEG frame. The RFB test verifies VNC authentication
and the same JPEG frame. The CH9329 emulator records a press and release
from each client.

Each run writes its test output under `artifacts/docker-e2e.*/`. On failure,
the script collects Compose status, service logs and the emulator's serial
capture before removing the test project. GitHub Actions uploads that directory.

## Multi-architecture builds

Both images build for `linux/amd64` and `linux/arm64`:

```sh
docker buildx build --platform linux/amd64,linux/arm64 \
  -f deploy/docker/backend.Dockerfile -t registry.example/pikvmgo-backend:dev .
docker buildx build --platform linux/amd64,linux/arm64 \
  -f deploy/docker/web.Dockerfile -t registry.example/pikvmgo-web:dev .
```

`make docker-buildx` wraps both builds and creates a `docker-container` builder
if the default driver does not support multi-platform output.

On arm64 the image builds, but functional parity depends on the HID backend.
The generic CH9329 configuration works with any USB-serial CH9329 adapter. OTG
and Raspberry Pi-specific GPIO are not part of this image.

## Acceptance checks

```sh
docker compose --env-file deploy/.env -f deploy/compose.yaml config --quiet
docker compose --env-file deploy/.env -f deploy/compose.yaml up -d --build --wait
curl -i http://localhost/api/info
curl -i http://localhost/api/ws          # HTTP 400/426 without an Upgrade header
curl -i http://localhost/streamer/stream # MJPEG after login
vncviewer localhost::5900
```

The vendor tree lives in `third_party/pikvm-v4.234/` (web, configs, extras,
keymaps) and matches `internal/version.Version = 4.234`.
