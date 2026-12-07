package activity

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/m0nt1g3m/github-activity-repo/internal/github"
)

func TestServiceBuild(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

	mux := http.NewServeMux()
	mux.HandleFunc("/repos/acme/demo", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, map[string]any{
			"full_name":      "Acme/Demo",
			"description":    "A demo repository",
			"html_url":       "https://github.com/Acme/Demo",
			"default_branch": "main",
			"private":        false,
			"archived":       false,
		})
	})
	mux.HandleFunc("/repos/acme/demo/branches", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") != "1" {
			writeJSON(t, w, []any{})
			return
		}
		writeJSON(t, w, []map[string]any{
			{"name": "main", "protected": true, "commit": map[string]string{"sha": "main-sha"}},
			{"name": "feature/login", "protected": false, "commit": map[string]string{"sha": "feature-sha"}},
		})
	})
	mux.HandleFunc("/repos/acme/demo/commits", func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("since"); got != "2026-11-29T00:00:00Z" {
			t.Errorf("since query = %q", got)
		}
		if r.URL.Query().Get("until") == "" {
			t.Error("until query is empty")
		}
		if r.URL.Query().Get("page") != "1" {
			writeJSON(t, w, []any{})
			return
		}

		switch r.URL.Query().Get("sha") {
		case "main":
			writeJSON(t, w, []map[string]any{
				commitJSON("b", "2026-12-07T10:00:00Z"),
				commitJSON("a", "2026-12-01T09:00:00Z"),
			})
		case "feature/login":
			writeJSON(t, w, []map[string]any{
				commitJSON("b", "2026-12-07T10:00:00Z"),
				commitJSON("c", "2026-12-06T08:00:00Z"),
				commitJSON("old", "2026-10-01T08:00:00Z"),
			})
		default:
			t.Fatalf("unexpected sha query: %q", r.URL.Query().Get("sha"))
		}
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	client := github.NewClient("test-token", github.WithBaseURL(server.URL), github.WithHTTPClient(server.Client()))
	service := &Service{GitHub: client, Now: func() time.Time { return now }}

	report, err := service.Build(context.Background(), Options{Repo: "acme/demo", Weeks: 2, Concurrency: 2})
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}

	if report.Repository.FullName != "Acme/Demo" {
		t.Errorf("FullName = %q", report.Repository.FullName)
	}
	if report.Range.Start != "2026-11-29" || report.Range.End != "2026-12-07" {
		t.Errorf("range = %s..%s, want 2026-11-29..2026-12-07", report.Range.Start, report.Range.End)
	}
	if report.Range.Weeks != 2 || report.Range.Days != 9 {
		t.Errorf("range weeks/days = %d/%d, want 2/9", report.Range.Weeks, report.Range.Days)
	}
	if report.Summary.TotalCommits != 3 {
		t.Errorf("TotalCommits = %d, want 3 (deduplicated)", report.Summary.TotalCommits)
	}
	if report.Summary.BranchCommitSum != 4 {
		t.Errorf("BranchCommitSum = %d, want 4", report.Summary.BranchCommitSum)
	}
	if report.Summary.BranchCount != 2 {
		t.Errorf("BranchCount = %d, want 2", report.Summary.BranchCount)
	}
	if report.Summary.ActiveDays != 3 {
		t.Errorf("ActiveDays = %d, want 3", report.Summary.ActiveDays)
	}
	if report.Summary.LongestStreak != 2 || report.Summary.CurrentStreak != 2 {
		t.Errorf("streaks = %d/%d, want 2/2", report.Summary.LongestStreak, report.Summary.CurrentStreak)
	}
	if report.Summary.FirstCommitDate != "2026-12-01" || report.Summary.LastCommitDate != "2026-12-07" {
		t.Errorf("first/last = %s/%s", report.Summary.FirstCommitDate, report.Summary.LastCommitDate)
	}

	if len(report.Branches) != 2 {
		t.Fatalf("branches = %d, want 2", len(report.Branches))
	}
	main := report.Branches[0]
	feature := report.Branches[1]
	if main.Name != "main" || !main.Default || main.Commits != 2 || main.LastCommitInWindow != "2026-12-07" {
		t.Errorf("main branch = %+v", main)
	}
	if feature.Name != "feature/login" || feature.Default || feature.Commits != 2 || feature.LastCommitInWindow != "2026-12-07" {
		t.Errorf("feature branch = %+v", feature)
	}

	counts := map[string]int{}
	for _, day := range report.Days {
		counts[day.Date] = day.Count
	}
	if counts["2026-12-01"] != 1 || counts["2026-12-06"] != 1 || counts["2026-12-07"] != 1 {
		t.Errorf("daily counts = %v", counts)
	}
	if counts["2026-10-01"] != 0 {
		t.Errorf("commit outside the window was counted: %v", counts)
	}

	if len(report.Warnings) != 0 {
		t.Errorf("unexpected warnings: %v", report.Warnings)
	}
}

