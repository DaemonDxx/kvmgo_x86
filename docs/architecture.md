# Целевая архитектура (Go)

## 1. Принципы

1. **Полная совместимость API** с существующим фронтендом (HTTP + WebSocket, форматы
   ответов, коды ошибок, бинарный протокол ввода).
2. **Один модуль, несколько бинарников/подкоманд.** Общая библиотека `internal/`,
   точка входа `cmd/kvmd` с подкомандами для сопутствующих демонов.
3. **Платформенная изоляция через build-теги.** Логика ядра — кроссплатформенная;
   Linux/железо-специфика (OTG, GPIO, SPI, I2C) — в файлах с `//go:build linux`.
4. **Горутины вместо `multiprocessing`.** HID-очереди, поллеры, notifier — обычные
   каналы и `context`, без межпроцессного обмена.
5. **Внешние процессы — через `os/exec`** с контекстом и супервизией (ustreamer).
6. **Конфиг — байт-совместим** с существующими YAML (`main.yaml` + `override*.yaml`).

## 2. Структура репозитория

```
pikvmgo/
├── go.mod
├── Makefile
├── cmd/
│   └── kvmd/                 # единая точка входа + подкоманды демонов
│       └── main.go
├── internal/
│   ├── htserver/             # HTTP + WebSocket сервер (Unix socket, SO_PASSCRED)
│   ├── htclient/             # HTTP/WS-клиент для межпроцессного общения
│   ├── kvmdclient/           # типизированный клиент API kvmd (auth/streamer/hid/atx/ws)
│   ├── ustreamer/            # HTTP-клиент ustreamer (/state, /snapshot, /stream)
│   │   └── memsink/         # клиент us_memsink_shared_s (shm/mmap/flock, WaitFrame)
│   ├── config/               # замена yamlconf: loader, merger, scheme, dump
│   ├── validators/           # валидаторы значений
│   ├── logging/              # log/slog + access-log формат
│   ├── aioproc/              # запуск/логирование/остановка дочерних процессов
│   ├── aiotools/             # notifier, фоновые задачи, shield
│   ├── fsnotify/             # обёртка над github.com/fsnotify/fsnotify
│   ├── keyboard/             # keymap/symmap, keysym-таблицы, маппинги evdev/AT1
│   ├── mouse/                # диапазоны и дельты мыши
│   ├── crypto/               # токены, пароли (bcrypt), TOTP
│   ├── tools/                # утилиты, форматирование
│   ├── env/                  # префиксы путей (ETC/SYSFS/PROC)
│   ├── edid/                 # EDID/bitbang
│   ├── pwm/                  # PWM
│   ├── usb/                  # USB-утилиты
│   ├── network/              # сетевые утилиты
│   ├── plugins/
│   │   ├── hid/              # BaseHid + otg/serial/spi/bt/ch9329
│   │   ├── atx/              # BaseAtx + gpio/disabled
│   │   ├── msd/              # BaseMsd + otg/disabled
│   │   ├── auth/             # htpasswd/http/ldap/pam/radius/onetime/forbidden
│   │   └── ugpio/            # BaseUserGpioDriver + 20+ драйверов
│   ├── clients/              # клиенты kvmd/nbd/pst/streamer
│   ├── nbd/                  # NBD-контроллер, устройство, remotes
│   └── apps/
│       ├── kvmd/             # главный демон (server, auth, info, logreader, ugpio,
│       │   │                 #   streamer, snapshoter, switch, alerts, api/, redfish)
│       │   └── ...
│       ├── vnc/              # RFB-сервер: rfb/ (handshake, security, encodings/update) + auth/сеть
│       ├── media/
│       ├── nbd/
│       ├── pst/  pstrun/
│       ├── otg/  otgnet/  otgmsd/  otgconf/
│       ├── oled/
│       ├── watchdog/
│       ├── janus/
│       ├── localhid/
│       ├── edidconf/ override/ htpasswd/ totp/ swctl/ ngxmkconf/
│       └── helpers/          # remount, swapfiles
├── web/                      # фронтенд (переносится как есть, не меняем)
├── configs/                  # конфиги/юниты/udev (адаптируются под Go)
├── scripts/                  # shell-скрипты (часть портируется в Go)
└── docs/                     # эта документация
```

## 3. Слои и зависимости

```
cmd/kvmd
   └── internal/apps/* ────┐
                           ├── internal/plugins/* ── internal/{keyboard,mouse,...}
   └── internal/clients ───┤
                           └── internal/htserver / htclient
   internal/config ── internal/validators
   всё ── internal/{logging,aioproc,aiotools,tools,env}
```

Правило: `internal/htserver` не знает о подсистемах; `apps/kvmd` регистрирует
обработчики и подсистемы через единый интерфейс.

Сетевые демоны используют типизированные клиенты: `apps/vnc` — `kvmdclient` и
`ustreamer`, `apps/media` — `ustreamer`/`memsink`.
Это исключает дублирование HTTP-логики и парсинга кадров.

