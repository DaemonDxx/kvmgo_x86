# План миграции

Поэтапный план переписывания KVMD на Go. Фазы упорядочены так, чтобы после Фазы 1
уже был рабочий KVM-путь, а риск снижался на ранних этапах.

Обозначения приоритета: **P0** — критично для запуска, **P1** — основной функционал,
**P2** — по мере необходимости.

---

## Фаза 0 — Каркас и фундамент (P0) — готово

Цель: скелет проекта, конфиг, HTTP/WS-каркас, раскладки.

- [x] `go.mod`, структура `cmd/`+`internal/`, `Makefile` (`build`, `test`, `lint`, `docs`).
- [x] `internal/config` — замена `yamlconf`:
  - [x] загрузка `main.yaml`, `override.d/*.yaml` (сортировка), `override.yaml`;
  - [x] legacy `auth.yaml` (стадия 1.5, для совместимости);
  - [x] глубокое слияние (`merger`), схема `Option`/`Section`, `unpack_as`;
  - [x] валидаторы (`internal/validators`), тип hint'ов `HEX`/`OCT`/`INLINED_ITEMS`;
  - [x] `patch_raw` (legacy-миграции: `wol`, `otg`, `otgnet`, `streamer`, `gpio.pulse`);
  - [x] `patch_dynamic` для `kvmd.hid` (`ch9329`), `kvmd.atx` (опции `disabled`/`gpio`), `kvmd.msd` (опции `disabled`/`otg`) и `kvmd.auth` (`gpio` — вне scope);
  - [x] dump-режим `-m` / `-M`.
- [x] `internal/htserver`:
  - [x] Unix-сокет + `SO_PASSCRED` (на Linux), `chmod`, удаление старого сокета;
  - [x] реестр `(method, path, authRequired, allowUSC, handler)` + мидлвари;
  - [x] JSON-конверт `{"ok","result"}` / `{"ok":false,"result":{"error","error_msg"}}`;
  - [x] WS: текстовые события и бинарные кадры, heartbeat, broadcast;
  - [x] access-log в формате `aiohttp.AccessLogger` (директивы `%a`/`%t`/`%P`/`%r`/`%s`/`%b`/`%T`/`%Tf`/`%D`/`%{X}i`/`%{X}o`, `%P` — auth-info).
- [x] `internal/htclient` — WS/HTTP-клиент (замена `clients/`).
- [x] `internal/{logging,aioproc,aiotools,tools,env}`; [x] `fsnotify` (обёртка без рантайм-потребителей).
- [x] `internal/keyboard` — генератор `cmd/genkeymap` из `keymap.csv` + `KEYMAP`/`WEB_TO_EVDEV`.
- [x] `cmd/kvmd` — точка входа: парсинг аргументов, загрузка конфига, `--run`, `-m`/`-M`.
- [x] Применение hint'ов (`HEX`/`OCT`/`INLINED_ITEMS`) при дампе YAML.

**Готово, когда:** бинарник стартует, читает существующие конфиги, слушает сокет,
отвечает на WS `ping`→`pong` и на бинарный ping (op 0 → op 255).

**Статус:** критерий готовности достигнут — `kvmd -M` корректно собирает конфиг из
реального `main.yaml`, сервер на Unix-сокете отвечает на WS `loop`/`ping` и бинарный
ping (покрыто `internal/htserver/htserver_test.go`).

---

## Фаза 1 — Ядро KVM (P0)

Цель: рабочий путь «клавиатура/мышь/видео» через CH9329 на x86.

- [x] `internal/plugins/hid`:
  - [x] `BaseHid` (интерфейс, состояние, джитглер, события);
  - [x] **`ch9329`** — протокол UART→USB-HID (см. [hid-protocol.md](hid-protocol.md));
  - [ ] ~~`serial` (`_mcu` протокол)~~ — **вне scope** (не требуется);
  - [ ] ~~`otg`/`bt`/`spi` — заглушки/за build-тегами (P2)~~ — **вне scope**.
- [x] `internal/plugins/atx` — интерфейс `BaseAtx`, тип `disabled`, опции `gpio`;
  [ ] ~~реальные GPIO-реле (libgpiod/aiogp, `AioExclusiveRegion`)~~ — **вне scope**.
