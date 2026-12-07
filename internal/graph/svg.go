// Package graph renders a GitHub-style commit activity heatmap as an SVG.
package graph

import (
	"fmt"
	"html"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/m0nt1g3m/github-activity-repo/internal/activity"
)

const (
	padding         = 24
	leftLabels      = 38
	cellSize        = 10
	cellGap         = 3
	cellStep        = cellSize + cellGap
	heatTop         = 96
	legendTop       = 200
	dividerY        = 224
	branchTitleY    = 252
	branchRowsTop   = 266
	branchRowHeight = 26
)

// Options controls SVG appearance.
type Options struct {
	// Theme is "light" (default) or "dark".
	Theme string
	// Lang is "en" (default) or "ru".
	Lang string
	// HideBranches removes the branch summary section.
	HideBranches bool
	// MaxBranches is the number of branch rows to show (default 10, max 50).
	MaxBranches int
}

type palette struct {
	bg      string
	fg      string
	muted   string
	border  string
	empty   string
	levels  [5]string
	accent  string
	track   string
	badgeBg string
	badgeFg string
}

var lightPalette = palette{
	bg:      "#ffffff",
	fg:      "#1f2328",
	muted:   "#59636e",
	border:  "#d0d7de",
	empty:   "#ebedf0",
	levels:  [5]string{"#ebedf0", "#9be9a8", "#40c463", "#30a14e", "#216e39"},
	accent:  "#2da44e",
	track:   "#eff2f5",
	badgeBg: "#dafbe1",
	badgeFg: "#116329",
}

var darkPalette = palette{
	bg:      "#0d1117",
	fg:      "#e6edf3",
	muted:   "#8d96a0",
	border:  "#30363d",
	empty:   "#161b22",
	levels:  [5]string{"#161b22", "#0e4429", "#006d32", "#26a641", "#39d353"},
	accent:  "#39d353",
	track:   "#21262d",
	badgeBg: "#1b4721",
	badgeFg: "#7ee787",
}

