# github-activity

[![CI](https://github.com/m0nt1g3m/github-activity-repo/actions/workflows/ci.yml/badge.svg)](https://github.com/m0nt1g3m/github-activity-repo/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

Per-branch commit statistics and a GitHub-profile-style activity heatmap for **one repository**, built with the GitHub REST API. Ships as a Go CLI, an HTTP JSON API, and a Docker-based GitHub Action.

[Русская версия](README.ru.md)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/example-dark.svg">
  <img src="docs/example-light.svg" alt="Example repository activity heatmap with per-branch commit bars" width="772">
</picture>

<sub>Example output with synthetic demo data. The tool itself generates the same layout from real repository data.</sub>

## Features

- Daily commit activity for a repository, rendered as a GitHub-style SVG heatmap.
- Commit counts for **every branch** in the selected window.
- Light and dark SVG themes; English and Russian labels.
- JSON HTTP API for reports, branch stats, daily activity, and the SVG graph.
- GitHub Action that writes an SVG, optional JSON, action outputs, and a job summary.
- In-memory API cache and configurable concurrency.
- Only the Go standard library, one static binary, no runtime dependencies.

## How it works

The tool asks the GitHub API for the repository, its branches, and the commits
reachable from each branch in the selected window (53 weeks by default). For each
branch it counts unique commits and tracks the last commit date inside the
window. For the heatmap, commits from all branches are deduplicated by SHA and
grouped by author date in UTC. If a commit has no author date, its committer date
is used.

A few consequences worth knowing:

- Branch counts are counts **inside the selected window**, not all-time counts.
  Likewise, `lastCommitInWindow` is the last commit seen in that window.
- Branch counts can overlap: a commit merged into several branches is reachable
  from each of them. The heatmap total is deduplicated; `branchCommitSum` is the
  non-deduplicated sum and may be larger than `totalCommits`.
- Request cost is roughly one repository call, one or more branch-list calls,
  plus one or more commit pages **per branch**. Use `--branch` to limit branches
  on large repositories.
- An authenticated token is strongly recommended. Without one GitHub allows
  about 60 requests per hour.

## Quick start

Requirements: Go 1.24+.

```bash
git clone https://github.com/m0nt1g3m/github-activity-repo.git
cd github-activity-repo
go build -o github-activity ./cmd/github-activity

export GITHUB_TOKEN="$(gh auth token)"   # optional but recommended
./github-activity report --repo owner/repo
./github-activity graph --repo owner/repo --output activity.svg --theme dark
```

Or install with Go:

```bash
go install github.com/m0nt1g3m/github-activity-repo/cmd/github-activity@latest
```

### CLI

```text
github-activity report [flags]   Print per-branch commit counts and activity stats
github-activity graph [flags]    Write a GitHub-style SVG heatmap
github-activity serve [flags]    Start the HTTP API server
github-activity action           Run as a GitHub Action (reads INPUT_* variables)
github-activity version
```

Common flags:

| Flag | Default | Description |
| --- | --- | --- |
| `--repo` | `$GITHUB_REPOSITORY` | Repository in `owner/name` form. A GitHub URL also works. |
| `--token` | `$GH_TOKEN`, `$GITHUB_TOKEN` | GitHub API token. |
| `--api-url` | `$GITHUB_API_URL` | API base URL, for GitHub Enterprise Server. |
| `--weeks` | `53` | Activity window and heatmap width, `1`–`53`. |
| `--branch` | all branches | Limit to a branch. Repeatable or comma-separated. |
| `--concurrency` | `4` | Parallel branch fetches, `1`–`16`. |

Report formats:

```bash
./github-activity report --repo owner/repo --format table
./github-activity report --repo owner/repo --format markdown --output activity.md
./github-activity report --repo owner/repo --format json --output activity.json
```

Graph options:

```bash
./github-activity graph \
  --repo owner/repo \
  --output docs/activity.svg \
  --theme dark \
  --lang ru \
  --weeks 26 \
  --max-branches-shown 8
```

Add `--no-branches` to render only the heatmap. Use `--output -` for stdout.

### HTTP API

```bash
./github-activity serve --repo owner/repo --addr :8080 --token "$GITHUB_TOKEN"
```

Open <http://localhost:8080> for a small dashboard, or use the JSON endpoints:

| Endpoint | Description |
| --- | --- |
| `GET /api/report?weeks=53` | Full report: repository, range, summary, branches, days. |
| `GET /api/branches?weeks=53` | Repository summary and per-branch commit counts. |
| `GET /api/activity?weeks=53` | Repository summary and daily activity. |
| `GET /api/graph.svg?weeks=53&theme=dark&lang=en&branches=true` | SVG heatmap. |
| `GET /api/healthz` | Health check. |
| `GET /` | HTML dashboard. |

All report endpoints accept `refresh=1` to bypass the cache. Server flags:

| Flag | Default | Description |
| --- | --- | --- |
| `--addr` | `:8080` | Listen address. |
| `--cache-ttl` | `5m` | Report cache duration. |
| `--theme` | `light` | Default SVG/dashboard theme. |
| `--lang` | `en` | Default label language for the SVG and dashboard. |
| `--cors` | `false` | Send `Access-Control-Allow-Origin: *`. |
| `--max-branches-shown` | `10` | Branch rows in the SVG. |

Example `/api/report` response (trimmed):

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
  "branches": [
    {
      "name": "main",
      "default": true,
      "protected": true,
      "commits": 852,
      "lastCommitInWindow": "2026-12-07"
    }
  ],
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

The repository root contains an `action.yml` for a Docker action. It runs on
Linux runners (including `ubuntu-latest`). The action:

1. builds the report with the workflow token,
2. writes the SVG and optional JSON,
3. appends a Markdown summary to the job summary,
4. exposes `total-commits`, `branch-count`, `svg-path`, and `json-path` outputs.

### Commit the graph on a schedule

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

If you only need the file as an artifact, remove `contents: write`, set
`contents: read`, and upload it with `actions/upload-artifact`.

> `@v1` is the intended release tag for consumers. While developing the action,
> use `uses: ./` (after checkout) or pin a commit SHA/tag that exists in your fork.

### Action inputs

| Input | Default | Description |
| --- | --- | --- |
| `token` | `${{ github.token }}` | Token for API reads. |
| `repository` | `${{ github.repository }}` | Repository in `owner/name` form. |
| `api-url` | `${{ github.api_url }}` | API base URL for GitHub Enterprise Server. |
| `output` | `github-activity.svg` | SVG output path. |
| `json-output` | empty | Optional full JSON report path. |
| `theme` | `light` | `light` or `dark`. |
| `lang` | `en` | SVG label language: `en` or `ru`. |
| `weeks` | `53` | Window and heatmap width, `1`–`53`. |
| `branches` | all | Comma-separated branch filter. |
| `show-branches` | `true` | Show the branch summary in the SVG. |
| `max-branches-shown` | `10` | Branch rows in the SVG, `1`–`50`. |
| `concurrency` | `4` | Parallel branch fetches, `1`–`16`. |

### Action outputs

| Output | Description |
| --- | --- |
| `total-commits` | Unique commits in the selected window. |
| `branch-count` | Branches included in the report. |
| `svg-path` | Path of the generated SVG. |
| `json-path` | Path of the JSON report, if requested. |

### Publishing the action

1. Push the repository to GitHub.
2. Create a release tag, for example `v1.0.0`.
3. Optionally move a major tag to the release so `@v1` stays current:

```bash
git tag -a v1.0.0 -m "github-activity v1.0.0"
git push origin v1.0.0
git tag -fa v1 v1.0.0
git push origin v1 --force
```

4. To publish on Marketplace, create a GitHub release from the tag and select
   **Publish this Action to the GitHub Marketplace**. `action.yml` already has a
   name, description, inputs, outputs, and branding.

## Development

```bash
gofmt -w .
go vet ./...
go test -race ./...
go build ./cmd/github-activity
docker build -t github-activity:test .
```

The project has no third-party Go dependencies. Main packages:

- `internal/github` — REST client, pagination, rate-limit errors.
- `internal/activity` — branch fetching and activity aggregation.
- `internal/graph` — SVG renderer and localization.
- `internal/server` — HTTP API and dashboard.
- `internal/action` — GitHub Action inputs, outputs, and step summary.
- `internal/report` — table and Markdown renderers.

## Limitations

- The activity window is capped at 53 weeks, like the GitHub profile graph.
- Per-branch numbers are window-scoped; the tool does not walk full branch
  history.
- Many branches and large histories mean many API requests. Filter branches,
  lower concurrency, or use a token.
- GitHub API rate limits apply. The server caches reports for 5 minutes by
  default; the Action is a single run with no persistent cache.
- GitHub-hosted macOS and Windows runners do not support Docker actions. Use the
  Go CLI there.

## License

MIT — see [LICENSE](LICENSE).
