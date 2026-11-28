# PiKVM-Go container deployment

This directory contains the two-service Compose stack:

- `pikvm` — all-in-one backend: `kvmd`, `kvmd-vnc`, `kvmd-media`, `ustreamer`,
  `s6-overlay`;
- `web` — nginx with the vendored PiKVM frontend v4.234.

The backend and web containers share the `pikvm-run` volume (`/run/kvmd`), so
nginx proxies to kvmd, media and ustreamer over Unix sockets. There is no
Janus/WebRTC service: the KVM page uses Direct H.264 over WebCodecs when the
VAAPI overlay is enabled, and MJPEG/HTTP otherwise or when the browser cannot
decode H.264.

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

## Session mode (start on SSH, stop on disconnect)

For short-lived access, copy `scripts/kvm-session.sh` to the server and run it
over a TTY:

```sh
scp scripts/kvm-session.sh server:/docker/pikmgo/kvm-session.sh
ssh server 'chmod +x /docker/pikmgo/kvm-session.sh'
ssh -t server /docker/pikmgo/kvm-session.sh
```

The script builds the Compose command with `compose.yaml`,
`compose.vaapi.yaml` and `compose.session.yaml`, starts the stack with
`--no-build --wait`, prints the web/VNC addresses and then follows the logs
until `Ctrl+C`, `SIGTERM` or an SSH disconnect (SIGHUP). On exit it runs
`docker compose down --remove-orphans`: containers and the network are removed,
but the named `pikvm-config` and `pikvm-run` volumes are preserved.

By default the script generates a new `KVMD_PASSWORD` (16 hex characters) and
`VNC_PASSWORD` (8 hex characters) for every session and prints them once. The
backend entrypoint writes them into `htpasswd`/`vncpasswd` on start, so the
`deploy/.env` passwords are not used and no new secret is stored on disk.
Pass `--keep-env` to reuse the values from `deploy/.env` instead.

`compose.session.yaml` sets `restart: "no"` so the stack does not come back
after a host reboot or Docker restart without the script. The VAAPI overlay is
always enabled; set `PIKVM_VAAPI_DEVICE` if the render node is not
`/dev/dri/renderD128`. The images referenced by `PIKVM_VAAPI_IMAGE` and
`PIKVM_WEB_IMAGE` must already exist on the server.

Use `--deploy-dir DIR` (or `PIKVM_DEPLOY_DIR`) if the Compose files live
elsewhere. Only one session can run at a time; the script takes a lock in
`/tmp/pikvm-session.lock`.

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

## VAAPI hardware encoding check (AMD/Linux)

Add the VAAPI Compose file to build the backend with FFmpeg and Mesa and map
the GPU render node. Set `VAAPI_DEVICE` in `deploy/.env` if the GPU uses a
different host node. The entrypoint grants the `kvmd` user access by the
mapped device's numeric group ID.

```sh
docker compose --env-file deploy/.env -f deploy/compose.yaml -f deploy/compose.vaapi.yaml up -d --build --wait
```

With the overlay enabled, kvmd supervises `kvmd-h264` alongside uStreamer.
The encoder reads the uStreamer JPEG memsink and publishes H.264 to
`kvmd::ffmpeg::h264` for the browser and compatible VNC clients. In the KVM
page, select **Direct H.264** over HTTPS or through a localhost tunnel.
The browser falls back to MJPEG if the H.264 stream stays unavailable or if
the browser has no H.264 WebCodecs support (for example, Chromium builds
without proprietary codecs). Use Google Chrome or Edge for Direct H.264.
VNC clients that negotiate H.264 use the H.264 sink; Tight/JPEG clients use
the JPEG stream.
With an active HDMI source, check the GPU-encoded sink by dumping a few frames:

```sh
docker compose --env-file deploy/.env -f deploy/compose.yaml -f deploy/compose.vaapi.yaml exec -T pikvm \
  runuser -u kvmd -- timeout 10 ustreamer-dump --sink kvmd::ffmpeg::h264 --count 30
```

The encoder repeats the last JPEG while the screen is static. At 30 fps,
a 30-frame GOP lets new clients join from a keyframe approximately once
per second.

For a repeatable check on a Linux host with a VAAPI render node, run
`make h264-live`. It builds the VAAPI backend and client image, then checks
VNC Tight/JPEG/H.264, Direct H.264 in Google Chrome, and the MJPEG fallback
in Chromium without H.264 codecs. Set `VAAPI_DEVICE` if the render node is
not `/dev/dri/renderD128`.

The authenticated `POST /api/streamer/set_params` accepts these starting
profiles. Send all four query parameters in one request.

| Profile | `resolution` | `desired_fps` | `h264_bitrate` (kbit/s) | `h264_gop` |
|---|---|---:|---:|---:|
| Full HD (default) | `1920x1080` | 30 | 4000 | 30 |
| Lower bandwidth | `1280x720` | 30 | 2000 | 30 |

