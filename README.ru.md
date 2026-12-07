# github-activity

[![CI](https://github.com/m0nt1g3m/github-activity-repo/actions/workflows/ci.yml/badge.svg)](https://github.com/m0nt1g3m/github-activity-repo/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

Количество коммитов по каждой ветке и график активности в стиле профиля GitHub — для **одного репозитория**, через GitHub REST API. Проект собирается в Go CLI, HTTP JSON API и GitHub Action на Docker.

[English version](README.md)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/example-dark.svg">
  <img src="docs/example-light.svg" alt="Пример графика активности с разбивкой по веткам" width="772">
</picture>

<sub>Пример с синтетическими демо-данными. Сам инструмент строит такой же график по реальным данным репозитория.</sub>

## Возможности

- Активность коммитов по дням в виде GitHub-style SVG heatmap.
- Количество коммитов по каждой ветке за выбранный период.
- Светлая и тёмная темы, подписи на английском и русском.
- HTTP JSON API: отчёт, ветки, активность по дням, SVG-график.
- GitHub Action: SVG, опциональный JSON, outputs и summary в job summary.
- Кэш ответов API и настраиваемая конкурентность.
- Только стандартная библиотека Go, один статический бинарник, без зависимостей во время работы.

## Как это работает

Инструмент запрашивает у GitHub API репозиторий, список веток и коммиты,
достижимые из каждой ветки, в выбранном окне (по умолчанию 53 недели). Для
каждой ветки считаются уникальные коммиты и последний коммит внутри окна. Для
графика коммиты из всех веток дедуплицируются по SHA и группируются по дате
автора в UTC. Если даты автора нет, используется дата коммиттера.

Что из этого следует:

- Счётчики веток — это коммиты **за выбранное окно**, а не за всю историю.
  `lastCommitInWindow` — последний коммит именно в этом окне.
- Счётчики веток могут пересекаться: коммит, влитый в несколько веток,
  достижим из каждой. В графике total дедуплицирован, а `branchCommitSum` — сумма
  по веткам без дедупликации, поэтому она может быть больше `totalCommits`.
- Стоимость запросов: примерно один запрос репозитория, один или несколько
  запросов списка веток и одна или несколько страниц коммитов **на каждую
  ветку**. На больших репозиториях используйте `--branch`.
- Токен настоятельно рекомендуется. Без него GitHub разрешает около 60
  запросов в час.

## Быстрый старт

Нужен Go 1.24+.

```bash
git clone https://github.com/m0nt1g3m/github-activity-repo.git
cd github-activity-repo
go build -o github-activity ./cmd/github-activity

export GITHUB_TOKEN="$(gh auth token)"   # опционально, но рекомендуется
./github-activity report --repo owner/repo
./github-activity graph --repo owner/repo --output activity.svg --theme dark
```

Установка через Go:

```bash
go install github.com/m0nt1g3m/github-activity-repo/cmd/github-activity@latest
```

### CLI

```text
github-activity report [flags]   Таблица коммитов по веткам и статистика
github-activity graph [flags]    SVG-график активности
github-activity serve [flags]    HTTP API сервер
github-activity action           Режим GitHub Action (читает INPUT_* переменные)
github-activity version
```

Общие флаги:

| Флаг | По умолчанию | Описание |
| --- | --- | --- |
| `--repo` | `$GITHUB_REPOSITORY` | Репозиторий в формате `owner/name`; можно передать URL. |
| `--token` | `$GH_TOKEN`, `$GITHUB_TOKEN` | Токен GitHub API. |
| `--api-url` | `$GITHUB_API_URL` | Базовый URL API для GitHub Enterprise Server. |
| `--weeks` | `53` | Окно и ширина графика, `1`–`53`. |
| `--branch` | все ветки | Ограничить ветками. Можно повторять или указать через запятую. |
| `--concurrency` | `4` | Параллельных запросов веток, `1`–`16`. |

Форматы отчёта:

```bash
./github-activity report --repo owner/repo --format table
./github-activity report --repo owner/repo --format markdown --output activity.md
./github-activity report --repo owner/repo --format json --output activity.json
```

Флаги графика:

```bash
./github-activity graph \
  --repo owner/repo \
  --output docs/activity.svg \
  --theme dark \
  --lang ru \
  --weeks 26 \
  --max-branches-shown 8
```

`--no-branches` оставляет только heatmap. `--output -` выводит SVG в stdout.

### HTTP API

```bash
./github-activity serve --repo owner/repo --addr :8080 --token "$GITHUB_TOKEN"
```

Дашборд: <http://localhost:8080>. JSON-эндпоинты:

| Эндпоинт | Описание |
| --- | --- |
| `GET /api/report?weeks=53` | Полный отчёт: репозиторий, диапазон, сводка, ветки, дни. |
| `GET /api/branches?weeks=53` | Сводка и количество коммитов по веткам. |
| `GET /api/activity?weeks=53` | Сводка и активность по дням. |
| `GET /api/graph.svg?weeks=53&theme=dark&lang=ru&branches=true` | SVG-график. |
| `GET /api/healthz` | Проверка состояния. |
| `GET /` | HTML-дашборд. |

Для всех отчётов можно передать `refresh=1`, чтобы обойти кэш. Флаги сервера:

| Флаг | По умолчанию | Описание |
| --- | --- | --- |
| `--addr` | `:8080` | Адрес прослушивания. |
| `--cache-ttl` | `5m` | Время жизни кэша отчётов. |
| `--theme` | `light` | Тема SVG и дашборда по умолчанию. |
| `--lang` | `en` | Язык SVG и дашборда по умолчанию. |
| `--cors` | `false` | Отправлять `Access-Control-Allow-Origin: *`. |
| `--max-branches-shown` | `10` | Количество веток в SVG. |

Пример ответа `/api/activity` (сокращённо):

```json
{
  "repository": {
    "fullName": "owner/repo",
    "url": "https://github.com/owner/repo",
    "defaultBranch": "main"
  },
  "range": {
    "start": "2025-12-07",
    "end": "2026-12-07",
    "weeks": 53,
    "days": 366
  },
  "summary": {
    "totalCommits": 1254,
    "branchCount": 5,
    "branchCommitSum": 1339,
    "activeDays": 268,
    "currentStreak": 4,
    "longestStreak": 13
  },
  "days": [
    { "date": "2026-12-06", "count": 0, "level": 0 },
    { "date": "2026-12-07", "count": 7, "level": 4 }
  ],
  "generatedAt": "2026-12-07T12:00:00Z"
}
```

### Docker

```bash
docker build -t github-activity .
docker run --rm \
  -e GITHUB_TOKEN \
  -v "$PWD:/work" -w /work \
  github-activity graph --repo owner/repo --output activity.svg --theme dark
```

## GitHub Action

В корне есть `action.yml` для Docker action. Он работает на Linux-раннерах,
включая `ubuntu-latest`. Action:

1. строит отчёт с токеном workflow,
2. записывает SVG и опциональный JSON,
3. добавляет Markdown-сводку в job summary,
4. отдаёт outputs `total-commits`, `branch-count`, `svg-path`, `json-path`.

### Обновление графика по расписанию

```yaml
name: Update activity graph

on:
  schedule:
    - cron: "17 3 * * *"
  workflow_dispatch:

permissions:
  contents: write

concurrency:
  group: activity-graph
  cancel-in-progress: true

jobs:
  activity:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4

      - name: Generate activity graph
        uses: m0nt1g3m/github-activity-repo@v1
        with:
          output: docs/activity.svg
          json-output: docs/activity.json
          theme: dark
          weeks: "53"

      - name: Commit changes
        run: |
          git config user.name "github-actions[bot]"
          git config user.email "41898282+github-actions[bot]@users.noreply.github.com"
          git add docs/activity.svg docs/activity.json
          if git diff --cached --quiet; then
            echo "No activity changes"
            exit 0
          fi
          git commit -m "docs: update repository activity"
          git push
```

Если файл нужен только как artifact, уберите `contents: write`, поставьте
`contents: read` и загрузите файл через `actions/upload-artifact`.

> `@v1` — предполагаемый тег релиза для потребителей. Пока action не
> опубликован, используйте `uses: ./` после checkout или пин на commit SHA/тег.

### Inputs

| Input | По умолчанию | Описание |
| --- | --- | --- |
| `token` | `${{ github.token }}` | Токен для чтения API. |
| `repository` | `${{ github.repository }}` | Репозиторий `owner/name`. |
| `api-url` | `${{ github.api_url }}` | API GitHub Enterprise Server. |
| `output` | `github-activity.svg` | Путь к SVG. |
| `json-output` | пусто | Необязательный путь к полному JSON. |
| `theme` | `light` | `light` или `dark`. |
| `lang` | `en` | Язык подписей в SVG: `en` или `ru`. |
| `weeks` | `53` | Окно и ширина графика, `1`–`53`. |
| `branches` | все | Список веток через запятую. |
| `show-branches` | `true` | Показывать блок веток в SVG. |
| `max-branches-shown` | `10` | Количество строк веток в SVG, `1`–`50`. |
| `concurrency` | `4` | Параллельных запросов веток, `1`–`16`. |

### Outputs

| Output | Описание |
| --- | --- |
| `total-commits` | Уникальные коммиты за окно. |
| `branch-count` | Количество веток в отчёте. |
| `svg-path` | Путь к сгенерированному SVG. |
| `json-path` | Путь к JSON, если запрошен. |

### Публикация action

1. Запушьте репозиторий на GitHub.
2. Создайте тег релиза, например `v1.0.0`.
3. При желании передвиньте мажорный тег, чтобы `@v1` указывал на релиз:

```bash
git tag -a v1.0.0 -m "github-activity v1.0.0"
git push origin v1.0.0
git tag -fa v1 v1.0.0
git push origin v1 --force
```

4. Для Marketplace создайте GitHub Release из тега и выберите
   **Publish this Action to the GitHub Marketplace**. В `action.yml` уже есть
   имя, описание, inputs, outputs и branding.

## Разработка

```bash
gofmt -w .
go vet ./...
go test -race ./...
go build ./cmd/github-activity
docker build -t github-activity:test .
```

В проекте нет сторонних Go-зависимостей. Основные пакеты:

- `internal/github` — REST-клиент, пагинация, ошибки rate limit.
- `internal/activity` — загрузка веток и агрегация активности.
- `internal/graph` — SVG и локализация.
- `internal/server` — HTTP API и дашборд.
- `internal/action` — inputs, outputs и summary GitHub Action.
- `internal/report` — таблица и Markdown.

## Ограничения

- Окно активности ограничено 53 неделями, как график в профиле GitHub.
- Счётчики веток считаются только внутри окна; полная история веток не
  обходится.
- Много веток и большая история означают много запросов к API. Ограничьте
  ветки, уменьшите конкурентность или используйте токен.
- Действуют лимиты GitHub API. Сервер кэширует отчёты 5 минут; Action — один
  запуск без постоянного кэша.
- GitHub-hosted macOS и Windows раннеры не поддерживают Docker actions.
  Используйте там Go CLI.

## Лицензия

MIT — см. [LICENSE](LICENSE).