- [x] `internal/plugins/msd` — интерфейс `BaseMsd`, reader/writer-абстракции,
  тип `disabled`, опции `otg`; [ ] ~~реальное OTG-хранилище и стриминг образов~~ — **вне scope**.
- [x] `internal/plugins/auth` — `htpasswd` (LDAP salted SHA, `$6$`/`$5$`/`$apr1$`) и `forbidden`;
  [ ] ~~внешние бэкенды `http`/`ldap`/`pam`/`radius`/`onetime`~~ — **вне scope**.
- [x] `internal/apps/kvmd` — каркас демона и HID-подсистема:
  - [x] `AuthManager` (login/logout, токены, expire/extend, USC, TOTP, `force_users`);
  - [x] `InfoManager` (system/auth/meta/extras/health/uptime/node/fan, legacy `hw`);
  - [x] `Streamer` — `Params`, `Runner` (запуск/рестарт/остановка `ustreamer`),
    `/state`, snapshot/preview, `TriggerState`/`PollState` и stream-контроллер;
  - [x] HTTP/WS-хендлеры `/hid*`, `/info`, `/ws`, `/streamer*`, `/auth/*`,
    `/atx*` и `/msd*` (тип `disabled`); `/gpio*` — **вне scope**.
- [x] Бинарный WS-протокол ввода (`op` 0–5) — байт-в-байт.
- [x] Golden-тесты совместимости против Python-демона — срез №1 (HID/auth/info/streamer,
  HTTP+WS), см. `internal/apps/kvmd/testdata/golden`; полный паритет — в Фазе 2.

**Готово, когда:** существующий фронтенд подключается, вводит клавиши/мышь через
CH9329, видит состояние стрима и HID.

**Статус:** HID-путь (CH9329 + WS-ввод + `/hid*` + broadcast), auth-слой
(`/auth/*`, cookie-сессии, expire/extend, TOTP, USC), info-слой
(`InfoManager`, `/info`, WS `info`, legacy `hw`) и streamer
(`Params`, `Runner`, `/state`, snapshot/preview, HTTP-API `/streamer*`,
stream-контроллер, WS `streamer`/`clients`), ATX-подсистема (тип `disabled`,
`/atx*`, WS `atx`; `gpio` — только опции конфига) и MSD-подсистема (тип
`disabled`, `/msd*`, WS `msd`; `otg` — только опции конфига) реализованы и
покрыты unit/integration-тестами. Все остальные пункты Фазы 1 (MSD `otg`,
HID `otg`/`bt`/`spi`, ATX `gpio`, HID `serial`, `/gpio*`, внешние auth) помечены
как **вне scope**.

---

## Фаза 2 — Полный функционал kvmd (P1)

- [x] ~~`internal/plugins/msd` — OTG (build-tag) / `disabled` (x86 по умолчанию)~~ — **вне scope** (остаётся `disabled`).
- [x] ~~`internal/plugins/ugpio` — все 20+ драйверов~~ — **вне scope** (подсистема `/gpio*` не требуется).
- [x] `internal/apps/kvmd`:
  - [x] `snapshoter` — периодические снапшоты `kvmd.snapshot` (idle/live-интервалы,
    wakeup через HID, ретраи, удержание `ustreamer` во время снапшота);
  - [x] `logreader` (через `s6-log` в Docker и `journalctl` вне Docker); [x] ~~`alerts`~~ — **вне scope**
    (донат-баннер, зависит от `kvmd-pst`); (`switch` — вне scope, см. ниже);
  - [x] `info/fan`, `info/health`, `info/uptime`, `info/extras` (отклонения см. `status.md`); клиент `kvmd-fan.sock` реализован (systemd-статус, HTTP и фильтрация timestamp);
  - [x] `api/export` (Prometheus metrics; без gpio-метрик);
  - [x] ~~`api/redfish` (root/atx/msd)~~ — **вне scope**.
- [x] ~~Остальные `auth`-бэкенды: `http`, `ldap`, `pam`, `radius`, `onetime`~~ — **вне scope** (`forbidden` уже есть).
- [x] Раздел `/streamer/ocr` и `kvmd.ocr` — **исключены** (ADR-006).

