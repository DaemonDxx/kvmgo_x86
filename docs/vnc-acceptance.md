# Живая приёмка VNC

Дата прогона: **2026-11-12**.

Стенд:

- Ubuntu 24.04.4 LTS, x86_64;
- capture: UVC `345f:2109`, `/dev/video0` (HDMI-источник не подключён);
- ustreamer **6.55** (ABI memsink v7; layout совпадает с v8 у 6.56–6.61);
- TigerVNC Viewer **1.13.1**;
- Go **1.27.4**;
- CH9329 на `/dev/ttyUSB0` (физический чип не отвечает на GET_INFO; ввод
  проверялся через fake CH9329 PTY);
- синтетическое видео: `ffmpeg testsrc2` → `v4l2loopback /dev/video10`.

## Запуск

```bash
make build
make vnc-live
```

`make vnc-live` запускает `scripts/vnc-acceptance.sh`. Скрипт создаёт
изолированный стек: свои сокеты, порт `15900`, Xvfb `:97`, временный каталог в
`/tmp`; системный `/etc/kvmd` не изменяется.

Фазы можно выбирать отдельно:

```bash
VNC_PHASES=base,auth,input,fallback,http,h264 make vnc-live
VNC_PHASES=h264 KEEP_RUN_DIR=1 make vnc-live
```

Для проверки уже запущенного контейнера (без локального стека):

```bash
make vnc-live-container VNC_ADDR=host:5900 VNC_PASS='<VNC_PASSWORD>'
```

Цель запускает `go test -tags live` против `VNC_ADDR` в режиме `vncauth`.
Она не поднимает `ustreamer`/`kvmd` и не требует v4l2loopback — видео должно
идти с реального capture-устройства контейнера.

Основные переменные:

| Переменная | По умолчанию | Назначение |
|---|---|---|
| `VNC_PHASES` | `base,auth,input,fallback,http,h264` | набор фаз |
| `VNC_PORT` | `15900` | порт VNC |
| `VIDEO_DEVICE` | `/dev/video10` | v4l2loopback |
| `HID_MODE` | `fake` | `fake` (PTY-responder) или `real` (`/dev/ttyUSB0` через PTY-прокси) |
| `HID_DEVICE` | `/dev/ttyUSB0` | реальный CH9329 для `HID_MODE=real` |
| `TIGERVNC` | `1` | запускать TigerVNC под Xvfb |
| `KEEP_RUN_DIR` | `0` | оставить логи/конфиги во `/tmp` |

Артефакты складываются в `artifacts/vnc-acceptance/<timestamp>/`
(`SUMMARY.txt`, скриншоты TigerVNC, `hid-down.bin`, лог H264-writer’а).
Каталог `artifacts/` исключён из git.

## Матрица и результаты

### Аутентификация

Проверялось Go live-клиентом и TigerVNC 1.13.1.

| Проверка | Go live | TigerVNC | Результат |
|---|---|---|---|
| `None` | да | `-SecurityTypes None` | OK |
| `VNCAuth` | да | `-SecurityTypes VncAuth -PasswordFile` | OK |
| Неверный VNC-пароль | да | — | отклоняется |
| `VeNCrypt/Plain` | да | `-SecurityTypes Plain` + `VNC_USERNAME`/`VNC_PASSWORD` | OK |
| Неверный пароль Plain | да | — | отклоняется |
| `VeNCrypt/X509Plain` | да | `-SecurityTypes X509Plain -X509CA` | OK |
| TLS handshake | да | да | OK, TLS 1.2+ |

### Кодировки

| Проверка | Клиент | Результат |
|---|---|---|
| Tight + JPEG quality | Go live + TigerVNC | OK |
| JPEG (encoding 21) + quality | Go live | OK |
| H264 (encoding 50) | Go live + TigerVNC | OK на synthetic memsink |
| Клиент без Tight/JPEG | Go live | соединение закрывается |
| Нет `SetEncodings` | Go live | закрытие примерно через 5 с |
| Resize с `RESIZE` | Go live + TigerVNC | pseudo-rect, размер 1280×720 |
| Resize без `RESIZE` | Go live | Tight-JPEG с текстом «Please reconnect» |

### Ввод

Проверялся по сырому потоку кадров CH9329, снятому fake-responder’ом. Реальный
чип не отвечает, поэтому это проверка цепочки **VNC → kvmd WS → CH9329 frame
encoder**, а не нажатий в целевой ОС.

