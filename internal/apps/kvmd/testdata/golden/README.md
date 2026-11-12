# Golden API tests (Python ↔ Go)

Эталоны в этом каталоге снимаются **только с Python-реализации kvmd** и
сравниваются с ответами Go-демона. Тесты живут в
`internal/apps/kvmd/golden_test.go` за build-тегом `golden`, поэтому обычный
`go test ./...` их не запускает.

## Что покрыто (срез №1)

HTTP (`http/<scenario>/*.json`) — статус, заголовки (`content-type`,
`location`, `set-cookie`) и канонический JSON:

- `/hid`, `/hid/inactivity`, `/hid/keymaps`, `/hid/set_params`,
  `/hid/set_connected`, `/hid/reset`, `/hid/events/*`;
- `/atx`, `/atx/power`, `/atx/click` (успешное состояние, `400`
  `AtxDisabledError`, ошибки валидаторов `action`/`button`);
- `/msd`, `/msd/set_params`, `/msd/set_connected`, `/msd/remove`, `/msd/reset`,
  `/msd/read`, `/msd/write` (успешное состояние, `400` `MsdDisabledError`,
  ошибки валидатора имени образа);
- `/info` (legacy и non-legacy, `fields`), `/auth/check`, `/auth/login`,
  `/auth/logout`;
- `/streamer`, `/streamer/snapshot`, `/streamer/set_params`,
  `/streamer/reset`;
- `/export/prometheus/metrics` (`text/plain`, Prometheus gauges);
- ошибки валидаторов, `401`/`403`, неизвестный маршрут (`404: Not Found`).

WebSocket (`ws/base.json`) — события при подключении (`loop`, `hid`,
`hid_keymaps`, `atx`, `msd`, `info`, `streamer`, `clients`), текстовый `ping` →
`pong`, бинарный `op=0` → `op=255`, приём ввода `op 1..5` и текстовых событий.
`ws/auth-auth.json` фиксирует отказ рукопожатия без учётных данных.

`AtxIsBusyError`/`MsdIsBusyError` → `409` в golden не воспроизводятся: типы
`disabled` всегда отвечают `AtxDisabledError`/`MsdDisabledError`. Соответствие
статусов проверяется unit-тестами `internal/apps/kvmd/atxapi_test.go` и
`msdapi_test.go` через `StatusCode()`.

`GET /log` в golden не покрывается: в capture-контейнере нет работающего
journald (импорт `systemd.journal` закрыт заглушкой), а на macOS его нет тем
более. Потоковый формат, разбор JSON, аргументы `journalctl` (seek/follow) и
ошибки `LogReaderDisabledError`/`LogReaderError` проверяются unit-тестами
`logreader_test.go` и `logapi_test.go`.

## Запуск

```bash
make golden            # Go против уже снятых эталонов
make golden-capture    # пересъёмка эталонов из Python kvmd (нужен Docker)
```

`make golden-capture` ожидает исходники Python kvmd в `../kvmd` (переопределяется
через `GOLDEN_KVMD_DIR=...`) и собирает лёгкий образ
`internal/apps/kvmd/testdata/golden/capture/Dockerfile` (Python 3.14 + зависимости
демона). Образ из `../kvmd/testenv/Dockerfile` слишком тяжёлый для этой задачи:
видео/ustreamer и веб-тулинг в срезе не используются, а импорт `ustreamer` и
`systemd.journal` закрыт заглушками в `capture/stubs`.

`go test -tags golden -run TestGolden -golden.update ./internal/apps/kvmd`
складывает фактические ответы Go в `_actual/` для диагностики. Канонические
файлы он **не перезаписывает**: канон всегда снимается с Python.

## Конфигурация

- `config/main.yaml` — минимальные базовые значения;
- `config/base.yaml` — auth off, HID `otg` + `noop`, ATX/MSD отключены,
  стример offline;
- `config/auth.yaml` — то же с включённым `htpasswd` (`test` / `secret`,
  `{SHA}`-хеш, пустой TOTP-секрет) и отключённым USC;
- `fakes/` — детерминированные `/proc` и `/sys` (uptime, device-tree,
  thermal, stat, meminfo);
- `platform`, `vcgencmd`, `fake-streamer` — детерминированные ответы
  `/info` и `/streamer`;
- `fixtures/hid.json` — состояние HID-бэкенда, снятое с Python `otg/noop`.

Путь `/golden` в YAML — это корень каталога в контейнере. Go-тест заменяет его
на локальный `testdata/golden`, поэтому обе стороны читают одинаковые файлы.
Go использует `PIKVMGO_ETC_PREFIX`, `PIKVMGO_SYSFS_PREFIX` и
`PIKVMGO_PROCFS_PREFIX`, чтобы смотреть в тот же `fakes/`, что и Python
(аналог `testenv/env.py`).

## Нормализация

Нормализация выполняется дважды: capture-харнесс записывает уже стабильные
маркеры (поэтому `make golden-capture` воспроизводим), а Go-тест применяет те же
правила к фактическим ответам. Сравнивается полный канонизированный JSON;
заменяются только заведомо нестабильные поля:

- `node.host` — строка-заглушка;
- `system.kernel.*` — строки-заглушки;
- `health.cpu.percent` и `health.mem.{percent,total,available}` — числа;
- все `online` в состоянии HID — bool;
- `hid.inactivity` — число;
- токен в `auth_token` и порядок атрибутов cookie;
- отсутствующие/платформенные поля `hw.health` сравниваются по ключам и типам;
- в `text/plain`-ответе `/export/prometheus/metrics` значения метрик
  `pikvm_hw_{cpu,mem,temp,uptime}_*` заменяются на `<number>`, а `base64`
  пересчитывается из нормализованного текста. Имена метрик,
  `pikvm_atx_*`/`pikvm_fan_*` и остальные `pikvm_hw_*` (например, throttling)
  сравниваются строго.

Остальное (включая `uptime`, параметры стримера, `hw.platform`, ошибки и
статусы) сравнивается строго.

## Найденные расхождения

Golden-тесты выявили и зафиксировали несколько отличий Go-реализации от Python
(исправлены в этом же срезе):

- формат ошибки — вложенный `{"ok":false,"result":{"error","error_msg"}}`,
  как в Python, а не плоский (см. `docs/api-contract.md`);
- неизвестный маршрут отвечает `404: Not Found` (`text/plain`);
- сообщения валидаторов используют Python-подобный `repr` и имена валидаторов
  (`stream FPS`, `stream H264 bitrate`, `Keyboard output`, …);
- `POST /auth/login` с `redirect` выставляет cookie без `HttpOnly`/`SameSite`
  и отвечает `302: Found`, как `aiohttp.HTTPFound`;
- `info.hw.health` читает пути через префиксы окружения, что позволяет
  использовать общий fake-`/proc`/`/sys` в тестах.
