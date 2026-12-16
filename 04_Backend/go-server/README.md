# EventMap — сервер на Go

Новый бэкенд EventMap, который постепенно заменяет Kotlin-сервер (`04_Backend/server`, Ktor).
Контракт тот же: пути, статусы, заголовки и JSON совпадают, поэтому веб-клиент (`02_Code/web`)
и мобильное приложение не меняются. Kotlin-сервер продолжает работать на Render; переключение —
только по слову владельца после проверок ниже.

## Статус на 16.12.2026

| Что | Статус |
|---|---|
| Фаза 1: события, предложения гостей, модерация, редакционный импорт, `/world`, здания и редактор планов, «Неточность на карте», админ-консоль | **есть в коде, проверено** (тесты + сравнение с Kotlin) |
| Фаза 2а: регистрация и вход, refresh/logout, интересы, профиль `/users/me`, история, лента, уведомления, подписки на организаторов, заявки, поиск, организаторы, оценки, участники | **есть в коде, проверено** (тесты + сравнение с Kotlin), 16.12.2026 |
| Фаза 2б/2в: соцфункции (комментарии, лайки, «иду»), билеты, бизнес, квесты, друзья, игра, карта-пульс, медиа/видео/Mux, push, демо-данные | **ещё на Kotlin**, не перенесено |
| Деплой Go-сервера на Render | **не делался**, переключение только по слову владельца |
| Docker-образ | Dockerfile есть, локально **не собирался** (Docker на Маке не запущен); собирается в CI |
| golangci-lint | конфиг есть, локально **не запускался** (не установлен); запускается в CI |

Пока фаза 2 не перенесена, Go-сервер не может заменить Kotlin целиком: мобильное приложение
пользуется и маршрутами фазы 2.

## Архитектура (Clean Architecture)

