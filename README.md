<div align="center">

<img src="app/src-tauri/icons/128x128.png" width="88" alt="">

# Astra

**Умный VPN для Windows: включается в один клик и сам знает, что пускать через VPN.**<br>
Списки заблокированного уже внутри — всё остальное идёт напрямую, на полной скорости.

[![Выпуск](https://img.shields.io/github/v/release/MadBl1ss/astra-app?label=%D0%B2%D1%8B%D0%BF%D1%83%D1%81%D0%BA&color=3ddc97)](https://github.com/MadBl1ss/astra-app/releases/latest)
[![CI](https://github.com/MadBl1ss/astra-app/actions/workflows/ci.yml/badge.svg)](https://github.com/MadBl1ss/astra-app/actions/workflows/ci.yml)
[![Лицензия: MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)
![Windows 10 | 11](https://img.shields.io/badge/Windows-10%20%7C%2011-0078D4?logo=windows&logoColor=white)

[**Скачать**](https://github.com/MadBl1ss/astra-app/releases/latest) · [Установка](#установка) · [Как устроена](#как-устроена) · [Сборка](#сборка-из-исходников) · [**English**](#english)

<br>

<img src=".github/assets/home-dark.png" width="820" alt="Главный экран Astra: VPN подключён, развилка «через VPN» и «напрямую», визуализация «Горизонт», сервер, режим «Смарт» и Kill-switch">

</div>

## Почему Astra

**Включил — и забыл.** Astra сама разводит трафик: что заблокировано —
через VPN, всё остальное — напрямую, без потери скорости. Ни правил
маршрутизации, ни geo-файлов, ни конфигов.

<table>
<tr>
<td width="50%" valign="top">

**Готовые списки**<br>
Тысячи сайтов, заблокированных и замедленных в России, уже внутри: YouTube,
Instagram, X, ChatGPT, Claude, Gemini. Списки обновляются сами, а Telegram,
WhatsApp, Discord и Spotify сразу идут через VPN.

</td>
<td width="50%" valign="top">

**Умный режим «Смарт»**<br>
Через VPN — только то, чему он нужен. Банки, Госуслуги и маркетплейсы идут
напрямую: не ругаются на зарубежный адрес и не тратят трафик подписки. Нужно
всё через VPN — один клик.

</td>
</tr>
<tr>
<td valign="top">

**Один клик — и подключено**<br>
Служба уже запущена, списки уже на диске, серверы перед стартом не
перебираются. Кнопка просто включает VPN: без долгого ожидания и без
запросов прав администратора.

</td>
<td valign="top">

**Смена сервера на лету**<br>
Сервер и режим меняются без перезапуска движка. Astra ждёт подтверждения
от него, прежде чем показать успех. Открытым соединениям может понадобиться
переподключение.

</td>
</tr>
<tr>
<td valign="top">

**Kill-switch в Windows**<br>
Пока защита активна, сетевой экран ограничивает выход в интернет при
перезапуске движка. На главной видно, действует ли защита прямо сейчас.

</td>
<td valign="top">

**Понятно и открыто**<br>
Главная с первого взгляда отвечает «всё ли в порядке», уведомления — только
о настоящих проблемах и человеческими словами. Открытый код (MIT), без
аккаунтов, рекламы и телеметрии.

</td>
</tr>
</table>

## Возможности

### Раздельный туннель

- **Два режима.** «Смарт»: через VPN — только то, чему он нужен. «Весь
  трафик»: через VPN — всё, кроме локальной сети и списка «Напрямую». Чем
  они отличаются и когда какой включать, объясняет само окно — значок «i»
  рядом с переключателем.
- **Автосписки.** Сайты, заблокированные и замедленные в России: YouTube,
  Instagram, X, ChatGPT, Claude, Gemini и тысячи других. Служба обновляет их
  автоматически.
- **Свои списки** «Через VPN» и «Напрямую»: программы, сайты с поддоменами,
  точные имена, слова в адресе, IP-сети. Сразу после установки в первом —
  Telegram, WhatsApp, Discord, Spotify, Roblox и другие. В диалоге «Из
  запущенных» видны настоящие значки программ и названия открытых окон с
  поиском по ним.
- **«Соединения сейчас»** — живая таблица: программа, адрес, путь. Перенести
  программу в другой список — одна кнопка.
- **«Куда пойдёт»** — проверка программы или сайта: через VPN или напрямую и
  по какому правилу.
- Правила применяются на лету, без переподключения.

### Защита

- **TUN.** Перехватывается весь трафик системы, а не только программы,
  которые слушаются системного прокси.
- **Замок (kill switch)** на Windows Filtering Platform. Переключатель
  задаёт, включать ли защиту вместе с VPN. Если Windows не смогла применить
  защиту, VPN может работать без неё. Astra покажет предупреждение.
- **DNS в режиме «Смарт».** В «Настройках» → «Сеть» по умолчанию выбран
  «Раздельный»: обычные сайты ищет твоя сеть (они продолжат открываться даже
  при сбое VPN-сервера), а сайты и программы из списка «Через VPN» (в том
  числе выбранные браузеры) ищут адреса через VPN, когда делают DNS-запрос
  сами. «Защищённый» отправляет через VPN почти все DNS-запросы (кроме
  локальных имён, VPN-серверов и доменов из списка «Напрямую»), но при сбое
  сервера могут не открыться и прямые сайты — при включении Astra отдельно
  предупреждает об этом. Смена настройки перезапускает VPN.
- **Защищённый DNS-сервер (DoH).** В «Настройках» → «Сеть» можно выбрать
  DNS-сервер поверх HTTPS для запросов через VPN: Cloudflare (`1.1.1.1`, по
  умолчанию), Google, Quad9, AdGuard (с блокировкой рекламы и трекеров) или
  свой адрес `https://…`. Смена настройки перезапускает VPN.
- **IPv6** можно заблокировать.
- Подписки и ключи хранит служба в `C:\ProgramData\Strelka`; обычный
  пользователь эту папку не читает.

### Надёжность

- **Служба Windows**: если VPN был включён, он поднимется вместе с
  компьютером — без окна и до входа в систему.
- **Диагнозы**: сервер не отвечает, все серверы не отвечают, нет интернета,
  нет сети, соединение нестабильно, движок перезапускается — каждый со своим
  текстом и советом.
- **Запасной сервер** включается в настройках. Если выбранный перестал отвечать, Astra
  переключится на первый работающий из избранных. Порядок избранных
  задаёшь перетаскиванием.
- **Свои уведомления** с кнопками действий. Можно оставить только проблемы
  или выключить совсем; в полноэкранной игре или фильме они не появляются.
- **Проверка соединения по шагам**: сеть → интернет → DNS → VPN → сервер →
  сайт через VPN, с советом, что делать. **Отчёт для поддержки** — архив
  логов без ключей и ссылок подписок.

### Серверы и подписки

- Подписка по ссылке или отдельный сервер: **VLESS** (в том числе
  **REALITY** и **XHTTP**), **Trojan**, **Shadowsocks**, **Hysteria2**.
- Подходит и ссылка, которую бот провайдера даёт для Happ, v2RayTun, Hiddify,
  INCY и других приложений, и короткая ссылка на страницу подписки с
  кнопками «Добавить в …»: Astra достаёт из них адрес подписки.
  Зашифрованную ссылку Happ прочитать нельзя — для неё попроси у провайдера
  обычную.
- **Ссылки `astra://` и буфер обмена.** Клик по `astra://…` открывает окно
  добавления с предзаполненной ссылкой и предупреждением (ничего не добавляется
  молча). В диалоге есть кнопка «Вставить из буфера», а если в буфере лежит
  ссылка подписки или сервера, Astra мягко предложит её добавить.
- Остаток трафика и срок подписки с предупреждением, когда они на исходе.
- Пинг, избранное, поиск по имени, стране и адресу.
- **Оценка каждого сервера** от 0 до 100: пинг, его ровность, доля ответов и
  скорость за последние дни. Свежие замеры весят больше старых, частые
  проверки не перетирают историю, а у сервера с парой удачных ответов
  оценка остаётся скромной, пока он не докажет своё. Серверы, которые
  отвечают почти всегда и ровно уже несколько дней, помечены
  «стабильный»; три лучших — карточками над списком. Пока VPN работает,
  Astra раз в 45 минут тихо пингует избранные, лучшие и давно не
  проверенные серверы, чтобы оценка оставалась свежей.
- **Замер скорости**: три пинга и скачивание на несколько секунд через
  каждый выбранный сервер по очереди, со спидометром и итогом «быстрее
  всех». Замер идёт мимо текущего сервера, так что VPN продолжает
  работать; при выключенном VPN Astra замеряет без него. На сервер уходит
  до 25 МБ трафика — сколько всего, окно скажет до начала.
- Проверка всех серверов: у каждого свои 5 секунд, по 16 разом, сверху вниз,
  и на экране видно, какая подписка проверяется и сколько в ней отвечает.
  Работает и при выключенном VPN.
- Сервер меняется на лету, без перезапуска VPN.
- Подписки обновляются сами. При загрузке Astra передаёт провайдеру HWID
  и сведения об ОС. Подробности в разделе [«Приватность»](#приватность).

### Окно

- Tauri 2 и Svelte 5: лёгкое окно на системном WebView2.
- На главном экране видны скорости через VPN и напрямую. В настройках
  оформления можно сравнить глобус с лучом к стране сервера, стеклянную
  сферу и «Горизонт» — чёрную дыру, которая реагирует на трафик и курсор.
  Наведи мышь на миниатюру, чтобы увидеть анимацию до выбора.
- Тёмная и светлая темы, значок в трее, автозапуск.
- **Обновления сами**: о новой версии скажет значок в окне; установщик
  проверяется по подписи.

## Установка

Нужна Windows 10 или 11, 64 бит.

1. Скачай `Astra_<версия>_x64-setup.exe` со страницы
   [выпусков](https://github.com/MadBl1ss/astra-app/releases/latest).
2. Запусти его. Windows SmartScreen может сказать «Windows защитила ваш
   компьютер»: у Astra пока нет подписи кода, поэтому издатель неизвестен.
   Нажми «Подробнее» → «Выполнить в любом случае».
3. Согласись на запрос прав администратора — он нужен один раз, чтобы
   поставить службу.
4. Откроется окно. Вставь ссылку на подписку (её даёт провайдер VPN) или на
   один сервер и нажми «Подключить».

Astra ставится для всех пользователей компьютера: окно — в
`C:\Program Files\Astra`, служба Astra запускается вместе с Windows.

### Обновление

Окно раз в несколько часов проверяет, нет ли новой версии; не ждать можно
кнопкой «Проверить сейчас» в «Настройках» → «О программе». Если версия есть —
над «Настройками» появляется значок «Обновить», а окошко с описанием
изменений откроется само один раз. «Установить сейчас» скачивает установщик,
проверяет его подпись и запускает.

- Windows спросит разрешения: установка — для всех пользователей.
- На минуту VPN и замок выключатся: вместе с окном обновляется служба. Потом
  VPN включится сам, если был включён.
- Подписки и настройки остаются на месте.

До версии 0.1.x Astra называлась «Стрелка». Обновление переименует её
само: старая папка, ярлык и запись в списке программ уйдут, подписки и
настройки останутся.

Можно и вручную: скачать свежий установщик и запустить поверх.

### Удаление

«Параметры» → «Приложения» → «Установленные приложения» → «Astra» →
«Удалить». Удаление останавливает службу, снимает фильтры замка и убирает
службу. Галочка «Удалить данные приложения» стирает и
`C:\ProgramData\Strelka` — подписки и ключи; без неё они остаются, и
переустановка их подхватит.

## Приватность

Astra не собирает телеметрию, не требует аккаунта и не показывает
рекламу. Кроме самих серверов VPN, она обращается вот куда:

| Куда | Зачем |
| --- | --- |
| Адрес подписки, включая резервный адрес при его использовании | Список серверов, остаток трафика и срок подписки. При добавлении и обновлении передаются HWID, тип и версия ОС, а также постоянная строка модели `sing-box-tray`. Это относится и к панелям без лимита устройств |
| GitHub | Проверка новой версии Astra и загрузка автосписков службой |
| ip-api.com | Только если ты включил «Определять город по IP» в настройках. Сервис видит внешний IP компьютера. Запрос идёт по HTTP в обход VPN при включении и затем раз в сутки. При ошибке фоновой проверки возможны повторы каждые 10 минут |
| Google, Cloudflare, Microsoft | Проверки связи. Ручная диагностика дополнительно проверяет доступность YouTube |
| Cloudflare, Hetzner | Во время замера скорости Astra скачивает данные через проверяемый сервер. Hetzner используется как запасной источник |

**HWID** — постоянный идентификатор профиля. Astra создаёт его случайно
при первом использовании или сохраняет прежний при переносе из «Стрелки».
Все подписки в профиле используют один ID. Провайдеры могут сопоставить
запросы по нему. При добавлении отдельного сервера по ссылке запроса
за подпиской нет.

**Город на глобусе** по умолчанию определяется приблизительно по часовому
поясу без сетевого запроса. При обновлении со старой версии запросы по IP
выключены до нового согласия. Уже сохранённый город остаётся на экране.
Можно выбрать город вручную или отключить автоматические запросы в настройках.

**Отчёт для поддержки** сохраняется на компьютере. В нём остаются адреса
серверов, правила и журналы. Проверь архив перед отправкой и не выкладывай его публично.

## Как устроена

```
┌──────────────────────────────────────────────────────────┐
│ Окно — app/            Tauri 2 (Rust) + Svelte 5          │
│   экраны, трей, уведомления, обновление                   │
│   права обычного пользователя                             │
└────────────────────────────▲─────────────────────────────┘
                             │ JSON-RPC по именованному каналу
┌────────────────────────────▼─────────────────────────────┐
│ Служба strelkad — core/   Go, права системы               │
│   подписки, правила, режимы, сборка конфига               │
│   надзор за движками, диагнозы, журнал                    │
│   замок в сетевом экране (WFP)                            │
└──────────┬───────────────────────────────┬───────────────┘
           │ запускает и следит            │ Clash API, 127.0.0.1
┌──────────▼──────────┐   SOCKS   ┌────────▼──────────────┐
│ xray.exe            │◄──────────│ sing-box.exe          │
│ REALITY, XHTTP      │           │ TUN, маршруты, DNS    │
└─────────────────────┘           └───────────────────────┘
```

- **Служба переживает окно.** VPN, замок и проверки работают, когда окно
  закрыто или в систему ещё никто не вошёл.
- **Состояние приходит само.** Служба знает, когда упал движок или сменилась
  сеть, и сразу присылает окну новое состояние — окно ничего не опрашивает.
- **Движки — отдельные процессы** в Job Object: умрёт служба — умрут и они,
  сирот не остаётся. Так sing-box под GPL-3.0 не превращает код Astra в GPL,
  а движок можно обновить без пересборки.
- **Конфиг собирается, а не правится**: из профиля, правил и шаблона, при
  каждом изменении заново.

### Почему так быстро

- **Списки уже в сборке.** Перед стартом движку нечего скачивать.
  Служба загружает свежие версии списков в фоне.
- **Без перебора серверов.** VPN сразу идёт на выбранный сервер. Проверка
  всех серверов — отдельная кнопка, а на запасной переключает служба по
  диагнозу, а не по одному замеру.
- **Адреса серверов резолвятся напрямую**, а не через ещё не поднятый
  туннель.
- **Свободный порт каждый раз.** Порт и секрет для управления движком
  выбираются при запуске, так что зарезервированные Windows порты не мешают.
- **Служба уже работает** с нужными правами: клик по кнопке — просто команда
  ей. Готовность движка она узнаёт по событию, а не по таймеру.
- **Без перезапусков.** Сервер и режим переключаются через API движка, а
  списки правил — это файлы, которые движок перечитывает сам.

## Сборка из исходников

Нужны Go (версия — в `core/go.mod`), Node.js 24 и pnpm 11, Rust (stable) с
инструментами сборки Visual Studio (C++), Windows 10 или 11.

```powershell
cd app; pnpm install; cd ..
.\scripts\build-installer.ps1
# → app\src-tauri\target\release\bundle\nsis\Astra_<версия>_x64-setup.exe
```

Скрипт собирает службу (`core/`), скачивает закреплённые версии движков с их
официальных страниц выпусков и сверяет суммы (`scripts/engines.json`,
`scripts/fetch-engines.ps1`), собирает окно (`app/`) и установщик NSIS. С
переменными `TAURI_SIGNING_PRIVATE_KEY` и `TAURI_SIGNING_PRIVATE_KEY_PASSWORD`
установщик ещё и подписывается для обновлений, а рядом пишется `latest.json`.

Выпуск собирает GitHub Actions (`.github/workflows/release.yml`) по тегу
`v<версия>`: черновик выпуска с установщиком, подписью и `latest.json`.
Версия одна на всё, в `app/package.json`; что изменилось — в
[CHANGELOG.md](CHANGELOG.md), раздел версии становится описанием обновления
в окне.

### Разработка

```powershell
cd core; go vet ./...; go test ./...           # служба
cd app; pnpm check; pnpm test; pnpm contrast   # окно: типы, логика, контраст цветов
cd app; pnpm dev                               # окно в браузере на заглушке службы
```

`pnpm dev` открывает окно на заглушке: `?mock=<сценарий>` показывает
готовые состояния (`ok`, `off`, `server_down`, `no_internet`, `many` и
другие), `&theme=light` — светлую тему. Служба в режиме разработки:
`go run ./cmd/strelkad run --data ../.dev --engines ../engines --no-tun` —
вместо адаптера локальный прокси на `127.0.0.1:20808`, без прав
администратора.

## Благодарности и лицензии

Astra распространяется под лицензией [MIT](LICENSE). Движки запускаются
отдельными процессами без изменений и ставятся вместе с Astra со своими
лицензиями (в папке установки — `licenses\`, там же `SOURCES.txt` с адресами
исходников именно тех версий, что внутри):

- [sing-box](https://github.com/SagerNet/sing-box) — GPL-3.0-or-later;
  полный текст — `licenses\GPL-3.0.txt`;
- [Xray-core](https://github.com/XTLS/Xray-core) — MPL-2.0.

Ещё Astra опирается на:

- [itdoginfo/allow-domains](https://github.com/itdoginfo/allow-domains) —
  списки заблокированных в России сайтов;
- [Twemoji](https://github.com/twitter/twemoji) — флаги стран (CC-BY 4.0);
- [ip-api.com](https://ip-api.com) — место компьютера для глобуса.

Версии движков и откуда они берутся — `scripts/engines.json`.

<br>

---

<div align="center">

<a id="english"></a>

# Astra

**A smart VPN for Windows: one click to connect, and it knows what to send through the VPN.**<br>
Lists of blocked sites are built in — everything else goes direct, at full speed.

[**Download**](https://github.com/MadBl1ss/astra-app/releases/latest) · [Install](#install) · [How it works](#how-it-works) · [Build](#building-from-source) · [**Русский**](#astra)

</div>

*Astra* is Latin for "the stars"; up to 0.1.x the app was called Strelka
(Russian for a railway switch) and updates rename it by themselves. The interface is in Russian; the
project targets users in Russia, where many sites are blocked or throttled
while local banks and services refuse foreign IP addresses.

## Why Astra

**Turn it on and forget it.** Astra splits the traffic itself: what is
blocked goes through the VPN, everything else goes direct, with no loss of
speed. No routing rules, no geo files, no configs.

<table>
<tr>
<td width="50%" valign="top">

**Lists out of the box**<br>
Thousands of sites blocked or throttled in Russia are already inside:
YouTube, Instagram, X, ChatGPT, Claude, Gemini. The lists update
themselves, and Telegram, WhatsApp, Discord and Spotify go through the VPN
from the start.

</td>
<td width="50%" valign="top">

**The Smart mode**<br>
Only what needs the VPN goes through it. Banks, government services and
marketplaces go direct: they don't object to a foreign address and don't eat
your plan's traffic. Need everything through the VPN — one click.

</td>
</tr>
<tr>
<td valign="top">

**One click and you're connected**<br>
The service is already running, the lists are already on disk, servers are
not probed before the start. The button just turns the VPN on: no long wait
and no admin prompts.

</td>
<td valign="top">

**Switch servers on the fly**<br>
Change servers and modes without restarting the engine. Astra waits for
the engine to confirm the change. Existing connections may need to reconnect.

</td>
</tr>
<tr>
<td valign="top">

**Windows kill switch**<br>
While active, the kill switch restricts internet access during an engine
restart. Home shows whether protection is currently active.

</td>
<td valign="top">

**Clear and open**<br>
Home tells you at a glance whether everything is fine; notifications come
only for real problems, in plain words. Open source (MIT), no account, no
ads, no telemetry.

</td>
</tr>
</table>

## Features

### Split tunnelling

- **Two modes.** *Smart*: only what needs the VPN goes through it. *All
  traffic*: everything goes through the VPN except the local network and the
  "Direct" list. The window itself explains the difference and when to pick
  which — the "i" next to the switch.
- **Auto-lists** of sites blocked or throttled in Russia: YouTube, Instagram,
  X, ChatGPT, Claude, Gemini and thousands more. The service keeps them fresh.
- **Your own lists**, "Through VPN" and "Direct": programs, domains with
  subdomains, exact names, keywords, IP networks. Out of the box the first
  one holds Telegram, WhatsApp, Discord, Spotify, Roblox and others. The
  "From running" picker shows real app icons and open window titles with search
  across titles, process names and paths.
- **Live connections**: program, address, route. Moving a program to the
  other list is one button.
- **"Where will it go"**: check a program or a site — through the VPN or
  direct, and by which rule.
- Rules apply on the fly, without reconnecting.

### Protection

- **TUN**: all system traffic is captured, not only the programs that honour
  the system proxy.
- **Kill switch** on the Windows Filtering Platform. The switch controls
  whether to request protection when connecting. If Windows cannot apply
  it, the VPN can still run and Astra shows a warning.
- **Smart mode DNS.** Under Settings → Network, Split is the default:
  ordinary sites use local DNS so direct traffic keeps working if a VPN
  server fails, while sites and programs on the VPN list (including selected
  browsers) resolve through the VPN when they send DNS queries directly.
  Protected sends almost all public DNS lookups through the VPN (keeping
  local names, VPN servers and Direct list domains on local DNS), at the
  cost that a VPN outage may also stop direct sites from loading — Astra
  shows a timed warning when you turn it on. Changing this setting restarts
  the VPN.
- **Encrypted DNS server (DoH).** Under Settings → Network you can choose the
  DNS-over-HTTPS server used for queries over the VPN: Cloudflare (`1.1.1.1`,
  default), Google, Quad9, AdGuard (ad and tracker blocking), or a custom
  `https://…` DoH URL. Changing this setting restarts the VPN.
- **IPv6** can be blocked.
- Subscriptions and keys are kept by the service in `C:\ProgramData\Strelka`,
  which a regular user cannot read.

### Reliability

- **A Windows service**: if the VPN was on, it comes back with the computer —
  without the window and before anyone signs in.
- **Diagnoses**: server down, all servers down, no internet, no network,
  unstable connection, engine restarting — each with its own text and advice.
- **Fallback server** is optional. Enable it in Settings. If the selected server stops answering, Astra
  switches to the first working one among your favourites. Their order is
  set by dragging.
- **Its own notifications** with action buttons. Keep only problems or turn
  them off; they never show up over a full-screen game or film.
- **Step-by-step connection check**: network → internet → DNS → VPN → server
  → a site through the VPN, with advice on what to do. **A support report**:
  an archive of logs without keys or subscription links.

### Servers and subscriptions

- A subscription link or a single server: **VLESS** (including **REALITY**
  and **XHTTP**), **Trojan**, **Shadowsocks**, **Hysteria2**.
- The link a provider's bot makes for Happ, v2RayTun, Hiddify, INCY and
  other apps works too, and so does a short link to a subscription page with
  "Add to …" buttons: Astra finds the subscription behind them. A link
  Happ has encrypted cannot be read; ask the provider for a plain one.
- **`astra://` deep links and clipboard import.** Opening an `astra://…` link
  pre-fills the Add dialog with the provider privacy notice so nothing is added
  silently. The dialog includes a "Paste from clipboard" button, and Astra
  shows a subtle non-repeating hint when a valid subscription or server link is
  in the clipboard.
- Traffic left and subscription term, with a warning before they run out.
- Ping, favourites, search by name, country and address.
- **A score for every server**, 0 to 100: ping, how evenly it holds, the
  share of answers and the speed over the last days. Fresh samples weigh
  more than old ones, frequent checks do not wash the history away, and a
  server with a couple of lucky answers scores modestly until it proves
  itself. Servers that have answered nearly always and evenly for several
  days are marked "stable"; the best three are cards above the list. While
  the VPN works, Astra quietly pings the favourites, the best and the
  least recently checked servers every 45 minutes to keep the scores fresh.
- **Speed test**: three pings and a download of a few seconds through each
  chosen server in turn, with a speedometer and the fastest one named. The
  test goes past the server in use, so the VPN keeps working; with the VPN
  off Astra measures without it. A server costs up to 25 MB of traffic,
  and the window says how much in all before it starts.
- Testing every server: each gets its own 5 seconds, 16 at a time, top to
  bottom, and the window shows which subscription is being tested and how
  many of its servers answer. Works with the VPN off too.
- The server changes on the fly, without restarting the VPN.
- Subscriptions refresh automatically. Requests include a profile ID
  (HWID) and OS details. See [Privacy](#privacy).

### The window

- Tauri 2 and Svelte 5: a light window on the system WebView2.
- Home shows live speeds for VPN and direct traffic. Hover over the
  previews in Settings to compare a globe with a beam to the server's
  country, a glass orb and Horizon, a black hole that responds to VPN
  traffic and the pointer.
- Dark and light themes, a tray icon, autostart.
- **Updates itself**: an icon in the window tells you about a new version;
  the installer is verified by its signature.

## Install

Windows 10 or 11, 64-bit.

1. Download `Astra_<version>_x64-setup.exe` from the
   [releases](https://github.com/MadBl1ss/astra-app/releases/latest) page.
2. Run it. Windows SmartScreen may say "Windows protected your PC": Astra
   has no code signing certificate yet, so the publisher is unknown. Click
   "More info" → "Run anyway".
3. Accept the administrator prompt — it is needed once, to install the
   service.
4. The window opens. Paste a subscription link (your VPN provider gives you
   one) or a single server link and press «Подключить» (Connect).

Astra is installed for all users: the window goes to
`C:\Program Files\Astra`, and the Astra service starts with Windows.

**Updates**: the window checks for a new version every few hours (or at once:
Settings → О программе → «Проверить сейчас») and shows an
«Обновить» (Update) icon above Settings. The installer is downloaded, its
signature checked, and it runs; the VPN and the kill switch are off for about
a minute while the service is updated and come back on by themselves.
Subscriptions and settings stay.

**Uninstall**: Settings → Apps → Installed apps → Astra → Uninstall. The
service is stopped, the kill switch filters are removed. The "Delete app
data" box also wipes `C:\ProgramData\Strelka` — subscriptions and keys;
without it they stay, and a reinstall picks them up.

## Privacy

No telemetry, no account, no ads. Besides the VPN servers themselves,
Astra talks to:

| Where | Why |
| --- | --- |
| Subscription URL, including a fallback URL when used | Server list, remaining traffic and expiry. Adding or refreshing a subscription sends the HWID, OS name and version, and a fixed model string `sing-box-tray`, even without a device limit |
| GitHub | App update checks and automatic rule list downloads by the service |
| ip-api.com | Only if you enable IP-based city detection in Settings. The service sees your public IP via HTTP outside the VPN on activation and daily thereafter. Failed background checks may retry every 10 minutes |
| Google, Cloudflare, Microsoft | Connectivity checks. Manual diagnostics also check YouTube |
| Cloudflare, Hetzner | Speed tests download data through the server being measured. Hetzner is the fallback source |

**HWID** is a persistent ID generated randomly on first use or retained
when migrating from Strelka. All subscriptions in a profile share this ID,
so providers can correlate requests. Adding an individual server link
does not fetch a subscription.

**The globe** uses your time zone by default, without a network request.
Upgrading from an older version disables IP lookups until you opt in again.
Your saved city stays visible. Choose a city manually or disable automatic
lookups in Settings to stop future requests.

**Support reports** are saved locally and contain server addresses, rules
and logs. Review the archive before sharing and keep it out of public issues.

## How it works

```
┌──────────────────────────────────────────────────────────┐
│ Window — app/          Tauri 2 (Rust) + Svelte 5          │
│   screens, tray, notifications, updates                   │
│   runs as the regular user                                │
└────────────────────────────▲─────────────────────────────┘
                             │ JSON-RPC over a named pipe
┌────────────────────────────▼─────────────────────────────┐
│ Service strelkad — core/   Go, runs as SYSTEM             │
│   subscriptions, rules, modes, config generation          │
│   engine supervision, diagnoses, journal                  │
│   kill switch in the Windows firewall (WFP)               │
└──────────┬───────────────────────────────┬───────────────┘
           │ starts and watches            │ Clash API, 127.0.0.1
┌──────────▼──────────┐   SOCKS   ┌────────▼──────────────┐
│ xray.exe            │◄──────────│ sing-box.exe          │
│ REALITY, XHTTP      │           │ TUN, routing, DNS     │
└─────────────────────┘           └───────────────────────┘
```

- **The service outlives the window.** The VPN, the kill switch and the
  probes keep working while the window is closed or nobody has signed in.
- **State is pushed, not polled.** The service knows the moment an engine
  dies or the network changes and sends the window the new state at once.
- **Engines are separate processes** in a Job Object: if the service dies,
  they die with it, no orphans. This also keeps sing-box's GPL-3.0 from
  extending to Astra's code and lets an engine be updated without a
  rebuild.
- **The config is generated, not edited**: from the profile, the rules and a
  template, anew on every change.

### Why it is fast

- **The lists ship with the build.** The engine has nothing to download
  before it starts; fresh versions of the lists come later, in the
  background.
- **No server probing.** The VPN goes straight to the selected server.
  Testing all servers is a separate button, and the service switches to a
  fallback on a diagnosis, not on a single probe.
- **Server addresses resolve directly**, not through a tunnel that is not up
  yet.
- **A free port every time.** The port and secret for controlling the engine
  are picked at start, so ports reserved by Windows don't get in the way.
- **The service is already running** with the rights it needs: a click is
  just a command to it. It learns that the engine is ready from an event,
  not a timer.
- **No restarts.** Server and mode switch through the engine's API, and rule
  lists are files the engine re-reads by itself.

## Building from source

You need Go (version in `core/go.mod`), Node.js 24 and pnpm 11, Rust (stable)
with the Visual Studio C++ build tools, Windows 10 or 11.

```powershell
cd app; pnpm install; cd ..
.\scripts\build-installer.ps1
# → app\src-tauri\target\release\bundle\nsis\Astra_<version>_x64-setup.exe
```

The script builds the service (`core/`), downloads the pinned engine versions
from their official release pages and verifies their checksums
(`scripts/engines.json`, `scripts/fetch-engines.ps1`), builds the window
(`app/`) and the NSIS installer. With `TAURI_SIGNING_PRIVATE_KEY` and
`TAURI_SIGNING_PRIVATE_KEY_PASSWORD` set, the installer is also signed for
updates and `latest.json` is written next to it.

Releases are built by GitHub Actions (`.github/workflows/release.yml`) on a
`v<version>` tag: a draft release with the installer, its signature and
`latest.json`. There is one version for everything, in `app/package.json`;
changes go to [CHANGELOG.md](CHANGELOG.md), whose section for a version
becomes the update notes in the window.

### Development

```powershell
cd core; go vet ./...; go test ./...           # service
cd app; pnpm check; pnpm test; pnpm contrast   # window: types, logic, colour contrast
cd app; pnpm dev                               # the window in a browser on a mock service
```

`pnpm dev` runs the window against a mock: `?mock=<scenario>` shows ready-made
states (`ok`, `off`, `server_down`, `no_internet`, `many` and more),
`&theme=light` the light theme. The service in development mode:
`go run ./cmd/strelkad run --data ../.dev --engines ../engines --no-tun` — a
local proxy on `127.0.0.1:20808` instead of the adapter, no admin rights
needed.

## Credits and licenses

Astra is licensed under [MIT](LICENSE). The engines run as separate,
unmodified processes and ship with Astra under their own licenses (see
`licenses\` in the install folder, with `SOURCES.txt` pointing at the source
of exactly the versions inside):

- [sing-box](https://github.com/SagerNet/sing-box) — GPL-3.0-or-later; full
  text in `licenses\GPL-3.0.txt`;
- [Xray-core](https://github.com/XTLS/Xray-core) — MPL-2.0.

Astra also relies on:

- [itdoginfo/allow-domains](https://github.com/itdoginfo/allow-domains) —
  lists of sites blocked in Russia;
- [Twemoji](https://github.com/twitter/twemoji) — country flags (CC-BY 4.0);
- [ip-api.com](https://ip-api.com) — the computer's location for the globe.

Engine versions and where they come from: `scripts/engines.json`.
