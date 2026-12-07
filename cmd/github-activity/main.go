// Command github-activity generates per-branch commit statistics and a
// GitHub-style activity heatmap for a single repository.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/m0nt1g3m/github-activity-repo/internal/action"
	"github.com/m0nt1g3m/github-activity-repo/internal/activity"
	"github.com/m0nt1g3m/github-activity-repo/internal/github"
	"github.com/m0nt1g3m/github-activity-repo/internal/graph"
	reportrender "github.com/m0nt1g3m/github-activity-repo/internal/report"
	"github.com/m0nt1g3m/github-activity-repo/internal/server"
)

var version = "dev"

func main() {
	if err := run(os.Args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		printUsage(os.Stdout)
		return nil
	}

	switch args[0] {
	case "help", "-h", "--help":
		printUsage(os.Stdout)
		return nil
	case "version", "--version":
		fmt.Printf("github-activity %s\n", version)
		return nil
	case "report":
		return runReport(args[1:])
	case "graph":
		return runGraph(args[1:])
	case "serve":
		return runServe(args[1:])
	case "action":
		return runAction(args[1:])
	default:
		printUsage(os.Stderr)
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func printUsage(out *os.File) {
	fmt.Fprint(out, `github-activity — commit activity and per-branch stats for one repository

Usage:
  github-activity report [flags]   Print per-branch commit counts and activity stats
  github-activity graph [flags]    Write a GitHub-style SVG heatmap
  github-activity serve [flags]    Start the HTTP API server
  github-activity action           Run as a GitHub Action (reads INPUT_* variables)
  github-activity version

Run "github-activity <command> -h" for command flags.

Environment:
  GITHUB_TOKEN / GH_TOKEN   GitHub token (recommended; raises the API rate limit)
  GITHUB_REPOSITORY          owner/name fallback for --repo
  GITHUB_API_URL             API endpoint fallback for --api-url
`)
}

type commonFlags struct {
	repo        string
	token       string
	apiURL      string
	branches    branchList
	concurrency int
}

func (c *commonFlags) register(fs *flag.FlagSet) {
	fs.StringVar(&c.repo, "repo", os.Getenv("GITHUB_REPOSITORY"), "repository in owner/name form")
	fs.StringVar(&c.token, "token", firstNonEmpty(os.Getenv("GH_TOKEN"), os.Getenv("GITHUB_TOKEN")), "GitHub API token")
	fs.StringVar(&c.apiURL, "api-url", firstNonEmpty(os.Getenv("GITHUB_API_URL"), github.DefaultBaseURL), "GitHub API base URL")
	fs.Var(&c.branches, "branch", "limit to a branch; may be repeated or comma-separated")
	fs.IntVar(&c.concurrency, "concurrency", 4, "number of branches fetched in parallel (1-16)")
}

func (c *commonFlags) options(weeks int) activity.Options {
	return activity.Options{
		Repo:        c.repo,
		Weeks:       weeks,
		Branches:    []string(c.branches),
		Concurrency: c.concurrency,
	}
}

func (c *commonFlags) service() *activity.Service {
	client := github.NewClient(c.token,
		github.WithBaseURL(c.apiURL),
		github.WithUserAgent("github-activity/"+version),
	)
	return activity.NewService(client)
}

func (c *commonFlags) warnToken(out *os.File) {
	if strings.TrimSpace(c.token) == "" {
		fmt.Fprintln(out, "warning: GITHUB_TOKEN is not set; unauthenticated GitHub API requests are limited to 60 per hour")
	}
}

type branchList []string

func (b *branchList) String() string {
	return strings.Join(*b, ",")
}

func (b *branchList) Set(value string) error {
	for _, part := range strings.Split(value, ",") {
		if part = strings.TrimSpace(part); part != "" {
			*b = append(*b, part)
		}
	}
	return nil
}

func runReport(args []string) error {
	fs := flag.NewFlagSet("report", flag.ContinueOnError)
	common := &commonFlags{}
	common.register(fs)
	weeks := fs.Int("weeks", 53, "activity window in weeks (1-53)")
	format := fs.String("format", "table", "output format: table, markdown, or json")
	output := fs.String("output", "-", "output file, or - for stdout")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "Usage: github-activity report [flags]")
		fmt.Fprintln(fs.Output(), "\nPrint per-branch commit counts and repository activity statistics.")
		fmt.Fprintln(fs.Output(), "\nFlags:")
		fs.PrintDefaults()
	}

	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if err := validateCommon(common, *weeks); err != nil {
		return err
	}

	formatValue := strings.ToLower(strings.TrimSpace(*format))
	switch formatValue {
	case "table", "markdown", "md", "json":
	default:
		return fmt.Errorf("unsupported format %q: use table, markdown, or json", *format)
	}

	common.warnToken(os.Stderr)
	report, err := common.service().Build(context.Background(), common.options(*weeks))
	if err != nil {
		return err
	}

	var data []byte
	switch formatValue {
	case "json":
		data, err = json.MarshalIndent(report, "", "  ")
		if err != nil {
			return err
		}
		data = append(data, '\n')
	case "markdown", "md":
		data = []byte(reportrender.Markdown(report))
	default:
		data = []byte(reportrender.Table(report))
	}

	return writeOutput(*output, data)
}

