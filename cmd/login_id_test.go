package cmd

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/omriariav/workspace-cli/internal/auth"
	"github.com/omriariav/workspace-cli/internal/config"
	"golang.org/x/oauth2"
)

// Another command can rotate the original grant while the browser is open.
func TestLoginIDAddDuringConsent(t *testing.T) {
	for _, change := range []string{"rotation", "new login"} {
		t.Run(change, func(t *testing.T) {
			isolateConfig(t)
			base := &oauth2.Token{AccessToken: "access", RefreshToken: "A"}
			record := func(token *oauth2.Token) {
				if err := auth.SaveGrantedAccess(map[string]string{"tasks": auth.AccessReadOnly}, auth.ReadOnlyScopesForServices([]string{"tasks"}), "acct", token); err != nil {
					t.Fatal(err)
				}
				if err := auth.SaveToken(token); err != nil {
					t.Fatal(err)
				}
			}
			stubMailboxLogin(t, func(request []string) []string {
				current := base
				for _, r := range []string{"B", "C"} {
					next := &oauth2.Token{AccessToken: "new", RefreshToken: r}
					if err := auth.SaveRefreshedToken(current, next); err != nil {
						t.Fatal(err)
					}
					current = next
				}
				if change == "new login" {
					record(&oauth2.Token{AccessToken: "other", RefreshToken: "D"})
				}
				return request
			})
			record(base)
			out, stderr, err := mailboxLogin(t, "--add", "--services", "drive")
			if change == "new login" {
				current, loadErr := auth.LoadToken()
				if err == nil || loadErr != nil || current.RefreshToken != "D" {
					t.Fatal("incremental login overwrote the replacement")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			status, err := captureStdout(t, func() error { return runStatus(statusCmd, nil) })
			if err != nil {
				t.Fatal(err)
			}
			var m struct {
				ID       string          `json:"login_id"`
				Previous json.RawMessage `json:"previous_token"`
			}
			b, err := os.ReadFile(config.GetGrantedAccessPath())
			if err != nil || json.Unmarshal(b, &m) != nil || m.ID == "" {
				t.Fatal("missing login ID")
			}
			if m.Previous != nil {
				t.Fatal("incremental login retained a predecessor from the earlier grant")
			}
			if strings.Contains(out+stderr+status, m.ID) {
				t.Fatal("login ID appeared in command output")
			}
		})
	}
}
