# Первая версия 19.11.2026: веб + Android

Цель: к 19.11 открыть веб-карту по ссылке и поставить Android-приложение на телефон.
Ветка `codex/eventmap-clean`. Сборки выполняет GitHub Actions после push. Публикацию сайта
и деплой сервера запускает только владелец.

## Что входит

| Часть | Что увидит пользователь | Откуда |
|---|---|---|
| Веб | 3D-город Астаны, 26 проверенных событий со ссылкой на источник, фильтры «Сегодня/Завтра/Выходные», погода, «Предложить событие», «Неточность на карте», страница «О данных» | GitHub Pages (или любой статический хостинг), сборка `02_Code/web` |
| Android | debug-APK: 3D-город — главная карта, те же события и формы, вход и регистрация через сервер | артефакт CI `eventmap-android-debug` |
| Сервер | очереди модерации предложений и сообщений о карте (V17, V18), админка `/admin` | Render (`render.yaml`), деплой из `main` |

iOS в первую версию не входит: iOS-таргет пока заглушка.

## Что сделано в репозитории

- `.github/workflows/ci.yml` запускается на push в `main`/`master`/`codex/**`/`feature/**`, на PR и вручную.
  Задачи независимы: если упадёт тест, APK и веб всё равно соберутся.
  - **Server.** `./gradlew build` → `VenuePostgresMigrationTest` на настоящем PostgreSQL 16 →
    смоук `.github/scripts/server-smoke.sh`. Смоук проверяет:
    - сервер поднимается на пустой базе, применены все миграции до последней;
    - `/world/manifest.json` отдаёт модели, `GET /events` работает;
    - предложение события попадает в очередь `/admin/api/events` только с админ-ключом
      и не появляется в публичном `/events` до модерации;
    - сообщение о карте попадает в `/admin/api/map-reports`.
  - **App (JVM tests).** Тесты контрактов и сервисов (`sdk:contracts`, `service:events|mapreports|weather`, `feature:map:ui`),
    затем `desktopTest` всех модулей. iOS и wasm-тесты требуют других раннеров и в CI не идут.
  - **Android debug APK.** `:androidApp:assembleDebug` → артефакт `eventmap-android-debug` (хранится 14 дней).
    Нужны секреты Mapbox, см. шаг 2.
  - **Web.** Движок (`npm ci`, `--preview-only`, 225 тестов) → веб (7 тестов, `build.mjs`) → артефакт `eventmap-web-dist`.
  - **Detekt.** Только отчёт, сборку не блокирует (baseline ещё нет; раньше detekt в CI не запускался на этой ветке).
    Это отступление от прежнего `ci.yml`. Прежний `:composeApp:assembleDebug` заменён на `:androidApp:assembleDebug`:
    после перехода на AGP 9 приложение собирается из `androidApp`.
- `.github/workflows/web-pages.yml` публикует веб на GitHub Pages. Запускается только вручную.
- `02_Code/web/build.mjs`: переменные `EVENTMAP_API_BASE` и `EVENTMAP_SITE_URL` переопределяют `config.json`.
  По умолчанию CI берёт `https://eventmap-guo1.onrender.com`. Адрес API автоматически попадает в CSP.

## Шаги владельца (по порядку)

1. **Push.** `git push eventmap codex/eventmap-clean`. В Cowork push закрыт (403).
   Дальше Actions → CI покажет результат.
2. **Секреты Mapbox** (Settings → Secrets and variables → Actions → New repository secret):
   - `MAPBOX_DOWNLOADS_TOKEN` — тот же секретный токен (`DOWNLOADS:READ`), что лежит у тебя в Gradle-свойствах для локальной сборки;
   - `MAPBOX_PUBLIC_TOKEN` — публичный `pk.…` из `local.properties`.
   После этого перезапусти задачу «Android debug APK».
   Без первого токена сборка остановится с понятной ошибкой. Без второго 3D-город работает, а запасная 2D-карта будет пустой.
3. **APK.** Actions → последний зелёный CI → Artifacts → `eventmap-android-debug`.
   Распакуй и поставь: `adb install -r app-debug.apk` либо отправь файл на телефон и разреши установку из этого источника.
   Это debug-сборка (versionCode 1), не для Google Play.