**Готово, когда:** достигнут паритет REST+WS API с Python-версией (кроме OCR и
исключённых фич), golden-тесты зелёные.

**Статус:** критерий готовности достигнут. Access-log пишется в формате
`aiohttp.AccessLogger` (с auth-info в `%P`), `GET /export/prometheus/metrics`
покрыт golden-сценарием `base`; все пункты чеклиста закрыты, оставшиеся
помечены как **вне scope**.

---

## Фаза 3 — Сопутствующие демоны (P1)

- [x] Общая база: `internal/kvmdclient`, `internal/ustreamer` (HTTP), keymap/symmap,
  `internal/network` (TCP-сервер, `GetListenHost`).
- [x] `internal/apps/vnc` — RFB-сервер (шифрование, кодировки, рендер, шрифты).
  - [x] B1: `kvmd-vnc`/`kvmd vnc`, RFB 3.3/3.5/3.7/3.8, None/VNCAuth, ServerInit.
  - [x] B2: VeNCrypt 0.2, `VeNCrypt/None`, `VeNCrypt/Plain` (через kvmd auth) и
    `VeNCrypt/VNCAuth` (DES-challenge).
  - [x] B3: TLS/X509-варианты VeNCrypt, self-signed сертификаты, mapping
    `vnc.server.tls.ciphers` и timeout TLS handshake. `TLS*` работают как
    сертификатные; anonymous TLS не поддерживается.
  - [x] C1: `ClientEncodings`, JPEG quality, pseudo-encodings, ContUpdates
    (150), QEMU Key Event (255), extended mouse, таймаут SetEncodings.
  - [x] C2: kvmd WS (`stream=1`), HID-клавиатура/мышь/колесо/extended buttons,
    модификаторы и fake Shift, clipboard-print Alt+Alt+P.
  - [x] C3: streamer-абстракция (memsink JPEG/H264 + HTTP), очередь 10 кадров,
    JPEG/Tight, text-JPEG (Azbuka04), resize без RESIZE.
  - [x] C4: H264, RESIZE/RENAME/LEDS/ContUpdates, общий `SharedParams`,
    закрытие WS/stream при отключении, документация и E2E.
  - [x] D1–D5: живая приёмка на реальном ustreamer/TigerVNC
    (`make vnc-live`, `docs/vnc-acceptance.md`), исправления memsink ABI
    v8/v11, offline-H264 fallback, JPEG-only quality, credentials в kvmd WS. H264
    проверен на synthetic memsink, hardware-H264 — на PiKVM.
- [x] ~~`internal/apps/ipmi` — RMCP/RMCP+ (аутентификация, SOL)~~ — **вне scope**
  (не требуется для простого KVM-подключения x86).
- [x] `internal/apps/media` — memsink + HTTP/WS (`kvmd media`/`kvmd-media`).
- [x] ~~`internal/nbd` — контроллер/устройство/процесс + remotes (nfs/smb/sftp/http/nbd)~~ — **вне scope** (нужен только для MSD `otg`).
- [x] ~~`internal/apps/pst` + `pstrun`~~ — **вне scope** (нужны только для switch и alerts).
- [x] ~~`otg`, `otgnet`, `otgmsd`, `otgconf`~~ — **вне scope** (OTG-бэкенды не требуются);
- [x] ~~`oled`, `watchdog`, `localhid`~~ — **вне scope**.
- [x] `htpasswd`, `totp`, `override` — утилиты и общий dispatcher подкоманд в `cmd/kvmd`.
- [x] `edidconf`: библиотека EDID, CLI, пресеты и управление `v4l2-ctl`.
- [x] `ngxmkconf`: `kvmd-nginx-mkconf` с оригинальным движком Mako.
- [x] ~~`swctl`~~ — **вне scope** (управление switch).
- [x] ~~`janus`~~ — **вне scope** (`janus` остаётся внешним по ADR-005).
- [x] ~~Helper `remount`~~ — **вне scope** (PST/OTG).
- [x] Helper `swapfiles`: Linux `renameat2(RENAME_EXCHANGE)`, entry point `kvmd-helper-swapfiles`.