func TestServiceBranchFilterAndMissingBranch(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/acme/demo", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, map[string]any{"full_name": "acme/demo", "default_branch": "main"})
	})
	mux.HandleFunc("/repos/acme/demo/branches", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") != "1" {
			writeJSON(t, w, []any{})
			return
		}
		writeJSON(t, w, []map[string]any{
			{"name": "main", "commit": map[string]string{"sha": "main-sha"}},
			{"name": "release", "commit": map[string]string{"sha": "release-sha"}},
		})
	})
	mux.HandleFunc("/repos/acme/demo/commits", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("sha") != "release" {
			t.Errorf("unexpected branch fetch: %q", r.URL.Query().Get("sha"))
		}
		writeJSON(t, w, []map[string]any{commitJSON("release-commit", "2026-12-05T12:00:00Z")})
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	client := github.NewClient("", github.WithBaseURL(server.URL), github.WithHTTPClient(server.Client()))
	service := &Service{GitHub: client, Now: func() time.Time { return now }}

	report, err := service.Build(context.Background(), Options{
		Repo:     "acme/demo",
		Weeks:    2,
		Branches: []string{"release", "does-not-exist"},
	})
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	if len(report.Branches) != 1 || report.Branches[0].Name != "release" {
		t.Fatalf("branches = %+v, want only release", report.Branches)
	}
	if report.Branches[0].Default {
		t.Error("release branch should not be marked default")
	}
	if len(report.Warnings) != 1 || report.Warnings[0] != `requested branch "does-not-exist" was not found` {
		t.Errorf("warnings = %v", report.Warnings)
	}
}

func TestServiceEmptyRepository(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/repos/acme/empty", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, map[string]any{"full_name": "acme/empty", "default_branch": "main"})
	})
	mux.HandleFunc("/repos/acme/empty/branches", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, []any{})
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	client := github.NewClient("", github.WithBaseURL(server.URL), github.WithHTTPClient(server.Client()))
	service := &Service{GitHub: client, Now: func() time.Time {
		return time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	}}

	report, err := service.Build(context.Background(), Options{Repo: "acme/empty", Weeks: 1})
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	if report.Summary.TotalCommits != 0 || len(report.Branches) != 0 {
		t.Errorf("unexpected empty report data: %+v", report.Summary)
	}
	if len(report.Warnings) != 1 {
		t.Errorf("warnings = %v, want one warning", report.Warnings)
	}
}

func TestAssignLevels(t *testing.T) {
	t.Parallel()

	days := make([]Day, 0, 10)
	counts := []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}
	for i, count := range counts {
		days = append(days, Day{Date: time.Date(2026, 1, i+1, 0, 0, 0, 0, time.UTC).Format(DateLayout), Count: count})
	}
	AssignLevels(days)

	if days[0].Level != 0 {
		t.Errorf("zero day level = %d, want 0", days[0].Level)
	}
	if days[len(days)-1].Level != 4 {
		t.Errorf("busiest day level = %d, want 4", days[len(days)-1].Level)
	}
	for _, day := range days[1:] {
		if day.Level < 1 || day.Level > 4 {
			t.Errorf("day %s level = %d, want 1..4", day.Date, day.Level)
		}
	}

	uniform := []Day{{Count: 0}, {Count: 5}, {Count: 5}}
	AssignLevels(uniform)
	if uniform[1].Level != 1 || uniform[2].Level != 1 {
		t.Errorf("uniform levels = %d/%d, want 1/1", uniform[1].Level, uniform[2].Level)
	}

	single := []Day{{Count: 3}}
	AssignLevels(single)
	if single[0].Level != 1 {
		t.Errorf("single day level = %d, want 1", single[0].Level)
	}
}

func TestSummarizeStreaksAndBusiestDay(t *testing.T) {
	t.Parallel()

	days := []Day{
		{Date: "2026-01-01", Count: 1},
		{Date: "2026-01-02", Count: 2},
		{Date: "2026-01-03", Count: 0},
		{Date: "2026-01-04", Count: 1},
		{Date: "2026-01-05", Count: 1},
		{Date: "2026-01-06", Count: 1},
		{Date: "2026-01-07", Count: 0},
	}
	summary := summarize(days)

	if summary.TotalCommits != 6 {
		t.Errorf("TotalCommits = %d, want 6", summary.TotalCommits)
	}
	if summary.LongestStreak != 3 {
		t.Errorf("LongestStreak = %d, want 3", summary.LongestStreak)
	}
	if summary.CurrentStreak != 3 {
		t.Errorf("CurrentStreak = %d, want 3", summary.CurrentStreak)
	}
	if summary.BusiestDay == nil || summary.BusiestDay.Date != "2026-01-02" || summary.BusiestDay.Count != 2 {
		t.Errorf("BusiestDay = %+v", summary.BusiestDay)
	}
	if summary.ActiveDays != 5 {
		t.Errorf("ActiveDays = %d, want 5", summary.ActiveDays)
	}
	if summary.AverageCommitsPerActiveDay != 1.2 {
		t.Errorf("AverageCommitsPerActiveDay = %v, want 1.2", summary.AverageCommitsPerActiveDay)
	}

	// A zero on the current day does not reset the streak yet.
	streak := []Day{{Count: 0}, {Count: 2}, {Count: 2}, {Count: 0}}
	current := summarize(streak)
	if current.CurrentStreak != 2 {
		t.Errorf("CurrentStreak with empty today = %d, want 2", current.CurrentStreak)
	}

	empty := summarize([]Day{{Count: 0}, {Count: 0}})
	if empty.BusiestDay != nil {
		t.Errorf("BusiestDay for zero activity = %+v, want nil", empty.BusiestDay)
	}
}

func commitJSON(sha, date string) map[string]any {
	return map[string]any{
		"sha": sha,
		"commit": map[string]any{
			"message": "commit " + sha,
			"author":  map[string]string{"date": date},
			"committer": map[string]string{
				"date": date,
			},
		},
	}
}

func writeJSON(t *testing.T, w http.ResponseWriter, value any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(value); err != nil {
		t.Fatalf("encode response: %v", err)
	}
}
