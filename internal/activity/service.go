package activity

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/m0nt1g3m/github-activity-repo/internal/github"
)

// Options controls report generation.
type Options struct {
	// Repo is "owner/name" or a GitHub repository URL.
	Repo string
	// Weeks is the number of heatmap columns, from 1 to 53.
	Weeks int
	// Branches optionally limits the report to these exact branch names.
	Branches []string
	// Concurrency is the number of branches fetched in parallel.
	Concurrency int
}

// Service builds activity reports from the GitHub API.
type Service struct {
	GitHub *github.Client
	// Now can be overridden in tests.
	Now func() time.Time
}

// NewService creates an activity service.
func NewService(client *github.Client) *Service {
	return &Service{GitHub: client}
}

// Build fetches branches and commits and returns an aggregated report.
func (s *Service) Build(ctx context.Context, opts Options) (*Report, error) {
	if s == nil || s.GitHub == nil {
		return nil, errors.New("GitHub client is not configured")
	}

	owner, repoName, err := splitRepo(opts.Repo)
	if err != nil {
		return nil, err
	}

	weeks := validateWeeks(opts.Weeks)
	concurrency := opts.Concurrency
	if concurrency <= 0 {
		concurrency = 4
	}
	if concurrency > 16 {
		concurrency = 16
	}

	now := time.Now().UTC()
	if s.Now != nil {
		now = s.Now().UTC()
	}
	today := ensureUTC(now)
	start := today.
		AddDate(0, 0, -int(today.Weekday())).
		AddDate(0, 0, -(weeks-1)*7)
	endOfToday := today.AddDate(0, 0, 1).Add(-time.Nanosecond)

	repo, err := s.GitHub.Repository(ctx, owner, repoName)
	if err != nil {
		return nil, err
	}

	repository := Repository{
		FullName:      owner + "/" + repoName,
		Description:   strings.TrimSpace(repo.Description),
		URL:           repo.HTMLURL,
		DefaultBranch: repo.DefaultBranch,
		Private:       repo.Private,
		Archived:      repo.Archived,
		Stars:         repo.StargazersCount,
		Forks:         repo.ForksCount,
	}
	if repo.FullName != "" {
		repository.FullName = repo.FullName
	}
	if repository.URL == "" {
		repository.URL = "https://github.com/" + repository.FullName
	}

	branchItems, err := s.GitHub.Branches(ctx, owner, repoName)
	if err != nil {
		return nil, err
	}

	selected, warnings := selectBranches(branchItems, opts.Branches)

	report := &Report{
		Repository: repository,
		Range: Range{
			Start: formatDay(start),
			End:   formatDay(today),
			Weeks: weeks,
			Days:  daysInclusive(start, today),
		},
		GeneratedAt: now,
	}

	if len(selected) == 0 {
		if len(branchItems) == 0 {
			warnings = append(warnings, "repository has no branches (empty repository?)")
		}
		report.Branches = []Branch{}
		report.Days = buildDays(start, today, nil)
		report.Summary = summarize(report.Days)
		report.Warnings = warnings
		return report, nil
	}

	branchStats := make([]Branch, len(selected))
	for i, branch := range selected {
		branchStats[i] = Branch{
			Name:      branch.Name,
			SHA:       branch.SHA,
			Default:   branch.Name == repo.DefaultBranch,
			Protected: branch.Protected,
		}
	}

	fetchCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	jobs := make(chan int, len(selected))
	for i := range selected {
		jobs <- i
	}
	close(jobs)

	results := make(chan branchOutcome, len(selected))
	var waitGroup sync.WaitGroup
	var fatalOnce sync.Once
	var fatalErr error

	workers := concurrency
	if workers > len(selected) {
		workers = len(selected)
	}

	for range workers {
		waitGroup.Add(1)
		go func() {
			defer waitGroup.Done()
			for index := range jobs {
				if fetchCtx.Err() != nil {
					return
				}

				branch := selected[index]
				result := fetchBranch(fetchCtx, s.GitHub, owner, repoName, branch, index, start, endOfToday)
				if result.err != nil {
					if branch.Name == repo.DefaultBranch || isFatalFetchError(result.err) {
						fatalOnce.Do(func() {
							fatalErr = result.err
							cancel()
						})
					}
				}
				results <- result
			}
		}()
	}

	waitGroup.Wait()
	close(results)

	seenCommits := make(map[string]struct{})
	dayCounts := make(map[string]int)
	branchCommitSum := 0

	for result := range results {
		stat := &branchStats[result.index]
		if result.err != nil {
			stat.Error = result.err.Error()
			continue
		}

		stat.Commits = len(result.commits)
		if !result.last.IsZero() {
			stat.LastCommitInWindow = formatDay(result.last)
		}
		branchCommitSum += len(result.commits)

		for sha, date := range result.commits {
			if _, exists := seenCommits[sha]; exists {
				continue
			}
			seenCommits[sha] = struct{}{}
			dayCounts[date]++
		}
	}

	if fatalErr != nil {
		return nil, fatalErr
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	for _, stat := range branchStats {
		if stat.Error != "" {
			warnings = append(warnings, fmt.Sprintf("branch %q: %s", stat.Name, stat.Error))
		}
	}

	days := buildDays(start, today, dayCounts)
	summary := summarize(days)
	summary.BranchCount = len(branchStats)
	summary.BranchCommitSum = branchCommitSum

	sortBranches(branchStats)

	report.Branches = branchStats
	report.Days = days
	report.Summary = summary
	report.Warnings = warnings
	return report, nil
}

type branchOutcome struct {
	index   int
	commits map[string]string
	last    time.Time
	err     error
}

func fetchBranch(ctx context.Context, client *github.Client, owner, repo string, branch github.Branch, index int, start, end time.Time) branchOutcome {
	result := branchOutcome{
		index:   index,
		commits: make(map[string]string),
	}

	err := client.EachCommitPage(ctx, owner, repo, branch.Name, start, end, func(page []github.Commit) error {
		for _, commit := range page {
			if commit.SHA == "" {
				continue
			}

			date := commit.AuthorDate
			if date.IsZero() {
				date = commit.CommitterDate
			}
			if date.IsZero() {
				continue
			}
			date = date.UTC()
			if date.Before(start) || date.After(end) {
				continue
			}
			if _, exists := result.commits[commit.SHA]; exists {
				continue
			}

			result.commits[commit.SHA] = formatDay(date)
			if date.After(result.last) {
				result.last = date
			}
		}
		return nil
	})

	result.err = err
	return result
}

func buildDays(start, end time.Time, counts map[string]int) []Day {
	days := make([]Day, 0, daysInclusive(start, end))
	for day := start; !day.After(end); day = day.AddDate(0, 0, 1) {
		date := formatDay(day)
		days = append(days, Day{
			Date:  date,
			Count: counts[date],
		})
	}
	AssignLevels(days)
	return days
}

func selectBranches(all []github.Branch, requested []string) ([]github.Branch, []string) {
	if len(requested) == 0 {
		return all, nil
	}

	wanted := make(map[string]struct{}, len(requested))
	order := make([]string, 0, len(requested))
	for _, name := range requested {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if _, exists := wanted[name]; exists {
			continue
		}
		wanted[name] = struct{}{}
		order = append(order, name)
	}
	if len(order) == 0 {
		return all, nil
	}

	available := make(map[string]struct{}, len(all))
	for _, branch := range all {
		available[branch.Name] = struct{}{}
	}

	var warnings []string
	for _, name := range order {
		if _, exists := available[name]; !exists {
			warnings = append(warnings, fmt.Sprintf("requested branch %q was not found", name))
		}
	}

	selected := make([]github.Branch, 0, len(wanted))
	for _, branch := range all {
		if _, exists := wanted[branch.Name]; exists {
			selected = append(selected, branch)
		}
	}
	return selected, warnings
}

func splitRepo(value string) (string, string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", "", errors.New("repository is required; use --repo owner/name or set GITHUB_REPOSITORY")
	}

	if parsed, err := url.Parse(value); err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") {
		value = strings.Trim(parsed.Path, "/")
	}
	value = strings.TrimSuffix(strings.TrimRight(value, "/"), ".git")

	parts := strings.Split(value, "/")
	if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
		return "", "", fmt.Errorf("invalid repository %q: expected owner/name", value)
	}
	return strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]), nil
}

func isFatalFetchError(err error) bool {
	if github.IsRateLimit(err) || github.IsAuthError(err) {
		return true
	}

	var apiErr *github.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests:
			return true
		}
	}
	return false
}
