# Статус реализации

Актуально на момент завершения **Фазы 0**, HID-части и auth-слоя **Фазы 1**,
info-слоя (`InfoManager`, `GET /info`, WS `info`), streamer'а
(`Params`, `Runner`, `Streamer`, HTTP API и stream-контроллер), снапшотера
(`kvmd.snapshot`), ATX-подсистемы (тип `disabled`; `gpio` — только опции конфига),
MSD-подсистемы (тип `disabled`; `otg` — только опции конфига), **Фазы 2** и
начала **Фазы 3** (dispatcher подкоманд и утилиты `htpasswd`/`totp`/`override`,
общая клиентская база `kvmdclient`/`ustreamer`, keymap/symmap, TCP-утилиты,
media-демон с memsink и VNC-демон, этапы B1–B3 и C1–C4: RFB handshake,
None/VNCAuth, VeNCrypt/TLS, реальный видео- и HID-прокси через kvmd/ustreamer,
а также этап D — живая приёмка VNC на реальном ustreamer/TigerVNC).

## Что уже реализовано

| Пакет / файл | Состояние |
|---|---|
| `cmd/kvmd` | dispatcher: основной демон и подкоманды `htpasswd`/`totp`/`override`/`media`; запуск через `kvmd-*` symlink тоже поддерживается |
| `cmd/genkeymap` | генератор `internal/keyboard/mappings.go` и `keysyms.go` из `keymap.csv`, `keysyms.csv` и `keysym_unicode.csv` |
| `internal/apps/common` | общие config-флаги (`--main-config`, `--override-*`), разрешение конфига с `patch_raw`/`patch_dynamic` |
| `internal/apps/htpasswd` | `kvmd-htpasswd`: `list`/`add`/`set`/`del`, атомарная запись файла, SSHA-512 |
| `internal/apps/totp` | `kvmd-totp`: `init`/`show`/`del`, генерация секрета, otpauth-URI и ASCII QR |
| `internal/apps/override` | `kvmd-override`: `-s key=value`, слияние с сохранением комментариев и проверка результата |
| `internal/config` | загрузка YAML, слияние (main + legacy auth + override.d + override), схема `Option`/`Scheme`/`Section`, `unpack_as`, валидаторы, `patch_raw` (legacy-миграции), dump `-m`/`-M` с hint'ами `HEX`/`OCT`/`INLINED_ITEMS`, `PatchDynamic` для `kvmd.hid`, `kvmd.atx`, `kvmd.msd` и `kvmd.auth` |
| `internal/validators` | базовые, пути, auth, сеть, железо, KVM, HID, ugpio, switch |
| `internal/htserver` | Unix-сокет (+`SO_PASSCRED` на Linux), HTTP-роутинг, JSON-конверт, WS (текст/бинарь), heartbeat, broadcast, access-log в формате `aiohttp.AccessLogger` |
| `internal/htclient` | HTTP/WS-клиент поверх Unix-сокетов: User-Agent, конверт ошибок, `GetResult`/`PostResult`, JSON-события и бинарные кадры |
| `internal/kvmdclient` | типизированный клиент kvmd: `Auth.Check`, `Streamer.GetState`/`SetParams`, `Hid.GetKeymaps`/`Print`/`SetParams`, `Atx.GetState`/`SwitchPower`, `Switch.*`; WS-сессия и `op 1…5` |
| `internal/ustreamer` | HTTP-клиент ustreamer: `/state`, `/snapshot`, `/stream` (`multipart/x-mixed-replace` JPEG), `TempError`/`PermError`, константы форматов |
| `internal/ustreamer/memsink` | клиент `us_memsink_shared_s` (version 11): точный layout, `shm_open`/`mmap`/`flock`, `WaitFrame`, `wants.key`, `drop_same_frames`, x87/binary128 `long double` |
| `internal/apps/media` | `kvmd-media`: HTTP `GET /`, WS `/ws` в pure/обычном режиме, fanout кадров из memsink, очередь 32 кадра и запрос keyframe |
| `internal/apps/vnc` | `kvmd-vnc` (этапы B1–B3, C1–C4, D): None/VNCAuth, VeNCrypt/TLS, RFB 3.3/3.5/3.7/3.8, реальный видео-поток (JPEG/Tight/H264), HID через kvmd WS, clipboard-print, ContinuousUpdates/ExtKeys/ExtMouse, resize/rename/LEDs, text-JPEG и Azbuka04; живая приёмка TigerVNC/ustreamer |
| `internal/apps/vnc/rfb` | протокол RFB: версии, security types, VeNCrypt, ServerInit/pixel format, `ClientEncodings` (JPEG quality, Tight/JPEG/H264 и pseudo-encodings), QEMU/ContUpdates, extended mouse, запись JPEG/Tight/H264/resize/rename/LEDs, строгая проверка encodings и таймаут SetEncodings |
| `internal/network` | `GetListenHost`, TCP-сервер с graceful shutdown, лимитом клиентов, `TCP_NODELAY`/keepalive |
| `internal/keyboard` | `KEYMAP`, `WEB_TO_EVDEV`, `EvdevNames`, `AT1_TO_EVDEV`, `X11_TO_AT1`, `KeysymNames`, модификаторы, парсер keymap-файлов и `Symmap`, `TextToKeyEvents` |
| `internal/mouse` | диапазоны, кнопки, нормализация |
| `internal/plugins/hid` | интерфейс `BaseHid`, общий `Base`: диапазоны мыши, джитглер, ignore-keys, squash дельт, poll/trigger состояния |
| `internal/plugins/hid/ch9329` | `Chip`/`ChipConnection` (кадры `57 AB …`, checksum, LED/ошибки), `Keyboard`, `Mouse`, `Plugin` (горутина + очередь команд + backoff) |
| `internal/plugins/hid/registry` | выбор плагина по `kvmd.hid.type` и динамические опции |
| `internal/plugins/atx` | интерфейс `BaseAtx`, ошибки `AtxDisabledError` (400) и `AtxIsBusyError` (409), заглушка `disabled`, опции `gpio`, реестр плагинов |
| `internal/plugins/msd` | интерфейс `BaseMsd`, reader/writer-абстракции, ошибки `MsdDisabledError` (400) и `MsdIsBusyError` (409), заглушка `disabled`, опции `otg`, реестр плагинов |
| `internal/plugins/auth` | `BaseAuthService`, `htpasswd` (SSHA-512/256, `$6$`/`$5$`/`$apr1$`/`$1$`, bcrypt), `forbidden`, реестр плагинов и динамические опции |
| `internal/apps/kvmd` | каркас демона: `/ws`, HID HTTP/WS API, `/atx*`, `/msd*`, `/auth/*`, `/info`, `/streamer*`, `GET /log` (journalctl), `GET /export/prometheus/metrics`, `AuthManager`, stream-контроллер, периодический снапшотер, broadcast `hid`/`atx`/`msd`/`info`/`streamer`/`clients`, poll состояния |
| `internal/apps/kvmd/info` | `InfoManager` и субменеджеры `system`, `auth`, `meta`, `extras`, `health`, `uptime`, `node`, `fan`; legacy-агрегация `hw` |
| `internal/apps/kvmd/streamer` | `Params`, `Runner` и ядро `Streamer`: параметры/лимиты/features, запуск и супервизия `ustreamer`, `/state`, snapshot/preview, `TriggerState`/`PollState` |
| `internal/apps/kvmd/testdata/golden` | golden-срез №1: эталоны Python (`http/*.json`, `ws/*.json`), capture-харнесс в Docker, `golden_test.go` (build tag `golden`) |
| `internal/tools`, `internal/env`, `internal/logging`, `internal/aioproc`, `internal/aiotools` | базовые утилиты |
| `internal/fsnotify` | обёртка над `fsnotify` (аналог `inotify.py`): watch, series, restart-события; рантайм-потребителей пока нет |
| `internal/version` | версия `4.234` |
| `deploy/` | Compose-стек `pikvm` + `web`, multi-stage Dockerfile'ы (Go, ustreamer v6.67, s6-overlay), entrypoint с обязательными `KVMD_PASSWORD`/`VNC_PASSWORD`, USC, CH9329 и маппингом устройств |
| `third_party/pikvm-v4.234/` | вендоренный frontend/конфиги/extras/keymaps из тега `pikvm/kvmd` v4.234 |
| `docs/` | проектная документация |

