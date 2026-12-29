package cmd

import (
	"context"
	"encoding/json"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/omriariav/workspace-cli/internal/auth"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"golang.org/x/oauth2"
	oauth2api "google.golang.org/api/oauth2/v2"
)

const mailboxURL = "https://mail.google.com/"

// Capture the real OAuth request without starting a browser or contacting Google.
func stubMailboxLogin(t *testing.T, consent func([]string) []string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	viper.Set("client_id", "id")
	viper.Set("client_secret", "secret")
	oldLogin, oldInfo := oauthLogin, getUserInfo
	t.Cleanup(func() {
		oauthLogin, getUserInfo = oldLogin, oldInfo
		viper.Set("client_id", nil)
		viper.Set("client_secret", nil)
		viper.Set("services", nil)
	})
	getUserInfo = func(*oauth2.Token) (*oauth2api.Userinfo, error) {
		return &oauth2api.Userinfo{Id: "acct"}, nil
	}
	oauthLogin = func(c *auth.OAuthClient, _ context.Context) (*oauth2.Token, error) {
		granted := consent(c.GetConfig().Scopes)
		token := &oauth2.Token{AccessToken: "fake", RefreshToken: "fake-refresh"}
		return token.WithExtra(map[string]interface{}{"scope": strings.Join(granted, " ")}), nil
	}
}

func mailboxLogin(t *testing.T, args ...string) (out, stderr string, err error) {
	t.Helper()
	cmd := &cobra.Command{}
	cmd.Flags().String("services", "", "")
	for _, name := range []string{"readonly", "add", "full-mailbox"} {
		cmd.Flags().Bool(name, false, "")
	}
	if e := cmd.ParseFlags(args); e != nil {
		t.Fatal(e)
	}
	stderr = captureStderrStr(t, func() {
		out, err = captureStdout(t, func() error { return runLogin(cmd, nil) })
	})
	return
}

func TestFullMailboxRequests(t *testing.T) {
	gmail := auth.ScopesForServices([]string{"gmail"})
	tasks := auth.ReadOnlyScopesForServices([]string{"tasks"})
	for _, tc := range []struct {
		args string
		want []string
	}{
		{"", auth.AllScopes},
		{"--services gmail", gmail},
		{"--services gmail,drive", auth.ScopesForServices([]string{"gmail", "drive"})},
		{"--readonly", auth.ReadOnlyScopesForServices(auth.ValidServiceNames())},
		{"--services gmail --readonly", auth.ReadOnlyScopesForServices([]string{"gmail"})},
		{"--add --services gmail", unionScopes(tasks, gmail)},
		{"--full-mailbox", unionScopes(auth.AllScopes, []string{mailboxURL})},
		{"--services gmail --full-mailbox", unionScopes(gmail, []string{mailboxURL})},
		{"--services gmail,drive --full-mailbox", unionScopes(auth.ScopesForServices([]string{"gmail", "drive"}), []string{mailboxURL})},
		{"--add --services gmail --full-mailbox", unionScopes(tasks, append(gmail, mailboxURL))},
	} {
		t.Run(tc.args, func(t *testing.T) {
			var got []string
			stubMailboxLogin(t, func(request []string) []string {
				got = slices.Clone(request)
				return request
			})
			if strings.Contains(tc.args, "--add") {
				token := &oauth2.Token{AccessToken: "old", RefreshToken: "old-refresh"}
				if err := auth.SaveToken(token); err != nil {
					t.Fatal(err)
				}
				if err := auth.SaveGrantedAccess(map[string]string{"tasks": auth.AccessReadOnly}, tasks, "acct", token); err != nil {
					t.Fatal(err)
				}
			}
			_, stderr, err := mailboxLogin(t, strings.Fields(tc.args)...)
			if err != nil || !slices.Equal(got, tc.want) || slices.Contains(got, mailboxURL) != strings.Contains(tc.args, "--full-mailbox") {
				t.Fatalf("login %v: %s\ngot %v, want %v", err, stderr, got, tc.want)
			}
		})
	}
	if slices.Contains(auth.AllScopes, mailboxURL) || auth.ServiceForScope(mailboxURL) != "gmail" {
		t.Error("full mailbox must map to Gmail without joining the default scopes")
	}
}

