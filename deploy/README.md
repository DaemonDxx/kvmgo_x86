# PiKVM-Go container deployment

This directory contains the two-service Compose stack:

- `pikvm` — all-in-one backend: `kvmd`, `kvmd-vnc`, `kvmd-media`, `ustreamer`,
  `s6-overlay`;
- `web` — nginx with the vendored PiKVM frontend v4.234.

The backend and web containers share the `pikvm-run` volume (`/run/kvmd`), so
nginx proxies to kvmd, media and ustreamer over Unix sockets. There is no
Janus/WebRTC service: the KVM page uses the MJPEG/HTTP fallback.

## Quick start (Linux host)

Requirements: Docker with Compose v2, a Linux host, `/dev/video0` (HDMI
capture) and `/dev/ttyUSB0` (CH9329).

```sh
cp deploy/.env.example deploy/.env
$EDITOR deploy/.env          # set KVMD_PASSWORD and VNC_PASSWORD
make docker-up
```

Open `http://<host>/`, log in as `admin` (or `KVMD_USER`) and use the KVM page.
The VNC page is available at `http://<host>/vnc/`; connect TigerVNC to
`<host>::5900` with `VNC_PASSWORD`.

To change the password, edit `.env` and run `make docker-up` again. The
entrypoint regenerates `/etc/kvmd/htpasswd` and `/etc/kvmd/vncpasswd`.

## Devices

Compose maps host devices to stable container paths:

| Host | Container | Used by |
|---|---|---|
| `${VIDEO_DEVICE}` (`/dev/video0`) | `/dev/kvmd-video` | ustreamer |
| `${HID_DEVICE}` (`/dev/ttyUSB0`) | `/dev/kvmd-hid` | CH9329 HID |

The entrypoint detects the GIDs of both devices at startup and adds the service
users to matching groups. Therefore the host may use `video`, `dialout`,
`plugdev`, or any other group name. The user must have permission to read and
write both device nodes.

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
docker compose -f deploy/compose.yaml restart pikvm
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
make docker-ps
make docker-logs
make docker-config
docker inspect --format '{{json .State.Health}}' "$(docker compose -f deploy/compose.yaml ps -q pikvm)"
```

The backend health check verifies both `/run/kvmd/kvmd.sock` (`/info`) and
`/run/kvmd/ustreamer.sock` (`/state`). The web service starts only after the
backend is healthy.

Restart recovery: stop/start the backend and confirm `/api/info` responds,
MJPEG is visible on the KVM page, and TigerVNC still connects on 5900. For the
full TigerVNC/Go live suite, run:

```sh
make vnc-live-container VNC_ADDR=<host>:5900 VNC_PASS=<password>
```

This uses `go test -tags live` against the already running container; it does
not start the local acceptance stack.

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
docker compose -f deploy/compose.yaml config
docker compose -f deploy/compose.yaml up -d --build
curl -i http://localhost/api/info
curl -i http://localhost/api/ws          # HTTP 400/426 without an Upgrade header
curl -i http://localhost/streamer/stream # MJPEG after login
vncviewer localhost::5900
```

The vendor tree lives in `third_party/pikvm-v4.234/` (web, configs, extras,
keymaps) and matches `internal/version.Version = 4.234`.
