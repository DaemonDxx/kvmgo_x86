# Анализ оригинального KVMD

Источник: репозиторий `kvmd` версии **4.234** (главный демон PiKVM).
Каталог с исходниками: `../kvmd`.

## 1. Что это

`kvmd` — это семейство демонов и утилит, образующих систему **KVM-over-IP**:

- **Главный демон `kvmd`** — asyncio-сервер на `aiohttp`, слушает Unix-сокет и отдаёт
  HTTP + WebSocket API. Внутри работает набор подсистем и плагинов.
- **Сопутствующие демоны** — `kvmd-vnc`, `kvmd-ipmi`, `kvmd-media`, `kvmd-nbd`,
  `kvmd-pst`, `kvmd-otg`, `kvmd-otgnet`, `kvmd-otgmsd`, `kvmd-otgconf`, `kvmd-oled`,
  `kvmd-watchdog`, `kvmd-janus`, `kvmd-localhid`, `kvmd-htpasswd`, `kvmd-totp`,
  `kvmd-edidconf`, `kvmd-override`, `kvmd-swctl`, `kvmd-nginx-mkconf`, плюс helper'ы
  (`kvmd-helper-pst-remount`, `kvmd-helper-swapfiles`).
- **Внешние бинарники**, которыми управляет демон: `ustreamer` (видео), `nginx`
  (TLS/прокси/статика), `janus` (WebRTC), `tesseract` (OCR), `ipmitool`.
- **Фронтенд** `web/` — vanilla JS + Pug/CSS (~8.2k строк JS), раздаётся nginx,
  общается с `kvmd` по HTTP/WebSocket.
- **Прошивка HID** `hid/` — C/C++ для AVR (Arduino) и RP2040 (Pico).

## 2. Объём

| Компонент | Объём |
|---|---|
| Python-код (`kvmd/`) | **239 файлов, ~36 059 строк** |
| JS-фронтенд (`web/`) | ~8 212 строк JS (+ ~5 801 строк HTML/Pug) |
| Прошивка (`hid/`) | C/C++ (не Python) |
| Консольные entry points | ~20 |
| systemd-сервисы (`configs/os/services`) | ~28 |
| Платформенные конфиги (`configs/kvmd/main`) | 20 вариантов (`v0…v4plus` × `rpi2/3/4/5/zero2w`) |

## 3. Модульная карта Python-кода

### 3.1. Базовая инфраструктура

| Модуль | LOC | Назначение |
|---|---|---|
| `htserver.py` | 541 | HTTP/WS-сервер поверх aiohttp: `exposed_http`/`exposed_ws`, JSON-ответы, Unix-сокет + `SO_PASSCRED`, broadcast WS-событий |
| `htclient.py`, `clients/` | ~600 | HTTP/WS-клиенты для межпроцессного общения демонов |
| `aiotools.py` | 378 | async-утилиты: notifier, «смертельные» задачи, shield |
| `aiomulti.py` | 265 | multiprocessing-обёртки (очереди, shared flags, notifier) |
| `aioproc.py` | ~120 | запуск/логирование/убийство дочерних процессов |
| `aiogp.py`, `aiohelpers.py` | — | GPIO/aux async-хелперы |
| `yamlconf/` | ~500 | конфиг-система: loader, merger, dumper, схема `Option`/`Section` |
| `validators/` | ~700 | валидаторы значений конфига и API |
| `logging.py`, `errors.py`, `env.py`, `tools.py` | ~500 | логирование, ошибки, префиксы путей, утилиты |
| `inotify.py` | 332 | наблюдение за файлами (htpasswd/totp.secret и т.п.) |
| `keyboard/` | ~900 | раскладки (`mappings.py` генерируется из `keymap.csv`), keysym, printer |
| `mouse.py` | — | модель диапазонов/дельт мыши |
| `crypto.py`, `edid.py`, `bitbang.py`, `pwm.py`, `fstab.py`, `usb.py`, `network.py`, `libc.py` | ~1000 | системные утилиты |

### 3.2. Главный демон (`apps/kvmd/`)

| Компонент | Назначение |
|---|---|
| `server.py` (377) | `KvmdServer`: подсистемы, WS-цикл, stream-контроллер, snapshoter, поллеры состояния |
| `auth.py` (322) | `AuthManager`: login/logout, токены, USС (Unix socket credentials), TOTP |
| `info/` | системная информация: system, hw/health, fan, meta, node, uptime, extras, auth |
| `logreader.py` | чтение журнала для UI |
| `ugpio.py` | пользовательские GPIO: драйверы + схема каналов |
| `streamer/` | управление `ustreamer`: params, runner, состояние |
| `snapshoter.py` | периодические скриншоты |
| `ocr.py` (197) | OCR через `libtesseract` + PIL (**исключается из переноса**) |
| `switch/` | управление KVM-свитчем: chain, device, proto, state, storage, types |
| `alerts.py` | алерты |
| `api/` | HTTP/WS-хендлеры: auth, info, log, ugpio, hid, atx, msd, streamer, switch, alerts, export, redfish |

