# pikvmgo — PiKVM-Go на Go для x86

Go-реализация KVMD и сопутствующих демонов PiKVM для платформы x86_64:
`kvmd`, `kvmd-vnc`, `kvmd-media`, управление `ustreamer`, HID через CH9329,
RFB/VNC и Docker Compose-развёртывание. Фронтенд — вендоренный PiKVM v4.234.

## Возможности

- **KVMD API/WS**: HID, streamer, info, auth, лог, snapshot, Prometheus-метрики.
- **VNC**: нативный RFB на TCP 5900, None/VNCAuth/VeNCrypt, Tight/JPEG/H.264.
- **Видео**: MJPEG/HTTP, а также **Direct H.264** через WebCodecs без Janus.
- **H.264/VAAPI**: опциональный AMD/Linux-оверлей с `kvmd-h264` и `h264_vaapi`.
- **Fallback**: если H.264 недоступен или браузер не умеет его декодировать,
  KVM-страница автоматически переходит на MJPEG.
- **Docker**: два сервиса (`pikvm` + `web`), s6-overlay, nginx и Unix-сокеты.
- **CH9329 HID**: клавиатура, мышь, колесо, extended keys/mouse, clipboard-print.
- **Скрипты**: сессионный запуск по SSH, hardware-free E2E, живая VNC/H.264-приёмка.

## Быстрый старт (MJPEG)

Нужен Linux-хост с Docker Engine и Compose v2, HDMI-картой захвата и
CH9329. Пути устройств задаются в `deploy/.env`.

```sh
cp deploy/.env.example deploy/.env
${EDITOR:-vi} deploy/.env   # пароли, VIDEO_DEVICE, HID_DEVICE
docker compose --env-file deploy/.env -f deploy/compose.yaml up -d --build --wait
```

Откройте `http://<host>/`, войдите как `admin` (или `KVMD_USER`).
Для VNC подключитесь к `<host>::5900` с `VNC_PASSWORD` или используйте
страницу `http://<host>/vnc/`.

Подробности: [deploy/README.md](deploy/README.md).

## Direct H.264 через VAAPI

H.264 доступен на AMD/Linux-хосте с VAAPI render node (обычно
`/dev/dri/renderD128`) и пакетами Mesa/FFmpeg (они уже есть в VAAPI-образе).

```sh
docker compose --env-file deploy/.env \
  -f deploy/compose.yaml -f deploy/compose.vaapi.yaml up -d --build --wait
```

Схема:

```
MS2109 → uStreamer (JPEG memsink) → kvmd-h264 → h264_vaapi
                                      │
                                      └→ kvmd::ffmpeg::h264
                                           ├→ kvmd-media → WebSocket/WebCodecs → браузер
                                           └→ kvmd-vnc   → H.264-клиенты VNC
```

В KVM-странице выберите **System → Video mode → Direct H.264**.
Требуется HTTPS или `localhost` (secure context) и браузер с H.264 WebCodecs:
Google Chrome или Edge. Chromium-сборки без проприетарных кодеков
автоматически уходят в MJPEG.

Профили `POST /api/streamer/set_params`:

| Профиль | `resolution` | `desired_fps` | `h264_bitrate`, кбит/с | `h264_gop` |
|---|---|---:|---:|---:|
| Full HD (по умолчанию) | `1920x1080` | 30 | 4000 | 30 |
| Пониженная нагрузка | `1280x720` | 30 | 2000 | 30 |

Важно про CPU: на GPU выполняется только финальное кодирование `h264_vaapi`.
Декодирование MJPEG из memsink и масштабирование идут на CPU, поэтому 720p
заметно снижает нагрузку. Проверка готового sink:

```sh
docker compose --env-file deploy/.env \
  -f deploy/compose.yaml -f deploy/compose.vaapi.yaml exec -T pikvm \
  runuser -u kvmd -- timeout 10 ustreamer-dump --sink kvmd::ffmpeg::h264 --count 30
```

Живая приёмка на GPU-хосте:

```sh
make h264-live
```

Она проверяет VNC Tight/JPEG/H.264, декодирование Direct H.264 в Google Chrome
(1080p → 720p → 1080p) и fallback на MJPEG в Chromium без H.264.

## Скрипты

| Скрипт | Назначение |
|---|---|
| [`scripts/kvm-session.sh`](scripts/kvm-session.sh) | Поднять стек на время SSH-сессии, сгенерировать одноразовые пароли, остановить всё по `Ctrl+C`/SIGHUP. Тома сохраняются. |
| [`scripts/docker-e2e.sh`](scripts/docker-e2e.sh) | Hardware-free Compose-приёмка: логин, MJPEG, nginx, CH9329-эмулятор, VNC. |
| [`scripts/h264-acceptance.sh`](scripts/h264-acceptance.sh) | GPU-приёмка H.264: VNC + Google Chrome + MJPEG-fallback (`make h264-live`). |
| [`scripts/vnc-acceptance.sh`](scripts/vnc-acceptance.sh) | Живой VNC-стенд: ustreamer, synthetic video, TigerVNC, CH9329 PTY (`make vnc-live`). |
| `scripts/fake_ch9329.py`, `scripts/ch9329_proxy.py`, `scripts/check_ch9329.py` | Эмулятор/прокси CH9329 и проверка кадров для приёмки. |

Сессионный запуск с рабочей машины:

```sh
ssh -t server@192.168.1.188 /docker/pikmgo/kvm-session.sh
```

Скрипт напечатает URL, одноразовые пароли и команду SSH-туннеля для браузера.
Подробнее — в разделе [Session mode](deploy/README.md#session-mode-start-on-ssh-stop-on-disconnect).

## Сборка и тесты

```sh
make build     # bin/kvmd + symlink'и kvmd-*
make test      # go test ./...
make lint      # gofmt + go vet
```

Дополнительные цели: `make vnc-live`, `make vnc-live-fake`, `make h264-live`,
`make docker-build`, `make docker-up`, `make docker-down`.

## Документация

| Документ | Содержание |
|---|---|
| [docs/README.md](docs/README.md) | индекс проектной документации |
| [docs/architecture.md](docs/architecture.md) | архитектура Go-реализации |
| [docs/status.md](docs/status.md) | текущий статус и API |
| [docs/docker.md](docs/docker.md) | контейнерное развёртывание |
| [deploy/README.md](deploy/README.md) | Compose, VAAPI/H.264, session mode, backup/rollback |
| [docs/vnc-acceptance.md](docs/vnc-acceptance.md) | живая приёмка VNC |

## Ограничения

- Janus/WebRTC и аудио не входят в стек; Direct H.264 использует WebCodecs.
- В generic x86-образе ATX/MSD выключены, HID — CH9329.
- TLS не терминируется nginx; для внешнего доступа используйте отдельный
  TLS-терминатор или SSH-туннель.