Основа — раскладка [evrone/go-clean-template](https://github.com/evrone/go-clean-template).
Зависимости направлены только внутрь.

```
cmd/app/                      точка входа, флаг -adopt-flyway
config/                       переменные окружения (те же имена и значения по умолчанию, что у Kotlin)
internal/
  entity/                     домен: типы и правила (валидация событий, планы зданий), без SQL/HTTP/JSON
  usecase/                    сценарии; contracts.go — порты (EventRepo, VenueCatalog, MapReportRepo, …)
    contracts_account.go      порты аккаунтов: UserRepo, RefreshTokenRepo, TokenIssuer, PasswordHasher, …
    event/ venue/ mapreport/ account/
    usecasetest/              фейки портов в памяти для тестов
  repo/
    persistent/               PostgreSQL: pgx v5 + sqlc (queries/*.sql → dbq/), транзакции, блокировки строк
    static/                   встроенные данные: /world, каталог зданий, админ-консоль (go:embed)
    webapi/                   каталог зданий по HTTP, если задан MAPDATA_URL
  controller/http/            chi: роутер, middleware (JWT, CORS, логи), v1-обработчики и DTO
  app/                        сборка зависимостей (DI), запуск, graceful shutdown
pkg/                          переиспользуемое: postgres, kjson, textx, jwtauth, passwords (bcrypt), logger, telemetry, httpserver
migrations/                   goose: копии Flyway V1–V18
api/openapi.yaml              контракт перенесённых маршрутов (тест сверяет его с роутером)
scripts/parity.py             сравнение ответов Kotlin и Go
```

Стек: Go 1.27, chi v5, pgx v5 + sqlc, goose, slog, OpenTelemetry (трейсы и метрики по OTLP,
только если задан `OTEL_EXPORTER_OTLP_ENDPOINT`), golang-jwt v5.

## Команды

```sh
make assets        # копирует world/venues/admin-venues из ../server/src/main/resources во встраиваемые данные
make build         # bin/server
make test          # юнит-тесты с -race
TEST_DATABASE_URL=postgres://user@127.0.0.1:5432/db make integration   # + интеграционные на PostgreSQL
make lint          # golangci-lint (v2)
make generate      # sqlc generate после правки queries/*.sql
```

Запуск локально: `DATABASE_URL=postgres://…  ADMIN_KEY=…  APP_ENV=dev  PORT=8080 ./bin/server`.
Переменные — те же, что у Kotlin (`DB_URL`/`DATABASE_URL`, `DB_USER`, `DB_PASSWORD`, `JWT_SECRET`,
`JWT_ISSUER`, `JWT_AUDIENCE`, `ADMIN_KEY`, `CORS_HOSTS`, `MAPDATA_URL`, `PORT`, `APP_ENV`); в prod
те же проверки обязательных секретов. Значения секретов в репозиторий не попадают.

Docker: `docker build -f go-server/Dockerfile 04_Backend` (контекст — `04_Backend`, потому что
данные берутся из ресурсов Kotlin-сервера).

## Схема базы и переключение

- Пустая база: goose применяет V1–V18.
- База, которую ведёт Flyway (production сейчас): Go-сервер **ничего не мигрирует**, только
  проверяет, что Flyway на V18, иначе не стартует. Поэтому Go можно запускать рядом с Kotlin на
  одной базе.
- После окончательного выключения Kotlin один раз: `./bin/server -adopt-flyway` — записывает
  V1–V18 в таблицу goose, схему не трогает. Дальше новые миграции ведёт goose.

## Проверки 16.12.2026

- Юнит-тесты: 25 тестов (entity, usecase на фейках, роутер на `httptest`), включая перенос
  сценариев Kotlin: `EventValidationTest`, `EventChannelsTest` (каналы, предложения гостей,
  модерация, импорт, лимитер, 429 + `Retry-After`), `MapReportsTest`, `WorldRoutesTest`; плюс тест,
  что `api/openapi.yaml` описывает ровно те маршруты, что обслуживает роутер. Все проходят с `-race`.
- Интеграционные тесты на PostgreSQL 17 (локально): 11 тестов, каждый в своей схеме с настоящими
  миграциями — идемпотентность миграций, режим Flyway → `-adopt-flyway`, события (территория,
  повтор, модерация, стирание контакта), импорт, сигналы, редактор планов из `VenueEditorTest`
  (черновики, конфликт версий, одновременное первое сохранение, запрет удалять опубликованные ID),
  жалобы на карту. Все проходят.
- Смоук CI Kotlin-сервера (`.github/scripts/server-smoke.sh`) проходит на Go-сервере без изменений.
- Сравнение с Kotlin (`scripts/parity.py`): Kotlin мигрировал свежую базу (Flyway V18), Go
  работал на той же базе, токен выдал Kotlin (`/auth/register`), Go его принял.
  **80 из 80 запросов** — одинаковые статус, заголовки (`Content-Type`, `Cache-Control`, CORS,
  `WWW-Authenticate`, `Retry-After`, CSP и др.) и JSON. По ходу найдены и исправлены расхождения:
  `WWW-Authenticate: Bearer realm=eventmap` без кавычек, `Content-Type` без `charset` у JSON и JS,
  `text/plain; charset=UTF-8` у `/health`.
- `sqlc diff` чистый, `go vet` чистый.

### Фаза 2а (16.12.2026, вечер)

- Перенесено 25 маршрутов: `/auth/*` (register, login, refresh, logout, password/forgot и
  reset — заглушки 200, как в Kotlin, interests), `/users/me` GET/PATCH, `/users/{id}/history`,
  `/feed`, `/notifications`, `/notifications/read-all`, `/subscriptions`, `/subscription-requests`
  (+ approve/reject), `/search`, `/organizers/{id}` (+ events, subscribe POST/DELETE),
  `/events/{id}/ratings`, `/events/{id}/rating`, `/events/{id}/participants`.
- Совместимость сессий: refresh-токены хранятся как sha256-хэш в той же таблице, ротация отзывает
  старый. Пароли — bcrypt `$2a$`, как у jBCrypt.
- Юнит-тесты: +12 (bcrypt, правила регистрации и длины пароля в UTF-16, вход, ротация и истечение
  refresh, профиль и счётчики, интересы, история, оценки, подписки и заявки, поиск; маршруты
  через роутер). Интеграционные на PostgreSQL: +3 (аккаунты и сессии, подписки/лента/уведомления
  с одновременными подписками, оценки с пересчётом `rating_avg` как у Exposed — до двух знаков,
  «иду» = отметки + анонимные билеты). Всего 37 юнит- и 14 интеграционных тестов, все проходят
  с `-race`, три прогона подряд.
- Сравнение с Kotlin: **132 из 132 запросов** одинаковые (52 новых), 4 осознанных отличия ниже.
  Go вошёл в аккаунт, созданный Kotlin (хэш jBCrypt читается), и каждый сервер принял
  refresh-токен, выпущенный другим. Для организатора скрипт вставляет строку через psql
  (`PARITY_PSQL`), API создания организаторов нет.

## Осознанные отличия от Kotlin

1. Тело, которое не разбирается как JSON (или без обязательного поля), в `POST /events`,
   `PATCH /events/{id}` и подобных: Kotlin отвечает 500 INTERNAL (необработанное исключение),
   Go — 400 BAD_REQUEST «Некорректный запрос». Клиенты в обоих случаях показывают ошибку.
   То же для `POST /auth/login` и `/auth/register` без `email` или `password`.
2. JSON без отступов (Kotlin форматирует с отступами). Содержимое идентично, ответы меньше.
3. Новый `GET /ready` — 200, если база отвечает (для проверки готовности); `/health` как был.
4. Числа вида 1e7 Go пишет как `1E+07`, Kotlin — `1.0E7`; в реальных данных (координаты, цены)
   не встречается.
5. `PATCH /users/me`, где менять нечего (`{}` или только пустое имя): Kotlin падает с 500
   (Exposed строит UPDATE без SET), Go возвращает профиль без изменений.
6. Двойное нажатие «Подписаться» одновременно: Kotlin проверял и вставлял, второй запрос мог
   получить 500 на первичном ключе; Go вставляет с `ON CONFLICT DO NOTHING`, оба ответа 200.

## Не проверено

- Работа на Render и на Neon (production-база) — не запускалось.
- Мобильное приложение против Go-сервера — не запускалось (сравнение шло на уровне HTTP).
- Нагрузка и замеры задержек.
- Docker-образ и golangci-lint — только в CI, локально не прогонялись.
- Testcontainers не подключены: интеграционные тесты идут на любом PostgreSQL по
  `TEST_DATABASE_URL` (в CI — сервис postgres), без него пропускаются, а не подменяются.
