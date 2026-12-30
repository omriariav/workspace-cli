package auth

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/omriariav/workspace-cli/internal/config"
	"golang.org/x/oauth2"
)

func rotationToken(name string) *oauth2.Token {
	return &oauth2.Token{AccessToken: "access-" + name, RefreshToken: "refresh-" + name, Expiry: time.Now().Add(time.Hour)}
}

func startRotationTest(t *testing.T) *oauth2.Token {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	a := rotationToken("A")
	a.Expiry = time.Now().Add(-time.Hour)
	if err := SaveGrantedAccess(map[string]string{"gmail": AccessReadOnly}, []string{"scope"}, "account", a); err != nil {
		t.Fatal(err)
	}
	if err := SaveToken(a); err != nil {
		t.Fatal(err)
	}
	return a
}

func rotationSource(t *testing.T, a *oauth2.Token) oauth2.TokenSource {
	t.Helper()
	original := exchangeRefreshToken
	t.Cleanup(func() { exchangeRefreshToken = original })
	exchangeRefreshToken = func(context.Context, string, string, *oauth2.Token) (*oauth2.Token, error) {
		t.Fatal("unexpected token exchange")
		return nil, nil
	}
	return GuardedTokenSource(context.Background(), "fake", "fake", a, nil)
}

func rotateLogin(t *testing.T, from *oauth2.Token, names ...string) *oauth2.Token {
	t.Helper()
	for _, name := range names {
		next := rotationToken(name)
		if err := SaveRefreshedToken(from, next); err != nil {
			t.Fatal(err)
		}
		from = next
	}
	return from
}

func loginFields(t *testing.T) map[string]any {
	t.Helper()
	b, err := os.ReadFile(config.GetGrantedAccessPath())
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func writeLoginFields(t *testing.T, m map[string]any) {
	t.Helper()
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config.GetGrantedAccessPath(), b, 0600); err != nil {
		t.Fatal(err)
	}
}

// A v1.44.0 rotation rewrites the struct with just its known fields.
func rotateV144(t *testing.T, from, to *oauth2.Token) {
	t.Helper()
	old := loginFields(t)
	writeLoginFields(t, map[string]any{
		"token": tokenFingerprint(to), "previous_token": tokenFingerprint(from),
		"account": old["account"], "services": old["services"], "scopes": old["scopes"],
	})
	if err := SaveToken(to); err != nil {
		t.Fatal(err)
	}
}

func TestLoginIDRotation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		legacy bool
		steps  []string
	}{
		{"ABC", false, []string{"B", "C"}},
		{"ABCD", false, []string{"B", "C", "D"}},
		{"legacy", true, []string{"B", "C"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := startRotationTest(t)
			if tc.legacy {
				m := loginFields(t)
				delete(m, "login_id")
				writeLoginFields(t, m)
			}
			ts := rotationSource(t, a)
			before, _ := loginFields(t)["login_id"].(string)
			last := rotateLogin(t, a, tc.steps...)
			got, err := ts.Token()
			if err != nil || got.RefreshToken != last.RefreshToken {
				t.Fatalf("failed to reuse current token: %v", err)
			}
			if before == "" || loginFields(t)["login_id"] != before {
				t.Fatal("missing or unstable login ID")
			}
			b, err := os.ReadFile(config.GetTokenPath())
			if err != nil || strings.Contains(string(b), before) {
				t.Fatal("login ID should only be in the access record")
			}
		})
	}
}

func TestLoginIDReplacement(t *testing.T) {
	for _, change := range []string{"same account", "other account", "logout", "reused credential"} {
		t.Run(change, func(t *testing.T) {
			a := startRotationTest(t)
			ts := rotationSource(t, a)
			before := loginFields(t)["login_id"]
			b := rotateLogin(t, a, "B")
			want := ErrLoginChanged
			if change == "logout" {
				if err := DeleteToken(); err != nil {
					t.Fatal(err)
				}
				DeleteGrantedMetadata()
				want = ErrLoginRemoved
			} else {
				acct := "account"
				if change == "other account" {
					acct = "other"
				}
				x := rotationToken("X")
				if change == "reused credential" {
					x = rotationToken("A")
				}
				if err := SaveGrantedAccess(map[string]string{"gmail": AccessReadOnly}, []string{"scope"}, acct, x); err != nil {
					t.Fatal(err)
				}
				if err := SaveToken(x); err != nil {
					t.Fatal(err)
				}
				if loginFields(t)["login_id"] == before {
					t.Fatal("login reused the previous ID")
				}
				if change != "reused credential" {
					rotateLogin(t, x, "Y", "Z")
				}
			}
			if tok, err := ts.Token(); tok != nil || !errors.Is(err, want) {
				t.Fatalf("wrong result after replacement: %v", err)
			}
			if change == "logout" && TokenExists() {
				t.Fatal("revived the logged-out token")
			}
			if err := SaveRefreshedToken(b, rotationToken("stale")); err != nil {
				t.Fatal(err)
			}
			if StoredTokenFingerprint() == tokenFingerprint(rotationToken("stale")) {
				t.Fatal("stale token saved")
			}
		})
	}
}

