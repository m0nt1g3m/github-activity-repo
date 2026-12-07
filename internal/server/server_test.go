package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/m0nt1g3m/github-activity-repo/internal/activity"
	"github.com/m0nt1g3m/github-activity-repo/internal/github"
)

type fakeFetcher struct {
	mu     sync.Mutex
	calls  int
	last   activity.Options
	report *activity.Report
	err    error
}

func (f *fakeFetcher) Build(_ context.Context, opts activity.Options) (*activity.Report, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.last = opts
	if f.err != nil {
		return nil, f.err
	}
	return f.report, nil
}

func (f *fakeFetcher) stats() (int, activity.Options) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls, f.last
}

func testReport() *activity.Report {
	days := []activity.Day{
		{Date: "2026-12-06", Count: 0, Level: 0},
		{Date: "2026-12-07", Count: 2, Level: 4},
	}
	return &activity.Report{
		Repository: activity.Repository{
			FullName:      "acme/demo",
			Description:   "Demo repository",
			URL:           "https://github.com/acme/demo",
			DefaultBranch: "main",
		},
		Range: activity.Range{Start: "2026-11-29", End: "2026-12-07", Weeks: 2, Days: 9},
		Summary: activity.Summary{
			TotalCommits:    2,
			BranchCount:     2,
			BranchCommitSum: 3,
			ActiveDays:      1,
			LongestStreak:   1,
			CurrentStreak:   1,
		},
		Branches: []activity.Branch{
			{Name: "main", SHA: "one", Default: true, Commits: 2, LastCommitInWindow: "2026-12-07"},
			{Name: "feature", SHA: "two", Commits: 1, LastCommitInWindow: "2026-12-06"},
		},
		Days:        days,
		GeneratedAt: time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC),
	}
}

func newTestServer(t *testing.T, config Config, fetcher Fetcher) *Server {
	t.Helper()
	s := New(config, fetcher, log.New(io.Discard, "", 0))
	s.now = func() time.Time { return time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC) }
	return s
}