// Render returns a standalone SVG document for the report.
func Render(report *activity.Report, opts Options) string {
	if report == nil {
		return ""
	}

	theme := lightPalette
	if strings.EqualFold(opts.Theme, "dark") {
		theme = darkPalette
	}
	labels := newLabels(opts.Lang)

	weeks := report.Range.Weeks
	if weeks <= 0 {
		weeks = (len(report.Days) + 6) / 7
	}
	if weeks < 1 {
		weeks = 1
	}
	if weeks > 53 {
		weeks = 53
	}

	width := padding*2 + leftLabels + weeks*cellStep - cellGap
	if width < 640 {
		width = 640
	}

	start, startOK := parseDate(report.Range.Start)
	end, endOK := parseDate(report.Range.End)

	showBranches := !opts.HideBranches && len(report.Branches) > 0
	maxBranches := opts.MaxBranches
	if maxBranches <= 0 {
		maxBranches = 10
	}
	if maxBranches > 50 {
		maxBranches = 50
	}
	rows := len(report.Branches)
	if rows > maxBranches {
		rows = maxBranches
	}
	hiddenBranches := len(report.Branches) - rows

	height := 254
	footerY := 238
	if showBranches {
		extra := 0
		if hiddenBranches > 0 {
			extra = 18
		}
		rowsBottom := branchRowsTop + rows*branchRowHeight + extra
		footnoteY := rowsBottom + 16
		footerY = footnoteY + 22
		height = footerY + 16
	}

	rangeText := formatRange(start, end, startOK && endOK, report.Range, labels)

	title := truncateRunes(report.Repository.FullName, 64)
	if title == "" {
		title = "repository"
	}

	var out strings.Builder
	fmt.Fprintf(&out, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d" role="img" aria-labelledby="gha-title gha-desc" class="github-activity">`+"\n", width, height, width, height)
	fmt.Fprintf(&out, `<title id="gha-title">%s</title>`+"\n", esc(report.Repository.FullName))
	fmt.Fprintf(&out, `<desc id="gha-desc">%s</desc>`+"\n", esc(labels.description(report.Repository.FullName, report.Summary.TotalCommits, report.Summary.BranchCount, rangeText)))
	writeStyle(&out, theme)

	fmt.Fprintf(&out, `<rect class="bg" width="%d" height="%d" rx="8"/>`+"\n", width, height)

	if safeURL := safeURL(report.Repository.URL); safeURL != "" {
		fmt.Fprintf(&out, `<a href="%s" target="_blank">`+"\n", esc(safeURL))
	}
	fmt.Fprintf(&out, `<text class="title" x="%d" y="34">%s</text>`+"\n", padding, esc(title))
	if safeURL := safeURL(report.Repository.URL); safeURL != "" {
		out.WriteString("</a>\n")
	}

	subtitleParts := []string{
		labels.commits(report.Summary.TotalCommits),
		labels.branches(report.Summary.BranchCount),
		rangeText,
	}
	fmt.Fprintf(&out, `<text class="subtitle" x="%d" y="56">%s</text>`+"\n", padding, esc(strings.Join(subtitleParts, " · ")))

	writeMonthLabels(&out, labels, start, startOK, weeks, width)
	writeWeekdayLabels(&out, labels)
	writeDays(&out, report, labels, start, startOK, width, weeks)
	writeLegend(&out, labels, width)
	writeStatsLine(&out, report, labels)

	if showBranches {
		fmt.Fprintf(&out, `<line class="line" x1="%d" y1="%d" x2="%d" y2="%d"/>`+"\n", padding, dividerY, width-padding, dividerY)
		fmt.Fprintf(&out, `<text class="heading" x="%d" y="%d">%s</text>`+"\n", padding, branchTitleY, esc(labels.branchesTitle))
		fmt.Fprintf(&out, `<text class="muted right" x="%d" y="%d" text-anchor="end">%s</text>`+"\n", width-padding, branchTitleY, esc(labels.commitsInPeriod))
		writeBranches(&out, report, labels, width, rows, hiddenBranches)
		footnoteY := branchRowsTop + rows*branchRowHeight
		if hiddenBranches > 0 {
			footnoteY += 18
		}
		footnoteY += 16
		fmt.Fprintf(&out, `<text class="footnote" x="%d" y="%d">%s</text>`+"\n", padding, footnoteY, esc(labels.branchNote))
	}

	generated := ""
	if !report.GeneratedAt.IsZero() {
		generated = labels.generated(report.GeneratedAt.UTC())
	}
	if generated != "" {
		fmt.Fprintf(&out, `<text class="footer" x="%d" y="%d">%s</text>`+"\n", padding, footerY, esc(generated))
	}
	fmt.Fprintf(&out, `<text class="footer right" x="%d" y="%d" text-anchor="end">github-activity</text>`+"\n", width-padding, footerY)

	out.WriteString("</svg>\n")
	return out.String()
}

func writeStyle(out *strings.Builder, theme palette) {
	fmt.Fprintf(out, `<style>
text{font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",Helvetica,Arial,sans-serif}
.title{font-size:20px;font-weight:600;fill:%s}
.subtitle{font-size:12px;fill:%s}
.muted{font-size:11px;fill:%s}
.month{font-size:10px;fill:%s}
.weekday{font-size:9px;fill:%s}
.legend{font-size:10px;fill:%s}
.l0{fill:%s}.l1{fill:%s}.l2{fill:%s}.l3{fill:%s}.l4{fill:%s}
.stats{font-size:11px;fill:%s}
.line{stroke:%s;stroke-width:1}
.heading{font-size:14px;font-weight:600;fill:%s}
.branch{font-size:12px;fill:%s}
.badge{fill:%s}
.badgeText{font-size:9px;font-weight:600;fill:%s}
.track{fill:%s}
.bar{fill:%s}
.branchCount{font-size:12px;fill:%s;font-variant-numeric:tabular-nums}
.footnote{font-size:10px;fill:%s}
.footer{font-size:10px;fill:%s}
.bg{fill:%s}
</style>
`,
		theme.fg, theme.muted, theme.muted, theme.muted, theme.muted, theme.muted,
		theme.levels[0], theme.levels[1], theme.levels[2], theme.levels[3], theme.levels[4],
		theme.muted, theme.border, theme.fg, theme.fg, theme.badgeBg, theme.badgeFg,
		theme.track, theme.accent, theme.fg, theme.muted, theme.muted, theme.bg,
	)
}

func writeMonthLabels(out *strings.Builder, labels labelSet, start time.Time, startOK bool, weeks, width int) {
	if !startOK {
		return
	}
	lastMonth := time.Month(-1)
	lastX := -100
	for week := 0; week < weeks; week++ {
		date := start.AddDate(0, 0, week*7)
		if date.Month() == lastMonth {
			continue
		}
		x := padding + leftLabels + week*cellStep
		if x < lastX+28 {
			continue
		}
		if x > width-padding-12 {
			continue
		}
		fmt.Fprintf(out, `<text class="month" x="%d" y="%d">%s</text>`+"\n", x, heatTop-8, esc(labels.months[date.Month()-1]))
		lastMonth = date.Month()
		lastX = x
	}
}

func writeWeekdayLabels(out *strings.Builder, labels labelSet) {
	for _, weekday := range []time.Weekday{time.Monday, time.Wednesday, time.Friday} {
		y := heatTop + int(weekday)*cellStep + 8
		fmt.Fprintf(out, `<text class="weekday" x="%d" y="%d" text-anchor="end">%s</text>`+"\n", padding+leftLabels-8, y, esc(labels.weekdays[weekday]))
	}
}

func writeDays(out *strings.Builder, report *activity.Report, labels labelSet, start time.Time, startOK bool, width, weeks int) {
	gridLeft := padding + leftLabels
	for index, day := range report.Days {
		date, err := time.Parse(activity.DateLayout, day.Date)
		if err != nil {
			continue
		}
		week := index / 7
		weekday := index % 7
		if startOK {
			offset := int(date.Sub(start).Hours() / 24)
			if offset < 0 {
				continue
			}
			week = offset / 7
			weekday = offset % 7
		}
		if week >= weeks {
			continue
		}

		level := day.Level
		if level < 0 {
			level = 0
		}
		if level > 4 {
			level = 4
		}
		x := gridLeft + week*cellStep
		y := heatTop + weekday*cellStep
		if x+cellSize > width-padding {
			continue
		}
		fmt.Fprintf(out, `<rect class="l%d" x="%d" y="%d" width="%d" height="%d" rx="2"><title>%s</title></rect>`+"\n",
			level, x, y, cellSize, cellSize, esc(labels.tooltip(day.Count, date)))
	}
}

func writeLegend(out *strings.Builder, labels labelSet, width int) {
	cellsRight := width - padding - 38
	cellsLeft := cellsRight - (5*cellStep - cellGap)
	fmt.Fprintf(out, `<text class="legend" x="%d" y="%d" text-anchor="end">%s</text>`+"\n", cellsLeft-8, legendTop+9, esc(labels.less))
	for i := 0; i < 5; i++ {
		fmt.Fprintf(out, `<rect class="l%d" x="%d" y="%d" width="%d" height="%d" rx="2"/>`+"\n", i, cellsLeft+i*cellStep, legendTop, cellSize, cellSize)
	}
	fmt.Fprintf(out, `<text class="legend" x="%d" y="%d">%s</text>`+"\n", cellsRight+8, legendTop+9, esc(labels.more))
}

func writeStatsLine(out *strings.Builder, report *activity.Report, labels labelSet) {
	parts := []string{labels.activeDays(report.Summary.ActiveDays)}
	if report.Summary.LongestStreak > 0 {
		parts = append(parts, labels.longestStreak(report.Summary.LongestStreak))
	}
	fmt.Fprintf(out, `<text class="stats" x="%d" y="%d">%s</text>`+"\n", padding, legendTop+9, esc(strings.Join(parts, " · ")))
}

func writeBranches(out *strings.Builder, report *activity.Report, labels labelSet, width, rows, hidden int) {
	maxCommits := 0
	for _, branch := range report.Branches {
		if branch.Commits > maxCommits {
			maxCommits = branch.Commits
		}
	}

	nameX := padding
	barX := padding + 332
	countX := width - padding
	barWidth := countX - 56 - barX
	if barWidth < 60 {
		barWidth = 60
	}

	for i := 0; i < rows; i++ {
		branch := report.Branches[i]
		rowTop := branchRowsTop + i*branchRowHeight
		baseline := rowTop + 16

		badgeWidth := 46
		if labels.code == "ru" {
			badgeWidth = 36
		}
		available := float64(barX - nameX - 16)
		if branch.Default {
			available = float64(barX - badgeWidth - 24 - nameX)
		}
		name := truncateRunes(branch.Name, 34)
		name = fitText(name, 12, available)
		fmt.Fprintf(out, `<text class="branch" x="%d" y="%d"><title>%s</title>%s</text>`+"\n", nameX, baseline, esc(branch.Name), esc(name))
		if branch.Default {
			badgeX := nameX + int(approxTextWidth(name, 12)) + 10
			if badgeX+badgeWidth > barX-8 {
				badgeX = barX - badgeWidth - 8
			}
			fmt.Fprintf(out, `<rect class="badge" x="%d" y="%d" width="%d" height="16" rx="8"/>`+"\n", badgeX, rowTop+4, badgeWidth)
			fmt.Fprintf(out, `<text class="badgeText" x="%d" y="%d" text-anchor="middle">%s</text>`+"\n", badgeX+badgeWidth/2, rowTop+15, esc(labels.defaultBranch))
		}

		if branch.Error != "" {
			fmt.Fprintf(out, `<text class="branchCount" x="%d" y="%d" text-anchor="end"><title>%s</title>—</text>`+"\n", countX, baseline, esc(branch.Error))
			continue
		}

		fmt.Fprintf(out, `<rect class="track" x="%d" y="%d" width="%d" height="9" rx="4"/>`+"\n", barX, rowTop+8, barWidth)
		if branch.Commits > 0 && maxCommits > 0 {
			fillWidth := int(float64(branch.Commits) / float64(maxCommits) * float64(barWidth))
			if fillWidth < 2 {
				fillWidth = 2
			}
			fmt.Fprintf(out, `<rect class="bar" x="%d" y="%d" width="%d" height="9" rx="4"/>`+"\n", barX, rowTop+8, fillWidth)
		}
		fmt.Fprintf(out, `<text class="branchCount" x="%d" y="%d" text-anchor="end">%s</text>`+"\n", countX, baseline, esc(formatNumber(branch.Commits)))
	}

	if hidden > 0 {
		y := branchRowsTop + rows*branchRowHeight + 12
		fmt.Fprintf(out, `<text class="footnote" x="%d" y="%d">%s</text>`+"\n", padding, y, esc(labels.moreBranches(hidden)))
	}
}

type labelSet struct {
	code     string
	months   [12]string
	weekdays map[time.Weekday]string

	less            string
	more            string
	branchesTitle   string
	commitsInPeriod string
	defaultBranch   string
	branchNote      string
}

func newLabels(lang string) labelSet {
	if strings.EqualFold(lang, "ru") {
		return labelSet{
			code:   "ru",
			months: [12]string{"янв.", "февр.", "март", "апр.", "май", "июнь", "июль", "авг.", "сент.", "окт.", "нояб.", "дек."},
			weekdays: map[time.Weekday]string{
				time.Monday:    "Пн",
				time.Wednesday: "Ср",
				time.Friday:    "Пт",
			},
			less:            "Меньше",
			more:            "Больше",
			branchesTitle:   "Ветки",
			commitsInPeriod: "коммитов за период",
			defaultBranch:   "осн.",
			branchNote:      "Суммы по веткам могут пересекаться из-за merge-коммитов.",
		}
	}

	return labelSet{
		code:   "en",
		months: [12]string{"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"},
		weekdays: map[time.Weekday]string{
			time.Monday:    "Mon",
			time.Wednesday: "Wed",
			time.Friday:    "Fri",
		},
		less:            "Less",
		more:            "More",
		branchesTitle:   "Branches",
		commitsInPeriod: "commits in period",
		defaultBranch:   "default",
		branchNote:      "Branch counts may overlap because merged commits are included.",
	}
}

func (l labelSet) plural(n int, one, few, many string) string {
	if l.code == "ru" {
		return pluralRU(n, one, few, many)
	}
	if n == 1 {
		return one
	}
	return many
}

func (l labelSet) commits(n int) string {
	return fmt.Sprintf("%d %s", n, l.plural(n, "commit", "commits", "commits"))
}

func (l labelSet) branches(n int) string {
	return fmt.Sprintf("%d %s", n, l.plural(n, "branch", "branches", "branches"))
}

func (l labelSet) activeDays(n int) string {
	if l.code == "ru" {
		return fmt.Sprintf("%d %s с коммитами", n, l.plural(n, "день", "дня", "дней"))
	}
	if n == 1 {
		return "1 active day"
	}
	return fmt.Sprintf("%d active days", n)
}

func (l labelSet) longestStreak(n int) string {
	if l.code == "ru" {
		return fmt.Sprintf("лучшая серия — %d %s", n, l.plural(n, "день", "дня", "дней"))
	}
	if n == 1 {
		return "longest streak 1 day"
	}
	return fmt.Sprintf("longest streak %d days", n)
}

func (l labelSet) moreBranches(n int) string {
	if l.code == "ru" {
		return fmt.Sprintf("ещё %d %s", n, l.plural(n, "ветка", "ветки", "веток"))
	}
	if n == 1 {
		return "+1 more branch"
	}
	return fmt.Sprintf("+%d more branches", n)
}

func (l labelSet) tooltip(count int, date time.Time) string {
	formatted := l.date(date)
	if count == 0 {
		if l.code == "ru" {
			return "Нет коммитов · " + formatted
		}
		return "No commits on " + formatted
	}
	if l.code == "ru" {
		return fmt.Sprintf("%d %s · %s", count, l.plural(count, "коммит", "коммита", "коммитов"), formatted)
	}
	return fmt.Sprintf("%d %s on %s", count, l.plural(count, "commit", "commits", "commits"), formatted)
}

func (l labelSet) date(value time.Time) string {
	month := l.months[value.Month()-1]
	if l.code == "ru" {
		return fmt.Sprintf("%d %s %d", value.Day(), month, value.Year())
	}
	return fmt.Sprintf("%s %d, %d", month, value.Day(), value.Year())
}

func (l labelSet) dateRange(start, end time.Time) string {
	return l.date(start) + " – " + l.date(end)
}

func (l labelSet) generated(value time.Time) string {
	timestamp := value.Format("2006-01-02 15:04 UTC")
	if l.code == "ru" {
		return "Создано " + timestamp
	}
	return "Generated " + timestamp
}

func (l labelSet) description(repo string, commits, branches int, dateRange string) string {
	if l.code == "ru" {
		return fmt.Sprintf("Активность коммитов в %s: %d %s в %d %s с %s.", repo, commits,
			l.plural(commits, "коммит", "коммита", "коммитов"), branches,
			l.plural(branches, "ветке", "ветках", "ветках"), dateRange)
	}
	return fmt.Sprintf("Commit activity for %s: %d commits across %d branches from %s.", repo, commits, branches, dateRange)
}

func formatRange(start, end time.Time, ok bool, reportRange activity.Range, labels labelSet) string {
	if ok {
		return labels.dateRange(start, end)
	}
	return reportRange.Start + " – " + reportRange.End
}

func parseDate(value string) (time.Time, bool) {
	parsed, err := time.Parse(activity.DateLayout, value)
	if err != nil {
		return time.Time{}, false
	}
	return parsed, true
}

func pluralRU(n int, one, few, many string) string {
	if n < 0 {
		n = -n
	}
	n %= 100
	if n >= 11 && n <= 14 {
		return many
	}
	switch n % 10 {
	case 1:
		return one
	case 2, 3, 4:
		return few
	default:
		return many
	}
}

func formatNumber(n int) string {
	value := fmt.Sprintf("%d", n)
	start := 0
	if strings.HasPrefix(value, "-") {
		start = 1
	}
	for i := len(value) - 3; i > start; i -= 3 {
		value = value[:i] + "," + value[i:]
	}
	return value
}

func truncateRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	if limit <= 1 {
		return string(runes[:limit])
	}
	return string(runes[:limit-1]) + "…"
}

func fitText(value string, fontSize int, maxWidth float64) string {
	runes := []rune(value)
	if len(runes) == 0 || maxWidth <= 0 {
		return ""
	}
	if approxTextWidth(value, fontSize) <= maxWidth {
		return value
	}
	for len(runes) > 1 {
		runes = runes[:len(runes)-1]
		candidate := string(runes) + "…"
		if approxTextWidth(candidate, fontSize) <= maxWidth {
			return candidate
		}
	}
	return string(runes)
}

func approxTextWidth(value string, fontSize int) float64 {
	width := 0.0
	for _, r := range value {
		switch {
		case r >= 0x2E80:
			width += float64(fontSize)
		case unicode.IsUpper(r):
			width += float64(fontSize) * 0.68
		case unicode.IsLetter(r):
			width += float64(fontSize) * 0.58
		case r == ' ':
			width += float64(fontSize) * 0.30
		default:
			width += float64(fontSize) * 0.52
		}
	}
	return width
}

func safeURL(value string) string {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil {
		return ""
	}
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return ""
	}
	return parsed.String()
}

func esc(value string) string {
	return html.EscapeString(value)
}