### HID API

Реализованы эндпоинты (конверт `{"ok":true,"result":{...}}`):

- `GET /hid`, `POST /hid/set_params`, `POST /hid/set_connected`, `POST /hid/reset`,
  `GET /hid/inactivity`, `GET /hid/keymaps`, `POST /hid/print`;
- `POST /hid/events/send_shortcut|send_key|send_mouse_button|send_mouse_move|send_mouse_relative|send_mouse_wheel`.

WebSocket:

- бинарные `op` 1…5 (клавиша, кнопка, абсолютное/относительное движение, колесо);
- текстовые события `key`, `mouse_button`, `mouse_move`, `mouse_relative`, `mouse_wheel`;
- при подключении отправляются `loop`, `hid`, `hid_keymaps`; изменения состояния HID
  рассылаются как `{"event_type":"hid", ...}`.

### ATX

Реализован интерфейс `internal/plugins/atx` и API:

- `GET /atx` — состояние `enabled`/`busy`/`acts`/`leds`;
- `POST /atx/power?action=on|off|off_hard|reset_hard&wait=0|1`;
- `POST /atx/click?button=power|power_long|reset&wait=0|1`;
- ошибки: `AtxDisabledError` → 400, `AtxIsBusyError` → 409 (через
  `ErrorName()`/`StatusCode()` в общем конверте).

В рантайме доступен только тип `disabled`: он отдаёт выключенное состояние и
отклоняет операции с `ATX is disabled`. При подключении WS клиент получает
событие `atx`, изменения рассылаются из общего поллера.

Тип `gpio` пока не реализован: для него объявлены динамические опции
(`device`, пины LED/switch, `click_delay`, `long_click_delay`), поэтому
`kvmd -m`/`kvmd -M` корректно разрешают и дампят такой конфиг, но запуск
демона с `kvmd.atx.type: gpio` завершается ошибкой «not implemented».

### MSD

Реализован интерфейс `internal/plugins/msd` (включая reader/writer-абстракции) и API:

- `GET /msd` — состояние `enabled`/`online`/`busy`/`storage`/`drive`;
- `POST /msd/set_params` (`image`, `guess`, `cdrom`, `rw`, remote URL),
  `set_connected`, `remove`, `reset`;
- `GET /msd/read`, `POST /msd/write`, `POST /msd/write_remote`;
- ошибки: `MsdDisabledError` → 400, `MsdIsBusyError` → 409 (через
  `ErrorName()`/`StatusCode()` в общем конверте).