4. **Сервер с новыми эндпоинтами.** Сейчас Render раскатывает `main` подключённого репозитория. Без этой ветки на нём нет
   `/events/suggestions` и `/map/reports`, и формы на сайте и в приложении ответят ошибкой.
   - Проверь, к какому репозиторию подключён Render. Состояние на 18.11:
     - `frtank1/eventMap`: `main` на 19 коммитов позади ветки и не расходится с ней, merge будет fast-forward;
     - `frtank1/repo_event_map`: `main` разошёлся с веткой (14 своих коммитов против 35), merge нужно смотреть отдельно.
   - Перед merge убедись, что у базы есть резервная копия: Render → база → Backups/Recovery или `pg_dump`.
     V17 и V18 только добавляют данные: новые колонки с умолчаниями, существующие события остаются опубликованными (`moderation_status='published'`),
     плюс новая таблица `map_reports`. CI проверяет их на пустом PostgreSQL, но не на копии боевой базы.
   - PR `codex/eventmap-clean → main` → дождаться зелёного CI → merge. Render задеплоит сам (`autoDeploy: true`).
5. **Сайт.**
   - Settings → Pages → Source: **GitHub Actions**.
   - Actions → «Web — publish to GitHub Pages» → Run workflow, ветка `main`. Окружение `github-pages` по умолчанию разрешает
     деплой только с основной ветки; другую ветку можно добавить в Settings → Environments.
   - Адрес будет вида `https://frtank1.github.io/eventMap/`.
   - Pages для приватного репозитория требует платный план. Тогда подойдёт любой статический хостинг:
     скачай артефакт `eventmap-web-dist` и выложи как есть. Или создай Render Static Site:
     - build: `cd 02_Code/game-city && npm ci && npm run build -- --preview-only && cd ../web && node build.mjs`;
     - publish dir: `02_Code/web/dist`;
     - env: `EVENTMAP_API_BASE`.
   - Необязательные переменные репозитория (Settings → Variables): `EVENTMAP_API_BASE`, `EVENTMAP_SITE_URL`.
6. **Оператор данных.** Заполни `02_Code/web/config.json → operator` (`name`, `email`, `storage`) до того, как давать ссылку людям:
   формы принимают контакт для связи. Пока поля пустые, страница «О данных» честно пишет, что оператор не указан,
   а сборка выводит предупреждение.
7. **CORS.** На Render стоит `APP_ENV=dev`, это значит anyHost: сайт с Pages достучится до API.
   Перед переводом в `prod` задай `CORS_HOSTS=frtank1.github.io` (и свой домен, если будет).
8. **Модерация.** `ADMIN_KEY` смотри в Render → Environment. Админка — `https://eventmap-guo1.onrender.com/admin`,
   разделы «События» (одобрить или отклонить предложения, импорт JSON) и «Сообщения о карте».

## Проверка после выкладки (5 минут)

- Сайт:
  - открывается, «Событий: 26», карточка события, «Подробнее у источника»;
  - «Предложить событие» → место на карте → отправка → «Отправлено на модерацию»;
  - предложение видно в админке, после одобрения появляется в `/events`.
- Приложение:
  - запуск → регистрация → 3D-город → событие → «Подробнее»;
  - здание → «Неточность на карте» → сообщение видно в админке.

## Известные ограничения первой версии

- **Render free засыпает после 15 минут простоя.** 18.11 сервер не проснулся за 5+ минут: страница Render «Application loading», 503.
  Посмотри Render → Logs. Возможно, это не сон, а падение при старте.
  Новому пользователю приложения нужен вход через сервер, и пока сервер спит, регистрация не пройдёт.
  Веб от сервера не зависит, кроме двух форм.
- В консоли браузера виден 404 на `city-geometry.emc`. Это ожидаемо: подготовленный город включается только флагом `--bake`,
  движок сам переходит на обычную загрузку.
- Подложка карты грузится с OpenFreeMap. Без интернета остаётся только объёмный город.
- Здесь не проверены (нет Gradle) сборка Kotlin-модулей, APK и смоук на PostgreSQL. Первая проверка — первый прогон CI.
  Если он красный, пришли лог упавшего шага.

## Что проверено 18.11 в Cowork

- Чистый клон ветки: `npm ci` → сборка движка → 225 тестов движка → 7 тестов веба → `build.mjs`. 26 событий, 33 файла контента, `dist` 41 МБ.
- `dist`, отданный из подпапки `/eventMap/` под не-localhost-именем (Playwright, 390×844):
  - карта, 26 событий и кнопка «Предложить событие» на месте;
  - same-origin 404 только у `city-geometry.emc`.
- С переменными окружения `config.json` получает `apiBase` и `siteUrl`, CSP — `connect-src` API, `og:url` указывает на сайт.
  Без них остаются значения из `config.json`.
- YAML обоих workflow разбирается; `server-smoke.sh` проходит `bash -n`.
  Форматы запросов в смоуке сверены с `Dto.kt`, `MapReportRoutes.kt` и `RequestGuards.kt`.
