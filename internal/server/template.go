package server

import (
	"html/template"

	"github.com/m0nt1g3m/github-activity-repo/internal/activity"
)

type pageData struct {
	Lang        string
	Theme       string
	OtherTheme  string
	ToggleLabel string

	Repository  activity.Repository
	Summary     activity.Summary
	Range       activity.Range
	Description string
	Warnings    []string

	SVG          template.HTML
	GeneratedAt  string
	CacheTTL     string
	TotalCommits string
	CommitsNote  string

	Labels pageLabels

	ReportURL   string
	BranchesURL string
	ActivityURL string
	GraphURL    string
}

type pageLabels struct {
	Commits      string
	Branches     string
	ActiveDays   string
	Longest      string
	Unique       string
	Warnings     string
	APITitle     string
	APIHint      string
	Generated    string
	ReportDesc   string
	BranchesDesc string
	ActivityDesc string
	GraphDesc    string
	HealthDesc   string
	Weeks        string
	toggle       map[string]string
}

func pageLabelsFor(lang string) pageLabels {
	if lang == "ru" {
		return pageLabels{
			Commits:      "Коммиты",
			Branches:     "Ветки",
			ActiveDays:   "Дней с коммитами",
			Longest:      "Лучшая серия",
			Unique:       "уникальных коммитов",
			Warnings:     "Предупреждения",
			APITitle:     "HTTP API",
			APIHint:      "Все эндпоинты, кроме SVG-графика, возвращают JSON. Добавьте ?refresh=1, чтобы обойти кэш.",
			Generated:    "Создано",
			ReportDesc:   "полный отчёт: ветки, сводка и активность по дням.",
			BranchesDesc: "количество коммитов по каждой ветке.",
			ActivityDesc: "только дневная активность и сводка.",
			GraphDesc:    "SVG-график активности (тема и язык задаются через query).",
			HealthDesc:   "проверка работоспособности сервера.",
			Weeks:        "нед.",
			toggle: map[string]string{
				"light": "Светлая тема",
				"dark":  "Тёмная тема",
			},
		}
	}

	return pageLabels{
		Commits:      "Commits",
		Branches:     "Branches",
		ActiveDays:   "Active days",
		Longest:      "Longest streak",
		Unique:       "unique commits",
		Warnings:     "Warnings",
		APITitle:     "HTTP API",
		APIHint:      "Every endpoint except the SVG graph returns JSON. Add ?refresh=1 to bypass the cache.",
		Generated:    "Generated",
		ReportDesc:   "full report with branches, summary, and daily activity.",
		BranchesDesc: "commit counts for every branch.",
		ActivityDesc: "daily activity and summary only.",
		GraphDesc:    "SVG activity heatmap (theme and language are query parameters).",
		HealthDesc:   "server health check.",
		Weeks:        "weeks",
		toggle: map[string]string{
			"light": "Light mode",
			"dark":  "Dark mode",
		},
	}
}

