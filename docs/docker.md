# Docker deployment

This document describes the containerized PiKVM-Go deployment. The Compose
files live in [`deploy/`](../deploy/).

## Scope

The stack has exactly two services:

```
browser ──HTTP:80──> web (nginx + PiKVM frontend v4.234)
                         │
                         ├─ /api/*      ──Unix──> pikvm /run/kvmd/kvmd.sock
                         ├─ /api/ws     ──Unix──> pikvm /run/kvmd/kvmd.sock
                         ├─ /api/media  ──Unix──> pikvm /run/kvmd/media.sock
                         └─ /streamer/* ──Unix──> pikvm /run/kvmd/ustreamer.sock

TigerVNC ──TCP:5900──────────────────────────> pikvm kvmd-vnc
```

The `pikvm` container is an all-in-one backend:

- `kvmd` — main API/WS daemon;
- `kvmd-vnc` — RFB/VNC proxy;
- `kvmd-media` — memsink fanout for the WebCodecs path;
- `ustreamer` v6.67 — supervised by kvmd's streamer runner;
- `s6-overlay` — PID 1 and service supervision.

The `web` container only contains nginx and static frontend assets. It mounts
the `pikvm-run` volume read-only for Unix sockets and the `pikvm-config`
volume read-only for the user-editable `web.css`, and proxies over Unix
sockets.

## Decisions

| Topic | Decision |
|---|---|
| Architecture | all-in-one `pikvm` backend + separate `web` nginx |
| Frontend | vendored `pikvm/kvmd` v4.234 (`third_party/pikvm-v4.234/`) |
| ustreamer | v6.67, memsink ABI v11, raw buffers sized for 4K |
| Janus/WebRTC | **not included**; KVM page uses Direct H.264 with the VAAPI overlay, MJPEG otherwise |
| Audio | not included |
| VNC | native RFB on TCP 5900, no noVNC/websockify; VNCAuth with `VNC_PASSWORD` by default |
| TLS | not included; nginx listens on HTTP/80 |
| Authentication | `KVMD_PASSWORD` and `VNC_PASSWORD` are mandatory |
| Platforms | `linux/amd64` and `linux/arm64` |
| Host integration | only `/dev/video0` and `/dev/ttyUSB0` devices |
| State | named volumes `pikvm-config` and `pikvm-run` |

### Why no Janus?

Janus is an external WebRTC gateway that PiKVM uses to deliver H.264 to the
browser. The Go port never embedded Janus; it was always an optional external
service (ADR-005). The default x86 image has no H.264 encoder, so the frontend
checks `features.h264` and selects the MJPEG/HTTP streamer.

The optional VAAPI overlay adds `kvmd-h264`, which encodes the uStreamer JPEG
memsink with `h264_vaapi` and publishes it to the media and VNC H.264 memsinks.
The stock frontend then uses the WebCodecs path for Direct H.264; Janus is
still not needed. Browsers without H.264 WebCodecs fall back to MJPEG.
Removing Janus therefore costs WebRTC latency benefits and audio, but not
basic KVM functionality, HID, clipboard, snapshots or VNC.

### What VNC is for

VNC is an independent RFB transport. It proxies video from the ustreamer
memsink and input into kvmd HID. It is useful for native desktop clients,
automation, and emergency access when the browser UI is inconvenient. It does
not depend on nginx or Janus. `kvmd-vnc` authenticates to kvmd over the Unix
socket using peer credentials (USC), so its user is a member of
`kvmd-selfauth`.

## Prerequisites

- Linux host with Docker Engine and Compose v2;
- HDMI capture device (`/dev/video0` by default);
- CH9329 USB-serial HID adapter (`/dev/ttyUSB0` by default);
- permission to read/write both devices.

The container creates users `kvmd` (1500), `kvmd-media` (1502) and `kvmd-vnc`
(1503). At startup the entrypoint detects the GIDs of the mapped device nodes
and adds the appropriate service users to matching groups. This works with
`video`, `dialout`, `plugdev`, or any custom group name.

## Configuration

```sh
cp deploy/.env.example deploy/.env
${EDITOR:-vi} deploy/.env
docker compose --env-file deploy/.env -f deploy/compose.yaml up -d --build --wait
```

Required variables:

| Variable | Meaning |
|---|---|
| `KVMD_PASSWORD` | password for the web UI / API user |
| `VNC_PASSWORD` | VNCAuth password for TCP 5900 |

Optional variables:

| Variable | Default | Meaning |
|---|---|---|
| `KVMD_USER` | `admin` | web UI login name |
| `PIKVM_HOSTNAME` | `pikvm` | hostname shown by `/api/info` |
| `VIDEO_DEVICE` | `/dev/video0` | host capture device |
| `HID_DEVICE` | `/dev/ttyUSB0` | host CH9329 device |
| `HTTP_PORT` | `80` | published nginx port |
| `VNC_PORT` | `5900` | published VNC port (the `/vnc/` page shows the container port from `vnc/server/port`) |
| `SHM_SIZE` | `512m` | `/dev/shm` size for memsinks |
| `USTREAMER_VERSION` | `v6.67` | build-time ustreamer tag |
| `S6_OVERLAY_VERSION` | `3.2.3.2` | build-time s6-overlay release |