В рантайме доступен только тип `disabled`: состояние выключено, все операции
отклоняются с `MSD is disabled`. При подключении WS клиент получает событие
`msd`, изменения рассылаются из общего поллера.

Тип `otg` пока не реализован: для него объявлена опция `remount_cmd`, поэтому
`kvmd -m`/`kvmd -M` корректно разрешают и дампят такой конфиг, но запуск
демона с `kvmd.msd.type: otg` завершается ошибкой «not implemented».
Стриминг образов появится вместе с `otg`.

### Auth

Реализованы `AuthManager` и `AuthApi`:

- `POST /auth/login` (form: `user`, `passwd`, `expire`, `redirect`), `POST /auth/logout`,
  `GET /auth/check`;
- cookie `auth_token` (`HttpOnly`, `SameSite=Strict`), редирект на `allow_redirects`;
- цепочка проверки `X-KVMD-User`/`X-KVMD-Passwd` → cookie-токен → HTTP Basic → USC;
- коды `401` (нет учётных данных) и `403` (неверные данные/истёкший токен);
- сессии: глобальный `expire`, пользовательский `expire`, `extend` через открытый WS
  (`start_ws_session`/`stop_ws_session` на `OnOpen`/`OnClose`);
- TOTP: последние 6 цифр пароля, окно ±1, секрет из `kvmd.auth.totp.secret.file`;
- internal/external бэкенды: `htpasswd` и `forbidden`, `force_users`, USC `uid → user`;
- `patch_dynamic` подмешивает опции `kvmd.auth.internal` и `kvmd.auth.external`.

### Info

Реализованы `InfoManager` и `GET /info`:

- субменеджеры `system` (kvmd/streamer/kernel/platform), `auth`, `meta`, `extras`,
  `health`, `uptime`, `node`, `fan`;
- `GET /info` с query `fields` (CSV) и `legacy` (по умолчанию `true`);
  legacy-режим пересобирает `hw` из `health` и `platform`, как Python-версия;
- валидатор `validators.InfoFields` ограничивает поля набором
  `system|auth|meta|extras|health|uptime|node|fan|hw`;
- при подключении WS клиент получает полное состояние `info`; поллеры
  субменеджеров рассылают частичные обновления `{"event_type":"info", ...}`
  по полю, состояние перечитывается по триггеру/таймеру.

### Streamer

Реализовано ядро `internal/apps/kvmd/streamer` (без HTTP/WS-обвязки):

- `Params` — `quality`/`resolution`/`desired_fps`/`h264_bitrate`/`h264_gop`,
  features, limits, clamp, `SetParams` с проверкой лимитов и доступных разрешений;
  `GetApplied` мержит ответ `ustreamer /state` и игнорирует битый ответ;
- `Runner` — `pre_start_cmd` → процесс → лог stdout/stderr → backoff 1 с и рестарт,
  `post_stop_cmd`, отложенная остановка через `shutdown_delay`, подстановка
  `{unix}`/`{quality}`/… в команды;
- `Streamer` — `GetState` (`features`, `limits`, `params`, `applied`, `streamer`,
  `snapshot`), `TakeSnapshot`/`RemoveSnapshot`, preview JPEG с сохранением
  пропорций и перекодировкой, `TriggerState`/`PollState` с гранулярностью
  `full`/`params`/`streamer`/`snapshot`.

HTTP/WS-обвязка:

- `GET /streamer`, `GET`/`DELETE /streamer/snapshot`,
  `POST /streamer/set_params`, `POST /streamer/reset`;
- snapshot поддерживает `save`, `load`, `allow_offline`, `preview`,
  `preview_max_width`, `preview_max_height`, `preview_quality`;
- WS-события `streamer` и `clients` (`{"count": N}`);
- stream-контроллер запускает `ustreamer` при наличии WS-клиентов с `stream=1`,
  `kvmd.streamer.forever` или во время периодического снапшота, останавливает
  после ухода клиентов, применяет `set_params` и делает рестарт по
  `/streamer/reset`.

### Snapshoter

Реализован `internal/apps/kvmd/snapshoter.go` — периодические снапшоты, аналог
`kvmd/apps/kvmd/snapshoter.py`:

- интервалы `kvmd.snapshot.idle_interval`/`live_interval` (если задан один,
  второй наследует его значение; оба `0` отключают задачу);
- для idle-снапшота выполняется wakeup: клавиша `wakeup_key` (через
  `WEB_TO_EVDEV`), движение мыши `wakeup_move` и ожидание `online_delay`;
- `TakeSnapshot(save=true, load=false, allow_offline=false)` с ретраями
  (`retries`/`retries_delay`); offline и ошибки соединения ретраятся одинаково;
- флаг `Snapshoting()` удерживает `ustreamer` в stream-контроллере, пока
  снапшот в полёте;
- собственного HTTP/WS API нет.

### Клиентская база Фазы 3

Реализованы общие пакеты, на которых построены media и VNC:

- `internal/kvmdclient` — типизированный клиент Unix-сокета kvmd. Повторяет
  `kvmd/clients/kvmd.py`: `auth.check` (400/401/403 → `false`), `streamer`,
  `hid` (включая `print` с `limit`/`keymap`), `atx` (409 → `false`), `switch`,
  а также WS-сессию с `stream=0|1`, чтением событий и отправкой `op 1…5`
  (клавиша, кнопка, абсолютное/относительное движение, колесо);
