// Package github implements the small subset of the GitHub REST API needed to
// count commits per branch and build a daily commit activity report.
package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultBaseURL is the public GitHub REST API endpoint.
	DefaultBaseURL = "https://api.github.com"

	apiVersion       = "2022-11-28"
	defaultUserAgent = "github-activity"
	perPage          = 100
	maxPages         = 1000
	maxResponseBytes = 32 << 20
)

// Client is a minimal GitHub REST API client.
type Client struct {
	baseURL   string
	token     string
	userAgent string
	http      *http.Client
}

// Option configures a Client.
type Option func(*Client)

// WithBaseURL overrides the GitHub API endpoint (for example for GitHub Enterprise).
func WithBaseURL(baseURL string) Option {
	return func(c *Client) {
		if baseURL = strings.TrimSpace(baseURL); baseURL != "" {
			c.baseURL = strings.TrimRight(baseURL, "/")
		}
	}
}

// WithHTTPClient overrides the HTTP client used for requests.
func WithHTTPClient(client *http.Client) Option {
	return func(c *Client) {
		if client != nil {
			c.http = client
		}
	}
}

// WithUserAgent overrides the User-Agent header.
func WithUserAgent(userAgent string) Option {
	return func(c *Client) {
		if userAgent = strings.TrimSpace(userAgent); userAgent != "" {
			c.userAgent = userAgent
		}
	}
}

