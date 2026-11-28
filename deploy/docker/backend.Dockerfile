# syntax=docker/dockerfile:1.7

ARG GO_VERSION=1.26
ARG USTREAMER_VERSION=v6.67
ARG S6_OVERLAY_VERSION=3.2.3.2

# ---------------------------------------------------------------------------
# Go daemons
# ---------------------------------------------------------------------------
FROM --platform=$BUILDPLATFORM golang:${GO_VERSION}-bookworm AS go-builder

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY cmd/ ./cmd/
COPY internal/ ./internal/

ARG TARGETOS=linux
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags="-s -w" -o /out/kvmd ./cmd/kvmd

FROM go-builder AS h264-builder
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags="-s -w" -o /out/kvmd-h264 ./cmd/kvmd-h264

# ---------------------------------------------------------------------------
# uStreamer
# ---------------------------------------------------------------------------
FROM ubuntu:24.04 AS ustreamer-builder

ARG USTREAMER_VERSION

RUN apt-get update \
    && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
        build-essential \
        ca-certificates \
        git \
        libbsd-dev \
        libevent-dev \
        libjpeg-dev \
        pkg-config \
    && rm -rf /var/lib/apt/lists/*

RUN git clone --depth 1 --branch "${USTREAMER_VERSION}" \
        https://github.com/pikvm/ustreamer.git /src/ustreamer \
    && make -C /src/ustreamer -j"$(nproc)" \
    && make -C /src/ustreamer install DESTDIR=/out PREFIX=/usr

# ---------------------------------------------------------------------------
# Runtime
# ---------------------------------------------------------------------------
FROM ubuntu:24.04 AS runtime

ARG TARGETARCH
ARG S6_OVERLAY_VERSION

ENV DEBIAN_FRONTEND=noninteractive \
    S6_BEHAVIOUR_IF_STAGE2_FAILS=2 \
    S6_CMD_WAIT_FOR_SERVICES_MAXTIME=0 \
    PATH=/command:/usr/local/bin:/usr/local/sbin:/usr/sbin:/usr/bin:/sbin:/bin

RUN apt-get update \
    && apt-get install -y --no-install-recommends \
        ca-certificates \
        curl \
        libatomic1 \
        libbsd0 \
        libevent-2.1-7t64 \
        libevent-pthreads-2.1-7t64 \
        libjpeg-turbo8 \
        passwd \
        python3-mako \
        util-linux \
        v4l-utils \
        xz-utils \
    && rm -rf /var/lib/apt/lists/*

# s6-overlay provides supervision for the all-in-one backend.
RUN case "${TARGETARCH}" in \
        amd64) s6_arch=x86_64; s6_sha=e6befcc96a437a3831386ecfc51808c5d3e939dc5fe3c02ae9284599e8aa2408 ;; \
        arm64) s6_arch=aarch64; s6_sha=b17f17a82e7a515c682a91edaf2ffdabb73f891981b6c1fd712115693a2f8b4c ;; \
        *) echo "unsupported architecture: ${TARGETARCH}" >&2; exit 1 ;; \
    esac \
    && curl -fsSL -o /tmp/s6-overlay-noarch.tar.xz \
        "https://github.com/just-containers/s6-overlay/releases/download/v${S6_OVERLAY_VERSION}/s6-overlay-noarch.tar.xz" \
    && echo "5379750ed30a84bbd2e2dd74847ba6b5bd29cd0b2e3ea2ec58049b57eb2eda12  /tmp/s6-overlay-noarch.tar.xz" | sha256sum -c - \
    && curl -fsSL -o "/tmp/s6-overlay-${s6_arch}.tar.xz" \
        "https://github.com/just-containers/s6-overlay/releases/download/v${S6_OVERLAY_VERSION}/s6-overlay-${s6_arch}.tar.xz" \
    && echo "${s6_sha}  /tmp/s6-overlay-${s6_arch}.tar.xz" | sha256sum -c - \
    && tar -C / -Jxpf /tmp/s6-overlay-noarch.tar.xz \
    && tar -C / -Jxpf "/tmp/s6-overlay-${s6_arch}.tar.xz" \
    && rm -f /tmp/s6-overlay-*.tar.xz

# Users mirror the PiKVM service split. kvmd-selfauth is used by the VNC
# daemon's Unix-socket credentials (USC) authentication to kvmd.
RUN groupadd -g 1500 kvmd \
    && groupadd -g 1501 kvmd-selfauth \
    && groupadd -g 1502 kvmd-media \
    && groupadd -g 1503 kvmd-vnc \
    && useradd -u 1500 -g kvmd -d /var/lib/kvmd -M -s /usr/sbin/nologin kvmd \
    && useradd -u 1502 -g kvmd-media -d /var/lib/kvmd-media -M -s /usr/sbin/nologin kvmd-media \
    && useradd -u 1503 -g kvmd-vnc -d /var/lib/kvmd-vnc -M -s /usr/sbin/nologin kvmd-vnc \
    && usermod -aG kvmd,kvmd-selfauth kvmd-vnc \
    && usermod -aG kvmd kvmd-media

COPY --from=go-builder /out/kvmd /usr/bin/kvmd
COPY --from=ustreamer-builder /out/usr/bin/ustreamer /usr/bin/ustreamer
COPY --from=ustreamer-builder /out/usr/bin/ustreamer-dump /usr/bin/ustreamer-dump

# The main configuration is baked into the image. Only /etc/kvmd is a volume.
COPY deploy/configs/x86/main.yaml /usr/lib/kvmd/main.yaml
COPY third_party/pikvm-v4.234/configs/kvmd/edid/ /usr/share/kvmd/configs.default/kvmd/edid/
COPY third_party/pikvm-v4.234/configs/nginx/nginx.conf.mako /usr/share/kvmd/configs.default/nginx/nginx.conf.mako
COPY third_party/pikvm-v4.234/keymaps/ /usr/share/kvmd/keymaps/
COPY third_party/pikvm-v4.234/extras/ /usr/share/kvmd/extras/
COPY deploy/rootfs/backend/ /

RUN ln -sf kvmd /usr/bin/kvmd-htpasswd \
    && ln -sf kvmd /usr/bin/kvmd-totp \
    && ln -sf kvmd /usr/bin/kvmd-override \
    && ln -sf kvmd /usr/bin/kvmd-media \
    && ln -sf kvmd /usr/bin/kvmd-vnc \
    && ln -sf kvmd /usr/bin/kvmd-helper-swapfiles \
    && ln -sf kvmd /usr/bin/kvmd-edidconf \
    && ln -sf kvmd /usr/bin/kvmd-nginx-mkconf \
    && chmod 0755 /usr/local/bin/docker-entrypoint.sh /usr/local/bin/docker-healthcheck.sh \
    && find /etc/s6-overlay/s6-rc.d -type f -name run -exec chmod 0755 {} + \
    && mkdir -p /etc/kvmd/override.d /run/kvmd /var/log/kvmd \
    && chown -R kvmd:kvmd /etc/kvmd /run/kvmd /var/log/kvmd

VOLUME ["/etc/kvmd"]
EXPOSE 5900

HEALTHCHECK --interval=15s --timeout=10s --start-period=30s --retries=5 \
    CMD ["/usr/local/bin/docker-healthcheck.sh"]

STOPSIGNAL SIGTERM
ENTRYPOINT ["/usr/local/bin/docker-entrypoint.sh"]

FROM runtime AS vaapi

COPY deploy/configs/x86/vaapi.yaml /usr/lib/kvmd/main.d/vaapi.yaml
COPY --from=h264-builder /out/kvmd-h264 /usr/bin/kvmd-h264

RUN apt-get update \
    && apt-get install -y --no-install-recommends ffmpeg mesa-va-drivers \
    && rm -rf /var/lib/apt/lists/*

FROM runtime AS backend
