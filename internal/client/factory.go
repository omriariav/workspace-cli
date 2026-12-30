package client

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/omriariav/workspace-cli/internal/auth"
	"github.com/omriariav/workspace-cli/internal/config"
	"golang.org/x/oauth2"
	admin "google.golang.org/api/admin/directory/v1"
	"google.golang.org/api/calendar/v3"
	"google.golang.org/api/chat/v1"
	"google.golang.org/api/docs/v1"
	"google.golang.org/api/drive/v3"
	driveactivity "google.golang.org/api/driveactivity/v2"
	"google.golang.org/api/forms/v1"
	"google.golang.org/api/gmail/v1"
	"google.golang.org/api/keep/v1"
	"google.golang.org/api/option"
	"google.golang.org/api/option/internaloption"
	"google.golang.org/api/people/v1"
	"google.golang.org/api/sheets/v4"
	"google.golang.org/api/slides/v1"
	"google.golang.org/api/tasks/v1"
	htransport "google.golang.org/api/transport/http"
	workspaceevents "google.golang.org/api/workspaceevents/v1"
)

// Factory provides lazy-initialized Google API service clients.
type Factory struct {
	mu              sync.Mutex
	ctx             context.Context
	authMode        *auth.AuthModeConfig
	tokenSource     oauth2.TokenSource
	grantedServices []string        // services granted at login time
	grantedScopes   []string        // exact scopes granted at login time, when recorded
	scopeWarned     map[string]bool // track warnings to avoid repeats

	gmail         *gmail.Service
	calendar      *calendar.Service
	drive         *drive.Service
	docs          *docs.Service
	sheets        *sheets.Service
	slides        *slides.Service
	tasks         *tasks.Service
	chat          *chat.Service
	forms         *forms.Service
	people        *people.Service
	admin         *admin.Service
	keep          *keep.Service
	driveActivity *driveactivity.Service
}

// NewFactory creates a new client factory. The token source depends on the
// configured auth mode: the default OAuth flow reuses the stored user token,
// while the service-account modes mint credentials from the configured JSON
// key (with the DWD mode impersonating the configured Workspace user).
func NewFactory(ctx context.Context) (*Factory, error) {
	// An externally managed access token takes precedence over every other
	// credential source. It is used as-is: never refreshed, never stored.
	// One that was supplied but is empty is an error, never a reason to
	// fall back to a different identity.
	if err := config.CheckAccessToken(); err != nil {
		return nil, err
	}
	if tok := config.GetAccessToken(); tok != "" {
		return &Factory{
			ctx:         ctx,
			authMode:    &auth.AuthModeConfig{Mode: auth.AuthModeOAuth},
			tokenSource: oauth2.StaticTokenSource(&oauth2.Token{AccessToken: tok}),
			scopeWarned: make(map[string]bool),
		}, nil
	}

	modeCfg, err := auth.ResolveAuthMode(
		config.GetAuthMode(),
		config.GetServiceAccountKeyFile(),
		config.GetImpersonateUser(),
	)
	if err != nil {
		return nil, err
	}

	if modeCfg.Mode == auth.AuthModeApp {
		// App mode never pre-mints credentials: only the Workspace Events
		// surface may request a token, scoped exactly to the granular
		// chat.app scopes its subscription class needs. Every other
		// service getter is rejected via requireUserAuth.
		return &Factory{
			ctx:         ctx,
			authMode:    modeCfg,
			scopeWarned: make(map[string]bool),
		}, nil
	}

	if modeCfg.Mode == auth.AuthModeDWD {
		ts, err := auth.ServiceAccountTokenSource(ctx, modeCfg, serviceAccountScopes(modeCfg))
		if err != nil {
			return nil, err
		}
		return &Factory{
			ctx:         ctx,
			authMode:    modeCfg,
			tokenSource: ts,
			scopeWarned: make(map[string]bool),
		}, nil
	}

	token, err := auth.LoadToken()
	if err != nil {
		return nil, err
	}

	clientID := config.GetClientID()
	clientSecret := config.GetClientSecret()

	if clientID == "" || clientSecret == "" {
		return nil, fmt.Errorf("missing OAuth credentials")
	}

	// The command at hand still works if a refresh cannot be saved, but if
	// the refresh token was rotated the stored login may stop working, so
	// say so. The error is a file or lock error and carries no credential.
	warnSaveFailed := func(saveErr error) {
		fmt.Fprintf(os.Stderr, "Warning: the refreshed login could not be saved (%v); if later commands fail to authenticate, run `gws auth login` again\n", saveErr)
	}

	// Track the login before the initial refresh as well as later ones.
	ts := auth.GuardedTokenSource(ctx, clientID, clientSecret, token, warnSaveFailed)
	token, err = ts.Token()
	if errors.Is(err, auth.ErrLoginChanged) || errors.Is(err, auth.ErrLoginRemoved) || errors.Is(err, auth.ErrRefreshBusy) || errors.Is(err, auth.ErrRefreshLockUnavailable) {
		// Not "run gws auth login": the stored login is fine, and logging
		// in again would not help.
		return nil, err
	}
	if err != nil {
		return nil, fmt.Errorf("token expired, run: gws auth login")
	}

	return &Factory{
		ctx:         ctx,
		authMode:    modeCfg,
		tokenSource: ts,
		// Read for the token this factory actually uses, not whatever is
		// on disk by now.
		grantedServices: auth.GrantedServicesFor(token),
		grantedScopes:   auth.LoadGrantedScopesFor(token),
		scopeWarned:     make(map[string]bool),
	}, nil
}

