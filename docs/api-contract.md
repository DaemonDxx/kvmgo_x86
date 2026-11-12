# Контракт HTTP / WebSocket API

Документ фиксирует контракт, который **обязан** сохраниться в Go-реализации, чтобы
существующий фронтенд работал без изменений (ADR-002).

Источники: `kvmd/htserver.py`, `kvmd/apps/kvmd/api/*`, `kvmd/clients/kvmd.py`.

## 1. Транспорт

- **Unix-сокет** (`/run/kvmd/kvmd.sock` по умолчанию), HTTP/1.1 + WebSocket.
- Сокет создаётся с `SO_PASSCRED` (для USC-авторизации) и правами `unix_mode` (0660).
- Перед стартом старый сокет удаляется (если `unix_rm`).

## 2. Формат ответов

Успех (HTTP 200):

```json
{
    "ok": true,
    "result": { }
}
```

Ошибка (Python `make_json_exception` передаёт словарь в
`make_json_response`, поэтому ошибка тоже лежит в `result`):

```json
{
    "ok": false,
    "result": {
        "error": "OperationError",
        "error_msg": "текст ошибки"
    }
}
```

Неизвестный маршрут обрабатывается aiohttp и возвращает `404` с
`content-type: text/plain; charset=utf-8` и телом `404: Not Found`.

Особенности, которые надо сохранить:
- JSON сериализуется с **сортировкой ключей** и отступом 4 (как `json.dumps(..., sort_keys=True, indent=4)`).
- `result` по умолчанию `{}`, если не задан.
- При авторизации выставляется cookie `auth_token` с `HttpOnly` и `SameSite=Strict`.

## 3. Коды ошибок (HTTP status)

| Исключение | Статус |
|---|---|
| `ValidatorError`, `OperationError` | 400 |
| `UnauthorizedError` | 401 |
| `ForbiddenError` | 403 |
| `IsBusyError` | 409 |
| `UnavailableError` | 503 |

## 4. Авторизация

Цепочка проверок (в порядке приоритета), если запрос требует авторизации:

1. **Header** `X-KVMD-User` + `X-KVMD-Passwd`.
2. **Cookie** `auth_token` (сессионный токен).
3. **HTTP Basic** `Authorization: Basic ...`.
4. **USC** — Unix socket credentials (`SO_PEERCRED`), только для путей с `allow_usc=true`.

Публичные (без авторизации) эндпоинты: `POST /auth/login`, `GET /redfish/v1`.
`GET /auth/check` и `/auth/*` — с `allow_usc=false`.

## 5. Эндпоинты главного демона (`kvmd`)

### 5.1. Системные / WebSocket

| Метод | Путь | Назначение |
|---|---|---|
| GET | `/ws` | WebSocket-сессия (`?stream=0|1`) |
| POST | `/streamer/set_params` | параметры стримера (quality, desired_fps, resolution, h264_bitrate, h264_gop) |
| POST | `/streamer/reset` | перезапуск стримера |

WS-хендлеры: текстовый `ping` → `pong`; бинарный `op=0` (ping) → `op=255` (пусто).

### 5.2. Auth

| Метод | Путь | Примечание |
|---|---|---|
| POST | `/auth/login` | form: `user`, `passwd`, `expire`, `redirect` |
| POST | `/auth/logout` | удаляет токен |
| GET | `/auth/check` | контроль доступа (не USC) |

### 5.3. Info / Log

| Метод | Путь | Назначение |
|---|---|---|
| GET | `/info` | системная информация (hw, meta, system, …) |
| GET | `/log` | чтение журнала |

### 5.4. HID

| Метод | Путь | Назначение |
|---|---|---|
| GET | `/hid` | состояние HID |
| POST | `/hid/set_params` | `keyboard_output`, `mouse_output`, `jiggler` |
| POST | `/hid/set_connected` | вкл/выкл USB |
| POST | `/hid/reset` | сброс |
| GET | `/hid/inactivity` | состояние джитглера |
| GET | `/hid/keymaps` | доступные раскладки |
| POST | `/hid/print` | печать текста (`limit`, `keymap`) |
| POST | `/hid/events/send_shortcut` | макрос/шорткат |
| POST | `/hid/events/send_key` | одиночная клавиша |
| POST | `/hid/events/send_mouse_button` | кнопка мыши |
| POST | `/hid/events/send_mouse_move` | абсолютное перемещение |
| POST | `/hid/events/send_mouse_relative` | относительное перемещение |
| POST | `/hid/events/send_mouse_wheel` | колесо |

WebSocket:
- текстовые события: `key`, `mouse_button`, `mouse_move`, `mouse_relative`, `mouse_wheel`;
- бинарные op: `1`…`5` (см. §7).

### 5.5. ATX

| Метод | Путь | Назначение |
|---|---|---|
| GET | `/atx` | состояние питания |
| POST | `/atx/power` | `action=on|off|off_hard|reset_hard` |
| POST | `/atx/click` | `button=power|reset` |

### 5.6. MSD (виртуальный носитель)

| Метод | Путь | Назначение |
|---|---|---|
| GET | `/msd` | состояние |
| POST | `/msd/set_params` | параметры |
| POST | `/msd/set_connected` | подключить/отключить |
| GET | `/msd/read` | скачать образ (стриминг) |
| POST | `/msd/write` | загрузить образ (стриминг) |
| POST | `/msd/write_remote` | загрузить с URL |
| POST | `/msd/remove` | удалить образ |
| POST | `/msd/reset` | сброс |

### 5.7. Streamer