// Losing the record after startup must not interrupt use of the same
// refresh token or let a later replacement pass without rotation evidence.
func TestLoginIDRecordLostAfterStart(t *testing.T) {
	for _, kind := range []string{"missing", "malformed", "no ID"} {
		t.Run(kind, func(t *testing.T) {
			a := startRotationTest(t)
			login := TrackLogin(a)
			ts := rotationSource(t, a)
			if login.record == nil || login.record.LoginID == "" {
				t.Fatal("expected a tracked login before losing the record")
			}
			stillStored := func() bool {
				t.Helper()
				unlock, err := LockLoginState()
				if err != nil {
					t.Fatal(err)
				}
				defer unlock()
				return login.StillStored()
			}
			switch kind {
			case "missing":
				if err := os.Remove(config.GetGrantedAccessPath()); err != nil {
					t.Fatal(err)
				}
			case "malformed":
				if err := os.WriteFile(config.GetGrantedAccessPath(), []byte("{"), 0600); err != nil {
					t.Fatal(err)
				}
			case "no ID":
				m := loginFields(t)
				delete(m, "login_id")
				writeLoginFields(t, m)
			}

			renewed := rotationToken("A")
			renewed.AccessToken = "renewed"
			if err := SaveToken(renewed); err != nil {
				t.Fatal(err)
			}
			if !stillStored() {
				t.Fatal("lost the unchanged refresh token")
			}
			got, err := ts.Token()
			if err != nil || got.AccessToken != renewed.AccessToken {
				t.Fatalf("could not reuse the renewed access token: %v", err)
			}
			got.Expiry = a.Expiry

			replacement := rotationToken("X")
			if kind == "no ID" {
				// A legacy login binds its own token but has no predecessor.
				m := loginFields(t)
				m["token"] = tokenFingerprint(replacement)
				writeLoginFields(t, m)
			}
			if err := SaveToken(replacement); err != nil {
				t.Fatal(err)
			}
			if stillStored() {
				t.Fatal("accepted a replacement during consent")
			}
			if got, err := ts.Token(); got != nil || !errors.Is(err, ErrLoginChanged) {
				t.Fatalf("expected rejection of the replacement: %v", err)
			}
		})
	}
}

func TestLoginIDFailClosed(t *testing.T) {
	for _, change := range []string{"missing", "broken", "foreign fingerprint", "reversed", "missing predecessor", "account", "scopes", "services", "ID lost", "bad ID", "old writer"} {
		t.Run(change, func(t *testing.T) {
			a := startRotationTest(t)
			ts := rotationSource(t, a)
			b := rotateLogin(t, a, "B")
			c := rotateLogin(t, b, "C")
			m := loginFields(t)
			switch change {
			case "missing":
				if err := os.Remove(config.GetGrantedAccessPath()); err != nil {
					t.Fatal(err)
				}
			case "broken":
				if err := os.WriteFile(config.GetGrantedAccessPath(), []byte("{"), 0600); err != nil {
					t.Fatal(err)
				}
			case "old writer":
				rotateV144(t, c, rotationToken("D"))
			default:
				switch change {
				case "foreign fingerprint":
					m["token"] = tokenFingerprint(a)
				case "reversed":
					m["token"], m["previous_token"] = m["previous_token"], m["token"]
				case "missing predecessor":
					delete(m, "previous_token")
				case "account":
					m["account"] = "different"
				case "scopes":
					m["scopes"] = []string{"different"}
				case "services":
					m["services"] = map[string]string{"gmail": AccessFull}
				case "ID lost":
					delete(m, "login_id")
				case "bad ID":
					m["login_id"] = "damaged"
				}
				writeLoginFields(t, m)
			}
			if tok, err := ts.Token(); tok != nil || !errors.Is(err, ErrLoginChanged) {
				t.Fatalf("unverified rotation accepted: %v", err)
			}
		})
	}
}

