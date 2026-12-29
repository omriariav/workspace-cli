---
name: gws-auth
version: 1.44.0
description: "Google Workspace CLI authentication setup and management. Use when users need to set up OAuth credentials, authenticate with Google APIs, or troubleshoot authentication issues. Triggers: gws auth, google workspace setup, oauth, credentials, client id, api setup."
metadata:
  short-description: Google Workspace CLI authentication
  compatibility: claude-code, codex-cli
---

# Google Workspace Auth (gws auth)

`gws auth` manages OAuth2 authentication for all Google Workspace services.

> **Disclaimer:** `gws` is not the official Google CLI. This is an independent, open-source project not endorsed by or affiliated with Google.

## Dependency Check

**Before executing any `gws` command**, verify the CLI is installed:
```bash
gws version
```

If not found, install: `go install github.com/omriariav/workspace-cli/cmd/gws@latest`

## Quick Command Reference

| Task | Command |
|------|---------|
| Check auth status | `gws auth status` |
| Login (standard scopes) | `gws auth login` |
| Login (specific services) | `gws auth login --services gmail,calendar,chat` |
| Login read-only | `gws auth login --readonly` |
| Login read-only for some services | `gws auth login --services gmail,drive --readonly` |
| Add a service to the existing login | `gws auth login --add --services tasks` |
| Use an existing access token | `GWS_ACCESS_TOKEN=<token> gws gmail list` |
| Scopes `gws auth login` requests for a command's service | `gws gmail send --show-scopes` |
| Describe a command's flags as JSON | `gws gmail send --schema` |
| Login with credentials | `gws auth login --client-id <id> --client-secret <secret>` |
| Logout (revokes token) | `gws auth logout` |

## Service-Account Modes (v1.43.0+)

Besides the default interactive OAuth flow, `gws` supports two explicit
service-account modes via `auth_mode` (`GWS_AUTH_MODE` or config file).
Modes are mutually exclusive and validated fail-closed with actionable
errors; key material is never persisted, printed, or echoed.

| Mode | Required settings | Behavior |
|------|-------------------|----------|
| `oauth` (default) | none | Interactive OAuth2 + PKCE via `gws auth login` |
| `service-account-dwd` | `service_account_key_file` (`GWS_SERVICE_ACCOUNT_KEY_FILE`) + `impersonate_user` (`GWS_IMPERSONATE_USER`) | Domain-wide delegation: the service account acts as the named Workspace user across all services |
| `service-account-app` | `service_account_key_file` | Admin-approved Google Chat app credentials; limited to `gws events` subscriptions on individual Chat spaces — every other service command is rejected |

```bash
# Domain-wide delegation (requires DWD enabled for the service account
# and the scopes authorized in the Admin console)
export GWS_AUTH_MODE=service-account-dwd
export GWS_SERVICE_ACCOUNT_KEY_FILE=~/keys/sa.json
export GWS_IMPERSONATE_USER=user@yourdomain.com
gws gmail list   # runs as the impersonated user, no login needed

# Chat app auth (events subscriptions only)
export GWS_AUTH_MODE=service-account-app
export GWS_SERVICE_ACCOUNT_KEY_FILE=~/keys/chat-app-sa.json
gws events subscriptions create --target //chat.googleapis.com/spaces/AAA ...
```

Notes:
- `gws auth login` fails fast in service-account modes (no login needed);
  `gws auth status` reports the configured mode instead of token state.
- Incomplete or mixed configuration is rejected: DWD without
  `impersonate_user`, app mode with `impersonate_user`, or OAuth mode with
  leftover service-account settings all produce clear errors.

## Least-Privilege Login

Start read-only and add write access only for the services that need it.

```bash
gws auth login --readonly                       # all services unless configured
gws auth login --services gmail,drive --readonly  # read-only, two services
gws auth login --add --services gmail           # add standard Gmail write access
```

- `--readonly` requests read-only scopes for the selected services. Commands
  that need a missing write scope fail with an insufficient-scope error
  (exit code 3). Check the error for a hint about the required access.
