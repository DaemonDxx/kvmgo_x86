# Статус реализации

Актуально на момент завершения **Фазы 0** и HID-части **Фазы 1**.

## Что уже реализовано

| Пакет / файл | Состояние |
|---|---|
| `cmd/kvmd` | точка входа: флаги `--main-config`, `--legacy-auth-config`, `--override-dir`, `--override-config`, `-m`, `-M`, `--run`; загрузка/динамика конфига, запуск `internal/apps/kvmd` |
| `cmd/genkeymap` | генератор `internal/keyboard/mappings.go` из `keymap.csv` |
| `internal/config` | загрузка YAML, слияние (main + legacy auth + override.d + override), схема `Option`/`Scheme`/`Section`, `unpack_as`, валидаторы, dump `-m`/`-M`, `PatchDynamic` для `kvmd.hid` |
| `internal/validators` | базовые, пути, auth, сеть, железо, KVM, HID, ugpio, switch |
| `internal/htserver` | Unix-сокет (+`SO_PASSCRED` на Linux), HTTP-роутинг, JSON-конверт, WS (текст/бинарь), heartbeat, broadcast, access-log |
| `internal/keyboard` | `KEYMAP`, `WEB_TO_EVDEV`, `EvdevNames`, модификаторы |
| `internal/mouse` | диапазоны, кнопки, нормализация |
| `internal/plugins/hid` | интерфейс `BaseHid`, общий `Base`: диапазоны мыши, джитглер, ignore-keys, squash дельт, poll/trigger состояния |
| `internal/plugins/hid/ch9329` | `Chip`/`ChipConnection` (кадры `57 AB …`, checksum, LED/ошибки), `Keyboard`, `Mouse`, `Plugin` (горутина + очередь команд + backoff) |
| `internal/plugins/hid/registry` | выбор плагина по `kvmd.hid.type` и динамические опции |
| `internal/apps/kvmd` | каркас демона: `/ws`, HID HTTP/WS API, broadcast `hid`, poll состояния |
| `internal/tools`, `internal/env`, `internal/logging`, `internal/aioproc`, `internal/aiotools` | базовые утилиты |
| `internal/version` | версия `4.234` |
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

## Ещё не реализовано (следующие шаги)

- `internal/htclient` — HTTP/WS-клиент для межпроцессного общения.
- `internal/fsnotify` — обёртка над `fsnotify` (аналог `inotify.py`).
- `patch_raw` — legacy-миграции конфига (`wol`, `otg`, `otgnet`, `streamer`, `gpio.pulse`).
- `patch_dynamic` для `auth`/`atx`/`msd`/`gpio` (сейчас только `kvmd.hid`).
- Применение hint'ов (`HEX`/`OCT`) и `INLINED_ITEMS` при дампе YAML.
- Точный nginx-совместимый формат access-log.
- Фаза 1: auth-менеджер, streamer, info, остальные HTTP/WS-API KVM.
- HID-бэкенды `serial`/`_mcu`, `otg`, `bt`, `spi` (в рантайме пока не реализованы).

## Сборка и проверка

```bash
make build        # bin/kvmd
make gen          # перегенерировать internal/keyboard/mappings.go
make test         # go test ./...
make lint         # gofmt + go vet
```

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
событие `loop`, затем `hid` и `hid_keymaps`; текстовый `ping` даёт `pong`,
бинарный `op=0` даёт `op=255`.

Проверка HID API:

```bash
curl --unix-socket /tmp/kvmd/kvmd.sock http://localhost/hid
curl --unix-socket /tmp/kvmd/kvmd.sock http://localhost/hid/keymaps
```

## Известные отклонения

- На macOS `SO_PASSCRED` недоступен (заглушка в `listen_other.go`); USC-авторизация
  работает только на Linux.
- Access-log пока в упрощённом формате (метод/путь/статус/размер/длительность).
- Динамические опции подмешиваются только для `kvmd.hid`; для `otg`/`serial`/`spi`/`bt`
  используется общий набор HID-опций, а в рантайме поддерживается только `ch9329`.
- `POST /hid/print` использует минимальную встроенную US-раскладку, а не полный
  X11-keymap из `keymap.csv`/файла раскладки.
- Роутер — `gin` (по решению заказчика): ~57 модулей в графе зависимостей, сборка
  требует Go 1.26+.
