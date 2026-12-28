# ADR 0006. Balda Gateway для входящего HTTP и публичного REST API

- Status: Proposed
- Date: 2026-12-18
- Owners: Balda maintainers
- Decision scope: граница входящего HTTP, профили запуска и обмен с Core
- Depends on: [ADR 0005](0005-managed-transport-integrations.md)
- Approval: pending

## Решение

Gateway принимает пользовательские вебхуки, callbacks мессенджеров и запросы публичного REST API. Core отвечает за авторизацию операций, маршруты, диалоги, выполнение задач и доставку. Telegram polling, Mattermost WebSocket, вызовы API провайдеров, проверка бота и отправка ответов остаются в Core. Переход к отдельному Gateway не меняет владельца этих операций.

Backoffice обращается напрямую к административному API Core `/api/core/v1`. Вход, setup и управление инстансом работают без Gateway. Публичные REST-операции описываем отдельно в OpenAPI и включаем по одной. Проксирование произвольных путей административного API запрещено. [OpenAPI v1](../../../api/ingress/openapi.yaml) описывает запуск вебхука и чтение состояния задания.

## Профили

| Возможность | Simple | Advanced и MF после переключения |
|---|---|---|
| Приложения | Core и Backoffice | Core, Backoffice и Gateway |
| Данные | SQLite | PostgreSQL в Advanced, действующая БД на MF |
| JetStream | Встроенный в Core на loopback | Внешний, в приватной сети |
| Telegram polling и Mattermost WebSocket | Core | Core |
| Вебхуки, команды по HTTP и публичный REST | Выключены | Gateway |

В [Simple](../../../compose.simple.yaml) наружу опубликован только Backoffice на loopback. Не открываем брокер для других контейнеров. Настройки, требующие входящего HTTP, отклоняем при сохранении и запуске. Установка возможна без провайдера и без интеграций.

```mermaid
flowchart LR
  Clients[Внешние клиенты] -->|HTTPS| G[Gateway]
  G <-->|запросы и ответы NATS| J[(JetStream)]
  J <--> C[Core]
  B[Backoffice] -->|внутренний REST| C
  C --> D[(SQL)]
  C -->|polling, WebSocket и отправка| P[Провайдеры]
```

## Модули и запуск

[go.work](../../../go.work) объединяет четыре модуля. [API](../../../api/) содержит контракты. [Gateway](../../../gateway/README.md) запускается отдельным процессом и не зависит от БД и SDK провайдеров. [Core](../../../core/internal/apps/balda/gateway_runtime.go) обслуживает запросы через JetStream. [Backoffice](../../../backoffice/) использует клиент из `api/core/gen`.

Оба процесса получают `BALDA_GATEWAY_NATS_URL`, `BALDA_GATEWAY_KEY_FILE` и собственный файл учётных данных `BALDA_GATEWAY_NATS_CREDS` при использовании NATS credentials. В этом режиме Core исключает вебхуки из своего HTTP-сервера и регистрирует callbacks в изолированном обработчике. Без переменных существующие установки сохраняют общий HTTP-сервер. Simple отклоняет подключение Gateway.

## Маршруты в Advanced и MF

| Путь | Обработка |
|---|---|
| `/gateway/telegram/{integration_id}` | Проверить секрет webhook, опубликовать обновление с update_id. Режим polling исключает активацию webhook. |
| `/gateway/slack/{integration_id}/events` | Проверить подпись по исходным байтам и времени. Вернуть challenge из адаптера Core для url_verification. Для событий использовать event_id. |
| `/gateway/slack/{integration_id}/commands` | Проверить подпись, сохранить существующую идентичность команды, убрать секреты из формы. |
| `/gateway/mattermost/{integration_id}/commands` | Проверить токен команды. Удалить token и закрытые адреса ответа до долговременной записи. |
| `/gateway/zulip/{integration_id}` | Проверить токен и принадлежность боту. Удалить токен из тела. |
| `GET /api/v1/webhooks/{name}/jobs/{job_id}` | Core проверяет сервисный токен администратора и принадлежность задания маршруту. Ответ содержит только идентификатор, время запроса, состояние выполнения и доставки. |
| `POST /api/v1/webhooks/{name}` и `POST /webhooks/{name}` | Сохранить адрес и различие между приёмом и доставкой. Управление в браузере доступно на `/settings/webhooks`. |
| `/backoffice/mcp/oauth/callback[/{issuer_digest}]` | Оставить в Core. Это завершение авторизации пользователя с одноразовым браузерным билетом. |

При заданном `balda.http.base_path` добавляем его перед путями. Сохраняем ранее выданные URL, привязку к исходной интеграции и подтверждение перехода для каждого endpoint. У Telegram одновременно активен один режим приёма. Смена режима сохраняет внешний ID события.

## Обмен с отдельным Gateway

Core создаёт поток WorkQueue `BALDA_GATEWAY_HTTP` и durable consumer `core` в выделенном аккаунте установки. Поток принимает до 2048 сообщений общим объёмом до 128 МиБ на `balda.gateway.in.v1`. При заполнении отклоняет новые сообщения. Время хранения ограничено минутой. Внешний брокер входящего HTTP не меняет настройки очередей акторов.

Gateway и Core шифруют запросы и ответы выделенным ключом AES-GCM с привязкой к subject. В запрос попадают заголовки и исходные байты для проверки подписи в Core. Для вебхуков Core проверяет доступ до чтения тела и повторно сверяет доступ и ревизию при приёме. Секреты интеграций остаются в Core.

Gateway ждёт результат Core по отдельному subject NATS `balda.gateway.reply.v1.<uuid>` в пределах 12 секунд. Подтверждение публикации JetStream само по себе не завершает HTTP-запрос. При потере ответа повторяют запрос с тем же ключом дедупликации. При `ack_on_delivery` ответ меняется с 202 на 200 только после подтверждения доставки.

## Переключение и откат

Проверить [настройки и пути](../../../gateway/README.md) на изолированной установке. Сохранить префикс URL. После запуска Core и Gateway проверить `/readyz` через реальный запрос к потребителю и переключить публичные маршруты на Gateway. При недоступности Core или брокера снять Gateway с балансировки. Для отката остановить входящий трафик, сверить незавершённые задания, отключить Gateway, убрать его переменные в Core, перезапустить Core и вернуть маршруты. Сохранить тома и единственный polling.

[Сквозная проверка](../../../core/internal/apps/balda/gateway_runtime_e2e_test.go) запускает отдельный процесс Gateway и тестовый JetStream. Она проверяет повтор вебхука, доступ к состоянию задания, callback, изоляцию маршрутов и потерю готовности. Для воспроизведения из корня workspace выполните

```sh
PACKAGES=./internal/apps/balda RUN='^TestWebhookActorRuntimeFromHTTP$' task worktree:run PROJECT=balda WORK="$WORK" TARGET=core:test:all
```