- Read scopes can still authorize Workspace Events subscriptions. With
  read-only `events` access, you can create, update, renew, reactivate and
  delete Chat and Meet subscriptions. A full `events` login requests
  `drive.metadata` for Drive. Google also accepts `drive.readonly` for
  file and permission events, so a read-only `drive` login can authorize
  those subscriptions even if you omit `events`.
  For Meet, a read-only `events` login requests `meetings.space.readonly`.
  A full `events` login also requests `meetings.space.created`.
  `--meet-created-scope` selects that scope for spaces the app created.
  With OAuth, `gws` reuses the existing token. Either Meet scope can
  authorize subscriptions for spaces it covers.
  Omitting `events` alone can still allow Chat subscriptions because
  `chat` requests the same Chat read scopes.
- `--add` requires `--services` or a configured `services` list. It requests
  the existing scopes again alongside the new ones, so `--add --readonly`
  preserves existing write access. Without `--add`, a login replaces the
  stored grant.
- `--add` rejects a different Google account or the loss of any previous
  scope except `openid`. To switch accounts, run `gws auth logout` first.
  Every login requires a new refresh token and rejects unrequested scopes
  except for identity scopes. A rejected login leaves the previous grant intact.
- To reduce access, run `gws auth logout` before logging in with narrower
  options. If logout reports `"revoked": false`, the local credentials are
  gone but the old grant may still be active. Remove it at
  https://myaccount.google.com/permissions before relying on the new limits.
- `gws auth login` records the scopes Google grants. If the response omits
  the scope list, `gws` uses the scopes requested in that login.
  `gws auth status` reflects any scopes you declined at consent. It reports
  per-service access as `full`, `readonly`,
  `partial` (incomplete access including a write scope) or
  `partial-readonly` (only some read scopes).
- Both commands report `read_only: true` only when the scope list is
  nonempty and every scope is either a known read-only scope or an identity
  scope (`openid`, `email` or `profile`, including the full userinfo URLs).
  A write scope or an unknown scope makes it `false`, even if every listed
  service is read-only. If a stored login has service levels but no scope
  list, `auth status` reports `read_only: false`. If both are missing,
  it omits `read_only`.

### Permanent Gmail deletion