func TestLoginIDOldWriterSingleStep(t *testing.T) {
	a := startRotationTest(t)
	ts := rotationSource(t, a)
	b := rotationToken("B")
	rotateV144(t, a, b)
	tok, err := ts.Token()
	if err != nil || tok.RefreshToken != b.RefreshToken {
		t.Fatalf("legacy one-step rotation failed: %v", err)
	}
	tok.Expiry = a.Expiry
	c := rotationToken("C")
	rotateV144(t, b, c)
	rotateV144(t, c, rotationToken("D"))
	if got, err := ts.Token(); got != nil || !errors.Is(err, ErrLoginChanged) {
		t.Fatalf("missing IDs bridged multiple rotations: %v", err)
	}
}

// The first observer of a legacy rotation can be the command already
// running. A later starter must share its ID through the next check.
func TestLoginIDFollowBeforeUpgrade(t *testing.T) {
	for _, caller := range []string{"token source", "incremental login"} {
		t.Run(caller, func(t *testing.T) {
			a := startRotationTest(t)
			b := rotationToken("B")
			var check func()
			if caller == "token source" {
				ts := rotationSource(t, a)
				check = func() {
					t.Helper()
					got, err := ts.Token()
					if err != nil || got.RefreshToken != b.RefreshToken {
						t.Fatalf("could not reuse B: %v", err)
					}
					got.Expiry = a.Expiry
				}
			} else {
				login := TrackLogin(a)
				check = func() {
					t.Helper()
					unlock, err := LockLoginState()
					if err != nil {
						t.Fatal(err)
					}
					defer unlock()
					if !login.StillStored() {
						t.Fatal("incremental login lost its base")
					}
				}
			}
			rotateV144(t, a, b)
			check()
			first := loginFields(t)
			rotationSource(t, b)
			check()
			if first["login_id"] == nil || first["login_id"] != loginFields(t)["login_id"] ||
				first["previous_token"] != tokenFingerprint(a) {
				t.Fatal("first observer did not persist a stable ID and predecessor")
			}
		})
	}
}

func TestLoginIDFollowWriteFailure(t *testing.T) {
	a := startRotationTest(t)
	ts := rotationSource(t, a)
	b := rotationToken("B")
	rotateV144(t, a, b)
	original := saveGrantedRecord
	t.Cleanup(func() { saveGrantedRecord = original })
	writes := 0
	saveGrantedRecord = func(grantedAccessRecord) error {
		writes++
		return os.ErrPermission
	}
	for range 2 {
		got, err := ts.Token()
		if err != nil || got.RefreshToken != b.RefreshToken {
			t.Fatalf("could not reuse B after failed ID write: %v", err)
		}
		got.Expiry = a.Expiry
	}
	if writes != 1 || loginFields(t)["login_id"] != nil {
		t.Fatal("expected one failed upgrade and no stored ID")
	}
	c := rotationToken("C")
	rotateV144(t, b, c)
	rotateV144(t, c, rotationToken("D"))
	if got, err := ts.Token(); got != nil || !errors.Is(err, ErrLoginChanged) {
		t.Fatalf("failed upgrade bridged multiple rotations: %v", err)
	}
}

func TestLoginIDOldWriterThenUpgrade(t *testing.T) {
	for _, change := range []string{"direct", "another rotation", "new login", "changed grant"} {
		t.Run(change, func(t *testing.T) {
			a := startRotationTest(t)
			first := rotationSource(t, a)
			oldID := loginFields(t)["login_id"]
			b := rotationToken("B")
			rotateV144(t, a, b)
			// A second command upgrades the old writer's record before
			// the first command needs its next access token.
			rotationSource(t, b)
			m := loginFields(t)
			if m["login_id"] == nil || m["login_id"] == oldID || m["previous_token"] != tokenFingerprint(a) {
				t.Fatal("upgrade must assign a fresh ID and preserve the predecessor")
			}
			switch change {
			case "another rotation":
				rotateLogin(t, b, "C")
			case "new login":
				// A fresh login with identical account, scopes and even
				// the same credential must clear the rotation evidence.
				if err := SaveGrantedAccess(map[string]string{"gmail": AccessReadOnly}, []string{"scope"}, "account", b); err != nil {
					t.Fatal(err)
				}
				if err := SaveToken(b); err != nil {
					t.Fatal(err)
				}
				if _, ok := loginFields(t)["previous_token"]; ok {
					t.Fatal("new login retained a predecessor")
				}
			case "changed grant":
				m["scopes"] = []string{"other"}
				writeLoginFields(t, m)
			}
			got, err := first.Token()
			if change == "direct" {
				if err != nil || got.RefreshToken != b.RefreshToken {
					t.Fatalf("direct rotation rejected after upgrade: %v", err)
				}
			} else if got != nil || !errors.Is(err, ErrLoginChanged) {
				t.Fatalf("accepted an unverified change: %v", err)
			}
		})
	}
}