- `internal/ustreamer` — HTTP-клиент ustreamer: `GET /state`, `GET /snapshot`,
  `GET /stream?extra_headers=1` с разбором `multipart/x-mixed-replace` на JPEG-
  кадры; ошибки разделены на временные (`StreamerTempError`) и постоянные
  (`StreamerPermError`), есть константы `V4L2_PIX_FMT_*`;
- `internal/keyboard` — порт `keyboard/keysym.py` и `keyboard/printer.py`:
  `BuildSymmap`/`ParseSymmap`, `ResolveKeysym`, `KeysymForRune`, приоритет
  записей файла раскладки над встроенным `X11_TO_AT1`, `addupper`, проверка
  модификаторов, `TextToKeyEvents`. Таблицы `X11_TO_AT1`/`AT1_TO_EVDEV` и
  keysym-таблицы генерируются `cmd/genkeymap`;
- `internal/network` — `GetListenHost` (IPv6 `::` при доступности, иначе
  `0.0.0.0`), TCP-сервер с `context`, graceful shutdown, лимитом клиентов и
  опциями `TCP_NODELAY`/keepalive.

Тесты: fake Unix-сокет для kvmd-клиента, fake ustreamer с multipart-потоком,
unit-тесты парсера раскладок/keysym/printer и TCP-эхо.

### Media

Реализован `internal/apps/media` + подкоманда `kvmd media`/`kvmd-media` —
аналог `kvmd/apps/media/server.py`:

- memsink-клиент `internal/ustreamer/memsink`:
  - ABI `us_memsink_shared_s` версии 11: `sizeof == 176`, data с offset 176,
    magic `0xCAFEBABECAFEBABE`;
  - `shm_open` через `/dev/shm`, `mmap`, `flock` с `lock_timeout`/`wait_timeout`;
  - `WaitFrame(keyRequired)` обновляет `client_magic`/`last_client_ts` при
    каждом захвате блокировки, пропускает неизменившийся `id`, поддерживает
    `drop_same_frames` и выставляет `wants.key`;
  - размер data по суффиксу объекта: `jpeg` — 4 MiB, `h264` — 2 MiB,
    `raw` — 3840×2160×3;
  - `long double` кодируется как x87 80-bit на x86_64 и как IEEE binary128 на
    aarch64 (обе раскладки дают `sizeof == 176`); golden-векторы x87 лежат в
    `testdata/longdouble.json`;
- HTTP `GET /` отдаёт `{"media":{"video":{...}}}` только для форматов с
  непустым `media.memsink.<fmt>.sink`; для `h264` `profile_level_id`
  извлекается из SPS первого keyframe (Annex-B) и отсутствует до него;
- WS `/ws`:
  - `?video=jpeg|h264` — pure-режим: только сырые binary-кадры, без события
    `media`, `op 0` игнорируется;
  - без `video` — событие `media` при подключении, кадры `op 1` + key-byte +
    data, `op 0` → `op 255`, текстовый `start` переключает формат;
  - `op 1` запрашивает keyframe для diff-формата (H264);
- fanout: один reader на формат, очередь клиента 32 кадра; переполнение
  очищает очередь и выставляет `keyRequired`, H264 delta-кадры не отправляются
  до keyframe; при отсутствии клиентов JPEG-sink не открывается, а H264-reader
  работает, чтобы получить SPS и отдать `profile_level_id` при подключении;
- `GET`/WS не требуют авторизации, как и Python media (Unix-сокет).

Тесты: layout/ABI, x87 и binary128 golden, Linux shm-тесты, API/fanout,
Linux-интеграция «fake shm-writer → media → WS-клиент». На macOS запускаются
layout/x87/API/fanout, Linux-специфичные тесты прогоняются в Docker на
`linux/amd64` и `linux/arm64`.

Пример конфига и запуска:

```yaml
media:
  memsink:
    jpeg:
      sink: "kvmd::ustreamer::jpeg"
    h264:
      sink: "kvmd::ustreamer::h264"
```

```bash
kvmd-media --run          # или kvmd media --run
```

В VAAPI-оверлее sink называется `kvmd::ffmpeg::h264`; его публикует
`kvmd-h264`, а читают `kvmd-media` и `kvmd-vnc`.

### VNC

Реализован `internal/apps/vnc` + подкоманда `kvmd vnc`/`kvmd-vnc` (этапы B1–B3 и C1–C4):

- TCP-сервер из `internal/network`: `vnc.server.host/port/max_clients/no_delay`
  и keepalive (`idle`/`interval`/`count` через `SetKeepAliveConfig`);
- RFB handshake: сервер предлагает `RFB 003.008\n`, принимает 3.3/3.5/3.7/3.8
  (3.5 трактуется как 3.3);
- security types:
  - `None` — только если `kvmdclient.Auth.Check("", "")` вернул `true`
    (в kvmd выключена авторизация);
  - `VNCAuth` — если `vnc.auth.vncauth.enabled`; пароли читаются из
    `vnc.auth.vncauth.file` (поддерживается старый формат `passwd -> note`),
    проверка выполняется DES-challenge без обращения к kvmd;
  - `VeNCrypt` (0.2) — если `vnc.auth.vencrypt.enabled`:
    - `VeNCrypt/None` — при выключенной авторизации kvmd;
    - `VeNCrypt/Plain` — user/password через `kvmdclient.Auth.Check`;
    - `VeNCrypt/VNCAuth` — DES-challenge по файлу VNCAuth;
    - `X509Plain`/`X509VNCAuth`/`X509None` — TLS с сертификатом из
      `vnc.server.tls.x509.{cert,key}`, `MinVersion=TLS1.2`;
    - `TLSPlain`/`TLSVNCAuth`/`TLSNone` — также работают с этим же
      сертификатом (anonymous TLS не поддерживается — осознанное ограничение,
      в лог пишется предупреждение о девиации от Python);
    - если сертификат не задан или не читается, TLS-варианты не предлагаются;
