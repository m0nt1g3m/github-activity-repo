package action

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/m0nt1g3m/github-activity-repo/internal/activity"
)

func TestConfigFromEnvDefaultsAndFallbacks(t *testing.T) {
	t.Parallel()

	env := map[string]string{
		"INPUT_REPOSITORY":         "acme/demo",
		"INPUT_TOKEN":              "input-token",
		"INPUT_JSON_OUTPUT":        "reports/report.json",
		"INPUT_MAX_BRANCHES_SHOWN": "7",
		"INPUT_SHOW_BRANCHES":      "no",
		"INPUT_BRANCHES":           " main, feature,main , ",
		"INPUT_THEME":              "DARK",
		"GITHUB_API_URL":           "https://ghe.example.com/api/v3",
	}
	config, err := ConfigFromEnv(mapGetter(env))
	if err != nil {
		t.Fatalf("ConfigFromEnv() error = %v", err)
	}

	if config.Repo != "acme/demo" || config.Token != "input-token" {
		t.Errorf("repo/token = %q/%q", config.Repo, config.Token)
	}
	if config.APIURL != "https://ghe.example.com/api/v3" {
		t.Errorf("APIURL = %q", config.APIURL)
	}
	if config.Output != defaultOutput || config.JSONOutput != "reports/report.json" {
		t.Errorf("output/json = %q/%q", config.Output, config.JSONOutput)
	}
	if config.Theme != "dark" || config.Lang != "en" {
		t.Errorf("theme/lang = %q/%q", config.Theme, config.Lang)
	}
	if config.Weeks != 53 || config.MaxBranchesShown != 7 || config.Concurrency != 4 {
		t.Errorf("numeric inputs = %+v", config)
	}
	if config.ShowBranches {
		t.Error("show-branches should be false")
	}
	if strings.Join(config.Branches, ",") != "main,feature" {
		t.Errorf("branches = %v", config.Branches)
	}

	fallback, err := ConfigFromEnv(mapGetter(map[string]string{
		"GITHUB_REPOSITORY": "fallback/repo",
		"GITHUB_TOKEN":      "env-token",
	}))
	if err != nil {
		t.Fatalf("fallback ConfigFromEnv() error = %v", err)
	}
	if fallback.Repo != "fallback/repo" || fallback.Token != "env-token" || fallback.APIURL != defaultAPIURL {
		t.Errorf("fallback config = %+v", fallback)
	}
}

func TestConfigFromEnvHyphenatedInputNames(t *testing.T) {
	t.Parallel()

	config, err := ConfigFromEnv(mapGetter(map[string]string{
		"INPUT_REPOSITORY":    "acme/demo",
		"INPUT_JSON-OUTPUT":   "out.json",
		"INPUT_SHOW-BRANCHES": "false",
	}))
	if err != nil {
		t.Fatalf("ConfigFromEnv() error = %v", err)
	}
	if config.JSONOutput != "out.json" {
		t.Errorf("JSONOutput = %q", config.JSONOutput)
	}
	if config.ShowBranches {
		t.Error("ShowBranches = true, want false")
	}
}