func TestFullMailboxUsage(t *testing.T) {
	if f := loginCmd.Flags().Lookup("full-mailbox"); f == nil || f.DefValue != "false" {
		t.Fatal("expected opt-in --full-mailbox flag")
	}
	stubMailboxLogin(t, func([]string) []string {
		t.Fatal("invalid login reached consent")
		return nil
	})
	viper.Set("services", []string{"tasks"})
	for _, args := range []string{"--full-mailbox", "--full-mailbox --services drive", "--add --services drive --full-mailbox", "--services gmail --readonly --full-mailbox"} {
		_, stderr, err := mailboxLogin(t, strings.Fields(args)...)
		if resolveExitError(err, io.Discard) != ExitUsage || !strings.Contains(stderr, "--full-mailbox") {
			t.Errorf("%s: %v, %s", args, err, stderr)
		}
	}
}

func TestFullMailboxGrant(t *testing.T) {
	for _, tc := range []struct {
		name              string
		granted           []string
		level             string
		mailbox, readOnly bool
	}{
		{"accepted", nil, auth.AccessFull, true, false},
		{"declined", auth.ScopesForServices([]string{"gmail"}), auth.AccessFull, false, false},
		{"read only", auth.ReadOnlyScopesForServices([]string{"gmail"}), auth.AccessReadOnly, false, true},
		{"only mailbox", []string{"email", mailboxURL}, auth.AccessPartial, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stubMailboxLogin(t, func(request []string) []string {
				if tc.granted != nil {
					return tc.granted
				}
				return request
			})
			out, stderr, err := mailboxLogin(t, "--services", "gmail", "--full-mailbox")
			if err != nil {
				t.Fatalf("login: %v (%s)", err, stderr)
			}
			if !tc.mailbox && (!strings.Contains(out, "did not grant full mailbox") || !strings.Contains(stderr, mailboxURL)) {
				t.Errorf("missing decline warning: %s %s", out, stderr)
			}
			status, err := captureStdout(t, func() error { return runStatus(statusCmd, nil) })
			if err != nil {
				t.Fatal(err)
			}
			for _, data := range []string{out, status} {
				var result struct {
					Services map[string]string
					Mailbox  *bool `json:"full_mailbox"`
					ReadOnly *bool `json:"read_only"`
				}
				if err := json.Unmarshal([]byte(data), &result); err != nil {
					t.Fatal(err)
				}
				if result.Mailbox == nil || *result.Mailbox != tc.mailbox ||
					result.ReadOnly == nil || *result.ReadOnly != tc.readOnly || result.Services["gmail"] != tc.level {
					t.Errorf("wrong grant: %s", data)
				}
			}
		})
	}
}

func TestFullMailboxAddAndLogout(t *testing.T) {
	var requests [][]string
	stubMailboxLogin(t, func(request []string) []string {
		requests = append(requests, request)
		if len(requests) == 3 {
			return slices.DeleteFunc(slices.Clone(request), func(s string) bool { return s == mailboxURL })
		}
		return request
	})
	for _, args := range []string{"--services gmail --full-mailbox", "--add --services tasks --readonly"} {
		if _, stderr, err := mailboxLogin(t, strings.Fields(args)...); err != nil {
			t.Fatalf("%s: %v %s", args, err, stderr)
		}
	}
	if !slices.Contains(requests[1], mailboxURL) || !slices.Contains(auth.LoadGrantedScopes(), mailboxURL) {
		t.Fatal("--add lost the previously authorized mailbox")
	}
	_, _, err := mailboxLogin(t, "--add", "--services", "drive")
	if err == nil || !strings.Contains(err.Error(), mailboxURL) || !slices.Contains(auth.LoadGrantedScopes(), mailboxURL) {
		t.Errorf("missing prior grant should leave the stored login unchanged: %v", err)
	}
	// Exercise local logout cleanup without contacting Google's revoke endpoint.
	if err := auth.DeleteToken(); err != nil {
		t.Fatal(err)
	}
	if _, err := captureStdout(t, func() error { return runLogout(logoutCmd, nil) }); err != nil || auth.GrantedMetadataExists() {
		t.Fatalf("logout left mailbox metadata: %v", err)
	}
}

func TestFullMailboxUnrequested(t *testing.T) {
	stubMailboxLogin(t, func(request []string) []string {
		return append(slices.Clone(request), mailboxURL)
	})
	_, _, err := mailboxLogin(t, "--services", "gmail")
	if err == nil || !strings.Contains(err.Error(), mailboxURL) || auth.TokenExists() {
		t.Fatalf("unexpected mailbox grant must be rejected: %v", err)
	}
}