- `vnc.server.tls.ciphers`: `ALL`/`DEFAULT`/`HIGH` → Go defaults, явные
  OpenSSL-имена маппятся в `tls.Config.CipherSuites`, незнакомые токены
  логируются и игнорируются; `vnc.server.tls.timeout` ставит deadline на TLS
  handshake;
- матрица типов как в Python: при выключенной авторизации kvmd предлагаются
  только None-варианты (`None`, `VeNCrypt/None`), при включённой — `VNCAuth`
  и/или `VeNCrypt/Plain`/`VeNCrypt/VNCAuth`;
- для RFB 3.3 None не отправляется `SecurityResult` (по спецификации), для
  VNCAuth — отправляется; reason при отказе пишется только в 3.8+;
- `ServerInit`: размер и имя берутся из общего `SharedParams` (по умолчанию
  800×600, `PiKVM`), 32bpp TrueColor;
- `SetEncodings` обязателен: клиент должен прислать Tight или JPEG и один из
  pseudo-encodings качества JPEG, иначе соединение закрывается; без
  `SetEncodings` за 5 секунд соединение также закрывается. Диагностический Raw
  остаётся только в опции `AllowRaw` для unit-тестов;
- поддерживаются `RESIZE` (-223), `RENAME` (-307), `LEDS_STATE` (-261),
  `EXT_KEYS` (-258), `EXT_MOUSE` (-316), `CONT_UPDATES` (-313), Tight-JPEG (7),
  JPEG (21) и H264 (50); pseudo-rect для ContUpdates/ExtKeys/ExtMouse
  отправляются сразу после `SetEncodings`;
- main loop: `SetPixelFormat`, `SetEncodings`, `FramebufferUpdateRequest`,
  `KeyEvent`, `PointerEvent` (+ extended кнопки), `ClientCutText`,
  `EnableContinuousUpdates` (150) и QEMU Extended Key Event (255); вместо
  игнорирования ввода вызываются хуки `rfb.Handler`;
- HID: после auth и `SetEncodings` открывается kvmd WS (`stream=1`),
  применяются `hid.set_params(mouse_output)` и
  `streamer.set_params(quality, desired_fps)`. Keysym → evdev через `Symmap`,
  отслеживание Shift/AltGr/Ctrl, fake Shift для JUMP; мышь remap в
  `-32768…32767`, left/right/middle/back/forward, колесо с `vnc.scroll_rate`,
  подавление неизменившихся событий; QEMU AT1 → evdev; Alt+Alt+P печатает
  clipboard через `/hid/print`;
- видео: порядок источников H264 memsink → JPEG memsink → HTTP `/stream`,
  очередь на 10 кадров с вытеснением старых, coalescing H264-дельт и ожидание
  keyframe. JPEG отправляется как JPEG при поддержке клиентом, иначе Tight-JPEG;
  текстовые кадры («Waiting for stream …», «Resolution changed …») рендерятся
  шрифтом Azbuka04 (20 px, отступ 20×20). Resize уходит pseudo-rect при
  поддержке RESIZE, иначе клиент получает текст с просьбой переподключиться;
- `RENAME` обновляется из WS-события `info.node.host`, `LEDS_STATE` — из
  `hid.keyboard.leds`; при отключении клиента закрываются kvmd WS и HTTP/stream
  (memsink закрывается через `Close`).

Тесты: unit RFB (версии, security types, VeNCrypt, OpenSSL cipher list,
ServerInit, таблица encodings и JPEG quality, Tight length, pseudo-rect,
QEMU/extended mouse, таймаут SetEncodings), DES golden-вектор, unit
видео-пайплайна (очередь, coalescing, text-JPEG), fake WS и fake HTTP
multipart-streamer, race-тест конкурентной отправки в WS, H264+resize,
интеграционный E2E (None/VNCAuth/VeNCrypt/TLS, реальный JPEG-поток, клавиши,
мышь, колесо, extended buttons, clipboard-print, rename/LEDs/ContUpdates).
Для TLS используется самоподписанный сертификат и Go TLS-клиент.

Живая приёмка (этап D, 2026-11-12): `scripts/vnc-acceptance.sh` +
`make vnc-live` поднимает изолированный стек (ffmpeg testsrc2 →
v4l2loopback → реальный ustreamer → Go kvmd → Go kvmd-vnc) и проверяет
TigerVNC 1.13.1 под Xvfb. Пройдены None/VNCAuth/VeNCrypt/Plain/X509Plain,
Tight/JPEG/H264, resize/rename/LEDs/ContUpdates, несколько клиентов,
реконнекты и закрытие memsink. Подробная матрица и ограничения —
в [vnc-acceptance.md](vnc-acceptance.md).

При приёмке исправлены: поддержка memsink ABI v7/v8 (ustreamer 6.55/6.56–6.61)
и v11,
fallback с offline H264 sink, JPEG-only клиенты с quality, проброс
credentials в kvmd HTTP/WS после VeNCrypt/Plain, synthetic Shift, ломавший
Alt+Alt+P.