| Проверка | Результат |
|---|---|
| Буквы, Shift, Ctrl, AltGr | OK (`mods` 0x02/0x01/0x40) |
| Fake Shift для uppercase | OK |
| QEMU Extended Key Event | OK |
| Left/right/middle, back/forward | OK (`buttons` 0x01/0x02/0x04/0x08/0x10) |
| Колесо вверх/вниз | OK (`wheel` 0x01/0xFF) |
| Углы и remap координат | OK (`x/y` 0…4096) |
| Clipboard → Alt+Alt+P → `/hid/print` | OK (в кадрах есть A/C/E/P/T/N) |

### UI и жизненный цикл

| Проверка | Результат |
|---|---|
| `RENAME` из `info.node.host` | OK, заголовок TigerVNC `... \| PiKVM - TigerVNC` |
| `LEDS_STATE` из `hid.keyboard.leds` | OK (pseudo-rect присутствует) |
| ContinuousUpdates on/off | OK |
| Несколько клиентов одновременно | OK |
| 5 последовательных реконнектов | OK |
| Закрытие memsink после отключения | OK (`sinks.jpeg.has_clients=false`) |
| Утечки fd в `kvmd-vnc` | нет: 8 → 8/9 после серии клиентов |

### Видео

| Проверка | Результат |
|---|---|
| JPEG memsink | OK, реальный ustreamer |
| HTTP `/stream` fallback | OK, без memsink |
| H264 memsink offline → fallback | OK: клиент переключается на HTTP без чёрного экрана |
| H264 synthetic memsink | OK: Go-клиент и TigerVNC декодируют поток |
| H264 keyframe/SPS/PPS/reset | OK |

## Найденные и исправленные баги

1. **Memsink ABI v7/v8.** Go-клиент ожидал ABI v11 (`sharedSize=176`,
   `client_magic`/`wants`), а ustreamer 6.55 использует ABI v7 (`sharedSize=144`,
   `key_requested`; v6.56–6.61 — байт-идентичный v8). TigerVNC подключался, но
   кадры не шли. Добавлена поддержка обоих layout’ов и inference по размеру
   shm-объекта.
2. **H264 sink offline.** Если H264 memsink существует, но энкодер не поднялся,
   клиент с H264 зависал навсегда. Теперь `WaitFrame` возвращает
   `ErrNotInitialized`, а VNC переключается на default source.
3. **JPEG-only клиент.** Клиент с encoding 21 и quality отвергался, потому что
   quality учитывался только вместе с Tight. Теперь JPEG+quality принимается.
4. **Credentials не доходили до kvmd.** После `VeNCrypt/Plain` VNC проверял
   пароль через `/auth/check`, но HID/streamer/WS шли без учётных данных и
   получали 401. Добавлен per-client `kvmdclient.WithAuth`, заголовки
   прокидываются в HTTP и WS.
5. **Fake Shift ломал Alt+Alt+P.** Синтетический Shift проходил через
   magic-handler и съедал два Alt-тапа. Теперь synthetic Shift отправляется
   напрямую, минуя magic.

## Известные ограничения

- **Реальный CH9329 не проверен до target.** `/dev/ttyUSB0` не отвечает на
  GET_INFO; приёмка ввода выполнена через fake CH9329 PTY. Для проверки на
  железе: подключить CH9329 к target и запустить
  `HID_MODE=real make vnc-live VNC_PHASES=input`.
- **H264 через реальный ustreamer на x86 недоступен.** Ustreamer 6.55 умеет
  H264 sink, но на стенде нет H264-энкодера (`vicodec` даёт только FWHT).
  H264 проверен на реальном shm-memsink с synthetic Annex B writer’ом;
  hardware-H264 остаётся проверить на PiKVM.
- **Нет HDMI-источника.** Видео синтетическое (`testsrc2`), а не реальный
  захват. При подключённом HDMI нужно повторить `VIDEO_DEVICE=/dev/video0` и
  убрать `start_ffmpeg`.
- **VNCAuth и USC.** VNCAuth не даёт пары user/password для kvmd. Как и Python,
  доступ к kvmd HTTP/WS идёт через Unix-socket peer credentials; пользователь
  `kvmd-vnc` должен быть в `kvmd.auth.usc.users` или `usc.groups`.
  VeNCrypt/Plain и X509Plain прокидывают credentials явно.
- **Anonymous TLS** не поддерживается: `TLS*`-варианты используют X.509
  сертификат.
- **`/switch`-магия** (стрелки/цифры) вне scope; Alt+Alt+P поддерживается.
- Resize без `RESIZE` проверяется по наличию Tight-JPEG и отсутствию
  DesktopSize; OCR текста «Please reconnect» не выполняется.