// NewClient creates a GitHub API client. An empty token is allowed for public
// repositories, but the unauthenticated rate limit is very low.
func NewClient(token string, opts ...Option) *Client {
	c := &Client{
		baseURL:   DefaultBaseURL,
		token:     strings.TrimSpace(token),
		userAgent: defaultUserAgent,
		http: &http.Client{
			Timeout: 45 * time.Second,
		},
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// APIError describes a non-successful response from the GitHub API.
type APIError struct {
	StatusCode         int
	Message            string
	DocumentationURL   string
	RateLimited        bool
	RateLimitRemaining int
	RateLimitReset     time.Time
	RetryAfter         time.Duration
}

func (e *APIError) Error() string {
	message := strings.TrimSpace(e.Message)
	if message == "" {
		message = http.StatusText(e.StatusCode)
	}

	if e.RateLimited {
		msg := "GitHub API rate limit exceeded"
		if !e.RateLimitReset.IsZero() {
			msg += fmt.Sprintf(" (resets at %s)", e.RateLimitReset.UTC().Format(time.RFC3339))
		}
		return msg + "; set GITHUB_TOKEN or --token for a higher limit"
	}

	switch e.StatusCode {
	case http.StatusUnauthorized:
		return fmt.Sprintf("GitHub API authentication failed (401): %s", message)
	case http.StatusForbidden:
		return fmt.Sprintf("GitHub API access forbidden (403): %s", message)
	case http.StatusNotFound:
		return fmt.Sprintf("GitHub API resource not found (404): %s; check the repository name and token permissions", message)
	default:
		return fmt.Sprintf("GitHub API returned %d: %s", e.StatusCode, message)
	}
}

// IsRateLimit reports whether err is a GitHub rate-limit error.
func IsRateLimit(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.RateLimited
}

// IsAuthError reports whether err is an authentication or authorization error.
func IsAuthError(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && (apiErr.StatusCode == http.StatusUnauthorized || apiErr.StatusCode == http.StatusForbidden)
}

// Repository contains repository metadata used in reports.
type Repository struct {
	FullName string `json:"full_name"`
	Name     string `json:"name"`
	Owner    struct {
		Login string `json:"login"`
	} `json:"owner"`
	Description     string `json:"description"`
	HTMLURL         string `json:"html_url"`
	DefaultBranch   string `json:"default_branch"`
	Private         bool   `json:"private"`
	Archived        bool   `json:"archived"`
	StargazersCount int    `json:"stargazers_count"`
	ForksCount      int    `json:"forks_count"`
}

// Branch is a branch reference returned by the branches endpoint.
type Branch struct {
	Name      string
	SHA       string
	Protected bool
}

// Commit is a single commit returned by the commits endpoint.
type Commit struct {
	SHA           string
	AuthorDate    time.Time
	CommitterDate time.Time
	Message       string
}

// Repository fetches repository metadata.
func (c *Client) Repository(ctx context.Context, owner, repo string) (*Repository, error) {
	var result Repository
	if _, err := c.getJSON(ctx, repositoryPath(owner, repo), nil, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// Branches returns all branches of a repository.
func (c *Client) Branches(ctx context.Context, owner, repo string) ([]Branch, error) {
	var result []Branch

	for page := 1; page <= maxPages; page++ {
		query := url.Values{}
		query.Set("per_page", strconv.Itoa(perPage))
		query.Set("page", strconv.Itoa(page))

		var raw []struct {
			Name      string `json:"name"`
			Protected bool   `json:"protected"`
			Commit    struct {
				SHA string `json:"sha"`
			} `json:"commit"`
		}
		if _, err := c.getJSON(ctx, repositoryPath(owner, repo)+"/branches", query, &raw); err != nil {
			return nil, err
		}

		for _, item := range raw {
			result = append(result, Branch{
				Name:      item.Name,
				SHA:       item.Commit.SHA,
				Protected: item.Protected,
			})
		}

		if len(raw) < perPage {
			return result, nil
		}
	}

	return nil, fmt.Errorf("GitHub returned more than %d pages of branches", maxPages)
}

// EachCommitPage fetches commits reachable from ref within [since, until],
// newest first, and calls fn once per API page. Processing page by page keeps
// memory usage low for large repositories.
func (c *Client) EachCommitPage(ctx context.Context, owner, repo, ref string, since, until time.Time, fn func([]Commit) error) error {
	for page := 1; page <= maxPages; page++ {
		query := url.Values{}
		query.Set("sha", ref)
		query.Set("per_page", strconv.Itoa(perPage))
		query.Set("page", strconv.Itoa(page))
		if !since.IsZero() {
			query.Set("since", since.UTC().Format(time.RFC3339))
		}
		if !until.IsZero() {
			query.Set("until", until.UTC().Format(time.RFC3339))
		}

		var raw []struct {
			SHA    string `json:"sha"`
			Commit struct {
				Message string `json:"message"`
				Author  struct {
					Date string `json:"date"`
				} `json:"author"`
				Committer struct {
					Date string `json:"date"`
				} `json:"committer"`
			} `json:"commit"`
		}

		if _, err := c.getJSON(ctx, repositoryPath(owner, repo)+"/commits", query, &raw); err != nil {
			if isEmptyRepositoryError(err) {
				return nil
			}
			return err
		}
		if len(raw) == 0 {
			return nil
		}

		commits := make([]Commit, 0, len(raw))
		for _, item := range raw {
			commits = append(commits, Commit{
				SHA:           item.SHA,
				AuthorDate:    parseTime(item.Commit.Author.Date),
				CommitterDate: parseTime(item.Commit.Committer.Date),
				Message:       firstLine(item.Commit.Message),
			})
		}

		if err := fn(commits); err != nil {
			return err
		}
		if len(raw) < perPage {
			return nil
		}
	}

	return fmt.Errorf("commit pagination exceeded %d pages; narrow the time window", maxPages)
}

func repositoryPath(owner, repo string) string {
	return "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(repo)
}

func (c *Client) getJSON(ctx context.Context, path string, query url.Values, out any) (*http.Response, error) {
	endpoint := c.baseURL + path
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}

	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		resp, body, err := c.do(ctx, endpoint)
		if err != nil {
			return nil, err
		}

		if resp.StatusCode >= 200 && resp.StatusCode <= 299 {
			if out != nil && len(body) > 0 {
				if err := json.Unmarshal(body, out); err != nil {
					return resp, fmt.Errorf("decode GitHub response for %s: %w", path, err)
				}
			}
			return resp, nil
		}

		apiErr := newAPIError(resp, body)
		lastErr = apiErr

		if !isRetryable(resp.StatusCode) {
			return resp, apiErr
		}

		wait := time.Duration(attempt+1) * 500 * time.Millisecond
		if resp.StatusCode == http.StatusTooManyRequests {
			if apiErr.RetryAfter <= 0 || apiErr.RetryAfter > 10*time.Second {
				return resp, apiErr
			}
			wait = apiErr.RetryAfter
		}

		select {
		case <-ctx.Done():
			return resp, ctx.Err()
		case <-time.After(wait):
		}
	}

	return nil, lastErr
}

func (c *Client) do(ctx context.Context, endpoint string) (*http.Response, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("create GitHub request: %w", err)
	}

	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", apiVersion)
	req.Header.Set("User-Agent", c.userAgent)
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("request GitHub API: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return resp, nil, fmt.Errorf("read GitHub response: %w", err)
	}

	return resp, body, nil
}

func newAPIError(resp *http.Response, body []byte) *APIError {
	apiErr := &APIError{
		StatusCode: resp.StatusCode,
		Message:    http.StatusText(resp.StatusCode),
	}

	var payload struct {
		Message          string `json:"message"`
		DocumentationURL string `json:"documentation_url"`
	}
	if err := json.Unmarshal(body, &payload); err == nil {
		if strings.TrimSpace(payload.Message) != "" {
			apiErr.Message = truncate(payload.Message, 500)
		}
		apiErr.DocumentationURL = payload.DocumentationURL
	}

	if value := resp.Header.Get("X-RateLimit-Remaining"); value != "" {
		if remaining, err := strconv.Atoi(value); err == nil {
			apiErr.RateLimitRemaining = remaining
			if remaining == 0 {
				apiErr.RateLimited = true
			}
		}
	}
	if value := resp.Header.Get("X-RateLimit-Reset"); value != "" {
		if seconds, err := strconv.ParseInt(value, 10, 64); err == nil {
			apiErr.RateLimitReset = time.Unix(seconds, 0).UTC()
		}
	}
	if value := resp.Header.Get("Retry-After"); value != "" {
		if seconds, err := strconv.Atoi(value); err == nil {
			apiErr.RetryAfter = time.Duration(seconds) * time.Second
		}
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		apiErr.RateLimited = true
	}
	if resp.StatusCode == http.StatusForbidden && strings.Contains(strings.ToLower(apiErr.Message), "rate limit") {
		apiErr.RateLimited = true
	}

	return apiErr
}

func isRetryable(statusCode int) bool {
	switch statusCode {
	case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

func isEmptyRepositoryError(err error) bool {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	if apiErr.StatusCode != http.StatusConflict && apiErr.StatusCode != http.StatusNotFound {
		return false
	}
	return strings.Contains(strings.ToLower(apiErr.Message), "empty")
}

func parseTime(value string) time.Time {
	if value == "" {
		return time.Time{}
	}
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}
	}
	return parsed
}

func firstLine(value string) string {
	if index := strings.IndexByte(value, '\n'); index >= 0 {
		value = value[:index]
	}
	return strings.TrimSpace(value)
}

func truncate(value string, maxLen int) string {
	runes := []rune(value)
	if len(runes) <= maxLen {
		return value
	}
	return string(runes[:maxLen]) + "…"
}
