package cmd

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/omriariav/workspace-cli/internal/auth"
	"github.com/omriariav/workspace-cli/internal/config"
	"golang.org/x/oauth2"
)

type loginRecord struct {
	ID       string          `json:"login_id"`
	Previous json.RawMessage `json:"previous_token"`
}

func readLoginRecord(t *testing.T) loginRecord {
	t.Helper()
	var m loginRecord
	b, err := os.ReadFile(config.GetGrantedAccessPath())
	if err != nil || json.Unmarshal(b, &m) != nil {
		t.Fatal("could not read login record")
	}
	if id, err := hex.DecodeString(m.ID); err != nil || len(id) != 16 {
		t.Fatal("invalid login ID")
	}
	return m
}

// Another command can rotate the original grant while the browser is open.
func TestLoginIDAddDuringConsent(t *testing.T) {
	const reused = "different valid login IDs with same token and one rotation"
	for _, change := range []string{"rotation", "new login", reused} {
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
				steps := []string{"B", "C"}
				before := readLoginRecord(t)
				if change == reused {
					// This looks like a legacy rotation followed by an ID
					// upgrade, so --add still saves the consented grant.
					record(base)
					steps = steps[:1]
				}
				for _, r := range steps {
					next := &oauth2.Token{AccessToken: "new", RefreshToken: r}
					if err := auth.SaveRefreshedToken(current, next); err != nil {
						t.Fatal(err)
					}
					current = next
				}
				if change == reused {
					after := readLoginRecord(t)
					if after.ID == before.ID || after.Previous == nil {
						t.Fatal("expected a new login ID and a recorded rotation")
					}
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
			m := readLoginRecord(t)
			if m.Previous != nil {
				t.Fatal("incremental login retained a predecessor from the earlier grant")
			}
			if strings.Contains(out+stderr+status, m.ID) {
				t.Fatal("login ID appeared in command output")
			}
		})
	}
}
