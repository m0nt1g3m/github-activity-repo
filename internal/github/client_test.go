package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestBranchesPaginationAndHeaders(t *testing.T) {
	t.Parallel()

	pages := map[string]int{}
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/acme/demo/branches", func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer secret" {
			t.Errorf("Authorization = %q", got)
		}
		if got := r.Header.Get("X-GitHub-Api-Version"); got != apiVersion {
			t.Errorf("X-GitHub-Api-Version = %q", got)
		}
		page := r.URL.Query().Get("page")
		pages[page]++
		switch page {
		case "1":
			items := make([]map[string]any, perPage)
			for i := 0; i < perPage; i++ {
				items[i] = map[string]any{
					"name":      fmt.Sprintf("branch-%03d", i),
					"protected": i == 0,
					"commit":    map[string]string{"sha": fmt.Sprintf("sha-%03d", i)},
				}
			}
			writeTestJSON(t, w, items)
		case "2":
			writeTestJSON(t, w, []map[string]any{
				{"name": "last", "commit": map[string]string{"sha": "sha-last"}},
			})
		default:
			writeTestJSON(t, w, []any{})
		}
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	client := NewClient("secret", WithBaseURL(server.URL), WithHTTPClient(server.Client()))
	branches, err := client.Branches(context.Background(), "acme", "demo")
	if err != nil {
		t.Fatalf("Branches() error = %v", err)
	}
	if len(branches) != perPage+1 {
		t.Fatalf("branches = %d, want %d", len(branches), perPage+1)
	}
	if !branches[0].Protected || branches[0].SHA != "sha-000" {
		t.Errorf("first branch = %+v", branches[0])
	}
	if branches[len(branches)-1].Name != "last" {
		t.Errorf("last branch = %+v", branches[len(branches)-1])
	}
	if pages["1"] != 1 || pages["2"] != 1 || pages["3"] != 0 {
		t.Errorf("page calls = %v", pages)
	}
}

func TestEachCommitPage(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/repos/acme/demo/commits", func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("sha"); got != "feature/x" {
			t.Errorf("sha = %q", got)
		}
		if got := r.URL.Query().Get("since"); got != "2026-01-01T00:00:00Z" {
			t.Errorf("since = %q", got)
		}
		switch r.URL.Query().Get("page") {
		case "1":
			items := make([]map[string]any, perPage)
			for i := 0; i < perPage; i++ {
				items[i] = map[string]any{
					"sha": fmt.Sprintf("sha-%03d", i),
					"commit": map[string]any{
						"message": "subject\nbody",
						"author":  map[string]string{"date": "2026-02-01T10:00:00Z"},
						"committer": map[string]string{
							"date": "2026-02-02T10:00:00Z",
						},
					},
				}
			}
			writeTestJSON(t, w, items)
		case "2":
			items := []map[string]any{{
				"sha": "no-author-date",
				"commit": map[string]any{
					"message":   "only committer date",
					"author":    map[string]string{},
					"committer": map[string]string{"date": "2026-03-01T00:00:00Z"},
				},
			}}
			writeTestJSON(t, w, items)
		default:
			writeTestJSON(t, w, []any{})
		}
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	client := NewClient("", WithBaseURL(server.URL), WithHTTPClient(server.Client()))
	var total int
	var fallbackSeen bool
	err := client.EachCommitPage(context.Background(), "acme", "demo", "feature/x",
		time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Time{}, func(commits []Commit) error {
			total += len(commits)
			for _, commit := range commits {
				if commit.Message != "subject" && commit.Message != "only committer date" {
					t.Errorf("message was not reduced to one line: %q", commit.Message)
				}
				if commit.SHA == "no-author-date" {
					fallbackSeen = true
					if !commit.AuthorDate.IsZero() {
						t.Errorf("author date = %v, want zero", commit.AuthorDate)
					}
					if !commit.CommitterDate.Equal(time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)) {
						t.Errorf("committer date = %v", commit.CommitterDate)
					}
				}
			}
			return nil
		})
	if err != nil {
		t.Fatalf("EachCommitPage() error = %v", err)
	}
	if total != perPage+1 {
		t.Errorf("total commits = %d, want %d", total, perPage+1)
	}
	if !fallbackSeen {
		t.Error("commit without an author date was not parsed")
	}
}

func TestEachCommitPageEmptyRepository(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusConflict)
		writeTestJSON(t, w, map[string]string{"message": "Git Repository is empty."})
	}))
	t.Cleanup(server.Close)

	client := NewClient("", WithBaseURL(server.URL), WithHTTPClient(server.Client()))
	called := false
	err := client.EachCommitPage(context.Background(), "acme", "empty", "main", time.Time{}, time.Time{}, func(commits []Commit) error {
		called = true
		return nil
	})
	if err != nil {
		t.Fatalf("empty repository error = %v, want nil", err)
	}
	if called {
		t.Error("callback was called for an empty repository")
	}
}

func TestRateLimitError(t *testing.T) {
	t.Parallel()

	reset := time.Now().Add(30 * time.Minute).Unix()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", fmt.Sprintf("%d", reset))
		w.WriteHeader(http.StatusForbidden)
		writeTestJSON(t, w, map[string]string{"message": "API rate limit exceeded for 127.0.0.1"})
	}))
	t.Cleanup(server.Close)

	client := NewClient("", WithBaseURL(server.URL), WithHTTPClient(server.Client()))
	_, err := client.Repository(context.Background(), "acme", "demo")
	if err == nil {
		t.Fatal("expected an error")
	}
	if !IsRateLimit(err) {
		t.Errorf("IsRateLimit(%v) = false", err)
	}

	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("error type = %T, want *APIError", err)
	}
	if apiErr.StatusCode != http.StatusForbidden || !apiErr.RateLimited {
		t.Errorf("APIError = %+v", apiErr)
	}
	if apiErr.RateLimitReset.Unix() != reset {
		t.Errorf("RateLimitReset = %v, want %v", apiErr.RateLimitReset, time.Unix(reset, 0))
	}
}

func TestUnauthorizedError(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		writeTestJSON(t, w, map[string]string{"message": "Bad credentials"})
	}))
	t.Cleanup(server.Close)

	client := NewClient("bad", WithBaseURL(server.URL), WithHTTPClient(server.Client()))
	_, err := client.Repository(context.Background(), "acme", "demo")
	if !IsAuthError(err) {
		t.Errorf("IsAuthError(%v) = false", err)
	}
}

func writeTestJSON(t *testing.T, w http.ResponseWriter, value any) {
	t.Helper()
	if err := json.NewEncoder(w).Encode(value); err != nil {
		t.Fatalf("encode response: %v", err)
	}
}
