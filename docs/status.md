# Статус реализации

Актуально на момент завершения **Фазы 0** (каркас).

## Что уже реализовано

| Пакет / файл | Состояние |
|---|---|
| `cmd/kvmd` | точка входа: флаги `--main-config`, `--legacy-auth-config`, `--override-dir`, `--override-config`, `-m`, `-M`, `--run`; загрузка конфига, запуск сервера |
| `cmd/genkeymap` | генератор `internal/keyboard/mappings.go` из `keymap.csv` |
| `internal/config` | загрузка YAML, слияние (main + legacy auth + override.d + override), схема `Option`/`Scheme`/`Section`, `unpack_as`, валидаторы, dump `-m`/`-M` |
| `internal/validators` | базовые, пути, auth, сеть, железо, KVM, HID, ugpio, switch |
| `internal/htserver` | Unix-сокет (+`SO_PASSCRED` на Linux), HTTP-роутинг, JSON-конверт, WS (текст/бинарь), heartbeat, broadcast, access-log |
| `internal/keyboard` | `KEYMAP`, `WEB_TO_EVDEV`, `EvdevNames`, модификаторы |
| `internal/mouse` | диапазоны, кнопки, нормализация |
| `internal/tools`, `internal/env`, `internal/logging`, `internal/aioproc`, `internal/aiotools` | базовые утилиты |
| `internal/version` | версия `4.234` |
| `docs/` | проектная документация |

## Ещё не реализовано (следующие шаги)

- `internal/htclient` — HTTP/WS-клиент для межпроцессного общения.
- `internal/fsnotify` — обёртка над `fsnotify` (аналог `inotify.py`).
- `patch_raw` — legacy-миграции конфига (`wol`, `otg`, `otgnet`, `streamer`, `gpio.pulse`).
- `patch_dynamic` — подмешивание опций плагинов по `type` (auth/hid/atx/msd/gpio).
- Применение hint'ов (`HEX`/`OCT`) и `INLINED_ITEMS` при дампе YAML.
- Точный nginx-совместимый формат access-log.
- Фаза 1: HID (CH9329), auth-менеджер, streamer, HTTP/WS-API KVM.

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

Для запуска сервера нужен каталог для сокета и `--run`:

```bash
mkdir -p /tmp/kvmd
cat > /tmp/kvmd/override.yaml <<'EOF'
kvmd:
    server:
        unix: /tmp/kvmd/kvmd.sock
EOF
go run ./cmd/kvmd \
  --main-config ../kvmd/configs/kvmd/main/v4plus-hdmi-rpi4.yaml \
  --legacy-auth-config /nonexistent --override-dir /nonexistent \
  --override-config /tmp/kvmd/override.yaml --run
```

Проверка WS: подключиться к `/tmp/kvmd/kvmd.sock` (путь `/ws`) — на вход приходит
событие `loop` с версией, текстовый `ping` даёт `pong`, бинарный `op=0` даёт `op=255`.

## Известные отклонения

- На macOS `SO_PASSCRED` недоступен (заглушка в `listen_other.go`); USC-авторизация
  работает только на Linux.
- Access-log пока в упрощённом формате (метод/путь/статус/размер/длительность).
- Динамические опции плагинов ещё не подмешиваются, поэтому незнакомые ключи
  `override.yaml` игнорируются (как и в Python до `patch_dynamic`).
- Роутер — `gin` (по решению заказчика): ~57 модулей в графе зависимостей, сборка
  требует Go 1.26+.