// A direct A -> B can hide a new login that reused A. Only an unbroken
// login ID lets the command follow two more rotations without seeing D.
func TestLoginIDAfterDirectRotation(t *testing.T) {
	for _, scenario := range []string{"same login", "new login", "v1.44.0 login"} {
		t.Run(scenario, func(t *testing.T) {
			a := startRotationTest(t)
			ts := rotationSource(t, a)
			if scenario != "same login" {
				if err := SaveGrantedAccess(map[string]string{"gmail": AccessReadOnly}, []string{"scope"}, "account", a); err != nil {
					t.Fatal(err)
				}
				if scenario == "v1.44.0 login" {
					m := loginFields(t)
					delete(m, "login_id")
					writeLoginFields(t, m)
				}
				if err := SaveToken(a); err != nil {
					t.Fatal(err)
				}
			}
			b := rotateLogin(t, a, "B")
			got, err := ts.Token()
			if err != nil || got.RefreshToken != b.RefreshToken {
				t.Fatalf("direct rotation failed: %v", err)
			}
			got.Expiry = a.Expiry
			e := rotateLogin(t, b, "D", "E")
			got, err = ts.Token()
			if scenario == "same login" {
				if err != nil || got.RefreshToken != e.RefreshToken {
					t.Fatalf("lost a continuous login: %v", err)
				}
			} else if got != nil || !errors.Is(err, ErrLoginChanged) {
				t.Fatalf("followed unseen rotations of a replacement login: %v", err)
			}
		})
	}
}

// An older writer drops the ID on A -> B, then another command upgrades B.
// Accepting B must move the long-running command onto that verified record.
func TestLoginIDAfterUpgrade(t *testing.T) {
	for _, change := range []string{"refresh then rotate", "new login", "same credential", "scopes", "account", "services", "logout"} {
		t.Run(change, func(t *testing.T) {
			a := startRotationTest(t)
			ts := rotationSource(t, a)
			b := rotationToken("B")
			rotateV144(t, a, b)
			TrackLogin(b)
			got, err := ts.Token()
			if err != nil || got.RefreshToken != b.RefreshToken {
				t.Fatalf("initial rotation failed: %v", err)
			}
			got.Expiry = a.Expiry
			want := ErrLoginChanged
			switch change {
			case "refresh then rotate":
				if err := SaveToken(got); err != nil {
					t.Fatal(err)
				}
				exchanges := 0
				exchangeRefreshToken = func(_ context.Context, _, _ string, tok *oauth2.Token) (*oauth2.Token, error) {
					exchanges++
					if tok.RefreshToken != b.RefreshToken {
						t.Fatal("exchanged the wrong credential")
					}
					return &oauth2.Token{AccessToken: "fresh", Expiry: time.Now().Add(time.Hour)}, nil
				}
				fresh, err := ts.Token()
				if err != nil || fresh.RefreshToken != b.RefreshToken || exchanges != 1 {
					t.Fatalf("B refresh failed: %v, exchanges %d", err, exchanges)
				}
				c := rotateLogin(t, b, "C")
				fresh.Expiry = a.Expiry
				last, err := ts.Token()
				if err != nil || last.RefreshToken != c.RefreshToken || exchanges != 1 {
					t.Fatalf("lost the direct rotation: %v, exchanges %d", err, exchanges)
				}
				// A later direct step with matching IDs must not restore
				// the ability to follow multiple unseen rotations.
				last.Expiry = a.Expiry
				rotateLogin(t, c, "D", "E")
			case "new login", "same credential":
				replacement := rotationToken("X")
				if change == "same credential" {
					replacement = b
				}
				if err := SaveGrantedAccess(map[string]string{"gmail": AccessReadOnly}, []string{"scope"}, "account", replacement); err != nil {
					t.Fatal(err)
				}
				if err := SaveToken(replacement); err != nil {
					t.Fatal(err)
				}
			case "logout":
				if err := DeleteToken(); err != nil {
					t.Fatal(err)
				}
				DeleteGrantedMetadata()
				want = ErrLoginRemoved
			default:
				m := loginFields(t)
				m[change] = map[string]any{
					"account":  "other",
					"scopes":   []string{"other"},
					"services": map[string]string{"gmail": AccessFull},
				}[change]
				writeLoginFields(t, m)
			}
			for range 2 {
				if tok, err := ts.Token(); tok != nil || !errors.Is(err, want) {
					t.Fatalf("unexpected acceptance after %s: %v", change, err)
				}
			}
		})
	}
}

