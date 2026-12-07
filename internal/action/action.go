// Package action implements the GitHub Action entrypoint.
package action

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/m0nt1g3m/github-activity-repo/internal/activity"
	"github.com/m0nt1g3m/github-activity-repo/internal/graph"
	reportrender "github.com/m0nt1g3m/github-activity-repo/internal/report"
)

const (
	defaultOutput      = "github-activity.svg"
	defaultAPIURL      = "https://api.github.com"
	defaultWeeks       = 53
	defaultMaxBranches = 10
	defaultConcurrency = 4
)

// Config is the action configuration read from GitHub Actions inputs.
type Config struct {
	Repo             string
	Token            string
	APIURL           string
	Output           string
	JSONOutput       string
	Theme            string
	Lang             string
	Weeks            int
	Branches         []string
	ShowBranches     bool
	MaxBranchesShown int
	Concurrency      int
}

// Fetcher builds an activity report.
type Fetcher interface {
	Build(ctx context.Context, opts activity.Options) (*activity.Report, error)
}

// Result contains values exposed as action outputs.
type Result struct {
	TotalCommits int
	BranchCount  int
	SVGPath      string
	JSONPath     string
}

// ConfigFromEnv reads action inputs from the environment.
func ConfigFromEnv(getenv func(string) string) (Config, error) {
	if getenv == nil {
		getenv = os.Getenv
	}

	repo := firstNonEmpty(inputValue(getenv, "repository"), getenv("GITHUB_REPOSITORY"))
	if strings.TrimSpace(repo) == "" {
		return Config{}, errors.New("input repository is required (expected owner/name)")
	}

	token := firstNonEmpty(inputValue(getenv, "token"), getenv("GITHUB_TOKEN"), getenv("GH_TOKEN"))
	apiURL := firstNonEmpty(inputValue(getenv, "api-url"), getenv("GITHUB_API_URL"), defaultAPIURL)
	output := firstNonEmpty(inputValue(getenv, "output"), defaultOutput)
	jsonOutput := inputValue(getenv, "json-output")

	theme := strings.ToLower(firstNonEmpty(inputValue(getenv, "theme"), "light"))
	if theme != "light" && theme != "dark" {
		return Config{}, errors.New("input theme must be light or dark")
	}
	lang := strings.ToLower(firstNonEmpty(inputValue(getenv, "lang"), "en"))
	if lang != "en" && lang != "ru" {
		return Config{}, errors.New("input lang must be en or ru")
	}

	weeks, err := intInput(getenv, "weeks", defaultWeeks, 1, 53)
	if err != nil {
		return Config{}, err
	}
	maxBranches, err := intInput(getenv, "max-branches-shown", defaultMaxBranches, 1, 50)
	if err != nil {
		return Config{}, err
	}
	concurrency, err := intInput(getenv, "concurrency", defaultConcurrency, 1, 16)
	if err != nil {
		return Config{}, err
	}

	showBranches, err := boolInput(getenv, "show-branches", true)
	if err != nil {
		return Config{}, err
	}

	for _, path := range []string{output, jsonOutput} {
		if strings.ContainsAny(path, "\r\n") {
			return Config{}, errors.New("output paths must not contain newlines")
		}
	}
	if jsonOutput != "" && filepath.Clean(jsonOutput) == filepath.Clean(output) {
		return Config{}, errors.New("input output and json-output must point to different files")
	}

	return Config{
		Repo:             strings.TrimSpace(repo),
		Token:            strings.TrimSpace(token),
		APIURL:           strings.TrimSpace(apiURL),
		Output:           output,
		JSONOutput:       jsonOutput,
		Theme:            theme,
		Lang:             lang,
		Weeks:            weeks,
		Branches:         splitList(inputValue(getenv, "branches")),
		ShowBranches:     showBranches,
		MaxBranchesShown: maxBranches,
		Concurrency:      concurrency,
	}, nil
}

