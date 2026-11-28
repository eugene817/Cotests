# Карта Cotests

Документ для первого знакомства с кодом. Текущее состояние и оставшиеся задачи:
[ROADMAP.md](ROADMAP.md), контракты: [HTTP_API.md](HTTP_API.md), интерфейс:
[FRONTEND_TODO.md](FRONTEND_TODO.md), развёртывание: [RELEASE.md](RELEASE.md).

## Куда смотреть сначала

| Что нужно понять | Где читать |
| --- | --- |
| Запуск, CLI, конфигурация | `main.go`, `internal/app/app.go`, `internal/config/runtime.go` |
| Маршруты и создание сервисов | `internal/server/router.go`; JSON-маршруты — `internal/server/api.go` и файлы `accounts.go`, `administration.go`, `submissions.go` |
| HTML, формы и HTMX | `internal/server/{handlers,pages,public,admin,problems}.go`, `static/templates/`, `static/js/app.js`, `static/css/style.css` |
| Пользователи, сессии, CSRF | `internal/auth/`, `internal/account/`, `internal/server/auth.go`, `internal/server/security.go` |
| Доступ, серии, версии и назначения | `internal/content/service.go`, `internal/db/models.go`, `internal/db/{contests,problems}.go` |
| Тесты задач, файлы и импорт | `internal/content/files.go`, `internal/artifact/`, `internal/importer/` |
| Сохранение и просмотр исходников | `internal/server/submissions.go`, `internal/submission/service.go` |
| Вопросы и администрация | `internal/content/questions.go`, `internal/server/administration.go` |
| Схема и обновления | `internal/db/models.go`, `internal/db/migrations.go`, отдельные файлы миграций; существующие версии не изменять |
| Проверка резервной копии | `internal/maintenance/verify.go`, [RELEASE.md](RELEASE.md) |
| Тесты | `tests/` по пакетам; общие помощники в `tests/internal/testutil/` |

Статические ресурсы и шаблоны встраиваются через `static/assets.go`; публичный
`/static` раздаёт только CSS/JS. SQLite используется по умолчанию, PostgreSQL —
через `DATABASE_URL`. Метаданные хранятся в БД, приватные файлы — отдельно в
`ARTIFACT_DIR`: для восстановления нужны обе части.

## Как сохраняется решение

1. `internal/server/router.go` создаёт `content.Service`, `submission.Service` и
   `judge.Noop`; API регистрируется под `/api/v1`.
2. `internal/server/submissions.go` принимает запрос на назначенную задачу,
   проверяет формат и передаёт исходник, язык и ключ повтора в `submission.Service`.
3. `Service.Save` ограничивает размер, проверяет пользователя, допуск и
   расписание через `content`, закреплённую опубликованную версию, язык и квоты.
   Одинаковый повтор с тем же ключом возвращает существующее решение; конфликтующий
   повтор отклоняется.
4. Исходник сохраняется в приватном хранилище `artifact`, метаданные и аудит — в
   БД; при ошибке транзакции созданный файл удаляется. После фиксации вызывается
   `Judge.RequestEvaluation`, но текущий Noop возвращает `ErrUnavailable`.
5. API представляет решение как `saved_not_judged`. История и скачивание исходника
   проверяют права. Очереди, выполнения и результатов оценивания пока нет.

## Как условие попадает участнику

1. Организатор готовит задачу и её черновик; опубликованная версия неизменяема.
   Серия назначает конкретную опубликованную версию, а не просто текущую задачу.
2. `internal/content/service.go` применяет проверки членства, видимости и времени
   открытия для выдачи. Правила выдачи условия и приёма решений различаются.
3. API в `internal/server/api.go` выдаёт доступные назначения и условия, а
   защищённые загрузки повторяют проверки. Скрытые тесты не предназначены участнику.
4. Браузерная часть пока неполная: публичная страница конкурса показывает серии,
   но сквозная навигация к задаче и отправка/история в UI ещё не реализованы.
   Список пробелов — [FRONTEND_TODO.md](FRONTEND_TODO.md).

## Где начинается будущий judge

`internal/judge/judge.go` — только интерфейс и заглушка. Пул контейнеров, checker,
метрики, рейтинги и выполнение программ ещё не реализованы. Исследовательские
гипотезы и план экспериментов находятся в [JUDGE_RESEARCH.md](JUDGE_RESEARCH.md).
Не считать язык/checker в метаданных наличием установленного компилятора или checker.

Для быстрой проверки изменений: `go test ./...`, `go vet ./...`, `go build ./...`.
Инструкции для race/PostgreSQL и восстановления — в [RELEASE.md](RELEASE.md).
