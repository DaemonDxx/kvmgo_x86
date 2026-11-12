# Go-зависимости

Политика: внешние библиотеки добавляются **по согласованию** (ADR-008). Ниже —
утверждённый набор и назначение.

## 1. Утверждённые (Фаза 0–1)

| Модуль | Назначение | Почему он |
|---|---|---|
| `gopkg.in/yaml.v3` | парсинг YAML-конфигов | стандарт де-факто, совместим с существующими файлами |
| `golang.org/x/sys/unix` | Unix-сокет, `SO_PASSCRED`, ioctl, chmod, termios | тонкий доступ к syscalls без cgo |
| `github.com/gin-gonic/gin` | HTTP-роутер и мидлвари | поверх `net/http`; удобные middleware; совместим с Unix-листенером |
| `github.com/gorilla/websocket` | WebSocket-сервер/клиент | зрелый, полный контроль над кадрами (нужен бинарный протокол) |
| `go.bug.st/serial` | последовательный порт (PL2303HX/CH9329) | чистый Go, кроссплатформенный, таймауты, надёжный |
| `golang.org/x/crypto` | bcrypt (htpasswd), позже ssh | официальный модуль |
| `github.com/GehirnInc/crypt` | `crypt(3)` форматы htpasswd (`$6$`, `$5$`, `$apr1$`, `$1$`) | совместимость с Apache/`htpasswd` |
| `github.com/pquerna/otp` | TOTP | стандарт для 2FA-кодов |
| `github.com/fsnotify/fsnotify` | наблюдение за файлами | кроссплатформенная замена `inotify.py` |

> **Примечание по gin.** Решением заказчика роутер остаётся `gin`. Важно учитывать,
> что gin v1.12 привносит ~30 транзитивных модулей (в т.ч. `quic-go` для HTTP/3,
> `bytedance/sonic` для JSON и `mongo-driver/bson` через `binding`), всего ~57 модулей.
> При необходимости роутер можно заменить на stdlib `net/http` (в Go 1.22+ `ServeMux`
> поддерживает методы и path-параметры вида `/redfish/v1/Systems/{sid}`) без изменения
> внешнего API.

## 2. Стандартная библиотека (без внешних зависимостей)

| Пакет | Назначение |
|---|---|
| `log/slog` | структурированное логирование (вместо кастомного `logging.py`) |
| `net/http` | HTTP-сервер/клиент, реверс-прокси (`httputil.ReverseProxy`) |
| `os/exec` | управление `ustreamer` и helper-процессами |
| `context` | отмена/таймауты горутин и процессов |
| `encoding/json` | JSON-конверт API (с сохранением формата) |
| `crypto/tls`, `crypto/x509` | TLS (при необходимости) |
| `encoding/binary` | бинарные протоколы (CH9329, WS-ввод, NBD) |
| `image/jpeg` | работа со скриншотами |
| `sync`, `sync/atomic` | разделяемое состояние подсистем |
| `errors`, `fmt`, `net` | базовое |

## 3. Отложенные (Фаза 2–3, только по необходимости)

| Модуль | Когда нужен |
|---|---|
| `github.com/godbus/dbus/v5` | только если понадобится Bluetooth HID (`plugins/hid/bt`) |
| `github.com/go-ldap/ldap/v3` | auth-бэкенд `ldap` |
| `github.com/layeh/radius` | auth-бэкенд `radius` |
| `github.com/klauspost/compress/zstd` | `nbd`/`media` (zstd) |
| `github.com/pkg/sftp` (+ `golang.org/x/crypto/ssh`) | `nbd` remote `sftp` |
| Go SMB-клиент (напр. `github.com/hirochachacha/go-smb2`) | `nbd` remote `smb` |
| libgpiod-биндинги (cgo) | `plugins/atx/gpio`, `plugins/ugpio/gpio` — только для ARM/GPIO-платформ |

> Пункты из §3 добавляются отдельным согласованием, когда соответствующий функционал
> попадает в работу.

## 4. Ограничения и принципы

- **Без cgo по умолчанию**: ядро и x86-путь собираются с `CGO_ENABLED=0`
  (один статический бинарник). cgo допускается только для GPIO/SPI/I2C/PAM на
  соответствующих платформах.
- **Минимизация зависимостей**: если задача решается stdlib — используем stdlib.
- **Совместимость API важнее выбора библиотек**: маршрутизация/WS/JSON должны
  воспроизводить текущий контракт (см. [api-contract.md](api-contract.md)).
- **Версии фиксируются** в `go.mod`/`go.sum`; обновления — осознанно.

## 5. Что НЕ добавляем

- Веб-фреймворки «всё-в-одном» с собственным форматом ответов (кроме gin как mux).
- ORM/БД — не нужны.
- Замену `nginx`/`ustreamer`/`janus` — они остаются внешними (ADR-005).
- OCR-библиотеки — функционал исключён (ADR-006).
