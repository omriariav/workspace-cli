package cmd

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/omriariav/workspace-cli/internal/client"
	"github.com/omriariav/workspace-cli/internal/printer"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"google.golang.org/api/gmail/v1"
	"google.golang.org/api/option"
)

func rateCommand(t *testing.T) *cobra.Command {
	t.Helper()
	isolateConfig(t)
	isolateFlags(t, rootCmd.PersistentFlags())
	prev := executedCmd
	t.Cleanup(func() {
		executedCmd = prev
		_ = client.ConfigureRateLimit("", false)
	})
	cmd := &cobra.Command{Use: "list", SilenceErrors: true, SilenceUsage: true, PersistentPreRunE: rootCmd.PersistentPreRunE}
	cmd.Flags().AddFlagSet(rootCmd.PersistentFlags())
	addGmailListFlags(cmd)
	return cmd
}

func TestRateLimitUsage(t *testing.T) {
	t.Setenv("GWS_ACCESS_TOKEN", "")
	t.Setenv("GWS_NO_UPDATE_CHECK", "1")
	for _, value := range []string{"0/s", "-1/s", "5", "5/h", "abc", "", "1.5/s", "1/s/s", "18446744073709551616/m"} {
		t.Run(value, func(t *testing.T) {
			cmd := rateCommand(t)
			cmd.RunE = func(*cobra.Command, []string) error { t.Fatal("ran with bad limit"); return nil }
			cmd.SetArgs([]string{"--rate-limit=" + value})
			var exit int
			out := captureStderrStr(t, func() { exit = resolveExitError(cmd.Execute(), io.Discard) })
			if exit != ExitUsage || !strings.Contains(out, "--rate-limit") {
				t.Fatalf("exit %d, stderr %q", exit, out)
			}
		})
	}
}

type rateRoundTrip func(*http.Request) (*http.Response, error)

func (f rateRoundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestRateLimitGmailAndSearch(t *testing.T) {
	t.Setenv("GWS_NO_UPDATE_CHECK", "1")
	t.Setenv("GWS_ACCESS_TOKEN", "fake")
	cmd := rateCommand(t)
	viper.Set("search_engine_id", "test")
	viper.Set("search_api_key", "test-key")
	synctest.Test(t, func(t *testing.T) {
		// Two pages, a retry, two thread lookups, an archive with two
		// message IDs, and a Search request all share the same schedule.
		steps := []gmailStep{
			{path: "threads", body: `{"threads":[{"id":"a"}],"nextPageToken":"p"}`},
			{path: "threads", page: "p", status: 429, after: "2", body: `{"error":{"code":429,"message":"retry"}}`},
			{path: "threads", page: "p", body: `{"threads":[{"id":"b"}]}`},
			{path: "threads/a", body: gmailDetail}, {path: "threads/b", body: gmailDetail},
			{path: "threads/a", body: gmailDetail},
			{path: "messages/old/modify", body: "{}"}, {path: "messages/latest/modify", body: "{}"},
			{path: "customsearch/v1", body: `{"items":[]}`},
		}
		calls := 0
		start := time.Now()
		mock := &http.Client{Transport: rateRoundTrip(func(req *http.Request) (*http.Response, error) {
			if req.Body != nil {
				defer req.Body.Close()
			}
			if calls >= len(steps) {
				t.Fatal("extra API request")
			}
			step := steps[calls]
			if !strings.HasSuffix(req.URL.Path, "/"+step.path) || req.URL.Query().Get("pageToken") != step.page {
				t.Fatalf("request %d unexpected path or page: %s", calls, req.URL.Path)
			}
			if got, want := time.Since(start), time.Duration(calls)*time.Minute; got != want {
				t.Errorf("request %d at %v, want %v", calls, got, want)
			}
			calls++
			header := http.Header{"Content-Type": {"application/json"}}
			if step.after != "" {
				header.Set("Retry-After", step.after)
			}
			if step.status == 0 {
				step.status = http.StatusOK
			}
			return &http.Response{StatusCode: step.status, Header: header, Body: io.NopCloser(strings.NewReader(step.body))}, nil
		})}
		cmd.RunE = func(cmd *cobra.Command, _ []string) error {
			svc, err := gmail.NewService(cmd.Context(), option.WithHTTPClient(client.APIClient(mock)))
			if err != nil {
				return err
			}
			reads := newGmailListReads(cmd.Context(), waitForGmailRead)
			reads.progress = nil
			if err := runGmailListWithService(cmd, svc, reads); err != nil {
				return err
			}
			if reads.waited != 2*time.Second || reads.retries != 1 {
				t.Fatalf("retry budget charged %v for %d retries", reads.waited, reads.retries)
			}
			if err := runGmailArchiveThreadWithService(cmd.Context(), svc, "a", printer.NewNullPrinter()); err != nil {
				return err
			}
			search := &cobra.Command{}
			search.SetContext(cmd.Context())
			search.Flags().Int64("max", 10, "")
			search.Flags().Int64("start", 1, "")
			return runSearchWithClient(search, []string{"test"}, mock)
		}
		cmd.SetArgs([]string{"--all", "--rate-limit", "1/m", "--quiet"})
		err := cmd.ExecuteContext(t.Context())
		if err != nil || calls != len(steps) {
			t.Fatalf("got %d calls, err %v", calls, err)
		}
	})
}

func TestRateLimitSearchCanceled(t *testing.T) {
	isolateConfig(t)
	viper.Set("search_engine_id", "test")
	viper.Set("search_api_key", "test-key")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	mock := &http.Client{Transport: rateRoundTrip(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("unexpected search request")
	})}
	if err := client.ConfigureRateLimit("1/m", true); err != nil {
		t.Fatal(err)
	}
	defer client.ConfigureRateLimit("", false)
	cmd := &cobra.Command{}
	cmd.SetContext(ctx)
	cmd.Flags().Int64("max", 1, "")
	cmd.Flags().Int64("start", 1, "")
	var err error
	stderr := captureStderrStr(t, func() { err = runSearchWithClient(cmd, []string{"query"}, mock) })
	if !errors.Is(err, context.Canceled) || strings.Contains(stderr, "test-key") || strings.Contains(err.Error(), "test-key") {
		t.Error("expected cancellation without API key in error")
	}
}