### 3.3. Плагины (`plugins/`)

| Группа | Реализации |
|---|---|
| `hid` | `otg` (USB gadget), `serial` (`_mcu` протокол), `spi`, `bt` (BlueZ), `ch9329` (UART→USB-HID) |
| `atx` | `gpio`, `disabled` |
| `msd` | `otg`, `disabled` |
| `auth` | `htpasswd`, `http`, `ldap`, `pam`, `radius`, `onetime`, `forbidden` |
| `ugpio` | 20+ драйверов: `gpio`, `amt`, `anelpwr`, `cmd`, `cmdret`, `extron`, `ezcoo`, `gz_hk401x`, `hidrelay`, `hue`, `ipmi`, `locator`, `noop`, `noyito`, `otgconf`, `pway`, `pwm`, `servo`, `tesmart`, `wol`, `xh_hk4401` |

### 3.4. NBD (`nbd/`)

Контроллер, устройство, процесс, линковка + удалённые источники образов:
`nfs`, `smb`, `sftp`, `http`, `nbd` (+ `_nfs`).

### 3.5. Сопутствующие приложения (`apps/`)

`vnc` (собственный RFB-сервер: `rfb/`, `render.py`), `ipmi` (RMCP поверх `pyghmi`),
`media`, `nbd`, `pst`/`pstrun` (постоянное хранилище), `otg*`, `oled` (SPI-дисплей),
`watchdog`, `janus`, `localhid`, `edidconf`, `override`, `htpasswd`, `totp`, `swctl`,
`ngxmkconf`.

## 4. Внешние зависимости (Python)

Из `PKGBUILD` (ключевые): `aiohttp`, `aiofiles`, `ruamel-yaml`, `async-lru`, `passlib`,
`bcrypt`, `pyotp`, `qrcode`, `pyserial`(+`asyncio`), `spidev`, `setproctitle`, `psutil`,
`netifaces`, `systemd`, `dbus`/`dbus-next`, `pygments`, `pyghmi`, `pam`, `pillow`, `xlib`,
`libxkbcommon`, `hidapi`, `pyrad`, `ldap`, `pysmbc`, `paramiko`, `zstandard`, `mako`,
`luma-core`/`luma-oled`, `pyusb`, `pyudev`, `evdev`, `libgpiod`, `libnfs`, `freetype2`,
`v4l-utils`.

Плюс системные: `nginx-mainline`, `openssl`, `iptables`, `iproute2`, `dnsmasq`,
`janus-gateway-pikvm`, `ustreamer`, `certbot`, `tesseract` (optdepends).

### Почему это проблема

- **Переносимость:** нужен интерпретатор + десятки нативных C-расширений, привязанных к
  версии Python и к дистрибутиву (Arch/ARM). Сборка и обновление хрупкие.
- **Производительность/накладные расходы:** asyncio-стек, `multiprocessing` с fork для
  HID и других задач, межпроцессные очереди/shared memory.
- **Сопровождение:** ~36k строк + генерация кода (раскладки через Mako/genmap).

## 5. Аппаратные интерфейсы

- **HID:** USB-gadget (`/dev/hidg*`, functionfs), serial (`_mcu` протокол: `0x33`/`0x34`),
  SPI, Bluetooth (BlueZ/DBus), CH9329 (UART→USB-HID).
- **ATX:** GPIO (libgpiod), сетевые/умные устройства через `ugpio`.
- **MSD:** USB-gadget mass storage (functionfs).
- **GPIO:** libgpiod v2 (chardev).
- **Прочее:** SPI (OLED), I2C (RTC), PWM, EDID (bitbang), V4L2 (через ustreamer), NBD.

## 6. Что переносим, а что нет

| Компонент | Действие |
|---|---|
| Весь Python (`kvmd/`, демоны, утилиты) | **Переносим на Go** |
| Фронтенд `web/` | Оставляем как есть (требуется полная совместимость API) |
| Прошивка `hid/` (C) | Не трогаем (бинарники MCU, не влияют на переносимость демона) |
| `nginx`, `ustreamer`, `janus` | Остаются внешними, демон управляет ими |
| `tesseract` / OCR | Исключается |

Детали решений и обоснования — в [decisions.md](decisions.md).