// serviceAccountScopes returns the scopes a DWD token source is minted
// with. DWD acts as a user, so it follows the same service-based scope
// resolution as an OAuth login (config `services` list, or all services).
func serviceAccountScopes(modeCfg *auth.AuthModeConfig) []string {
	if services := config.GetServices(); len(services) > 0 {
		return auth.ScopesForServices(services)
	}
	return auth.AllScopes
}

// requireUserAuth rejects service access under service-account-app mode.
// App credentials are limited to Workspace Events subscriptions on
// individual Chat spaces; every regular service client needs user
// credentials (OAuth or DWD impersonation).
func (f *Factory) requireUserAuth(service string) error {
	if f.authMode != nil && f.authMode.Mode == auth.AuthModeApp {
		return fmt.Errorf("%s is not available with auth_mode %q: Chat app credentials only support `gws events` subscriptions on individual Chat spaces; use auth_mode %q or the default OAuth login for %s",
			service, auth.AuthModeApp, auth.AuthModeDWD, service)
	}
	return nil
}

// AuthMode returns the resolved authentication mode config for this factory.
func (f *Factory) AuthMode() *auth.AuthModeConfig {
	return f.authMode
}

// TokenSource exposes the factory's token source so commands can construct
// clients for services not cached on the factory.
func (f *Factory) TokenSource() oauth2.TokenSource {
	return f.tokenSource
}

// serviceAliases maps every accepted alias for a service to its canonical
// name. Aliases share the same OAuth scope set in auth.ServiceScopes — see
// `people` ↔ `contacts` (both surface the People API).
var serviceAliases = map[string]string{
	"contacts": "contacts",
	"people":   "contacts",
}

// checkServiceScopes checks if the required service was granted during login.
// Prints a warning to stderr if the service was not included in the scoped login.
// Treats `people` and `contacts` (and any other entry in serviceAliases) as
// equivalent — a login with one grants the other.
func (f *Factory) checkServiceScopes(service string) {
	if len(f.grantedServices) == 0 {
		return // Full auth or no metadata — skip check
	}

	canonical := canonicalService(service)
	for _, s := range f.grantedServices {
		if canonicalService(s) == canonical {
			return // Granted (directly or via alias)
		}
	}

	// Scopes are shared between services (events and chat, people and
	// contacts), so a service that was never named at login can still be
	// partly usable. If the token holds any of this service's scopes, do
	// not claim it lacks permission; a real gap surfaces as the API's own
	// insufficient-scope error.
	if f.holdsAnyScopeOf(canonical) || f.holdsAnyScopeOf(service) {
		return
	}

	// Only warn once per service per session
	if f.scopeWarned[service] {
		return
	}
	f.scopeWarned[service] = true

	// Suggest adding just the missing service, so following the hint
	// neither replaces the stored authorization nor widens other
	// services, and offer the read-only variant.
	fmt.Fprintf(os.Stderr, "%s requires additional permissions. Add it with:\n  gws auth login --add --services %s\n(append --readonly if read-only access is enough)\n",
		service, service)
}

// holdsAnyScopeOf reports whether the recorded grant includes at least one
// of the service's own scopes (full or read-only). The userinfo scopes
// every login carries do not count.
func (f *Factory) holdsAnyScopeOf(service string) bool {
	if len(f.grantedScopes) == 0 {
		return false
	}
	held := make(map[string]bool, len(f.grantedScopes))
	for _, s := range f.grantedScopes {
		held[s] = true
	}
	one := []string{service}
	for _, s := range append(auth.ScopesForServices(one), auth.ReadOnlyScopesForServices(one)...) {
		if held[s] && !strings.Contains(s, "/auth/userinfo.") {
			return true
		}
	}
	return false
}

