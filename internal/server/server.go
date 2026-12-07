// Package server exposes activity reports over HTTP.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/m0nt1g3m/github-activity-repo/internal/activity"
	"github.com/m0nt1g3m/github-activity-repo/internal/github"
	"github.com/m0nt1g3m/github-activity-repo/internal/graph"
)

// Fetcher builds an activity report. It is implemented by *activity.Service.
type Fetcher interface {
	Build(ctx context.Context, opts activity.Options) (*activity.Report, error)
}

// Config controls the HTTP server.
type Config struct {
	Repo             string
	Weeks            int
	Branches         []string
	Concurrency      int
	Theme            string
	Lang             string
	CacheTTL         time.Duration
	CORS             bool
	MaxBranchesShown int
}

// Server serves HTML and JSON representations of a repository activity report.
type Server struct {
	config  Config
	fetcher Fetcher
	logger  *log.Logger
	now     func() time.Time

	cacheMu sync.Mutex
	cache   map[int]cacheEntry
	fetchMu sync.Mutex

	page *template.Template
}

type cacheEntry struct {
	report  *activity.Report
	expires time.Time
}

// New creates a server. It applies defaults for missing configuration values.
func New(config Config, fetcher Fetcher, logger *log.Logger) *Server {
	if config.Weeks <= 0 || config.Weeks > 53 {
		config.Weeks = 53
	}
	if !strings.EqualFold(config.Theme, "dark") {
		config.Theme = "light"
	} else {
		config.Theme = "dark"
	}
	if !strings.EqualFold(config.Lang, "ru") {
		config.Lang = "en"
	} else {
		config.Lang = "ru"
	}
	if config.CacheTTL <= 0 {
		config.CacheTTL = 5 * time.Minute
	}
	if config.MaxBranchesShown <= 0 {
		config.MaxBranchesShown = 10
	}
	if config.MaxBranchesShown > 50 {
		config.MaxBranchesShown = 50
	}
	if logger == nil {
		logger = log.New(discardWriter{}, "", 0)
	}

	return &Server{
		config:  config,
		fetcher: fetcher,
		logger:  logger,
		now:     time.Now,
		cache:   make(map[int]cacheEntry),
		page:    template.Must(template.New("index").Parse(indexTemplate)),
	}
}

// Handler returns the HTTP handler for the server.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/healthz", s.handleHealth)
	mux.HandleFunc("GET /api/report", s.handleReport)
	mux.HandleFunc("GET /api/branches", s.handleBranches)
	mux.HandleFunc("GET /api/activity", s.handleActivity)
	mux.HandleFunc("GET /api/graph.svg", s.handleGraph)
	mux.HandleFunc("GET /", s.handleIndex)

	var handler http.Handler = mux
	if s.config.CORS {
		handler = cors(handler)
	}
	return handler
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}

func (s *Server) handleReport(w http.ResponseWriter, r *http.Request) {
	report, weeks, err := s.reportFromRequest(w, r)
	if err != nil {
		return
	}
	s.writeJSON(w, report, weeks)
}

func (s *Server) handleBranches(w http.ResponseWriter, r *http.Request) {
	report, weeks, err := s.reportFromRequest(w, r)
	if err != nil {
		return
	}
	type response struct {
		Repository  activity.Repository `json:"repository"`
		Range       activity.Range      `json:"range"`
		Summary     activity.Summary    `json:"summary"`
		Branches    []activity.Branch   `json:"branches"`
		Warnings    []string            `json:"warnings,omitempty"`
		GeneratedAt time.Time           `json:"generatedAt"`
	}
	s.writeJSON(w, response{
		Repository:  report.Repository,
		Range:       report.Range,
		Summary:     report.Summary,
		Branches:    report.Branches,
		Warnings:    report.Warnings,
		GeneratedAt: report.GeneratedAt,
	}, weeks)
}

