package client

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/omriariav/workspace-cli/internal/auth"
	"github.com/omriariav/workspace-cli/internal/config"
	"github.com/spf13/viper"
	"golang.org/x/oauth2"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/option"
)

func TestRateLimitUnset(t *testing.T) {
	useTestLimit(t, "5/s")
	if err := ConfigureRateLimit("", false); err != nil {
		t.Fatal(err)
	}
	ts := oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "test-only"})
	build := func(_ context.Context, opts ...option.ClientOption) (*struct{}, error) {
		if len(opts) != 1 || !reflect.DeepEqual(opts[0], option.WithTokenSource(ts)) {
			t.Fatal("expected only the original token source option")
		}
		return &struct{}{}, nil
	}
	if svc, err := newService(t.Context(), ts, build); err != nil || svc == nil {
		t.Fatal("could not construct unlimited service")
	}
}

func TestRateLimitFactoryAuth(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	for _, mode := range []string{auth.AuthModeOAuth, "external", auth.AuthModeDWD, auth.AuthModeApp} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("XDG_CONFIG_HOME", dir)
			t.Setenv(config.AccessTokenEnv, "")
			if err := os.Unsetenv(config.AccessTokenEnv); err != nil {
				t.Fatal(err)
			}
			v := viper.GetViper()
			saved := *v
			*v = *viper.New()
			t.Cleanup(func() { *v = saved })
			useTestLimit(t, "50/s")
			const scope = "https://www.googleapis.com/auth/chat.app.messages.readonly"
			const user = "delegated@example.invalid"
			var mint, api atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/token" {
					mint.Add(1)
					if r.Header.Get("Authorization") != "" {
						t.Error("API authorization reached token endpoint")
					}
					parts := strings.Split(r.FormValue("assertion"), ".")
					if len(parts) != 3 {
						t.Error("missing service-account assertion")
						w.WriteHeader(400)
						return
					}
					raw, err := base64.RawURLEncoding.DecodeString(parts[1])
					var claims struct{ Sub, Scope string }
					if err != nil || json.Unmarshal(raw, &claims) != nil {
						t.Error("invalid assertion claims")
					}
					if mode == auth.AuthModeApp && (claims.Sub != "" || claims.Scope != scope) {
						t.Error("app subject or scopes changed")
					}
					if mode == auth.AuthModeDWD && claims.Sub != user {
						t.Error("delegated subject lost")
					}
					fmt.Fprintf(w, `{"access_token":"%s-test","token_type":"Bearer","expires_in":3600}`, mode)
					return
				}
				api.Add(1)
				if r.Header.Get("Authorization") != "Bearer "+mode+"-test" {
					t.Error("wrong API credentials")
				}
				if !strings.Contains(r.UserAgent(), googleapi.UserAgent) {
					t.Error("Google user agent lost")
				}
				io.WriteString(w, "{}")
			}))
			defer server.Close()

			switch mode {
			case "external":
				t.Setenv(config.AccessTokenEnv, mode+"-test")
			case auth.AuthModeOAuth:
				v.Set(config.KeyClientID, "test-id")
				v.Set(config.KeyClientSecret, "test-secret")
				if err := auth.SaveToken(&oauth2.Token{AccessToken: mode + "-test", RefreshToken: "test-only", Expiry: time.Now().Add(time.Hour)}); err != nil {
					t.Fatal(err)
				}
			default:
				path := filepath.Join(dir, "key.json")
				data, err := json.Marshal(map[string]string{"type": "service_account", "client_email": "app@example.invalid", "private_key": string(keyPEM), "token_uri": server.URL + "/token"})
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, data, 0600); err != nil {
					t.Fatal(err)
				}
				v.Set(config.KeyAuthMode, mode)
				v.Set(config.KeyServiceAccountKey, path)
				if mode == auth.AuthModeDWD {
					v.Set(config.KeyImpersonateUser, user)
				}
			}
			f, err := NewFactory(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if mode == auth.AuthModeApp {
				if _, err := f.Gmail(); err == nil {
					t.Fatal("app mode unexpectedly allowed Gmail")
				}
			} else {
				g, err := f.Gmail()
				if err != nil {
					t.Fatal(err)
				}
				g.BasePath = server.URL + "/"
				if _, err := g.Users.Threads.List("me").Do(); err != nil {
					t.Fatal(err)
				}
			}
			// Events uses a different token source in both service-account modes.
			limit := processLimit.Load()
			first := limit.next
			f2, err := NewFactory(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			events, err := f2.WorkspaceEvents([]string{scope})
			if err != nil {
				t.Fatal(err)
			}
			events.BasePath = server.URL + "/"
			if _, err := events.Subscriptions.List().Do(); err != nil {
				t.Fatal(err)
			}
			if limit.next.IsZero() {
				t.Fatal("Events bypassed the limiter")
			}
			if mode != auth.AuthModeApp && (first.IsZero() || limit.next.Sub(first) < limit.interval) {
				t.Fatal("factories did not share spacing")
			}
			wantAPI, wantMint := int32(2), int32(0)
			if mode == auth.AuthModeApp {
				wantAPI, wantMint = 1, 1
			}
			if mode == auth.AuthModeDWD {
				wantMint = 2
			}
			if api.Load() != wantAPI || mint.Load() != wantMint {
				t.Errorf("API calls %d, token exchanges %d", api.Load(), mint.Load())
			}
		})
	}
}