**Готово, когда:** все entry points из `setup.py`, оставшиеся в scope, имеют Go-аналог
и проходят smoke-тесты.

---

## Фаза 4 — Встраивание внешних бинарников

**Не выполняется.** `nginx`, `ustreamer`, `janus` остаются внешними (ADR-005).
Раздел сохранён для истории; работы здесь нет.

---

## Фаза 5 — Полный запуск через Docker Compose (P1)

**Цель.** На чистом Linux x86_64 оператор указывает пароли и пути к устройствам
в `deploy/.env` и запускает из корня проекта:

```sh
docker compose --env-file deploy/.env -f deploy/compose.yaml up -d --build --wait
```

На хосте нужны Docker Engine с Compose v2, драйверы ядра и доступные устройства
V4L2 и USB–UART. Все процессы приложения, зависимости CLI (включая Mako и
`v4l2-ctl`) и средства приёмки поставляются в образах. Установка Go, Python,
Make, nginx, пакетов KVMD и systemd-юнитов приложения на хосте не требуется.
Штатный профиль и его исключения описаны в [deploy/README.md](../deploy/README.md).

**Исходное состояние.** В [compose.yaml](../deploy/compose.yaml) уже есть
`pikvm` (s6, kvmd, media, VNC и ustreamer), `web` (nginx и фронтенд),
проверки готовности, проброс устройств и тома конфигурации и сокетов. CI
проверяет структуру Compose и собирает образы amd64/arm64. Запуск собранного
стека и прохождение пользовательских сценариев — отдельные критерии этой фазы.

Каждый этап завершается проверкой и отдельным коммитом.

1. **[x] 5.1. Первый запуск и зависимости.** Сделать команду выше основным
   сценарием в инструкции. Сверить команды запуска, служебных пользователей,
   GID устройств, пути сокетов, `/dev/shm` и томов с образами. Проверить
   холодный старт с пустыми томами, понятную ошибку при неверном пути
   устройства и готовность обоих сервисов при корректных настройках.

   Проверено на Linux amd64 с образами из `9d8526c`. Compose создал пустые тома
   и дождался готовности обоих контейнеров. Пользователь `kvmd` получил
   группы видеозахвата и USB–UART. Docker выдал понятную ошибку для
   отсутствующего узла устройства в отдельном запуске.
2. **[ ] 5.2. Проверить функции в контейнерном окружении.** Выполнить
   `nginx -t` в `web` для фактически используемого конфига. Отдельно
   сгенерировать конфиг через упакованный `kvmd-nginx-mkconf` и проверить
   его nginx с соответствующими include-файлами и тестовым сертификатом.
   Проверить `swapfiles` на Linux, импорт/экспорт EDID и вызов остальных
   поддерживаемых CLI по установленным именам через `docker compose exec`.
   Для `/api/log`, `info/extras` и `info/fan` проверить контракт без systemd
   и journald хоста. Где функция включена, обеспечить источник данных внутри
   стека; для опционального вентилятора проверить также режим без устройства.

   На стенде прошли `nginx -t` для рабочего и сгенерированного Mako-конфигов,
   обмен файлов и круговой импорт/экспорт EDID внутри образов. Проверены
   вход через nginx, WebSocket, тестовый JPEG от захвата и баннер VNC.
   `info/extras` показывает VNC, `info/fan` без вентилятора возвращает
   `monitored=false`. После обновления backend до `18417dd` эндпоинт
   `/api/log` отдаёт историю трёх служб через nginx. Без авторизации
   возвращается HTTP 401. При принудительной ротации `follow` доставил
   каждую тестовую запись один раз, а история сохранила архив.
   CH9329 не ответил на запрос состояния. Управляемый ПК к стенду не подключён.