Ограничения этапа: anonymous TLS не поддерживается (`TLS*` используют
X.509-сертификат); магия `/switch` (стрелки/цифры) не реализована — это
вне scope, Alt+Alt+P поддерживается. VNCAuth использует USC для доступа к
kvmd (как Python), VeNCrypt/Plain и X509Plain прокидывают credentials явно.

### Логи

Реализован `internal/apps/kvmd/logreader.go` + `logapi.go`:

- `GET /log?seek=<сек>&follow=0|1` — потоковый `text/plain` с записями
  `[YYYY-mm-dd HH:MM:SS unit] --- message`;
- по умолчанию источник — `journalctl --output=json --priority=debug --boot --unit 'kvmd*'`;
- в Docker `kvmd.log_reader.s6_dir` указывает на журнал `s6-log`. Он поддерживает
  историю, `seek` и чтение новых записей при ротации в режиме `follow`;
  `seek` транслируется в `--since "<N> seconds ago"`, `follow` — в `--follow`;
- при `kvmd.log_reader.enabled=false` эндпоинт отвечает `400`
  `LogReaderDisabledError`;
- golden не покрывает (в capture-контейнере нет journald), есть unit-тесты на
  разбор JSON, аргументы и ошибки.

### Утилиты и подкоманды

`cmd/kvmd` теперь является dispatcher'ом. Поддерживаются оба варианта запуска:

```bash
kvmd htpasswd list
kvmd-totp show            # symlink на kvmd (make build создаёт его)
```

`kvmd-htpasswd` повторяет поведение Python-утилиты: `list`, `add`, `set`, `del`,
`-i/--read-stdin`, `-q/--quiet`, атомарная замена файла с сохранением режима.
Новые пароли пишутся как `{SSHA512}` с случайной солью.

`kvmd-totp` поддерживает `init`, `show`, `del`, `-f/--force`, `-n/--name`;
секрет — base32, для `show` печатаются otpauth-URI и ASCII QR-код.

`kvmd-override -s key=value ...` собирает вложенный override, сохраняет
комментарии существующего YAML, проверяет итоговый конфиг и только после этого
атомарно заменяет файл.

### Access log

Реализован `internal/htserver/access_log.go` — рендерер строки
`kvmd.server.access_log_format` по правилам `aiohttp.AccessLogger`:

- директивы `%%`, `%a`, `%t`, `%P`, `%r`, `%s`, `%b`, `%T`, `%Tf`, `%D`,
  `%{X}i`, `%{X}o`, `%{X}e`; неизвестные директивы печатаются как есть;
- `%P` переопределён на auth-info запроса (`user (xhdr)`, `user (token)`,
  `- (token)`, `user (basic)`, `user[uid] (unix)`), как в Python;
- на каждый запрос middleware пишет ровно одну строку `logger.Info(line)`;
- формат по умолчанию совпадает с `kvmd/apps/_scheme.py`.

### Prometheus metrics

Реализован `GET /export/prometheus/metrics` (`exportapi.go`):

- текстовый формат Prometheus: `# TYPE … gauge`, `name value`, пустая строка;
- метрики ATX (`pikvm_atx_enabled`, `pikvm_atx_power`) и info
  (`pikvm_hw_*`, `pikvm_fan_*`), рекурсивное разворачивание state;
- gpio-метрики не отдаются (ugpio вне scope);
- `kvmd.prometheus.auth.enabled=false` делает эндпоинт неаутентифицируемым;
- `GET /export/prometheus/metrics` покрыт golden-сценарием `base`
  (`text/plain`; волатильные значения `pikvm_hw_{cpu,mem,temp,uptime}_*`
  нормализуются, `pikvm_atx_*`/`pikvm_fan_*` и имена метрик сравниваются строго).

### Golden-тесты

Срез №1 покрывает реализованные подсистемы (HID, auth, info, streamer, ATX
`disabled`, MSD `disabled`, Prometheus metrics) без железа. Канон снимается с
Python `kvmd` в лёгком Docker-образе
(`testdata/golden/capture/Dockerfile`) с детерминированным конфигом и
fake-`/proc`/`/sys`; Go-тест запускает демон с тем же конфигом и сравнивает
ответы после нормализации волатильных полей. Подробности и список найденных
расхождений — в [testdata/golden/README.md](../internal/apps/kvmd/testdata/golden/README.md).

```bash
make golden            # Go против эталонов Python
make golden-capture    # пересъёмка эталонов (нужен Docker и ../kvmd)
```

Обычный `go test ./...` golden-тесты не запускает (build tag `golden`), для них
есть отдельная цель и отдельный job в `.github/workflows/golden.yml`.

## Утилиты `ngxmkconf`, `edidconf` и `swapfiles`

`kvmd-nginx-mkconf [--print] INPUT OUTPUT` использует штатные параметры
KVMD и рендерит шаблон через Python 3 с Mako. Пакет `python3-mako` есть
в backend-образе. Для запуска команды после локальной сборки нужно
установить Mako для используемого `python3`.

`kvmd-edidconf` реализован: hex/bin и stdin/stdout, редактор полей,
CEA-аудио, пресеты, импорт OUT2 и применение через `v4l2-ctl`.
Преобразования проверяются по эталонам Python; вызовы устройства —
через подставной исполнитель. Проверка на физическом видеозахвате остаётся отдельной приёмкой.