func TestConfigFromEnvErrors(t *testing.T) {
	t.Parallel()

	base := map[string]string{"INPUT_REPOSITORY": "acme/demo"}
	tests := []struct {
		name string
		env  map[string]string
	}{
		{"missing repo", map[string]string{}},
		{"bad theme", mergeEnv(base, map[string]string{"INPUT_THEME": "blue"})},
		{"bad lang", mergeEnv(base, map[string]string{"INPUT_LANG": "de"})},
		{"bad weeks", mergeEnv(base, map[string]string{"INPUT_WEEKS": "0"})},
		{"too many weeks", mergeEnv(base, map[string]string{"INPUT_WEEKS": "54"})},
		{"bad max branches", mergeEnv(base, map[string]string{"INPUT_MAX_BRANCHES_SHOWN": "51"})},
		{"bad concurrency", mergeEnv(base, map[string]string{"INPUT_CONCURRENCY": "0"})},
		{"bad bool", mergeEnv(base, map[string]string{"INPUT_SHOW_BRANCHES": "maybe"})},
		{"same output", mergeEnv(base, map[string]string{"INPUT_OUTPUT": "out.svg", "INPUT_JSON_OUTPUT": "./out.svg"})},
		{"newline path", mergeEnv(base, map[string]string{"INPUT_OUTPUT": "a\nb.svg"})},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := ConfigFromEnv(mapGetter(test.env)); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

type recordingFetcher struct {
	report *activity.Report
	opts   activity.Options
	err    error
}

func (f *recordingFetcher) Build(_ context.Context, opts activity.Options) (*activity.Report, error) {
	f.opts = opts
	return f.report, f.err
}

func TestRunWritesFilesAndOutputs(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	outputPath := filepath.Join(dir, "nested", "activity.svg")
	jsonPath := filepath.Join(dir, "nested", "activity.json")
	githubOutput := filepath.Join(dir, "github-output.txt")
	stepSummary := filepath.Join(dir, "step-summary.md")
	if err := os.WriteFile(githubOutput, []byte("existing=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	report := actionTestReport()
	fetcher := &recordingFetcher{report: report}
	config := Config{
		Repo:             "acme/demo",
		Output:           outputPath,
		JSONOutput:       jsonPath,
		Theme:            "light",
		Lang:             "en",
		Weeks:            2,
		Branches:         []string{"main"},
		ShowBranches:     true,
		MaxBranchesShown: 5,
		Concurrency:      2,
	}
	env := mapGetter(map[string]string{
		"GITHUB_OUTPUT":       githubOutput,
		"GITHUB_STEP_SUMMARY": stepSummary,
	})
	var stdout bytes.Buffer

	result, err := Run(context.Background(), config, fetcher, env, &stdout)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	if result.TotalCommits != 2 || result.BranchCount != 2 || result.SVGPath != outputPath || result.JSONPath != jsonPath {
		t.Errorf("result = %+v", result)
	}
	if fetcher.opts.Repo != "acme/demo" || fetcher.opts.Weeks != 2 || fetcher.opts.Concurrency != 2 {
		t.Errorf("fetch options = %+v", fetcher.opts)
	}
	if len(fetcher.opts.Branches) != 1 || fetcher.opts.Branches[0] != "main" {
		t.Errorf("branch filter = %v", fetcher.opts.Branches)
	}

	svg, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("read SVG: %v", err)
	}
	if !strings.HasPrefix(string(svg), "<svg ") || !strings.Contains(string(svg), "acme/demo") {
		t.Error("SVG content is invalid")
	}

	jsonData, err := os.ReadFile(jsonPath)
	if err != nil {
		t.Fatalf("read JSON: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(jsonData, &decoded); err != nil {
		t.Fatalf("decode JSON: %v", err)
	}
	if decoded["repository"] == nil {
		t.Error("JSON report has no repository")
	}

	outputs, err := os.ReadFile(githubOutput)
	if err != nil {
		t.Fatal(err)
	}
	outputsText := string(outputs)
	if !strings.HasPrefix(outputsText, "existing=1\n") {
		t.Error("GITHUB_OUTPUT was truncated instead of appended")
	}
	for _, want := range []string{
		"total-commits=2",
		"branch-count=2",
		"svg-path=" + outputPath,
		"json-path=" + jsonPath,
	} {
		if !strings.Contains(outputsText, want) {
			t.Errorf("GITHUB_OUTPUT is missing %q:\n%s", want, outputsText)
		}
	}

	summary, err := os.ReadFile(stepSummary)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"acme/demo", "2 commits", "| main |", outputPath, jsonPath} {
		if !strings.Contains(string(summary), want) {
			t.Errorf("step summary is missing %q:\n%s", want, summary)
		}
	}
	if !strings.Contains(stdout.String(), "Generated "+outputPath) {
		t.Errorf("stdout = %q", stdout.String())
	}
}

func TestRunFetcherError(t *testing.T) {
	t.Parallel()

	fetcher := &recordingFetcher{err: context.DeadlineExceeded}
	config := Config{Repo: "acme/demo", Output: filepath.Join(t.TempDir(), "out.svg")}
	_, err := Run(context.Background(), config, fetcher, mapGetter(nil), io.Discard)
	if err == nil {
		t.Fatal("expected an error")
	}
	if _, statErr := os.Stat(config.Output); !os.IsNotExist(statErr) {
		t.Error("SVG was written despite the fetch error")
	}
}

func actionTestReport() *activity.Report {
	return &activity.Report{
		Repository: activity.Repository{
			FullName:      "acme/demo",
			Description:   "Demo",
			URL:           "https://github.com/acme/demo",
			DefaultBranch: "main",
		},
		Range: activity.Range{Start: "2026-11-29", End: "2026-12-07", Weeks: 2, Days: 9},
		Summary: activity.Summary{
			TotalCommits:    2,
			BranchCount:     2,
			BranchCommitSum: 2,
			ActiveDays:      1,
			LongestStreak:   1,
		},
		Branches: []activity.Branch{
			{Name: "main", SHA: "one", Default: true, Commits: 2, LastCommitInWindow: "2026-12-07"},
			{Name: "feature", SHA: "two", Commits: 0},
		},
		Days: []activity.Day{
			{Date: "2026-12-06", Count: 0, Level: 0},
			{Date: "2026-12-07", Count: 2, Level: 4},
		},
		Warnings:    []string{"branch \"feature\": no commits in window"},
		GeneratedAt: time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC),
	}
}

func mapGetter(values map[string]string) func(string) string {
	return func(key string) string {
		return values[key]
	}
}

func mergeEnv(base, extra map[string]string) map[string]string {
	result := make(map[string]string, len(base)+len(extra))
	for key, value := range base {
		result[key] = value
	}
	for key, value := range extra {
		result[key] = value
	}
	return result
}