func runGraph(args []string) error {
	fs := flag.NewFlagSet("graph", flag.ContinueOnError)
	common := &commonFlags{}
	common.register(fs)
	weeks := fs.Int("weeks", 53, "heatmap width in weeks (1-53)")
	output := fs.String("output", "github-activity.svg", "output SVG file, or - for stdout")
	theme := fs.String("theme", "light", "color theme: light or dark")
	lang := fs.String("lang", "en", "label language: en or ru")
	hideBranches := fs.Bool("no-branches", false, "hide the branch summary from the SVG")
	maxBranches := fs.Int("max-branches-shown", 10, "maximum branch rows in the SVG (1-50)")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "Usage: github-activity graph [flags]")
		fmt.Fprintln(fs.Output(), "\nWrite a GitHub-style commit activity heatmap as a standalone SVG.")
		fmt.Fprintln(fs.Output(), "\nFlags:")
		fs.PrintDefaults()
	}

	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if err := validateCommon(common, *weeks); err != nil {
		return err
	}
	themeValue, err := validateChoice("theme", *theme, "light", "dark")
	if err != nil {
		return err
	}
	langValue, err := validateChoice("lang", *lang, "en", "ru")
	if err != nil {
		return err
	}
	if *maxBranches < 1 || *maxBranches > 50 {
		return errors.New("max-branches-shown must be between 1 and 50")
	}

	common.warnToken(os.Stderr)
	report, err := common.service().Build(context.Background(), common.options(*weeks))
	if err != nil {
		return err
	}
	for _, warning := range report.Warnings {
		fmt.Fprintln(os.Stderr, "warning:", warning)
	}

	svg := graph.Render(report, graph.Options{
		Theme:        themeValue,
		Lang:         langValue,
		HideBranches: *hideBranches,
		MaxBranches:  *maxBranches,
	})
	if err := writeOutput(*output, []byte(svg)); err != nil {
		return err
	}
	if *output != "-" {
		fmt.Fprintf(os.Stdout, "wrote %s (%d commits, %d branches)\n", *output, report.Summary.TotalCommits, report.Summary.BranchCount)
	}
	return nil
}

func runServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	common := &commonFlags{}
	common.register(fs)
	addr := fs.String("addr", ":8080", "listen address")
	weeks := fs.Int("weeks", 53, "default heatmap width in weeks (1-53)")
	theme := fs.String("theme", "light", "default theme: light or dark")
	lang := fs.String("lang", "en", "default label language: en or ru")
	cacheTTL := fs.Duration("cache-ttl", 5*time.Minute, "how long reports are cached")
	corsEnabled := fs.Bool("cors", false, "allow cross-origin requests")
	maxBranches := fs.Int("max-branches-shown", 10, "maximum branch rows in the SVG (1-50)")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "Usage: github-activity serve [flags]")
		fmt.Fprintln(fs.Output(), "\nStart an HTTP server with JSON endpoints and an SVG heatmap.")
		fmt.Fprintln(fs.Output(), "\nFlags:")
		fs.PrintDefaults()
	}

	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if err := validateCommon(common, *weeks); err != nil {
		return err
	}
	themeValue, err := validateChoice("theme", *theme, "light", "dark")
	if err != nil {
		return err
	}
	langValue, err := validateChoice("lang", *lang, "en", "ru")
	if err != nil {
		return err
	}
	if *cacheTTL <= 0 {
		return errors.New("cache-ttl must be greater than zero")
	}
	if *maxBranches < 1 || *maxBranches > 50 {
		return errors.New("max-branches-shown must be between 1 and 50")
	}

	common.warnToken(os.Stderr)
	logger := log.New(os.Stderr, "", log.LstdFlags)
	handler := server.New(server.Config{
		Repo:             common.repo,
		Weeks:            *weeks,
		Branches:         []string(common.branches),
		Concurrency:      common.concurrency,
		Theme:            themeValue,
		Lang:             langValue,
		CacheTTL:         *cacheTTL,
		CORS:             *corsEnabled,
		MaxBranchesShown: *maxBranches,
	}, common.service(), logger).Handler()

	httpServer := &http.Server{
		Addr:              *addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	displayAddr := *addr
	if strings.HasPrefix(displayAddr, ":") {
		displayAddr = "localhost" + displayAddr
	}
	logger.Printf("listening on http://%s (repository %s)", displayAddr, common.repo)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		errCh <- httpServer.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		logger.Println("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("shutdown server: %w", err)
		}
		return nil
	}
}

func runAction(args []string) error {
	fs := flag.NewFlagSet("action", flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "Usage: github-activity action")
		fmt.Fprintln(fs.Output(), "\nRun the GitHub Action entrypoint. Configuration is read from INPUT_* variables.")
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}

	config, err := action.ConfigFromEnv(os.Getenv)
	if err != nil {
		return err
	}

	client := github.NewClient(config.Token,
		github.WithBaseURL(config.APIURL),
		github.WithUserAgent("github-activity/"+version))
	service := activity.NewService(client)

	if strings.TrimSpace(config.Token) == "" {
		fmt.Fprintln(os.Stderr, "warning: no token provided; the GitHub API rate limit may be exhausted quickly")
	}

	_, err = action.Run(context.Background(), config, service, os.Getenv, os.Stdout)
	return err
}

func validateCommon(common *commonFlags, weeks int) error {
	if strings.TrimSpace(common.repo) == "" {
		return errors.New("repository is required: use --repo owner/name or set GITHUB_REPOSITORY")
	}
	if weeks < 1 || weeks > 53 {
		return errors.New("weeks must be between 1 and 53")
	}
	if common.concurrency < 1 || common.concurrency > 16 {
		return errors.New("concurrency must be between 1 and 16")
	}
	return nil
}

func validateChoice(name, value string, allowed ...string) (string, error) {
	value = strings.ToLower(strings.TrimSpace(value))
	for _, candidate := range allowed {
		if value == candidate {
			return value, nil
		}
	}
	return "", fmt.Errorf("%s must be one of: %s", name, strings.Join(allowed, ", "))
}

func writeOutput(path string, data []byte) error {
	if path == "-" {
		_, err := os.Stdout.Write(data)
		return err
	}
	if directory := filepath.Dir(path); directory != "." && directory != "" {
		if err := os.MkdirAll(directory, 0o755); err != nil {
			return err
		}
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return err
	}
	return nil
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}