func (s *Server) handleActivity(w http.ResponseWriter, r *http.Request) {
	report, weeks, err := s.reportFromRequest(w, r)
	if err != nil {
		return
	}
	type response struct {
		Repository  activity.Repository `json:"repository"`
		Range       activity.Range      `json:"range"`
		Summary     activity.Summary    `json:"summary"`
		Days        []activity.Day      `json:"days"`
		Warnings    []string            `json:"warnings,omitempty"`
		GeneratedAt time.Time           `json:"generatedAt"`
	}
	s.writeJSON(w, response{
		Repository:  report.Repository,
		Range:       report.Range,
		Summary:     report.Summary,
		Days:        report.Days,
		Warnings:    report.Warnings,
		GeneratedAt: report.GeneratedAt,
	}, weeks)
}

func (s *Server) handleGraph(w http.ResponseWriter, r *http.Request) {
	theme, err := s.paramChoice(r, "theme", s.config.Theme, "light", "dark")
	if err != nil {
		s.writeError(w, r, http.StatusBadRequest, err)
		return
	}
	lang, err := s.paramChoice(r, "lang", s.config.Lang, "en", "ru")
	if err != nil {
		s.writeError(w, r, http.StatusBadRequest, err)
		return
	}
	report, weeks, err := s.reportFromRequest(w, r)
	if err != nil {
		return
	}

	hideBranches := false
	switch strings.ToLower(strings.TrimSpace(r.URL.Query().Get("branches"))) {
	case "0", "false", "no", "off":
		hideBranches = true
	}

	svg := graph.Render(report, graph.Options{
		Theme:        theme,
		Lang:         lang,
		HideBranches: hideBranches,
		MaxBranches:  s.config.MaxBranchesShown,
	})
	w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
	w.Header().Set("Cache-Control", fmt.Sprintf("public, max-age=%d", int(s.config.CacheTTL.Seconds())))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Report-Weeks", strconv.Itoa(weeks))
	_, _ = w.Write([]byte(svg))
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}

	theme, err := s.paramChoice(r, "theme", s.config.Theme, "light", "dark")
	if err != nil {
		s.writeError(w, r, http.StatusBadRequest, err)
		return
	}
	lang, err := s.paramChoice(r, "lang", s.config.Lang, "en", "ru")
	if err != nil {
		s.writeError(w, r, http.StatusBadRequest, err)
		return
	}

	report, err := s.getReport(r.Context(), s.config.Weeks, isTrue(r.URL.Query().Get("refresh")))
	if err != nil {
		s.handleFetchError(w, r, err)
		return
	}

	svg := graph.Render(report, graph.Options{
		Theme:       theme,
		Lang:        lang,
		MaxBranches: s.config.MaxBranchesShown,
	})

	labels := pageLabelsFor(lang)
	otherTheme := "dark"
	if theme == "dark" {
		otherTheme = "light"
	}

	description := report.Repository.Description
	data := pageData{
		Lang:         lang,
		Theme:        theme,
		OtherTheme:   otherTheme,
		ToggleLabel:  labels.toggle[otherTheme],
		Repository:   report.Repository,
		Summary:      report.Summary,
		Range:        report.Range,
		Description:  description,
		SVG:          template.HTML(svg), //nolint:gosec // SVG is generated locally and all user content is escaped.
		GeneratedAt:  report.GeneratedAt.UTC().Format(time.RFC3339),
		CacheTTL:     s.config.CacheTTL.String(),
		TotalCommits: formatInt(report.Summary.TotalCommits),
		CommitsNote:  labels.Unique,
		Warnings:     report.Warnings,
		Labels:       labels,
		ReportURL:    fmt.Sprintf("/api/report?weeks=%d", s.config.Weeks),
		BranchesURL:  fmt.Sprintf("/api/branches?weeks=%d", s.config.Weeks),
		ActivityURL:  fmt.Sprintf("/api/activity?weeks=%d", s.config.Weeks),
		GraphURL:     fmt.Sprintf("/api/graph.svg?theme=%s&lang=%s", theme, lang),
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", fmt.Sprintf("public, max-age=%d", int(s.config.CacheTTL.Seconds())))
	if err := s.page.Execute(w, data); err != nil {
		s.logger.Printf("render dashboard: %v", err)
	}
}

func (s *Server) reportFromRequest(w http.ResponseWriter, r *http.Request) (*activity.Report, int, error) {
	weeks, err := s.weeksFromRequest(r)
	if err != nil {
		s.writeError(w, r, http.StatusBadRequest, err)
		return nil, 0, err
	}
	report, err := s.getReport(r.Context(), weeks, isTrue(r.URL.Query().Get("refresh")))
	if err != nil {
		s.handleFetchError(w, r, err)
		return nil, 0, err
	}
	return report, weeks, nil
}