3. **[ ] 5.3. Поднимать стек в CI.** Добавить тестовый Compose override
   с источником кадров и эмулятором CH9329 для Linux-раннера без KVM-железа.
   Использовать те же образы приложения, вход через nginx и отдельный контейнер
   с браузером и VNC-клиентом. Критерий: вход в штатный UI, защита API до входа,
   обмен по WebSocket, получение MJPEG-кадра и VNC-кадра, нажатие и отпускание
   клавиши с подтверждением на стороне эмулятора. При сбое сохранять статусы
   сервисов и логи. Подключать эмуляторы через тестовый Compose override.

   Скрипт `bash scripts/docker-e2e.sh` собрал образы и прошёл весь сценарий
   на Linux amd64 с Docker Compose. При намеренной подмене клавиши тест
   завершился с кодом 1, сохранил статусы, логи и дамп CH9329, затем удалил
   контейнеры и тома тестового проекта. Первый запуск задания в GitHub
   Actions ожидается после публикации коммитов.
4. **[x] 5.4. Проверить эксплуатацию и обновление.** На заполненном томе
   изменить настройки, перезапустить и пересоздать контейнеры. Проверить
   сохранность конфигурации, ротацию паролей и повторное подключение клиентов.
   Зафиксировать совместимые версии пары образов; проверить обновление и
   возврат к предыдущей версии с резервной копией тома. Добавить команды
   диагностики, резервного копирования и восстановления в инструкцию.

   На отдельном Compose-стеке Linux amd64 изменения `meta.yaml`, `web.css`
   и `override.yaml` пережили обычный restart и пересоздание обоих
   контейнеров. После каждого запуска Chromium и VNC подключились заново,
   получили кадр и передали команды ввода эмулятору CH9329.
   После смены паролей через `.env` новые пароли сработали в браузере и VNC.
   Со старым паролем веб-вход вернул HTTP 403, а VNC вернул отказ RFB
   в аутентификации. Настройки из тома сохранились.

   Проверено обновление пары `pikmgo-backend:9d8526c` и
   `pikmgo-web:9d8526c` на backend `18417dd` с той же версией web.
   На обновлённой паре сохранились настройки, работали браузер и VNC,
   а `/api/log` отдавал историю. При откате проверена SHA-256 архива,
   восстановлены настройки и права файлов учётных данных в новом томе.
   Старая пара успешно запустилась на этом томе с рабочими видео и вводом.
   На ней воспроизвёлся известный HTTP 500 от `/api/log` без journald.

   Команды из [инструкции](../deploy/README.md#backup-update-and-rollback)
   повторно прошли на отдельном Compose-проекте. Эмулятор uStreamer
   получил настройку 25 FPS из восстановленного тома, а
   `/api/streamer` подтвердил её применение.
5. **[x] 5.5. Принять релиз на Linux amd64 с реальным железом.** Запустить
   основной Compose с HDMI-захватом и CH9329/PL2303HX. Подтвердить изображение
   в браузере и VNC, клавиатуру и мышь на целевом ПК, восстановление после
   перезапуска и переподключения устройства. Проверить применение EDID на
   совместимом захвате. В протоколе указать версии образов, модели устройств
   и результаты; отдельно зафиксировать то, что проверялось только в CI.

   Приёмка 2026-11-28 на основном Compose-проекте `pikmgo`.
   Образы `pikmgo-backend:18417dd` и `pikmgo-web:9d8526c`. Захват
   MACROSILICON 2109 (UVC `345f:2109`), ввод через CH9329 и PL2303
   (`067b:2303`).

   - Chromium через nginx отобразил рабочий стол целевого ПК по MJPEG
     1920×1080. Клиент VNC декодировал кадры того же размера в Tight и JPEG.
   - При нажатии Caps Lock из браузера целевой ПК переключил индикатор.
     Повторное нажатие вернуло исходное состояние. На двух кадрах HDMI
     виден курсор в координатах, отправленных браузером.
   - Журнал Linux зафиксировал отключение и повторное обнаружение UVC и
     PL2303. Захват и HID заработали на исходных узлах `video0` и
     `ttyUSB0` в том же контейнере. После перезапуска backend оба сервиса
     вернулись в `healthy`, Chromium и VNC снова получили реальные кадры,
     а клавиатура и мышь вернулись в состояние `online`.
   - Драйвер `uvcvideo` вернул `Inappropriate ioctl for device` на
     `VIDIOC_G_EDID`. Редактор EDID проверен в контейнере на этапе 5.2.
     Проверка записи EDID требует захвата с поддержкой V4L2 EDID.
   - Доставка событий ввода от VNC до CH9329 проверена на эмуляторе в 5.3.
     Реакция целевого ПК на ввод подтверждена через браузер.

**Фаза завершена**, когда опубликованные инструкции воспроизводят запуск и
обновление на чистом хосте, контейнерные E2E проходят в CI, а основной профиль
прошёл проверку с физическим захватом и вводом.

---

## Вне scope

По решению для этого проекта не реализуется:

- **`kvmd-oled`, `kvmd-watchdog`, `kvmd-localhid`** — OLED-дисплей, RTC watchdog
  и ввод с локальных устройств не требуются.
- **`/switch`** — KVM-свитч (`apps/kvmd/switch/*`: chain/device/proto/state/storage,
  EDID и цвета портов) и связанные с ним API/UI. Многопортовый свитч не нужен.
- **IPMI (`internal/apps/ipmi`) — RMCP/RMCP+ и SOL** — эмуляция BMC для
  `ipmitool` и IPMI-ориентированной инфраструктуры. Для простого подключения к
  x86 не требуется: видео/клавиатура/мышь идут через VNC/HID, питание — через
  ATX, консоль — через VNC.
- `kvmd-update-switch` и прочие утилиты управления свитчем.
- **`/gpio*` (ugpio)** — `UserGpio` и все драйверы (`gpio`, `wol`, `ipmi`, `amt`,
  `hidrelay`, сетевые/USB-реле, `hue`, `servo`, `pwm`, `cmd`, `noop` и т.д.);
  вместе с `patch_dynamic` для `kvmd.gpio`. Универсальная панель кнопок/индикаторов
  в этом проекте не нужна.
- **HID `serial` (`_mcu`)** — запасной serial→HID-бэкенд не требуется.
- **HID `otg`/`bt`/`spi`** — заглушки/альтернативные HID-бэкенды не требуются.
- **ATX `gpio`** — реальное реле питания (libgpiod/aiogp, `AioExclusiveRegion`,
  `AioReader`); остаются только тип `disabled` и опции конфига для дампа.
- **MSD `otg`** — реальное OTG-хранилище, стриминг образов и NBD; остаётся тип
  `disabled` и опции конфига. Нужен USB OTG device-режим, которого нет на x86.
- **Сопутствующие OTG-демоны** `otg`, `otgnet`, `otgmsd`, `otgconf` — не
  требуются (все OTG-бэкенды вне scope).
- `info/fan` возвращён в scope и реализован: состояние systemd-службы и `/state` через Unix-сокет.
- **`alerts`** — донат-баннер (`GET /alerts`, `POST /alerts/ack`, WS `alerts`);
  зависит от `kvmd-pst` и в проекте не нужен.
- **`api/redfish`** (`/redfish/v1`, root/atx/msd) — DMTF Redfish-интеграция не
  требуется.
- **`NBD`, `PST`, `pstrun`** — нужны только для MSD `otg`, switch и alerts,
  которые уже вне scope.
- **`swctl`** — управление KVM-свитчем не требуется.
- **`janus` / WebRTC** — исключены из штатного Docker-стека; по умолчанию видео в браузере идёт через MJPEG, Direct H.264 доступен через VAAPI-оверлей без Janus.
- **Helper `remount`** — обслуживает PST/OTG; `swapfiles` пока остаётся в плане.
- **Внешние auth-бэкенды** `http`/`ldap`/`pam`/`radius`/`onetime`; остаются
  `htpasswd` и `forbidden`.

---

## Порядок и зависимости

```
Фаза 0 ──► Фаза 1 ──► Фаза 2 ──► Фаза 3 ──► Фаза 5
                     └──────────────────────► (golden-тесты, упаковка)
```

## Риски

| Риск | Митигация |
|---|---|
| Расхождения API/WS | Golden-тесты «Python ↔ Go» с первых дней Фазы 1 |
| Семантика `yamlconf` | Тесты слияния/валидации на реальных конфигах всех платформ |
| Платформенная изоляция | Build-теги `linux/amd64` как основной профиль сборки |
| Объём (36k LOC + демоны) | Фазовость; рабочий результат уже после Фазы 1 |
| VNC — сложный протокол | Отдельная фаза, изолированный пакет `apps/vnc` |