// canonicalService returns the canonical name for a service, resolving any
// alias (e.g. "people" → "contacts"). Unknown services pass through.
func canonicalService(s string) string {
	if c, ok := serviceAliases[s]; ok {
		return c
	}
	return s
}

// newService preserves the generated client's normal setup when unlimited.
// WithHTTPClient overrides WithTokenSource, so build the signed transport
// first using the same Google auth stack as the generated services.
func newService[S any](ctx context.Context, ts oauth2.TokenSource, build func(context.Context, ...option.ClientOption) (*S, error)) (*S, error) {
	authOpt := option.WithTokenSource(ts)
	limit := processLimit.Load()
	if limit == nil {
		return build(ctx, authOpt)
	}
	c, _, err := htransport.NewClient(ctx, authOpt, internaloption.EnableNewAuthLibrary())
	if err != nil {
		return nil, err
	}
	c.Transport = &limitedTransport{limit: limit, base: c.Transport, signed: true}
	return build(ctx, option.WithHTTPClient(c))
}

// Gmail returns the Gmail service client.
func (f *Factory) Gmail() (*gmail.Service, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if err := f.requireUserAuth("gmail"); err != nil {
		return nil, err
	}
	f.checkServiceScopes("gmail")

	if f.gmail != nil {
		return f.gmail, nil
	}

	svc, err := newService(f.ctx, f.tokenSource, gmail.NewService)
	if err != nil {
		return nil, fmt.Errorf("failed to create Gmail client: %w", err)
	}

	f.gmail = svc
	return svc, nil
}

// Calendar returns the Calendar service client.
func (f *Factory) Calendar() (*calendar.Service, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if err := f.requireUserAuth("calendar"); err != nil {
		return nil, err
	}
	f.checkServiceScopes("calendar")

	if f.calendar != nil {
		return f.calendar, nil
	}

	svc, err := newService(f.ctx, f.tokenSource, calendar.NewService)
	if err != nil {
		return nil, fmt.Errorf("failed to create Calendar client: %w", err)
	}

	f.calendar = svc
	return svc, nil
}

// Drive returns the Drive service client.
func (f *Factory) Drive() (*drive.Service, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if err := f.requireUserAuth("drive"); err != nil {
		return nil, err
	}
	f.checkServiceScopes("drive")

	if f.drive != nil {
		return f.drive, nil
	}

	svc, err := newService(f.ctx, f.tokenSource, drive.NewService)
	if err != nil {
		return nil, fmt.Errorf("failed to create Drive client: %w", err)
	}

	f.drive = svc
	return svc, nil
}

// Docs returns the Docs service client.
func (f *Factory) Docs() (*docs.Service, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if err := f.requireUserAuth("docs"); err != nil {
		return nil, err
	}
	f.checkServiceScopes("docs")

	if f.docs != nil {
		return f.docs, nil
	}

	svc, err := newService(f.ctx, f.tokenSource, docs.NewService)
	if err != nil {
		return nil, fmt.Errorf("failed to create Docs client: %w", err)
	}

	f.docs = svc
	return svc, nil
}

// Sheets returns the Sheets service client.
func (f *Factory) Sheets() (*sheets.Service, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if err := f.requireUserAuth("sheets"); err != nil {
		return nil, err
	}
	f.checkServiceScopes("sheets")

	if f.sheets != nil {
		return f.sheets, nil
	}

	svc, err := newService(f.ctx, f.tokenSource, sheets.NewService)
	if err != nil {
		return nil, fmt.Errorf("failed to create Sheets client: %w", err)
	}

	f.sheets = svc
	return svc, nil
}

// Slides returns the Slides service client.
func (f *Factory) Slides() (*slides.Service, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if err := f.requireUserAuth("slides"); err != nil {
		return nil, err
	}
	f.checkServiceScopes("slides")

	if f.slides != nil {
		return f.slides, nil
	}

	svc, err := newService(f.ctx, f.tokenSource, slides.NewService)
	if err != nil {
		return nil, fmt.Errorf("failed to create Slides client: %w", err)
	}

	f.slides = svc
	return svc, nil
}

// Tasks returns the Tasks service client.
func (f *Factory) Tasks() (*tasks.Service, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if err := f.requireUserAuth("tasks"); err != nil {
		return nil, err
	}
	f.checkServiceScopes("tasks")

	if f.tasks != nil {
		return f.tasks, nil
	}

	svc, err := newService(f.ctx, f.tokenSource, tasks.NewService)
	if err != nil {
		return nil, fmt.Errorf("failed to create Tasks client: %w", err)
	}

	f.tasks = svc
	return svc, nil
}

