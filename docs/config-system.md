# Конфиг-система: `yamlconf` → Go

Документ описывает, как воспроизвести поведение Python-конфига, чтобы существующие
YAML-файлы работали без изменений (ADR-007).

Источники: `kvmd/apps/__init__.py`, `kvmd/apps/_scheme.py`, `kvmd/yamlconf/*`,
`kvmd/validators/*`.

## 1. Пути и приоритеты

Аргументы CLI (те же значения по умолчанию):

| Аргумент | По умолчанию |
|---|---|
| `--main-config` | `/usr/lib/kvmd/main.yaml` |
| `--legacy-auth-config` | `/etc/kvmd/auth.yaml` (устарел, только совместимость) |
| `--override-dir` | `/etc/kvmd/override.d` |
| `--override-config` | `/etc/kvmd/override.yaml` |

Порядок сборки `override`:

1. **main** — базовые значения (не override, а «дефолты»).
2. **legacy auth** — если файл существует: `merge(override, {"kvmd":{"auth": <auth.yaml>}})`.
3. **override.d/** — все `*.yaml` в **отсортированном** порядке имён, последовательно merge.
4. **override.yaml** — ручные переопределения, merge поверх.
5. **test_override** — только для тестов.

Слияние — **глубокое** (`yaml_merge`): словари рекурсивно объединяются, скаляры/списки
заменяются.

## 2. Схема

Схема — вложенный `dict`, листья — `Option`:

```
Option(
    default,          # значение по умолчанию
    type=callable,    # валидатор/коэрсер (если None — тип default)
    if_none=...,      # подстановка при None
    if_empty=...,     # подстановка при пустом значении (0, "", [])
    unpack_as="name", # под каким именем отдавать в _unpack()
    hint=Hint.NONE,   # подсказка для дампера: HEX / OCT / INLINED_ITEMS
)
```

Сборка конфига (`make_config(main, override, scheme)`):

- Для каждого ключа схемы:
  - если `Option`:
    - `option.default = main[key]`, **если** ключ есть в `main` и значение не равно дефолту;
    - `value = override.get(key, option.default)`;
    - `if_none` / `if_empty` — подстановки;
    - иначе `value = option.type(value)` (с ошибкой `ConfigError` при невалидности);
  - если `dict` — рекурсивный спуск (`main`/`override` подразделы);
  - иначе — ошибка определения схемы.

Результат — `Section` (dict + методы `_unpack`, `_get_default`, `_get_hint`, и т.д.).
`Section._unpack(ignore=[...])` отдаёт плоский dict для `**kwargs` конструкторов;
вложенные `Section` распаковываются рекурсивно; имена берутся из `unpack_as` или ключа.

## 3. Legacy-патчи (`patch_raw`)

Применяются к `main` и `override` до сборки:

- `kvmd.gpio.scheme.*.pulse == false` → `{"delay": 0}`;
- `otgnet.iface.ip_cmd` / `otgnet.firewall.iptables_cmd` → `otgnet.commands.*`;
- `otg.{msd,acm,drives}` → `otg.devices.{msd,serial,drives}`;
- `kvmd.wol` → `kvmd.gpio.drivers.__wol__` + `scheme.__wol__`;
- `kvmd.streamer`:
  - `desired_fps` (скаляр) → `{default: ...}`;
  - `max_fps` → `desired_fps.max`;
  - `resolution` (скаляр) → `{default: ...}`;
  - `available_resolutions` → `resolution.available`.

## 4. Динамические опции (`patch_dynamic`)

После первой сборки в схему подмешиваются опции плагинов, выбранных по `type`:

- **auth**: `kvmd.auth.internal.type` → `get_auth_service_class(...).get_plugin_options()`;
  при наличии `external.type` — аналогично.
- **hid** / **atx** / **msd**: `kvmd.<section>.type` → опции соответствующего плагина.
- **gpio**: читается `main`+`override`, перечисляются драйверы (`kvmd.gpio.drivers.*`,
  по умолчанию `__gpio__` = `gpio`) и каналы (`kvmd.gpio.scheme.*`); для каждого
  драйвера/канала строятся `Option` с учётом режима (`input`/`output`), пина,
  `busy_delay`, `initial`, `switch`, `pulse{delay,min,max}` или `debounce`.

Если что-то подмешалось (`rebuild=True`) — сборка конфига повторяется.

## 5. Дерево секций (верхний уровень)

```
clients.{kvmd,nbd,pst,streamer.http}.timeout
kvmd:
  server.{unix,unix_rm,unix_mode,heartbeat,access_log_format}
  auth.{enabled,expire,extend,allow_redirects,usc,internal,external,totp}
  info.{meta,extras,hw,fan}
  log_reader.enabled
  prometheus.auth.enabled
  hid.{type,keymap,...}            # dynamic
  atx.{type,...}                   # dynamic
  msd.{type,...}                   # dynamic
  streamer.{forever,reset_delay,shutdown_delay,state_poll,quality,resolution,
            desired_fps,h264_bitrate,h264_gop,h264_boost,slowdown,passthrough,
            unix,timeout,snapshot_timeout,process_name_prefix,
            pre_start_cmd*,cmd*,post_stop_cmd*}
  snapshot.{idle_interval,live_interval,wakeup_key,wakeup_move,online_delay,retries,...}
  gpio.{state_poll,drivers,scheme,view}   # dynamic
  switch.{device,default_edid,ignore_hpd_on_top}
  ocr.*                             # ИСКЛЮЧЕНО (ADR-006)
media.{server,memsink}
pst.{server,ro_retries_delay,ro_cleanup_delay,remount_cmd}
otg.{vendor_id,product_id,...,devices{hid,msd,serial,ethernet,audio,camera,drives}}
otgnet.{iface,firewall,commands}
nbd.{server,device,use_blkroset}
ipmi.{server,auth,sol}             # вне scope (ADR-012), остаётся для дампа
vnc.{desired_fps,mouse_output,keymap,scroll_rate,server,memsink,auth}
nginx.{http,https}
janus.{stun,check,cmd*}
watchdog.{rtc,timeout,interval}
oled.{width,height,rotate,fahrenheit,credentials,contrast}
```

> Полные значения по умолчанию и валидаторы — в `../kvmd/kvmd/apps/_scheme.py`
> (836 строк). При реализации перенести их в Go-схему эквивалентно.

## 6. Режимы дампа

- `-m` / `--dump-config` — вывести итоговый конфиг (со всеми override).
- `-M` / `--dump-config-changes` — только изменённые относительно дефолтов поля.
- `--run` — обязателен для запуска сервиса («защита от случайного старта»).

При дампе конфиг собирается с `load_all=True` (все плагины, все опции).

## 7. Реализация в Go (`internal/config`)

Предлагаемая структура:

```go
type Option struct {
    Default  any
    Type     Validator        // функция приведения/валидации
    IfNone   any              // sentinel, если не задан
    IfEmpty  any
    UnpackAs string
    Hint     Hint
}

type Section struct {
    values  map[string]any
    options map[string]Option
}

func Make(main, override map[string]any, scheme Scheme) (*Section, error)
```

Ключевые требования:
- **Типизация по схеме**, не по YAML: значения приводятся `Option.Type`.
- **Порядок и семантика слияния** — как в Python (см. §1–§2).
- **`unpack_as`** — именованный маппинг для конструкторов подсистем.
- **Динамические плагины** — реестр плагинов с `Options()` (аналог `get_plugin_options`).
- **Диагностика**: те же тексты ошибок вида
  `Invalid value ... for key 'a/b/c': ...` (для совместимости с логами/тестами).

## 8. Тесты

- Слияние `main` + `override.d` + `override` на реальных конфигах всех 20 платформ
  (`configs/kvmd/main/*.yaml`) + тестовых `override`.
- Эквивалентность `-m`-дампа: Python vs Go.
- Legacy-патчи: фикстуры старых конфигов → ожидаемое дерево.
- Динамические опции: каждый тип `hid/atx/msd/auth` + все драйверы `gpio`.