// The checks before and after --add consent must use the latest verified
// token, even if the first check followed several rotations at once.
func TestLoginIDStillStoredAfterSharedID(t *testing.T) {
	for _, change := range []string{"legacy rotation", "new login", "same credential"} {
		t.Run(change, func(t *testing.T) {
			a := startRotationTest(t)
			login := TrackLogin(a)
			check := func() bool {
				t.Helper()
				unlock, err := LockLoginState()
				if err != nil {
					t.Fatal(err)
				}
				defer unlock()
				return login.StillStored()
			}
			c := rotateLogin(t, a, "B", "C")
			if !check() {
				t.Fatal("shared login ID did not establish continuity")
			}
			if login.record == nil || login.record.Token != tokenFingerprint(c) || login.directOnly {
				t.Error("shared ID check did not retain the current record and continuity")
			}
			if change == "legacy rotation" {
				rotateV144(t, c, rotationToken("D"))
				if !check() {
					t.Fatal("lost the direct rotation from C during consent")
				}
				return
			}
			before := login
			replacement := rotationToken("X")
			if change == "same credential" {
				replacement = c
			}
			if err := SaveGrantedAccess(map[string]string{"gmail": AccessReadOnly}, []string{"scope"}, "account", replacement); err != nil {
				t.Fatal(err)
			}
			if err := SaveToken(replacement); err != nil {
				t.Fatal(err)
			}
			if check() || login != before {
				t.Fatal("accepted a replacement or changed the tracked login on refusal")
			}
		})
	}
}

// Even if exchanging C fails, its login was already verified under lock.
// The next retry may find a legacy rotation from C on disk.
func TestLoginIDRetryAfterSharedID(t *testing.T) {
	a := startRotationTest(t)
	ts := rotationSource(t, a)
	c := rotateLogin(t, a, "B", "C")
	c.Expiry = a.Expiry
	if err := SaveToken(c); err != nil {
		t.Fatal(err)
	}
	unavailable := errors.New("provider unavailable")
	exchangeRefreshToken = func(_ context.Context, _, _ string, tok *oauth2.Token) (*oauth2.Token, error) {
		if tok.RefreshToken != c.RefreshToken {
			t.Fatal("exchanged a retired credential")
		}
		return nil, unavailable
	}
	if got, err := ts.Token(); got != nil || !errors.Is(err, unavailable) {
		t.Fatalf("expected exchange failure, got %v", err)
	}
	d := rotationToken("D")
	rotateV144(t, c, d)
	if got, err := ts.Token(); err != nil || got.RefreshToken != d.RefreshToken {
		t.Fatalf("retry lost the direct rotation from C: %v", err)
	}
}

func TestLoginIDStillStoredAfterUpgrade(t *testing.T) {
	a := startRotationTest(t)
	login := TrackLogin(a)
	check := func(want bool) {
		t.Helper()
		unlock, err := LockLoginState()
		if err != nil {
			t.Fatal(err)
		}
		defer unlock()
		if login.StillStored() != want {
			t.Fatalf("StillStored should return %t", want)
		}
	}
	b := rotationToken("B")
	rotateV144(t, a, b)
	TrackLogin(b)
	check(true)
	c := rotateLogin(t, b, "C")
	check(true)
	d := rotateLogin(t, c, "D")
	check(true)
	if err := SaveGrantedAccess(map[string]string{"gmail": AccessReadOnly}, []string{"scope"}, "account", d); err != nil {
		t.Fatal(err)
	}
	check(false)
	check(false)
}