Bitrate and GOP changes restart only the H.264 encoder. Resolution and frame
rate also apply to the capture process. To change the startup defaults, set
`kvmd.streamer.resolution.default` and `kvmd.streamer.h264_bitrate.default`
in the usual `/etc/kvmd/override.yaml`.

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

- **Janus/WebRTC and audio** — out of scope. Direct H.264 uses the WebCodecs
  path (`kvmd-media`) and does not need Janus. Without the VAAPI overlay,
  `features.h264=false` and the frontend stays on MJPEG. A browser without
  H.264 WebCodecs also falls back to MJPEG.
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

## Backup, update and rollback

Run these commands from the checkout used for deployment. Set `project` to
the project's Compose name, which defaults to `pikvmgo`. Use a versioned tag
for each image in `deploy/.env` and keep the previous pair available in Docker
until the updated stack has passed its checks.

The following pairings were exercised on Linux amd64 with emulated capture
and HID.

| Scenario | Backend | Web |
| --- | --- | --- |
| Before the update and after rollback | `pikmgo-backend:9d8526c` | `pikmgo-web:9d8526c` |
| After the update | `pikmgo-backend:18417dd` | `pikmgo-web:9d8526c` |

The older backend returns HTTP 500 for `/api/log` in Docker. Backend
`18417dd` reads the service logs from s6.

### Back up the configuration

The backup contains the configuration volume and deployment environment,
including credentials. The following creates a private backup directory
outside the build context and records the running image tags and IDs.

```sh
project=pikvmgo
deploy_env=deploy/.env
deploy_compose() {
    docker compose -p "$project" --env-file "$deploy_env" -f deploy/compose.yaml "$@"
}

umask 077
backup_dir=$(mktemp -d "$HOME/pikvm-backup.XXXXXX")
backend=$(deploy_compose ps -q pikvm)
web=$(deploy_compose ps -q web)
config_volume=$(docker inspect -f '{{range .Mounts}}{{if eq .Destination "/etc/kvmd"}}{{.Name}}{{end}}{{end}}' "$backend")
docker volume inspect "$config_volume" >/dev/null
docker inspect -f '{{.Name}} {{.Config.Image}} {{.Image}}' "$backend" "$web" > "$backup_dir/images.txt"
docker inspect -f '{{.Image}}' "$backend" > "$backup_dir/backend.image-id"
install -m 0600 "$deploy_env" "$backup_dir/deploy.env"

deploy_compose stop web pikvm
docker run --rm --network none \
    --mount "type=volume,src=$config_volume,dst=/config,readonly" \
    --entrypoint tar "$(cat "$backup_dir/backend.image-id")" \
    -C /config -czpf - . > "$backup_dir/config.tar.gz"
(cd "$backup_dir" && sha256sum config.tar.gz > config.sha256)
tar -tzf "$backup_dir/config.tar.gz"
printf '%s\n' "$backup_dir"
```

### Update the pair

After the archive listing succeeds, build or pull the new pair under its
versioned tags. Set `PIKVM_BACKEND_IMAGE` and `PIKVM_WEB_IMAGE` in
`deploy/.env` to match and start the stack on the existing configuration
volume.

```sh
deploy_compose config --images
deploy_compose up -d --no-build --pull never --wait
deploy_compose ps
deploy_compose logs --tail=100 pikvm web
```

Sign in through nginx, check KVM video and reconnect VNC.

### Restore and start the previous pair

Use the backup directory printed above. Verify the checksum before stopping
the stack.

```sh
(cd "$backup_dir" && sha256sum -c config.sha256)
```

After the checksum reports success, restore into a fresh volume and point the
previous image pair at it.

```sh
deploy_compose stop web pikvm
restored_volume=$(docker volume create)
docker run --rm -i --network none \
    --mount "type=volume,src=$restored_volume,dst=/config" \
    --entrypoint sh "$(cat "$backup_dir/backend.image-id")" \
    -ec 'test -z "$(ls -A /config)"; tar -xzpf - -C /config' < "$backup_dir/config.tar.gz"
```

After extraction succeeds, mount that volume in the previous stack.

```sh
cat > "$backup_dir/compose.recovery.yaml" <<EOF
volumes:
  pikvm-config:
    external: true
    name: $restored_volume
EOF
deploy_env="$backup_dir/deploy.env"
recovery_compose() {
    deploy_compose -f "$backup_dir/compose.recovery.yaml" "$@"
}
recovery_compose config --images
recovery_compose up -d --no-build --pull never --wait
recovery_compose ps
```

Compare the running pair with `images.txt` and repeat the client checks
with the credentials from the backup. Use `recovery_compose` for subsequent
commands while the deployment uses the recovered configuration.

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