Prefer `gws gmail trash` or `gws gmail trash-thread` for recoverable deletion.
Only if the user explicitly wants permanent deletion, explain that
`gmail delete`, `delete-thread` and `batch-delete` require
`https://mail.google.com/`. [Google classifies it as restricted](https://developers.google.com/workspace/gmail/api/auth/scopes).
It gives full access to the mailbox, including reading, sending and
permanently deleting mail. Ask before requesting it.

`gws auth login --add --services gmail --full-mailbox` keeps existing grants
and requests both full mailbox access and the standard Gmail scopes.
For a read-only Gmail user, approving these adds permission to send mail,
modify messages and manage Gmail settings. Standard login excludes full
mailbox access. Once granted, `--add` preserves it even when adding a
read-only service. Login warns
if the user declines. Check `full_mailbox` in the login result or
`gws auth status` when scopes are recorded. Gmail's `full` service level
alone covers only the standard scopes.

## External Access Token

If another system already manages Google OAuth tokens (CI, a secrets broker,
a domain-wide-delegation token service), hand the token to `gws` directly:

```bash
export GWS_ACCESS_TOKEN="$(my-token-broker)"
gws calendar events --days 1
```

- The token takes precedence over the stored login and over the
  service-account modes. No login is needed.
- `gws` uses it as-is: it is never refreshed, stored, or printed. An expired
  or under-scoped token surfaces the API error (exit code 3).
- The token must carry the scopes the command needs. `--show-scopes`
  lists what `gws auth login` requests for the command's whole service
  (plus any known endpoint-specific scope); it does not inspect the token
  and is not the minimum for that one command. A default
  `gcloud auth print-access-token` token, for example, has no Workspace
  scopes.
- `gws auth logout` refuses to run while an external token is set: it
  acts on the stored login, which may be a different account.
- The token is read only from the environment variable or the flag,
  never from `config.yaml`.
- A token that is supplied but empty (`GWS_ACCESS_TOKEN=""`, or
  `--access-token ""`) is an error: gws never falls back to the stored
  login in that case. Unset the variable to use the stored login.
- Local caches belong to the stored login: with an external token,
  `chat build-cache`, `chat find-group` and `chat find-space` refuse to
  run, and `chat members` does not use the local name cache or the People
  lookup that fills it: members come back as Chat reports them, so some
  may lack `display_name` / `email`.
- Session context hooks (`gws hooks`) never use it, and while it is set
  they add no Workspace context at all: that context is gathered and
  cached with the stored login, which may be a different account.
- `--access-token <token>` also works, but a flag value is visible in process
  listings and shell history — prefer the environment variable.

## Token Refresh Needs a Writable Config Directory

An expired stored token is refreshed under a lock file in the gws config
directory (`~/.config/gws`). If that lock cannot be created (read-only or
full directory), gws does not refresh and the command fails with "the
login lock is unavailable": refreshing without it could invalidate the
stored login for other gws processes. Make the directory writable, or
supply a token with `GWS_ACCESS_TOKEN`. Logging in again does not help.

The no-concurrent-refresh guarantee holds between gws binaries of this
version or later. An older binary sharing the same config directory
refreshes without the lock, so upgrade every copy that uses it.

## Inspecting Commands Without Running Them

Two global flags print JSON and exit without calling any Google API and
without needing credentials:

```bash
gws drive share --schema        # flags (name, type, default, required), usage, subcommands
gws drive share --show-scopes   # full and read-only scopes of the command's service
```

`--schema` also shows whether the confirmation gate covers a command:
`"sensitive": true` (with an `effect`) when it always does, and
`"sensitive_when": {"flag": "...", "effect": "..."}` when it does only if
that flag is used. If only certain values of the flag trigger it, they are
listed as `"values"` (for example `["TRASH", "SPAM"]` for
`gmail label --add`); any other value runs without confirmation. Where it
depends on the payload instead, the shape is
`"sensitive_when": {"flags": ["..."], "condition": "...", "effect": "..."}`
(for example `sheets write`, when a cell value is an empty string). Scope
output is per service, not per command.

## Confirmation Gate for Sensitive Commands

Off by default. When turned on, commands that send messages, change sharing,
or delete data ask for approval before they run.

```bash
export GWS_CONFIRM_SENSITIVE=1     # or confirm_sensitive: true in config.yaml
gws gmail send --to a@example.com --subject Hi --body Hello
# stderr: About to run: gws gmail send --body "Hello" --subject "Hi" --to "a@example.com"
#         gws gmail send sends an email. Proceed? [y/N]:
```

- Accepted values are `1`/`true`/`yes`/`on` and `0`/`false`/`no`/`off`
  (any case). If the setting is anything else (a typo, an empty value),
  or the config file exists but cannot be read or parsed, gws cannot tell
  whether the gate is on: sensitive commands are then refused until the
  setting or file is fixed, or `--yes` is given.
- In a terminal, the prompt is written to stderr and reads `y`/`n` from stdin.
- Without a terminal (agents, scripts), the command fails with
  `confirmation required` instead of hanging. **Ask the user for explicit
  approval, then re-run the same command with `--yes`.** Never add `--yes`
  on your own initiative.
- Covered by name: every command that starts with `delete`, `trash`,
  `remove`, `clear`, `empty` or `batch-delete`, in any service (including
  content deletes such as `docs delete-table-row` or `sheets clear`).
- Covered when a flag is used: `drive update --trashed`, `chat setup-space
  --members`, `calendar create --attendees`, `calendar update
  --add-attendees`, `calendar rsvp --message`, `drive approve` / `decline` / `cancel-approval --message`, `forms update --file`, `drive resolve-comment --content` and
  `drive unresolve-comment --content`, Drive commands given a
  destination folder (`drive upload --folder`, `drive create-folder --parent`), and `gmail label --add` / `gmail
  batch-modify --add-labels` when the labels include `TRASH` or `SPAM`, and
  `docs replace`, `slides replace-text` and `sheets find-replace` when
  `--replace` is empty, and `docs replace-named-range` when `--text` is
  empty (that deletes every match), and `sheets write` / `sheets
  batch-write` when a cell value is an empty string (that clears the
  cell; a JSON `null` leaves the cell as it is and needs no confirmation).
- Covered explicitly: `docs replace-content` (replaces the whole document
  body); `sheets merge` (discards every value in the range except the upper-left one); `sheets copy-to` (copies a sheet into another spreadsheet); `events subscriptions create`, `reactivate`, `renew` and
  `update` (start, resume, extend or change delivery of events to a
  Pub/Sub topic); `auth logout` (revokes the stored login); commands that send (Gmail `send`, `reply`, `forward`,
  `send-draft`; Chat `send`, `upload`) and commands that change access (Calendar
  `share`, `unshare`, `update-acl`, `unsubscribe`, `move`; Drive `share`, `unshare`,
  `update-permission`, `move`, `copy`, `convert`, `add-comment`, `reply`,
  `comment-approval`,
  `start-approval`, `reassign-approval`; Chat
  `add-member`, `update-member`); Chat `react` and `unreact`.
- Not covered: creating or editing content, `untrash`, and responding to
  a Drive approval (`approve`, `decline`, `cancel-approval`).
- To check before running: `gws <command> --schema` shows
  `"sensitive": true` for a command that always needs confirmation, and
  `"sensitive_when"` naming the flag for one that needs it only when that
  flag is used (for example `calendar create` with `--attendees`). Check
  both fields.

## First-Time Setup

If you haven't set up Google Cloud credentials yet, see the detailed setup guide:
**[Setup Guide](references/setup-guide.md)**

Quick summary:
1. Create a Google Cloud project
2. Enable the required Workspace APIs
3. Create OAuth 2.0 credentials (Desktop app type)
4. Set credentials via environment variables or config file
5. Run `gws auth login`

## Detailed Usage

### status — Check authentication status

```bash
gws auth status
```

Shows whether you're authenticated, the current user email, and token expiry info.

### login — Authenticate with Google

```bash
gws auth login [flags]
```

**Flags:**
- `--client-id string` — OAuth client ID (overrides env/config)
- `--client-secret string` — OAuth client secret (overrides env/config)
- `--services string` — Comma-separated services to authorize (e.g. `gmail,calendar,chat`). Defaults to the configured services or all services.
- `--full-mailbox` — Request restricted full mailbox access. Requires Gmail in the selected services and conflicts with `--readonly`.
- `--readonly` — Request only read-only scopes for the selected services
- `--add` — Add the selected services to the existing authorization instead of replacing it

Opens a browser for Google OAuth consent. The token is stored at `~/.config/gws/token.json`.

**Available services:** gmail, calendar, drive, docs, sheets, slides, tasks, chat, forms, contacts

**Credential sources (in priority order):**
1. Command-line flags (`--client-id`, `--client-secret`)
2. Environment variables (`GWS_CLIENT_ID`, `GWS_CLIENT_SECRET`)
3. Config file (`~/.config/gws/config.yaml`)

### logout — Remove stored credentials

```bash
gws auth logout
```

Revokes the token server-side with Google, then deletes the local token at `~/.config/gws/token.json`.

## Configuration

### Environment Variables

```bash
export GWS_CLIENT_ID="your-client-id.apps.googleusercontent.com"
export GWS_CLIENT_SECRET="your-client-secret"
```

### Config File (`~/.config/gws/config.yaml`)

```yaml
client_id: "your-client-id.apps.googleusercontent.com"
client_secret: "your-client-secret"
services:
  - gmail
  - calendar
  - chat
```

## Token Management

- Token stored at: `~/.config/gws/token.json` (atomic writes, file-locked)
- Granted services tracked in: `~/.config/gws/granted_services.json`; per-service access level, tied to the stored token, in `~/.config/gws/granted_access.json`
- Access tokens auto-refresh when expired. Every `gws auth login` stores the new refresh token Google returns and never reuses the previous one; if Google returns none, the login is rejected and the stored authorization is left unchanged
- Scoped login: use `--services` to request only needed scopes (smaller consent screen)
- Default services can be set in config.yaml: `services: [gmail, calendar, chat]`
- To add more scopes, run `gws auth login --add --services drive` (or re-run the full list without `--add`)
- Logout revokes the token server-side before deleting locally

## Tips for AI Agents

- Always check `gws auth status` before running any gws command to verify authentication
- Prefer `gws auth login --readonly` for tasks that only read data; ask the user before requesting write access
- If a command fails with `confirmation required`, ask the user to approve the action, then re-run it with `--yes`
- Use `--schema` and `--show-scopes` to learn a command's flags and scopes instead of guessing
- If auth fails, guide users to the setup guide at `references/setup-guide.md`
- Credentials should NEVER be committed to version control or output in logs
- The OAuth flow opens a browser — this requires a desktop environment or manual URL handling
- Token refresh is automatic; if a command fails with auth errors, try `gws auth logout` then `gws auth login`