// Chat returns the Chat service client.
func (f *Factory) Chat() (*chat.Service, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if err := f.requireUserAuth("chat"); err != nil {
		return nil, err
	}
	f.checkServiceScopes("chat")

	if f.chat != nil {
		return f.chat, nil
	}

	svc, err := newService(f.ctx, f.tokenSource, chat.NewService)
	if err != nil {
		return nil, fmt.Errorf("failed to create Chat client: %w", err)
	}

	f.chat = svc
	return svc, nil
}

// Forms returns the Forms service client.
func (f *Factory) Forms() (*forms.Service, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if err := f.requireUserAuth("forms"); err != nil {
		return nil, err
	}
	f.checkServiceScopes("forms")

	if f.forms != nil {
		return f.forms, nil
	}

	svc, err := newService(f.ctx, f.tokenSource, forms.NewService)
	if err != nil {
		return nil, fmt.Errorf("failed to create Forms client: %w", err)
	}

	f.forms = svc
	return svc, nil
}

// Admin returns the Admin Directory API service client.
func (f *Factory) Admin() (*admin.Service, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if err := f.requireUserAuth("groups"); err != nil {
		return nil, err
	}
	f.checkServiceScopes("groups")

	if f.admin != nil {
		return f.admin, nil
	}

	svc, err := newService(f.ctx, f.tokenSource, admin.NewService)
	if err != nil {
		return nil, fmt.Errorf("failed to create Admin Directory client: %w", err)
	}

	f.admin = svc
	return svc, nil
}

// Keep returns the Keep API service client.
func (f *Factory) Keep() (*keep.Service, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if err := f.requireUserAuth("keep"); err != nil {
		return nil, err
	}
	f.checkServiceScopes("keep")

	if f.keep != nil {
		return f.keep, nil
	}

	svc, err := newService(f.ctx, f.tokenSource, keep.NewService)
	if err != nil {
		return nil, fmt.Errorf("failed to create Keep client: %w", err)
	}

	f.keep = svc
	return svc, nil
}

// DriveActivity returns the Drive Activity API v2 service client.
func (f *Factory) DriveActivity() (*driveactivity.Service, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if err := f.requireUserAuth("driveactivity"); err != nil {
		return nil, err
	}
	f.checkServiceScopes("driveactivity")

	if f.driveActivity != nil {
		return f.driveActivity, nil
	}

	svc, err := newService(f.ctx, f.tokenSource, driveactivity.NewService)
	if err != nil {
		return nil, fmt.Errorf("failed to create Drive Activity client: %w", err)
	}

	f.driveActivity = svc
	return svc, nil
}

// People returns the People API service client. Used by Contacts commands
// and any path that needs the directory/contacts scopes.
func (f *Factory) People() (*people.Service, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if err := f.requireUserAuth("contacts"); err != nil {
		return nil, err
	}
	f.checkServiceScopes("contacts")

	return f.peopleLocked()
}

// PeopleProfile returns the People API service client for profile-only paths
// (e.g. self-identity lookups via people/me) that work with the userinfo
// scope and do not require the contacts scope. This avoids printing a
// misleading "requires contacts" warning to users who authenticated with a
// scoped login that omitted contacts.
func (f *Factory) PeopleProfile() (*people.Service, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.requireUserAuth("people"); err != nil {
		return nil, err
	}
	return f.peopleLocked()
}

// peopleLocked builds (or returns the cached) People service. Caller must
// hold f.mu.
func (f *Factory) peopleLocked() (*people.Service, error) {
	if f.people != nil {
		return f.people, nil
	}
	svc, err := newService(f.ctx, f.tokenSource, people.NewService)
	if err != nil {
		return nil, fmt.Errorf("failed to create People client: %w", err)
	}
	f.people = svc
	return svc, nil
}

// WorkspaceEvents returns a Workspace Events API client. In the
// service-account modes a dedicated token source is minted with exactly the
// provided least-privilege scopes (computed by the events command from the
// subscription class); the default OAuth mode reuses the stored user token,
// whose scopes were granted at login. Not cached: scopes vary per call.
func (f *Factory) WorkspaceEvents(scopes []string) (*workspaceevents.Service, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.authMode != nil && f.authMode.Mode != auth.AuthModeOAuth {
		ts, err := auth.ServiceAccountTokenSource(f.ctx, f.authMode, scopes)
		if err != nil {
			return nil, err
		}
		svc, err := newService(f.ctx, ts, workspaceevents.NewService)
		if err != nil {
			return nil, fmt.Errorf("failed to create Workspace Events client: %w", err)
		}
		return svc, nil
	}

	f.checkServiceScopes("events")

	svc, err := newService(f.ctx, f.tokenSource, workspaceevents.NewService)
	if err != nil {
		return nil, fmt.Errorf("failed to create Workspace Events client: %w", err)
	}
	return svc, nil
}