## 4. HTTP/WS-слой (`internal/htserver`)

Замена `htserver.py` с сохранением контракта:

- **Транспорт:** `net.Listen("unix", path)`; `SO_PASSCRED` через
  `golang.org/x/sys/unix.SetsockoptInt(fd, SOL_SOCKET, SO_PASSCRED, 1)`; `chmod` сокета;
  удаление старого сокета при старте.
- **Роутинг:** реестр обработчиков `(method, path, authRequired, allowUSC, handler)`,
  регистрируемый «декораторами»; `gin` используется как mux/мидлвари-слой.
- **WS:** `gorilla/websocket`; heartbeat; текстовые события `{event_type, event}` и
  бинарные кадры `op + payload`.
- **Единый конверт ответа:** `{"ok": bool, "result": {...}}` либо
  `{"error": name, "error_msg": msg}` (JSON с сортировкой ключей и отступом 4 —
  как в оригинале).
- **Маппинг ошибок:** `ValidatorError`/`OperationError` → 400, `Unauthorized` → 401,
  `Forbidden` → 403, `IsBusy` → 409, `Unavailable` → 503.
- **Авторизация:** цепочка проверок `X-KVMD-User/Passwd` → cookie-токен → HTTP Basic →
  Unix-credentials (USC) для разрешённых путей.
- **Access-log** с кастомным форматом (совместимость с nginx-логами).

### Media (`internal/apps/media` + `internal/ustreamer/memsink`)

`kvmd-media` не ходит в HTTP-API ustreamer: кадры забираются напрямую из
POSIX shared memory, как в Python-клиенте `ustreamer.Memsink`.

- ABI `us_memsink_shared_s` версии 11: 176 байт метаданных + data-область
  (`jpeg` 4 MiB, `h264` 2 MiB, `raw` 8 MiB); открытие через `/dev/shm/<obj>`,
  `mmap`, `flock` с таймаутами. Legacy ABI v7/v8 (ustreamer 6.55–6.61,
  144 байта, `key_requested`) поддержан тем же кодом.
- `WaitFrame` повторяет `_wait_frame` из `ustreamer/python/src/ustreamer.c`:
  обновляет `client_magic`/`last_client_ts`, пропускает неизменившийся `id`,
  поддерживает `drop_same_frames`, выставляет `wants.key`.
- `long double` в ABI платформозависим: x87 80-bit на `linux/amd64` и
  IEEE binary128 на `linux/arm64`; оба варианта дают `sizeof == 176`.
- HTTP `GET /` описывает доступные форматы, WS `/ws` работает в pure-режиме
  (`?video=...`, сырые binary-кадры) и обычном (`op 1` + key-byte + data).
- Один reader-горутина на формат, клиентская очередь на 32 кадра; переполнение
  очищает очередь и запрашивает keyframe. Без клиентов JPEG-sink не
  открывается; H264-reader работает, чтобы получить SPS и опубликовать
  `profile_level_id` в media-событии.

### VNC (`internal/apps/vnc` + `internal/apps/vnc/rfb`)

`kvmd-vnc` — отдельный TCP-сервер (не Unix-сокет), использующий общий
`internal/network` с `TCP_NODELAY` и keepalive (`idle`/`interval`/`count`).

- `internal/apps/vnc/rfb` — чистый протокол RFB без зависимостей от kvmd:
  версии 3.3/3.5/3.7/3.8, security types (`None`, `VNCAuth`, `VeNCrypt`),
  `SecurityResult`/reason, `ServerInit`/pixel format, `ClientEncodings`
  (Tight/JPEG/H264, JPEG quality, pseudo-encodings), QEMU/ContinuousUpdates,
  extended mouse и запись JPEG/Tight/H264/resize/rename/LEDs. Ввод и
  управление передаются в `rfb.Handler`; запись кадров можно вызывать из
  отдельной sender-горутины (защищено мьютексом). Дополнительно доступен
  диагностический Raw. Сетевой слой и аутентификация передаются через
  колбэки/опции, поэтому протокол тестируется на `bytes.Buffer`/`net.Pipe`.
- `internal/apps/vnc` — конфиг `vnc.*`, жизненный цикл сервера, проверка режима
  kvmd (`Auth.Check("", "")`), чтение файла VNCAuth и DES-challenge. Для
  VeNCrypt/Plain callback `UserPass` вызывает `Auth.Check(user, passwd)`.
- VeNCrypt 0.2: версия, список внутренних auth types и выбор клиента.
  При выключенной авторизации kvmd внутри VeNCrypt доступен только
  `VeNCrypt/None`; при включённой — `Plain` и, если настроен файл паролей,
  `VNCAuth`. TLS-варианты предлагаются только при загруженном X.509-сертификате.