func (s *Server) getReport(ctx context.Context, weeks int, refresh bool) (*activity.Report, error) {
	now := s.now()

	if !refresh {
		s.cacheMu.Lock()
		entry, ok := s.cache[weeks]
		s.cacheMu.Unlock()
		if ok && now.Before(entry.expires) {
			return entry.report, nil
		}
	}

	// Serialize cache misses to avoid hammering the GitHub API when several
	// clients request the same report concurrently.
	s.fetchMu.Lock()
	defer s.fetchMu.Unlock()

	if !refresh {
		s.cacheMu.Lock()
		entry, ok := s.cache[weeks]
		s.cacheMu.Unlock()
		if ok && now.Before(entry.expires) {
			return entry.report, nil
		}
	}

	report, err := s.fetcher.Build(ctx, activity.Options{
		Repo:        s.config.Repo,
		Weeks:       weeks,
		Branches:    s.config.Branches,
		Concurrency: s.config.Concurrency,
	})
	if err != nil {
		return nil, err
	}

	expires := s.now().Add(s.config.CacheTTL)
	s.cacheMu.Lock()
	for key, entry := range s.cache {
		if s.now().After(entry.expires) {
			delete(s.cache, key)
		}
	}
	if len(s.cache) >= 20 {
		for key := range s.cache {
			delete(s.cache, key)
			break
		}
	}
	s.cache[weeks] = cacheEntry{report: report, expires: expires}
	s.cacheMu.Unlock()

	return report, nil
}

func (s *Server) weeksFromRequest(r *http.Request) (int, error) {
	raw := strings.TrimSpace(r.URL.Query().Get("weeks"))
	if raw == "" {
		return s.config.Weeks, nil
	}
	weeks, err := strconv.Atoi(raw)
	if err != nil || weeks < 1 || weeks > 53 {
		return 0, errors.New("weeks must be an integer between 1 and 53")
	}
	return weeks, nil
}

func (s *Server) paramChoice(r *http.Request, name, fallback string, allowed ...string) (string, error) {
	raw := strings.ToLower(strings.TrimSpace(r.URL.Query().Get(name)))
	if raw == "" {
		return fallback, nil
	}
	for _, candidate := range allowed {
		if raw == candidate {
			return raw, nil
		}
	}
	return "", fmt.Errorf("%s must be one of: %s", name, strings.Join(allowed, ", "))
}

func (s *Server) writeJSON(w http.ResponseWriter, value any, weeks int) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", fmt.Sprintf("public, max-age=%d", int(s.config.CacheTTL.Seconds())))
	w.Header().Set("X-Report-Weeks", strconv.Itoa(weeks))
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(value); err != nil {
		s.logger.Printf("encode JSON response: %v", err)
	}
}

func (s *Server) handleFetchError(w http.ResponseWriter, r *http.Request, err error) {
	s.logger.Printf("fetch activity report: %v", err)

	var apiErr *github.APIError
	if errors.As(err, &apiErr) && apiErr.RateLimited {
		if !apiErr.RateLimitReset.IsZero() {
			wait := apiErr.RateLimitReset.Sub(s.now())
			if wait > 0 {
				w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
			}
		}
		s.writeError(w, r, http.StatusServiceUnavailable, err)
		return
	}
	if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound {
		s.writeError(w, r, http.StatusNotFound, err)
		return
	}
	s.writeError(w, r, http.StatusBadGateway, err)
}

func (s *Server) writeError(w http.ResponseWriter, r *http.Request, status int, err error) {
	if r.Method == http.MethodHead {
		w.WriteHeader(status)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

func cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isTrue(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func formatInt(n int) string {
	value := strconv.Itoa(n)
	start := 0
	if strings.HasPrefix(value, "-") {
		start = 1
	}
	for i := len(value) - 3; i > start; i -= 3 {
		value = value[:i] + "," + value[i:]
	}
	return value
}

type discardWriter struct{}

func (discardWriter) Write(p []byte) (int, error) { return len(p), nil }
