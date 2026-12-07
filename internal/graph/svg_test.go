package graph

import (
	"encoding/xml"
	"strings"
	"testing"
	"time"

	"github.com/m0nt1g3m/github-activity-repo/internal/activity"
)

func testReport() *activity.Report {
	days := make([]activity.Day, 0, 9)
	counts := []int{0, 1, 0, 0, 0, 0, 3, 0, 1}
	for i, count := range counts {
		date := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC).AddDate(0, 0, i)
		days = append(days, activity.Day{Date: date.Format(activity.DateLayout), Count: count})
	}
	activity.AssignLevels(days)

	return &activity.Report{
		Repository: activity.Repository{
			FullName:      "acme/<demo>",
			Description:   "A demo repository",
			URL:           "https://github.com/acme/demo",
			DefaultBranch: "main",
		},
		Range: activity.Range{
			Start: "2026-11-29",
			End:   "2026-12-07",
			Weeks: 2,
			Days:  len(days),
		},
		Summary: activity.Summary{
			TotalCommits:  5,
			BranchCount:   3,
			ActiveDays:    3,
			LongestStreak: 1,
			BusiestDay:    &days[6],
		},
		Branches: []activity.Branch{
			{Name: "main", SHA: "one", Default: true, Commits: 3, LastCommitInWindow: "2026-12-07"},
			{Name: "feature/<script>", SHA: "two", Commits: 2, LastCommitInWindow: "2026-12-06"},
			{Name: "release", SHA: "three", Commits: 1, LastCommitInWindow: "2026-12-01"},
		},
		Days:        days,
		GeneratedAt: time.Date(2026, 12, 7, 12, 30, 0, 0, time.UTC),
	}
}

func TestRenderLightSVGIsValid(t *testing.T) {
	t.Parallel()

	svg := Render(testReport(), Options{Theme: "light", Lang: "en"})
	assertValidXML(t, svg)

	for _, want := range []string{
		"<svg ",
		"acme/&lt;demo&gt;",
		"feature/&lt;script&gt;",
		"3 commits on Dec 5, 2026",
		"No commits on Nov 29, 2026",
		"Branches",
		"commits in period",
		"default",
		"Generated 2026-12-07 12:30 UTC",
		"#9be9a8",
	} {
		if !strings.Contains(svg, want) {
			t.Errorf("SVG does not contain %q", want)
		}
	}
	if strings.Contains(svg, "<script>") {
		t.Error("branch name was not escaped")
	}
	if !strings.Contains(svg, `href="https://github.com/acme/demo"`) {
		t.Error("repository link is missing")
	}
}

func TestRenderRussianAndDark(t *testing.T) {
	t.Parallel()

	svg := Render(testReport(), Options{Theme: "dark", Lang: "ru"})
	assertValidXML(t, svg)

	for _, want := range []string{
		"#0d1117",
		"#39d353",
		"Ветки",
		"Меньше",
		"Больше",
		"3 коммита · 5 дек. 2026",
		"Нет коммитов · 29 нояб. 2026",
		"Создано 2026-12-07 12:30 UTC",
		"Суммы по веткам",
	} {
		if !strings.Contains(svg, want) {
			t.Errorf("Russian/dark SVG does not contain %q", want)
		}
	}
}

func TestRenderHideBranches(t *testing.T) {
	t.Parallel()

	svg := Render(testReport(), Options{Theme: "light", HideBranches: true})
	assertValidXML(t, svg)
	if strings.Contains(svg, ">Branches<") {
		t.Error("branch section is present despite HideBranches")
	}
	if strings.Contains(svg, "feature/") {
		t.Error("branch name is present despite HideBranches")
	}
}

func TestRenderBranchLimitAndError(t *testing.T) {
	t.Parallel()

	report := testReport()
	report.Branches[2].Error = "boom"
	svg := Render(report, Options{Theme: "light", MaxBranches: 2})
	assertValidXML(t, svg)
	if !strings.Contains(svg, "+1 more branch") && !strings.Contains(svg, "+1 more branches") {
		t.Errorf("missing more-branches label: %s", svg)
	}
	if strings.Contains(svg, ">release<") {
		t.Error("hidden branch was rendered")
	}

	report2 := testReport()
	report2.Branches[1].Error = "boom"
	svg2 := Render(report2, Options{Theme: "light"})
	if !strings.Contains(svg2, "—") || !strings.Contains(svg2, "boom") {
		t.Error("branch error was not rendered")
	}
}

func TestRenderUnsafeURL(t *testing.T) {
	t.Parallel()

	report := testReport()
	report.Repository.URL = "javascript:alert(1)"
	svg := Render(report, Options{})
	if strings.Contains(svg, "javascript:") {
		t.Error("unsafe URL was rendered")
	}
}

func TestRenderEmptyReport(t *testing.T) {
	t.Parallel()

	report := &activity.Report{
		Repository: activity.Repository{FullName: "acme/empty"},
		Range:      activity.Range{Start: "2026-12-01", End: "2026-12-07", Weeks: 1},
		Days:       []activity.Day{},
		Branches:   []activity.Branch{},
	}
	svg := Render(report, Options{})
	assertValidXML(t, svg)
	if strings.Contains(svg, ">Branches<") {
		t.Error("branches section rendered for an empty repository")
	}
}

func assertValidXML(t *testing.T, svg string) {
	t.Helper()
	var node struct {
		XMLName xml.Name
	}
	if err := xml.Unmarshal([]byte(svg), &node); err != nil {
		t.Fatalf("SVG is not valid XML: %v\n%s", err, svg)
	}
	if node.XMLName.Local != "svg" {
		t.Errorf("root element = %q, want svg", node.XMLName.Local)
	}
}