const indexTemplate = `<!doctype html>
<html lang="{{.Lang}}">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Repository.FullName}} · activity</title>
<style>
*{box-sizing:border-box}
:root{color-scheme:light}
body{--page:#f6f8fa;--panel:#ffffff;--fg:#1f2328;--muted:#59636e;--border:#d0d7de;--accent:#0969da;--note:#f6f8fa}
body.dark{color-scheme:dark;--page:#010409;--panel:#0d1117;--fg:#e6edf3;--muted:#8d96a0;--border:#30363d;--accent:#4493f8;--note:#161b22}
body{margin:0;background:var(--page);color:var(--fg);font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",Helvetica,Arial,sans-serif;line-height:1.5}
main{max-width:920px;margin:0 auto;padding:40px 20px 64px}
.top{display:flex;align-items:flex-start;justify-content:space-between;gap:20px}
h1{font-size:26px;line-height:1.25;margin:0 0 6px;letter-spacing:-.01em}
.desc{margin:0 0 6px;color:var(--muted);max-width:680px}
.range{margin:0;color:var(--muted);font-size:13px}
.toggle{flex:none;font-size:12px;color:var(--accent);text-decoration:none;border:1px solid var(--border);background:var(--panel);padding:6px 10px;border-radius:999px}
.toggle:hover{border-color:var(--accent)}
.cards{display:grid;grid-template-columns:repeat(4,minmax(0,1fr));gap:12px;margin:24px 0}
.card{background:var(--panel);border:1px solid var(--border);border-radius:10px;padding:14px}
.card strong{display:block;font-size:23px;line-height:1.2;font-variant-numeric:tabular-nums}
.card span{display:block;font-size:12px;color:var(--muted);margin-top:2px}
.card small{display:block;font-size:11px;color:var(--muted);opacity:.85;margin-top:6px}
.graph{background:var(--panel);border:1px solid var(--border);border-radius:12px;padding:10px;overflow-x:auto}
.graph svg{display:block;max-width:100%;height:auto;margin:0 auto}
.warnings{margin:16px 0;background:var(--panel);border:1px solid var(--border);border-radius:10px;padding:10px 14px;font-size:13px}
.warnings summary{cursor:pointer;color:var(--muted)}
.warnings ul{margin:8px 0 0;padding-left:20px}
.api{background:var(--panel);border:1px solid var(--border);border-radius:12px;margin-top:24px;padding:18px 22px}
.api h2{font-size:16px;margin:0 0 4px}
.api p{margin:0 0 12px;color:var(--muted);font-size:13px}
.api ul{margin:0;padding-left:20px}
.api li{margin:5px 0;color:var(--muted);font-size:13px}
.api a,.api code{color:var(--accent)}
.api code{font-family:ui-monospace,SFMono-Regular,SF Mono,Menlo,Consolas,monospace;font-size:12px}
footer{margin-top:28px;color:var(--muted);font-size:12px;display:flex;justify-content:space-between;gap:16px;flex-wrap:wrap}
footer a{color:var(--accent);text-decoration:none}
@media (max-width:700px){.cards{grid-template-columns:repeat(2,minmax(0,1fr))}.top{flex-direction:column}.toggle{order:-1}}
</style>
</head>
<body class="{{.Theme}}">
<main>
<header class="top">
<div>
<h1>{{.Repository.FullName}}</h1>
{{if .Description}}<p class="desc">{{.Description}}</p>{{end}}
<p class="range">{{.Range.Start}} – {{.Range.End}} · {{.Range.Weeks}} {{.Labels.Weeks}}</p>
</div>
<a class="toggle" href="?theme={{.OtherTheme}}&lang={{.Lang}}">{{.ToggleLabel}}</a>
</header>

<section class="cards">
<div class="card"><strong>{{.TotalCommits}}</strong><span>{{.Labels.Commits}}</span><small>{{.CommitsNote}}</small></div>
<div class="card"><strong>{{.Summary.BranchCount}}</strong><span>{{.Labels.Branches}}</span></div>
<div class="card"><strong>{{.Summary.ActiveDays}}</strong><span>{{.Labels.ActiveDays}}</span></div>
<div class="card"><strong>{{.Summary.LongestStreak}}</strong><span>{{.Labels.Longest}}</span></div>
</section>

{{if .Warnings}}
<details class="warnings">
<summary>{{.Labels.Warnings}} ({{len .Warnings}})</summary>
<ul>{{range .Warnings}}<li>{{.}}</li>{{end}}</ul>
</details>
{{end}}

<div class="graph">{{.SVG}}</div>

<section class="api">
<h2>{{.Labels.APITitle}}</h2>
<p>{{.Labels.APIHint}}</p>
<ul>
<li><a href="{{.ReportURL}}"><code>/api/report</code></a> — {{.Labels.ReportDesc}}</li>
<li><a href="{{.BranchesURL}}"><code>/api/branches</code></a> — {{.Labels.BranchesDesc}}</li>
<li><a href="{{.ActivityURL}}"><code>/api/activity</code></a> — {{.Labels.ActivityDesc}}</li>
<li><a href="{{.GraphURL}}"><code>/api/graph.svg</code></a> — {{.Labels.GraphDesc}}</li>
<li><a href="/api/healthz"><code>/api/healthz</code></a> — {{.Labels.HealthDesc}}</li>
</ul>
</section>

<footer>
<span>{{.Labels.Generated}} {{.GeneratedAt}}</span>
<span><a href="{{.Repository.URL}}" target="_blank" rel="noreferrer">GitHub</a> · cache {{.CacheTTL}}</span>
</footer>
</main>
</body>
</html>
`
