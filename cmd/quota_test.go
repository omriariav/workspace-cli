package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/omriariav/workspace-cli/internal/printer"
	"google.golang.org/api/googleapi"
	"gopkg.in/yaml.v3"
)

func TestLimitErrors(t *testing.T) {
	isolateConfig(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, tc := range []struct {
		name           string
		code           int
		reasons, after string
		exit           int
		kind, seconds  string
	}{
		{"429", 429, "", "12", ExitTransient, "rate_limit", "12"},
		{"no header", 429, "", "", ExitTransient, "rate_limit", ""},
		{"invalid header", 429, "", "later", ExitTransient, "rate_limit", ""},
		{"rate", 403, "rateLimitExceeded", "0", ExitTransient, "rate_limit", "0"},
		{"user", 403, "userRateLimitExceeded", "", ExitTransient, "rate_limit", ""},
		{"both rates", 403, "rateLimitExceeded userRateLimitExceeded", "61", ExitTransient, "rate_limit", "61"},
		{"quota", 403, "quotaExceeded", "60", ExitError, "quota_exceeded", "60"},
		{"daily", 403, "dailyLimitExceeded", "", ExitError, "quota_exceeded", ""},
		{"daily unregistered", 403, "dailyLimitExceededUnreg", "", ExitError, "quota_exceeded", ""},
		{"daily term", 403, "variableTermExpiredDailyExceeded", "", ExitError, "quota_exceeded", ""},
		{"mixed denial", 403, "rateLimitExceeded insufficientPermissions", "42", ExitAuth, "", ""},
		{"mixed quota", 403, "quotaExceeded rateLimitExceeded", "", ExitAuth, "", ""},
		{"unknown", 403, "forbidden", "", ExitAuth, "", ""},
		{"plain", 403, "", "", ExitAuth, "", ""},
		{"unauthorized", 401, "rateLimitExceeded", "", ExitAuth, "", ""},
		{"server", 500, "", "", ExitTransient, "", ""},
		{"unavailable", 503, "", "15", ExitTransient, "", "15"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := &googleapi.Error{Code: tc.code, Message: "request refused", Header: make(http.Header)}
			for _, reason := range strings.Fields(tc.reasons) {
				api.Errors = append(api.Errors, googleapi.ErrorItem{Reason: reason, Message: api.Message})
			}
			if tc.after != "" {
				api.Header.Set("Retry-After", tc.after)
			}
			wrapped := fmt.Errorf("failed to list: %w", api)
			if got := exitCodeForError(wrapped); got != tc.exit {
				t.Errorf("exit %d, want %d", got, tc.exit)
			}
			for _, format := range []string{"json", "yaml", "text"} {
				t.Run(format, func(t *testing.T) {
					var stderr bytes.Buffer
					p := &hintingPrinter{Printer: printer.NewWithWriters(io.Discard, &stderr, format)}
					printed := p.PrintError(wrapped)
					if !errors.Is(printed, api) || resolveExitError(printed, &stderr) != tc.exit {
						t.Errorf("unexpected printed error or exit code: %v", printed)
					}
					if format == "text" {
						want := "Error: " + wrapped.Error() + "\n"
						if tc.kind != "" {
							want += "error_type: " + tc.kind + "\n"
						}
						if tc.seconds != "" {
							want += "retry_after_seconds: " + tc.seconds + "\n"
						}
						if stderr.String() != want {
							t.Errorf("got %q, want %q", stderr.String(), want)
						}
						return
					}
					var fields map[string]any
					decode := json.Unmarshal
					if format == "yaml" {
						decode = yaml.Unmarshal
					}
					if err := decode(stderr.Bytes(), &fields); err != nil {
						t.Fatal(err)
					}
					if fields["error"] != wrapped.Error() {
						t.Errorf("error changed: %v", fields)
					}
					if kind, ok := fields["error_type"]; ok != (tc.kind != "") || (ok && kind != tc.kind) {
						t.Errorf("unexpected error_type: %v", fields)
					}
					delay, ok := fields["retry_after_seconds"]
					if tc.seconds == "" {
						if ok {
							t.Errorf("unexpected retry delay: %v", fields)
						}
					} else {
						n, _ := strconv.Atoi(tc.seconds)
						if delay != n && delay != float64(n) {
							t.Errorf("want numeric retry delay %d: %v", n, fields)
						}
					}
				})
			}
		})
	}
}