func performRequest(handler http.Handler, method, target string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, target, nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func TestAPIEndpoints(t *testing.T) {
	t.Parallel()

	fetcher := &fakeFetcher{report: testReport()}
	s := newTestServer(t, Config{Repo: "acme/demo", Weeks: 53}, fetcher)
	handler := s.Handler()

	recorder := performRequest(handler, http.MethodGet, "/api/report?weeks=2")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if contentType := recorder.Header().Get("Content-Type"); !strings.HasPrefix(contentType, "application/json") {
		t.Errorf("Content-Type = %q", contentType)
	}
	var report map[string]json.RawMessage
	if err := json.Unmarshal(recorder.Body.Bytes(), &report); err != nil {
		t.Fatalf("decode report: %v", err)
	}
	for _, key := range []string{"repository", "range", "summary", "branches", "days"} {
		if _, ok := report[key]; !ok {
			t.Errorf("report is missing %q", key)
		}
	}
	if _, options := fetcher.stats(); options.Weeks != 2 || options.Repo != "acme/demo" {
		t.Errorf("fetch options = %+v", options)
	}

	recorder = performRequest(handler, http.MethodGet, "/api/branches?weeks=2")
	assertKeys(t, recorder.Body.Bytes(), "repository", "summary", "branches")
	assertMissingKey(t, recorder.Body.Bytes(), "days")

	recorder = performRequest(handler, http.MethodGet, "/api/activity?weeks=2")
	assertKeys(t, recorder.Body.Bytes(), "repository", "summary", "days")
	assertMissingKey(t, recorder.Body.Bytes(), "branches")

	recorder = performRequest(handler, http.MethodGet, "/api/graph.svg?weeks=2")
	if recorder.Code != http.StatusOK {
		t.Fatalf("SVG status = %d", recorder.Code)
	}
	if contentType := recorder.Header().Get("Content-Type"); !strings.HasPrefix(contentType, "image/svg+xml") {
		t.Errorf("SVG Content-Type = %q", contentType)
	}
	svg := recorder.Body.String()
	if !strings.Contains(svg, "<svg ") || !strings.Contains(svg, "acme/demo") || !strings.Contains(svg, "feature") {
		t.Error("SVG body is missing expected content")
	}

	recorder = performRequest(handler, http.MethodGet, "/api/graph.svg?weeks=2&branches=false")
	if strings.Contains(recorder.Body.String(), "feature") {
		t.Error("branches=false did not hide the branch section")
	}

	recorder = performRequest(handler, http.MethodGet, "/api/healthz")
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"ok"`) {
		t.Errorf("health response = %d %s", recorder.Code, recorder.Body.String())
	}
}

func TestCacheAndRefresh(t *testing.T) {
	t.Parallel()

	fetcher := &fakeFetcher{report: testReport()}
	s := newTestServer(t, Config{Repo: "acme/demo", Weeks: 53, CacheTTL: time.Minute}, fetcher)
	handler := s.Handler()

	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }

	performRequest(handler, http.MethodGet, "/api/report")
	performRequest(handler, http.MethodGet, "/api/report")
	if calls, _ := fetcher.stats(); calls != 1 {
		t.Errorf("calls after cache hits = %d, want 1", calls)
	}

	performRequest(handler, http.MethodGet, "/api/report?refresh=1")
	if calls, _ := fetcher.stats(); calls != 2 {
		t.Errorf("calls after refresh = %d, want 2", calls)
	}

	now = now.Add(2 * time.Minute)
	performRequest(handler, http.MethodGet, "/api/report")
	if calls, _ := fetcher.stats(); calls != 3 {
		t.Errorf("calls after expiry = %d, want 3", calls)
	}

	performRequest(handler, http.MethodGet, "/api/report?weeks=2")
	if calls, _ := fetcher.stats(); calls != 4 {
		t.Errorf("calls after a different window = %d, want 4", calls)
	}
}

func TestDashboardPage(t *testing.T) {
	t.Parallel()

	fetcher := &fakeFetcher{report: testReport()}
	s := newTestServer(t, Config{Repo: "acme/demo", Theme: "light", Lang: "en"}, fetcher)
	handler := s.Handler()

	recorder := performRequest(handler, http.MethodGet, "/?theme=dark")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	body := recorder.Body.String()
	for _, want := range []string{"acme/demo", `body class="dark"`, "<svg ", "/api/report", "/api/graph.svg", "HTTP API"} {
		if !strings.Contains(body, want) {
			t.Errorf("dashboard does not contain %q", want)
		}
	}
}

func TestBadParameters(t *testing.T) {
	t.Parallel()

	fetcher := &fakeFetcher{report: testReport()}
	s := newTestServer(t, Config{Repo: "acme/demo"}, fetcher)
	handler := s.Handler()

	for _, target := range []string{
		"/api/report?weeks=0",
		"/api/report?weeks=54",
		"/api/report?weeks=nope",
		"/api/graph.svg?theme=blue",
		"/api/graph.svg?lang=de",
		"/?theme=blue",
	} {
		recorder := performRequest(handler, http.MethodGet, target)
		if recorder.Code != http.StatusBadRequest {
			t.Errorf("%s status = %d, want 400", target, recorder.Code)
		}
	}
	if calls, _ := fetcher.stats(); calls != 0 {
		t.Errorf("fetcher was called %d times for invalid parameters", calls)
	}
}

func TestFetchErrors(t *testing.T) {
	t.Parallel()

	t.Run("generic", func(t *testing.T) {
		fetcher := &fakeFetcher{err: errors.New("upstream exploded")}
		handler := newTestServer(t, Config{Repo: "acme/demo"}, fetcher).Handler()
		recorder := performRequest(handler, http.MethodGet, "/api/report")
		if recorder.Code != http.StatusBadGateway {
			t.Errorf("status = %d, want 502", recorder.Code)
		}
		if !strings.Contains(recorder.Body.String(), "upstream exploded") {
			t.Errorf("error body = %s", recorder.Body.String())
		}
	})

	t.Run("rate limit", func(t *testing.T) {
		fetcher := &fakeFetcher{err: &github.APIError{
			StatusCode:     http.StatusForbidden,
			Message:        "API rate limit exceeded",
			RateLimited:    true,
			RateLimitReset: time.Date(2026, 12, 7, 12, 30, 0, 0, time.UTC),
		}}
		handler := newTestServer(t, Config{Repo: "acme/demo"}, fetcher).Handler()
		recorder := performRequest(handler, http.MethodGet, "/api/report")
		if recorder.Code != http.StatusServiceUnavailable {
			t.Errorf("status = %d, want 503", recorder.Code)
		}
		if recorder.Header().Get("Retry-After") == "" {
			t.Error("Retry-After header is missing")
		}
	})

	t.Run("not found", func(t *testing.T) {
		fetcher := &fakeFetcher{err: &github.APIError{StatusCode: http.StatusNotFound, Message: "Not Found"}}
		handler := newTestServer(t, Config{Repo: "acme/demo"}, fetcher).Handler()
		recorder := performRequest(handler, http.MethodGet, "/api/report")
		if recorder.Code != http.StatusNotFound {
			t.Errorf("status = %d, want 404", recorder.Code)
		}
	})
}

func TestCORS(t *testing.T) {
	t.Parallel()

	fetcher := &fakeFetcher{report: testReport()}
	handler := newTestServer(t, Config{Repo: "acme/demo", CORS: true}, fetcher).Handler()

	recorder := performRequest(handler, http.MethodOptions, "/api/report")
	if recorder.Code != http.StatusNoContent {
		t.Errorf("preflight status = %d", recorder.Code)
	}
	if got := recorder.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("Access-Control-Allow-Origin = %q", got)
	}

	recorder = performRequest(handler, http.MethodGet, "/api/healthz")
	if got := recorder.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("GET Access-Control-Allow-Origin = %q", got)
	}
}

func assertKeys(t *testing.T, body []byte, keys ...string) {
	t.Helper()
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("decode JSON: %v", err)
	}
	for _, key := range keys {
		if _, ok := payload[key]; !ok {
			t.Errorf("response is missing %q", key)
		}
	}
}

func assertMissingKey(t *testing.T, body []byte, key string) {
	t.Helper()
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("decode JSON: %v", err)
	}
	if _, ok := payload[key]; ok {
		t.Errorf("response unexpectedly contains %q", key)
	}
}