// Run generates the SVG and optional JSON report, writes action outputs and a
// job summary, and returns the result.
func Run(ctx context.Context, cfg Config, fetcher Fetcher, getenv func(string) string, stdout io.Writer) (Result, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	if stdout == nil {
		stdout = io.Discard
	}

	report, err := fetcher.Build(ctx, activity.Options{
		Repo:        cfg.Repo,
		Weeks:       cfg.Weeks,
		Branches:    cfg.Branches,
		Concurrency: cfg.Concurrency,
	})
	if err != nil {
		return Result{}, err
	}

	svg := graph.Render(report, graph.Options{
		Theme:        cfg.Theme,
		Lang:         cfg.Lang,
		HideBranches: !cfg.ShowBranches,
		MaxBranches:  cfg.MaxBranchesShown,
	})
	if err := writeFile(cfg.Output, []byte(svg)); err != nil {
		return Result{}, fmt.Errorf("write SVG report: %w", err)
	}

	result := Result{
		TotalCommits: report.Summary.TotalCommits,
		BranchCount:  report.Summary.BranchCount,
		SVGPath:      cfg.Output,
	}

	if cfg.JSONOutput != "" {
		data, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			return Result{}, fmt.Errorf("encode JSON report: %w", err)
		}
		data = append(data, '\n')
		if err := writeFile(cfg.JSONOutput, data); err != nil {
			return Result{}, fmt.Errorf("write JSON report: %w", err)
		}
		result.JSONPath = cfg.JSONOutput
	}

	outputs := map[string]string{
		"total-commits": strconv.Itoa(result.TotalCommits),
		"branch-count":  strconv.Itoa(result.BranchCount),
		"svg-path":      result.SVGPath,
	}
	if result.JSONPath != "" {
		outputs["json-path"] = result.JSONPath
	}
	if path := strings.TrimSpace(getenv("GITHUB_OUTPUT")); path != "" {
		if err := appendLines(path, outputs); err != nil {
			return Result{}, fmt.Errorf("write GITHUB_OUTPUT: %w", err)
		}
	}

	summary := reportrender.Markdown(report)
	summary += fmt.Sprintf("\nFiles: `%s`", cfg.Output)
	if cfg.JSONOutput != "" {
		summary += fmt.Sprintf(", `%s`", cfg.JSONOutput)
	}
	summary += "\n"
	if path := strings.TrimSpace(getenv("GITHUB_STEP_SUMMARY")); path != "" {
		if err := appendFile(path, []byte(summary)); err != nil {
			return Result{}, fmt.Errorf("write GITHUB_STEP_SUMMARY: %w", err)
		}
	}

	fmt.Fprintf(stdout, "Generated %s for %s: %d commits across %d branches\n",
		cfg.Output, report.Repository.FullName, result.TotalCommits, result.BranchCount)
	if result.JSONPath != "" {
		fmt.Fprintf(stdout, "Generated %s\n", result.JSONPath)
	}
	for _, warning := range report.Warnings {
		fmt.Fprintf(stdout, "warning: %s\n", warning)
	}

	return result, nil
}

func inputValue(getenv func(string) string, name string) string {
	upper := strings.ToUpper(name)
	candidates := []string{
		"INPUT_" + strings.ReplaceAll(upper, "-", "_"),
		"INPUT_" + upper,
	}
	for _, key := range candidates {
		if value := strings.TrimSpace(getenv(key)); value != "" {
			return value
		}
	}
	return ""
}

func intInput(getenv func(string) string, name string, fallback, minimum, maximum int) (int, error) {
	raw := inputValue(getenv, name)
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < minimum || value > maximum {
		return 0, fmt.Errorf("input %s must be an integer between %d and %d", name, minimum, maximum)
	}
	return value, nil
}

func boolInput(getenv func(string) string, name string, fallback bool) (bool, error) {
	raw := strings.ToLower(strings.TrimSpace(inputValue(getenv, name)))
	if raw == "" {
		return fallback, nil
	}
	switch raw {
	case "1", "true", "yes", "on":
		return true, nil
	case "0", "false", "no", "off":
		return false, nil
	default:
		return false, fmt.Errorf("input %s must be true or false", name)
	}
}

func splitList(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	result := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if _, exists := seen[part]; exists {
			continue
		}
		seen[part] = struct{}{}
		result = append(result, part)
	}
	return result
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}

func writeFile(path string, data []byte) error {
	if path == "-" {
		return errors.New("writing to stdout is not supported in action mode")
	}
	if directory := filepath.Dir(path); directory != "." && directory != "" {
		if err := os.MkdirAll(directory, 0o755); err != nil {
			return err
		}
	}
	return os.WriteFile(path, data, 0o644)
}

func appendFile(path string, data []byte) error {
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer file.Close()
	_, err = file.Write(data)
	return err
}

func appendLines(path string, values map[string]string) error {
	var builder strings.Builder
	for _, key := range []string{"total-commits", "branch-count", "svg-path", "json-path"} {
		value, exists := values[key]
		if !exists {
			continue
		}
		if strings.ContainsAny(value, "\r\n") {
			return fmt.Errorf("output %s contains a newline", key)
		}
		fmt.Fprintf(&builder, "%s=%s\n", key, value)
	}
	return appendFile(path, []byte(builder.String()))
}