| Метод | Путь | Назначение |
|---|---|---|
| GET | `/streamer` | состояние стримера |
| GET | `/streamer/snapshot` | получить снапшот (JPEG) |
| DELETE | `/streamer/snapshot` | удалить снапшот |
| ~~GET~~ | ~~`/streamer/ocr`~~ | **исключён (ADR-006)** |

### 5.8. Switch (KVM-свитч)

| Метод | Путь |
|---|---|
| GET | `/switch` |
| POST | `/switch/set_active_prev` |
| POST | `/switch/set_active_next` |
| POST | `/switch/set_active` |
| POST | `/switch/set_beacon` |
| POST | `/switch/set_port_params` |
| POST | `/switch/set_colors` |
| POST | `/switch/reset` |
| POST | `/switch/edids/create` |
| POST | `/switch/edids/change` |
| POST | `/switch/edids/remove` |
| POST | `/switch/atx/power` |
| POST | `/switch/atx/click` |

### 5.9. GPIO

| Метод | Путь |
|---|---|
| GET | `/gpio` |
| POST | `/gpio/switch` |
| POST | `/gpio/pulse` |

### 5.10. Alerts / Export

| Метод | Путь |
|---|---|
| GET | `/alerts` |
| POST | `/alerts/ack` |
| GET | `/export/prometheus/metrics` |

### 5.11. Redfish

| Метод | Путь |
|---|---|
| GET | `/redfish/v1` (без авторизации) |
| GET | `/redfish/v1/Systems` |
| GET | `/redfish/v1/Systems/{sid}` |
| PATCH | `/redfish/v1/Systems/{sid}` |
| POST | `/redfish/v1/Systems/{sid}/Actions/ComputerSystem.Reset` |
| GET | `/redfish/v1/Managers` |
| GET | `/redfish/v1/Managers/BMC` |
| GET | `/redfish/v1/Managers/BMC/VirtualMedia` |
| GET | `/redfish/v1/Managers/BMC/VirtualMedia/MSD` |
| POST | `/redfish/v1/Managers/BMC/VirtualMedia/MSD/Actions/VirtualMedia.InsertMedia` |
| POST | `/redfish/v1/Managers/BMC/VirtualMedia/MSD/Actions/VirtualMedia.EjectMedia` |

## 6. WS-события от сервера (broadcast)

Текстовый кадр:

```json
{"event_type": "<type>", "event": { }}
```

Типы событий, рассылаемых подсистемами:

| `event_type` | Источник |
|---|---|
| `loop` | при подключении: `{"version": {"major", "minor"}}` |
| `gpio` | состояние каналов GPIO |
| `hid` | состояние HID |
| `hid_keymaps` | доступные раскладки |
| `atx` | состояние питания |
| `msd` | состояние MSD |
| `streamer` | состояние стримера |
| `info` | системная информация |
| `switch` | состояние свитча |
| `alerts` | алерты |
| `clients` | число стрим-клиентов |

## 7. Бинарный протокол ввода (WS)

Кадр = **1 байт op** + payload. Клиент → сервер:

| op | Payload | Назначение |
|---|---|---|
| `0` | — | ping (сервер отвечает `op=255` + пусто) |
| `1` | `mask(B) + key` | клавиша |
| `2` | `mask(B) + button` | кнопка мыши |
| `3` | `to_x(h) + to_y(h)` | абсолютное перемещение |
| `4` | `squash(B) + (dx(b),dy(b))*` | относительное перемещение |
| `5` | `squash(B) + (dx(b),dy(b))*` | колесо |

Разбор `op=1` (клавиша):
- `payload[0]` — маска: `bit0` = state, `bit1` = finish, `bit7` = «бинарный код»;
- если `bit7` установлен — `key = BE uint16(payload[1:3])` (evdev-код);
- иначе — ASCII-имя клавиши в `payload[1:33]`.

Разбор `op=2` (кнопка): аналогично (`bit0` = state, `bit7` = бинарный код).

Разбор `op=4/5`: `payload[0]` — `squash`, далее пары `BE int8 (dx, dy)`.

Совместимость: клиент `clients/kvmd.py` отправляет:
`op1: >BBH`, `op2: >BBH`, `op3: >Bhh`, `op4/5: >BBbb`. Сервер обязан принимать
ровно это.

## 8. Стриминговые ответы

- `GET /streamer/snapshot`, `GET /msd/read` — `StreamResponse` с заданным
  `Content-Type`/`Content-Length` (для скачивания — `Content-Disposition: attachment`).
- `POST /msd/write`, `POST /msd/write_remote` — потоковый приём, ответы построчно в
  формате `{"ok": ..., "result": {...}}` (JSON + `\r\n`), в т.ч. по мере прогресса.

## 9. Прочие демоны (для справки)

| Демон | Пути |
|---|---|
| `media` | `GET /`, `GET /ws`, WS bin `0`,`1`, WS `start` |
| `nbd` | `GET /state`, `GET /remotes`, `POST /explore|/plan|/unplan|/bind|/unbind`, `GET /ws`, WS `ping` |
| `pst` | `GET /state`, `GET /ws`, WS `ping` |

## 10. Критерии совместимости (тесты)

1. Идентичный JSON-конверт и коды статусов на одинаковых запросах.
2. Одинаковый набор полей в `result` для `GET /info`, `/hid`, `/atx`, `/msd`, `/streamer`,
   `/switch`, `/gpio`, `/alerts`.
3. Бинарный WS-ввод принимается в тех же форматах (`op 1–5`).
4. Broadcast-события имеют те же `event_type` и структуру `event`.
5. Публичные/приватные пути совпадают (в т.ч. `allow_usc`).

Реализация среза №1 этих критериев: golden-тесты
`internal/apps/kvmd/testdata/golden` (см. README рядом с эталонами).