// If even the latest token expired, only that credential may be exchanged.
// After its own refresh the same command must still follow other writers.
func TestLoginIDRefreshAfterRotations(t *testing.T) {
	a := startRotationTest(t)
	ts := rotationSource(t, a)
	c := rotateLogin(t, a, "B", "C")
	c.Expiry = a.Expiry
	if err := SaveToken(c); err != nil {
		t.Fatal(err)
	}
	calls := 0
	exchangeRefreshToken = func(_ context.Context, _, _ string, tok *oauth2.Token) (*oauth2.Token, error) {
		calls++
		if tok.RefreshToken != c.RefreshToken {
			t.Fatal("tried to exchange a retired refresh token")
		}
		return rotationToken("D"), nil
	}
	d, err := ts.Token()
	if err != nil || d.RefreshToken != "refresh-D" || calls != 1 {
		t.Fatalf("refresh failed: %v, exchanges %d", err, calls)
	}
	rotateLogin(t, d, "E", "F")
	d.Expiry = a.Expiry
	if got, err := ts.Token(); err != nil || got.RefreshToken != "refresh-F" || calls != 1 {
		t.Fatalf("lost the login after refreshing: %v, exchanges %d", err, calls)
	}
}

func TestLoginIDUntrustedStart(t *testing.T) {
	for _, kind := range []string{"absent", "null", "invalid", "foreign", "write failed"} {
		t.Run(kind, func(t *testing.T) {
			a := startRotationTest(t)
			m := loginFields(t)
			switch kind {
			case "absent":
				DeleteGrantedMetadata()
			case "null":
				m["login_id"] = nil
			case "invalid":
				m["login_id"] = "broken"
			case "foreign":
				m["token"] = tokenFingerprint(rotationToken("other"))
			case "write failed":
				delete(m, "login_id")
			}
			if kind != "absent" {
				writeLoginFields(t, m)
			}
			original := saveGrantedRecord
			if kind == "write failed" {
				saveGrantedRecord = func(grantedAccessRecord) error { return os.ErrPermission }
				t.Cleanup(func() { saveGrantedRecord = original })
			}
			ts := rotationSource(t, a)
			saveGrantedRecord = original
			rotateLogin(t, a, "B", "C")
			if got, err := ts.Token(); got != nil || !errors.Is(err, ErrLoginChanged) {
				t.Fatalf("untrusted start followed multiple rotations: %v", err)
			}
		})
	}
}

// Two commands start on the same untagged record. Hold both until two
// rotations have completed, then require both to recognize the result.
func TestLoginIDProcesses(t *testing.T) {
	if os.Getenv("GWS_TEST_LOGIN_ID_CHILD") == "1" {
		a, err := LoadToken()
		if err != nil {
			t.Fatal(err)
		}
		ts := rotationSource(t, a)
		fmt.Println("ready")
		if _, err := bufio.NewReader(os.Stdin).ReadString('\n'); err != nil {
			t.Fatal(err)
		}
		if got, err := ts.Token(); err != nil || got.RefreshToken != "refresh-C" {
			t.Fatalf("rotation not recognized: %v", err)
		}
		return
	}
	a := startRotationTest(t)
	m := loginFields(t)
	delete(m, "login_id")
	writeLoginFields(t, m)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var ready, finish []func()
	for range 2 {
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestLoginIDProcesses$")
		cmd.Env = []string{"GWS_TEST_LOGIN_ID_CHILD=1", "XDG_CONFIG_HOME=" + os.Getenv("XDG_CONFIG_HOME"), "HOME=" + filepath.Dir(config.GetConfigDir())}
		in, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		ready = append(ready, func() {
			if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || line != "ready\n" {
				t.Fatalf("worker failed to start: %v", err)
			}
		})
		finish = append(finish, func() {
			if _, err := fmt.Fprintln(in, "resume"); err != nil {
				t.Fatal(err)
			}
			in.Close()
			if err := cmd.Wait(); err != nil {
				t.Errorf("worker rejected rotation: %v", err)
			}
		})
	}
	for _, wait := range ready {
		wait()
	}
	rotateLogin(t, a, "B", "C")
	for _, resume := range finish {
		resume()
	}
}