Passwords are written into `/etc/kvmd/htpasswd` and `/etc/kvmd/vncpasswd` on
every start. Editing `deploy/.env` and rerunning the Compose command above
rotates them. The other files (`meta.yaml`, `web.css`, `override.yaml`) are seeded only when
missing, so user changes survive restarts.

### Custom streamer settings

The image's `/usr/lib/kvmd/main.yaml` uses:

```
--device=/dev/kvmd-video --format=mjpeg --jpeg-sink=kvmd::ustreamer::jpeg
```

This is MJPEG passthrough: cheap and compatible with common UVC HDMI capture
sticks, and `kvmd.streamer.quality` is `0` because frames are not re-encoded.
If the device exposes raw UYVY instead, override `kvmd.streamer.cmd` in
`/etc/kvmd/override.yaml`, set `kvmd.streamer.quality: 80`, and add
`--encoder=cpu`. See `deploy/rootfs/backend/usr/local/share/pikvmgo/defaults/override.yaml`
for a complete example.

Do not use the v6.55 tag for builds: the binary found on the reference stand
reported ABI v8 while tag v6.55 contains ABI v7. v6.67 is a clean tag, is
supported by the Go client (ABI v11), and carries the 4K/raw and capture fixes.

## Web UI and nginx

The web container uses `deploy/rootfs/web/nginx.conf`:

- `/` and `/vnc/` — static frontend, protected by `auth_request`;
- `/login/`, `/share/`, `/favicon.ico`, `/robots.txt` — public static files;
- `/api/ws` — kvmd WebSocket (kvmd performs its own auth);
- `/api/*` — kvmd HTTP API (kvmd performs cookie/header/Basic/USC auth);
- `/api/media/ws` — kvmd-media WebSocket, protected by nginx `auth_request`;
- `/streamer/*` — ustreamer MJPEG, protected by nginx `auth_request`;
- `/redfish` — reserved kvmd passthrough.

Nginx workers join GID 1500 (`kvmd`) and GID 1502 (`kvmd-media`) at image
build time, matching the backend socket owners. No host users or host Python
packages are involved.

## Acceptance

```sh
docker compose --env-file deploy/.env -f deploy/compose.yaml config --quiet
docker compose --env-file deploy/.env -f deploy/compose.yaml up -d --build --wait
docker compose --env-file deploy/.env -f deploy/compose.yaml ps
docker compose --env-file deploy/.env -f deploy/compose.yaml logs --tail=200

curl -i http://<host>/                       # 200 or 302 /login/
curl -i http://<host>/api/info               # 401 before login
curl -i http://<host>/login/                 # 200
curl -i http://<host>/streamer/stream        # MJPEG after login
vncviewer <host>::5900                       # VNC password
```

Backend readiness checks the kvmd, ustreamer and media Unix sockets. The web
service waits for backend readiness and checks the nginx login page.

The backend uses `s6-log` to store KVMD, media and VNC logs in
`/var/log/kvmd` and also forwards them to `docker compose logs`. The web UI
reads the current file and up to five archives through `/api/log`. Logs in
this directory are retained until the backend container is recreated.

To run the live VNC acceptance against the container:

```sh
make vnc-live-container VNC_ADDR=<host>:5900 VNC_PASS=<password>
```

The exact test set can be adjusted in the Makefile target or by running
`go test -tags live` manually (see `docs/vnc-acceptance.md`). The local
`make vnc-live` harness is separate: it creates its own ustreamer/v4l2loopback
stack and does not use the container.

## Multi-arch and CI

`.github/workflows/docker.yml` runs Go tests, `go vet`, Compose validation and
multi-arch image builds for `linux/amd64` and `linux/arm64`.

Local multi-arch build:

```sh
make docker-buildx
```

The target creates a `docker-container` buildx builder named `pikvmgo-builder`
when necessary. It validates both platforms without pushing; use the explicit
`docker buildx build --push` commands above to publish images. Building a
foreign architecture requires QEMU binfmt support: Docker Desktop provides it,
and on Linux you can enable it with:

```sh
docker run --privileged --rm tonistiigi/binfmt --install all
```

The arm64 image builds, but the generic configuration still expects a CH9329
USB HID adapter. OTG/GPIO PiKVM hardware support is outside this deployment.

## Troubleshooting

| Symptom | Check |
|---|---|
| container exits immediately | `docker compose logs pikvm`; both passwords and both devices must exist |
| `/api/info` returns 502 | backend health; `ls -l /run/kvmd` inside container |
| web UI loads but video is blank | `ustreamer` in logs; capture format (`--format=mjpeg` vs raw) |
| VNC asks for password but rejects it | only the first 8 characters are used by VNCAuth |
| HID does not respond | Check the backend logs, the mapped `/dev/kvmd-hid` permissions and CH9329 wiring |
| MJPEG request returns 401 | log in first; `/streamer/` is protected by nginx |