`kvmd-helper-swapfiles` реализован через Linux `renameat2(RENAME_EXCHANGE)`.

## Вне scope

По решению для этого проекта не реализуется:

- `kvmd-oled`, `kvmd-watchdog`, `kvmd-localhid` — OLED-дисплей, RTC watchdog
  и ввод с локальных устройств не требуются.
- `/switch` (KVM-свитч: `chain`/`device`/`proto`/`state`/`storage`, EDID и цвета
  портов) — **не требуется**.
- IPMI (`internal/apps/ipmi`): RMCP/RMCP+, RAKP и SOL — эмуляция BMC для
  `ipmitool` и IPMI-ориентированной инфраструктуры. Для простого подключения к
  x86 не требуется: видео/ввод идут через VNC/HID, питание — через ATX.
- `/gpio*` (ugpio): `UserGpio` и все драйверы, а также `patch_dynamic` для
  `kvmd.gpio` — универсальная панель кнопок/индикаторов не нужна.
- HID `serial` (`_mcu`) — запасной serial→HID-бэкенд не требуется.
- HID `otg`/`bt`/`spi` — альтернативные HID-бэкенды не требуются.
- ATX `gpio` — реальное реле питания (libgpiod/`AioExclusiveRegion`/`AioReader`);
  остаются тип `disabled` и опции конфига для дампа.
- MSD `otg` — реальное OTG-хранилище, стриминг образов и NBD (нужен USB OTG
  device-режим, которого нет на x86); остаются тип `disabled` и опции конфига.
- `info/fan` возвращён в scope по запросу пользователя и реализован.
- `alerts` — донат-баннер (`GET /alerts`, `POST /alerts/ack`, WS `alerts`);
  зависит от `kvmd-pst` и в проекте не нужен.
- `api/redfish` (`/redfish/v1`, root/atx/msd) — DMTF Redfish-интеграция не
  требуется.
- `NBD`, `PST`, `pstrun` — нужны только для MSD `otg`, switch и alerts,
  которые уже вне scope.
- `swctl` — управление KVM-свитчем не требуется.
- `janus` / WebRTC — исключены из штатного Docker-стека.
- Helper `remount` — обслуживает PST/OTG; `swapfiles` остаётся в плане.
- Внешние auth-бэкенды `http`/`ldap`/`pam`/`radius`/`onetime`; остаются
  `htpasswd` и `forbidden`.

## Сборка и проверка

```bash
make build        # bin/kvmd + symlinks kvmd-htpasswd/kvmd-totp/kvmd-override/kvmd-media
make gen          # перегенерировать internal/keyboard/mappings.go
make test         # go test ./...
make lint         # gofmt + go vet
make vnc-live     # живая приёмка VNC (ustreamer + TigerVNC, см. docs/vnc-acceptance.md)
make vnc-live-container VNC_ADDR=host:5900 VNC_PASS=...  # live-тесты против запущенного контейнера
make golden       # golden-тесты Python ↔ Go (не входит в go test ./...)
make golden-capture  # пересъёмка эталонов из Python (Docker + ../kvmd)
make docker-config   # проверка deploy/compose.yaml
make docker-up       # сборка и запуск pikvm + web (нужен deploy/.env)
make docker-logs     # логи обоих сервисов
```

### Контейнерное развёртывание

Стек в `deploy/`: all-in-one backend (`kvmd`, `kvmd-vnc`, `kvmd-media`,
`ustreamer` v6.67 + s6-overlay) и отдельный nginx с frontend v4.234. Сервисы
общаются через общий том `/run/kvmd`, наружу открыты HTTP/80 и VNC/5900.
`KVMD_PASSWORD` и `VNC_PASSWORD` обязательны; Janus/WebRTC и noVNC не входят.
Полная инструкция — [docker.md](docker.md).

## Запуск с эталонным конфигом (для разработки)

```bash
go run ./cmd/kvmd \
  --main-config ../kvmd/configs/kvmd/main/v4plus-hdmi-rpi4.yaml \
  --legacy-auth-config /nonexistent \
  --override-dir /nonexistent \
  --override-config /nonexistent \
  -M
```

Для запуска сервера нужен каталог для сокета и `--run`. Пример override для CH9329
(на x86 обычно `/dev/ttyUSB0`):

```bash
mkdir -p /tmp/kvmd
cat > /tmp/kvmd/override.yaml <<'EOF'
kvmd:
    hid:
        type: ch9329
        device: /dev/ttyUSB0
    server:
        unix: /tmp/kvmd/kvmd.sock
EOF
go run ./cmd/kvmd \
  --main-config ../kvmd/configs/kvmd/main/v4plus-hdmi-rpi4.yaml \
  --legacy-auth-config /nonexistent --override-dir /nonexistent \
  --override-config /tmp/kvmd/override.yaml --run
```

Проверка WS: подключиться к `/tmp/kvmd/kvmd.sock` (путь `/ws`) — на вход приходит
событие `loop`, затем `hid`, `hid_keymaps`, полное `info`, а также `streamer`
и `clients`; текстовый `ping` даёт `pong`, бинарный `op=0` даёт `op=255`.

Проверка HID, info и streamer API:

