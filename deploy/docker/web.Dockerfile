# syntax=docker/dockerfile:1.7

FROM nginx:1.27-alpine

# Match the backend's kvmd GID so nginx workers can connect to the Unix
# sockets and read the ustreamer memsinks through the shared /run/kvmd volume.
# kvmd-media owns its own socket, so nginx also joins that group.
RUN addgroup -g 1500 kvmd 2>/dev/null || true \
    && addgroup -g 1502 kvmd-media 2>/dev/null || true \
    && addgroup nginx kvmd \
    && addgroup nginx kvmd-media

RUN rm -f /etc/nginx/conf.d/default.conf

COPY deploy/rootfs/web/nginx.conf /etc/nginx/nginx.conf
COPY deploy/rootfs/web/etc/nginx/snippets/ /etc/nginx/snippets/
COPY deploy/rootfs/web/web.css /etc/kvmd/web.css
COPY third_party/pikvm-v4.234/web/ /usr/share/kvmd/web/
COPY third_party/pikvm-v4.234/extras/ /usr/share/kvmd/extras/

RUN mkdir -p /run/kvmd /usr/share/kvmd

EXPOSE 80

HEALTHCHECK --interval=15s --timeout=5s --start-period=10s --retries=5 \
    CMD wget -q -O /dev/null http://127.0.0.1/login/ || exit 1

STOPSIGNAL SIGQUIT