- TLS: `crypto/tls` поверх уже принятого `net.Conn` после VeNCrypt TLS Ack,
  `MinVersion=TLS1.2`, deadline из `vnc.server.tls.timeout`. Поддерживаются
  `X509Plain`/`X509VNCAuth`/`X509None`; `TLSPlain`/`TLSVNCAuth`/`TLSNone`
  используют тот же сертификат, потому что anonymous TLS не поддерживается
  (отличие от Python документируется в логе). `vnc.server.tls.ciphers`
  переводится из OpenSSL-имён в `tls.Config.CipherSuites`, группы
  `ALL`/`DEFAULT`/`HIGH` оставляют Go defaults.
- При выключенной авторизации kvmd предлагается `None`; при включённой —
  только `VNCAuth`/`VeNCrypt` (если задан файл паролей или разрешён Plain).
  Для RFB 3.3 None не сопровождается `SecurityResult` — это осознанное отличие
  от Python-сервера, соответствующее спецификации.
- Этапы C1–C4 превращают сервер в реальный прокси. После auth и
  `SetEncodings` клиент получает `rfb.Server`, связанный с app-клиентом:
  открывается kvmd WS (`stream=1`), применяются HID/streamer-параметры,
  запускаются streamer-loop и sender-loop.
- Видео: источники пробуются в порядке H264 memsink → JPEG memsink → HTTP
  `/stream`; кадры складываются в очередь на 10 штук с вытеснением старых.
  Sender ждёт `FramebufferUpdateRequest` или ContinuousUpdates, склеивает
  H264-дельты до keyframe (лимит 4 МиБ), отправляет H264 (50) с reset-флагом
  только от keyframe и не отправляет дельты при разрыве GOP. JPEG уходит как
  JPEG/Tight-JPEG. При смене разрешения отправляется
  DesktopSize pseudo-rect, если клиент его прислал, иначе text-JPEG с просьбой
  переподключиться.
- HID: X11 keysym → `keyboard.Symmap` → evdev; учитываются Shift/AltGr/Ctrl,
  fake Shift для клиентов без Shift-событий; мышь remap’ится в диапазон
  `-32768…32767`, поддерживаются back/forward, колесо и подавление повторов.
  QEMU Key Event переводится через `AT1_TO_EVDEV`; clipboard печатается по
  Alt+Alt+P через `/hid/print`. Rename/LEDs обновляются из WS-событий
  `info.node.host`/`hid.keyboard.leds`.
- `SharedParams` хранит общие width/height/name; при отключении клиента
  закрываются kvmd WS и stream. Магия `/switch` не реализована (вне scope).

## 5. Конкурентность

| Python | Go |
|---|---|
| `asyncio.create_task` | горутина под `context.Context` |
| `aiomulti.AioMpProcess` (HID в отдельном процессе) | горутина + канал команд |
| `aiomulti.AioMpQueue` | буферизованный канал (`chan []byte`) |
| `AioNotifier` | `sync.Cond` / канал-сигнал |
| `aiomulti.AioSharedFlags` | `atomic`/`sync.Mutex` + поле состояния |
| `shield_fg`, `wait_all_short_tasks` | `errgroup` + `WaitGroup` |
| fork для helper'ов | отдельные процессы через `os/exec` |

Поллеры состояния подсистем (`poll_state`) — горутина, публикующая изменения в
broadcast-шину WS.

## 6. Управление внешними процессами

`ustreamer` запускается/перезапускается как дочерний процесс (`internal/aioproc`):
`pre_start_cmd` → процесс → лог stdout → `post_stop_cmd`, с задержками `reset_delay` /
`shutdown_delay` (как в `streamer/runner.py`). Управление — через `exec.CommandContext`
и сигналы.

`nginx`/`janus` — внешние сервисы systemd; демоны (`kvmd-nginx-mkconf`, `kvmd-janus`)
только генерируют конфиг/следят за процессом. Переписывания самих бинарников нет.

## 7. Платформенная изоляция

- `plugins/hid/ch9329` + `plugins/hid/serial` — основной путь для x86.
- `plugins/hid/otg`, `plugins/msd/otg`, `plugins/atx/gpio` — за `//go:build linux && arm*`
  (или отдельный тег `pikvm_otg`), на x86 неактивны.
- Абстракция `BaseHid`/`BaseAtx`/`BaseMsd`/`BaseUserGpioDriver` сохраняет единый API
  для подсистем.

## 8. Обработка ошибок

- Типизированные ошибки (`OperationError`, `IsBusyError`, валидаторы) → одинаковые
  JSON-ответы и коды, что и в Python.
- Паника в горутине-подсистеме не роняет демон: `recover` + логирование + рестарт
  (аналог «deadly task»).

## 9. Сборка

- Один `go build` → статический бинарник (`CGO_ENABLED=0` там, где возможно; cgo только
  для libgpiod/SPI/I2C/PAM на соответствующих платформах).
- Кросс-компиляция под `linux/amd64` из коробки.
- `Makefile` с целями: `build`, `test`, `lint`, `docs`, `run`, `package`.