```bash
curl --unix-socket /tmp/kvmd/kvmd.sock http://localhost/hid
curl --unix-socket /tmp/kvmd/kvmd.sock http://localhost/hid/keymaps
curl --unix-socket /tmp/kvmd/kvmd.sock http://localhost/info
curl --unix-socket /tmp/kvmd/kvmd.sock 'http://localhost/info?legacy=0&fields=node,uptime'
curl --unix-socket /tmp/kvmd/kvmd.sock http://localhost/streamer
curl --unix-socket /tmp/kvmd/kvmd.sock -X POST 'http://localhost/streamer/set_params?desired_fps=25'
curl --unix-socket /tmp/kvmd/kvmd.sock 'http://localhost/streamer/snapshot?save=1' -o snapshot.jpg
```

## Известные отклонения

- `internal/env` читает префиксы `PIKVMGO_ETC_PREFIX`, `PIKVMGO_SYSFS_PREFIX`,
  `PIKVMGO_PROCFS_PREFIX` (по умолчанию пустые). Это тестовый хук для golden-среза,
  аналог `testenv/env.py` в Python.
- `info.hw.health` по-прежнему считает CPU/память по `/proc` вместо psutil;
  golden-тесты сравнивают эти значения как числа, а не абсолютные величины.
- На macOS `SO_PASSCRED` недоступен (заглушка в `listen_other.go`); USC-авторизация
  работает только на Linux.
- Если файл TOTP-секрета отсутствует, TOTP считается выключенным (в Python это была
  бы ошибка чтения); пустой файл также означает «TOTP выключен».
- Внешние auth-бэкенды (`http`/`ldap`/`pam`/`radius`/`onetime`) пока не реализованы.
- `htpasswd`: legacy DES-crypt-хэши (13 символов без префикса) не поддерживаются
  (Python/passlib их проверяет); при миграции таких файлов пароли нужно
  перегенерировать через `kvmd-htpasswd set`. Plaintext-схема passlib (последний
  fallback) воспроизведена. Go дополнительно принимает bcrypt и LDAP-хэши
  `{SSHA}/{SMD5}/{SHA256}/{SHA512}/{MD5}`, которые Python-контекст KVMD не
  использует (расширение в сторону большей совместимости с чужими файлами).
- В access-log `%b` — размер тела ответа (`gin.ResponseWriter.Size`), тогда как
  `aiohttp.AccessLogger` печатает все записанные байты вместе с заголовками;
  остальные директивы и формат строки совпадают.
- Динамические опции подмешиваются для `kvmd.hid` и `kvmd.auth`; для
  `otg`/`serial`/`spi`/`bt` используется общий набор HID-опций, а в рантайме
  поддерживается только `ch9329`.
- `POST /hid/print` теперь использует полноценный `Symmap`: парсер файла
  раскладки, `Shift`/`AltGr`, встроенный `X11_TO_AT1` и Unicode→keysym. Кэш
  раскладок — по `mtime`/размеру, до 10 файлов, как в Python.
- `info/fan` проверяет systemd-службу через `systemctl show` и читает `/state`
  через Unix-сокет. Без systemd или пути сокета — `monitored=false`; при
  недоступном сокете отслеживаемой службы — `monitored=true`, `state=null`.
  WS игнорирует изменения только `service.now_ts`, явный trigger форсирует событие.
- `info/extras` не читает systemd-статус: при наличии `daemon` выставляет
  `enabled=false`, `started=false`; `port` резолвится из конфига.
- `info/health` считает `cpu.percent` по `/proc/stat` и память по `/proc/meminfo`
  вместо psutil (значения могут незначительно отличаться от Python-версии).
- `info/system.streamer` запускает `--version`/`--features` через `os/exec` с
  таймаутом; при отсутствии бинарника `version` пустой, `features` пустые.
- Роутер — `gin` (по решению заказчика): ~57 модулей в графе зависимостей, сборка
  требует Go 1.26+.
- Preview снапшота масштабируется nearest-neighbour средствами Go, а не LANCZOS
  как PIL: размеры/пропорции и JPEG-качество совместимы, но пиксельная
  интерполяция может отличаться.
- `PollState` пока не устанавливает обработчик `SIGUSR2` (в Python он форсирует
  обновление `streamer`); триггеры `TriggerState`/`SetParams` работают.
- Memsink поддерживает ABI v7/v8 (`sharedSize=144`, `key_requested`: ustreamer
  6.55 пишет v7, 6.56–6.61 — v8, PiKVM-образы встречаются на обоих) и v11
  (`sharedSize=176`, `client_magic`/`wants`, 6.63+); layout определяется по
  version/размеру shm-объекта. Промежуточный ABI v10 (ustreamer 6.62) не
  поддерживается.
- Go VNC принимает JPEG (encoding 21) вместе с quality; Python-версия отдаёт
  только Tight. Tight-поведение и quality совпадают.
- VNCAuth не даёт пары user/password для kvmd, поэтому HID/streamer/WS идут
  через USC (Unix-socket peer credentials), как в Python. Пользователь
  `kvmd-vnc` должен быть разрешён в `kvmd.auth.usc.users`/`usc.groups`.
- H264 на x86-стенде проверен через synthetic memsink writer: у ustreamer
  6.55 нет доступного H264-энкодера (`vicodec` — только FWHT). Hardware-H264
  нужно повторно проверить на PiKVM.
- Живая приёмка ввода выполнена с fake CH9329 PTY: физический
  `/dev/ttyUSB0` не ответил на GET_INFO. Для проверки на target использовать
  `HID_MODE=real` (PTY-прокси) после подключения чипа.
