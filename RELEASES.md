# Releases

## v1.48.0

**Filter JSON output with `--jq` or `--template`**

- **Output filters** ([#261](https://github.com/omriariav/workspace-cli/pull/261), completes [#117](https://github.com/omriariav/workspace-cli/issues/117)). Filter command output with `--jq` or `--template`. Wrong syntax or an empty filter stops before any call to Google. When a filter fails on the data, the error says whether the command itself had already run.

**Upgrade notes**

- `--jq` and `--template` are new global flags. Use one at a time. Commands without them print as before. There are no new permissions.

## v1.47.1

**Google's rule for AI agents, and clearer skills**

- **Google's rule for AI agents** ([#259](https://github.com/omriariav/workspace-cli/pull/259)). Starting February 1, 2027, Google requires external AI agents to access Workspace data through Google's Workspace MCP servers or its [official CLI, `gwscli`](https://developers.google.com/workspace/guides/workspace-cli). This project's `gws` calls Workspace APIs directly, including when agents run it through the Claude Code or Codex plugin. The skills and hooks work as before. Read [Google Workspace access for AI agents](https://github.com/omriariav/workspace-cli#google-workspace-access-for-ai-agents) in the README. Check [Google's terms](https://workspace.google.com/terms/ai-tools) and [overview](https://developers.google.com/workspace/tools-safety) to decide whether the internal-use exception applies to your setup.
- **Skills** ([#258](https://github.com/omriariav/workspace-cli/pull/258)). The command references explain how `--rate-limit` spaces requests within one process, and the Search skill explains when to retry or wait for a quota reset. The Slides skill lists the invalid `--from` and `--to` ranges that make `update-text-style` and `update-paragraph-style` exit with code 2 before calling Slides.

**Upgrade notes**

- No commands, flags or permissions changed.

## v1.47.0

**Request spacing, clear quota errors and correct Slides ranges**

- **Request spacing** ([#256](https://github.com/omriariav/workspace-cli/pull/256), completes [#215](https://github.com/omriariav/workspace-cli/issues/215)). The new global `--rate-limit` flag spaces Google API requests, for example `gws gmail list --all --rate-limit 5/s`. It takes a positive whole number as `N/s` or `N/m`. Pages, lookups, parallel requests and retries all count, and so does `gws search`. Sign-in, token refresh, update checks and downloads from other hosts do not. Each `gws` process has its own limit. The flag is off by default.
- **Rate limit and quota errors** ([#255](https://github.com/omriariav/workspace-cli/pull/255), part of [#215](https://github.com/omriariav/workspace-cli/issues/215)). `gws` now tells a rate limit and an exhausted quota apart from a login problem. Errors on stderr add `error_type`. It is `rate_limit` for HTTP 429 or a 403 that gives only rate-limit reasons. It is `quota_exceeded` for a 403 that gives only quota or daily-limit reasons. These errors and 5xx errors also add `retry_after_seconds` when Google sends a usable `Retry-After` header. Text output shows both as extra lines. A 403 with missing, mixed or unknown reasons still counts as a login or permission error. This adds no automatic retries.
- **Slides text ranges** ([#254](https://github.com/omriariav/workspace-cli/pull/254), fixes [#252](https://github.com/omriariav/workspace-cli/issues/252)). With `--from` and no `--to`, `gws slides update-text-style` and `update-paragraph-style` now style from that index to the end of the text. Before, they ignored `--from` and styled all text.
- **Search errors** ([#256](https://github.com/omriariav/workspace-cli/pull/256)). When `gws search` cannot connect, the error no longer shows the request URL, which includes your API key. If errors from an older version were saved or shared, consider replacing the key.

**Upgrade notes**

- Check exit codes in scripts. In every command except `gws search`, a failure on a rate-limit 403 now exits 4, and a failure on an exhausted-quota 403 exits 1. Both exited 3 before. HTTP 401 and other 403s still exit 3. HTTP 429 and 5xx still exit 4.
- `gws search` used to exit 1 for every failed request. Now HTTP 401 and other 403s exit 3. HTTP 429, rate-limit 403s and 5xx exit 4. Exhausted-quota 403s, other HTTP errors and connection errors still exit 1.
- A daily limit that Google reports as HTTP 429 shows as `rate_limit`, not `quota_exceeded`.
- Scripts that passed `--from` without `--to` to the two Slides style commands now style less text. These commands now exit 2, before any request, for a negative `--from` or for a `--to` that is not greater than the given `--from`.
- There are no new permissions. Without `--rate-limit`, `gws` adds no spacing between requests.

## v1.46.0

**Gmail reports incomplete results, Sheets adds dropdowns and Slides adds native lists**

- **Gmail thread lists** ([#249](https://github.com/omriariav/workspace-cli/pull/249), fixes [#248](https://github.com/omriariav/workspace-cli/issues/248)). `gws gmail list` used to silently omit threads it couldn't read. It now retries rate limits and server errors up to 12 times, with up to three minutes of waiting across the whole listing. If a thread disappears (HTTP 404), its ID appears in `not_found_thread_ids` without causing a failure.
- **Archiving a thread** ([#249](https://github.com/omriariav/workspace-cli/pull/249)). `gws gmail archive-thread` now reports `partial` when some message updates fail and `failed` when all fail. Previously both cases showed `archived`. Successful updates stay in effect.
- **Sheets data validation** ([#247](https://github.com/omriariav/workspace-cli/pull/247), fixes [#204](https://github.com/omriariav/workspace-cli/issues/204)). Use `gws sheets add-validation` to set a dropdown or another rule on a cell or bounded range. `list-validations` groups rules by range and lists skipped connected data source sheets in `skipped_sheets` by default. `delete-validation` clears the rule and keeps cell values and formatting.
- **Slides lists** ([#251](https://github.com/omriariav/workspace-cli/pull/251), fixes [#203](https://github.com/omriariav/workspace-cli/issues/203)). Use `gws slides add-bullets` and `remove-bullets` to add or remove bullets, numbering or checkbox markers in a shape or table cell.
- **Long-running commands** ([#246](https://github.com/omriariav/workspace-cli/pull/246), fixes [#234](https://github.com/omriariav/workspace-cli/issues/234)). A command can now continue when other gws commands rotate the refresh token several times between checks, as long as the stored login ID and grants stay the same.

**Upgrade notes**

- Check the exit code in scripts. Both `gmail list` and `gmail archive-thread` now exit nonzero on failures that previously returned success. For archives, check the `archived`, `failed` and `total` counts.
- If a listing page fails or Gmail denies access on the first thread lookup, `gmail list` returns only an error. For other unresolved thread lookups, it returns the readable threads with `status: incomplete`, `incomplete_count` and `incomplete_thread_ids`. The count and IDs cover failed and unattempted lookups, even with `--all`. The `--raw` option still lists individual messages.
- `gmail list` writes `Fetched page N` and retry progress to stderr only in text format or when stderr is a terminal. `--quiet` suppresses both.
- `sheets list-validations` keeps results in memory. For spreadsheets with millions of separate validation ranges, use `--sheet` to scan one grid sheet at a time.
- Default permissions are unchanged. gws stores a local login ID in `granted_access.json`. Older versions can drop it during refresh. See [limits of the login check](README.md#credential-storage).

## v1.45.0

**Gmail permissions and search, read-only access and Workspace Events subscriptions**

- **Permanent Gmail deletion** ([#242](https://github.com/omriariav/workspace-cli/pull/242)). Prefer `gws gmail trash` or `trash-thread` for recoverable deletion. The commands `gmail delete`, `delete-thread` and `batch-delete` bypass Trash and require restricted access to the whole mailbox. To request it while keeping existing grants, use `gws auth login --add --services gmail --full-mailbox`. This also asks for Gmail send, modify and settings permissions, even if you previously had read-only access. Agents must ask the user before running this login.
- **Read-only access** ([#237](https://github.com/omriariav/workspace-cli/pull/237)). `gws auth login` and `gws auth status` now check every granted scope when reporting `read_only`. A write scope or an unrecognized scope kept by `--add` makes it `false`, even if every listed service is read-only.
- **Gmail search** ([#238](https://github.com/omriariav/workspace-cli/pull/238), [#244](https://github.com/omriariav/workspace-cli/pull/244)). Help and the Gmail skill now explain that `gws gmail list` includes sent and archived mail and excludes Spam and Trash by default. Use `--query "in:inbox"` for inbox threads. Each thread's `message_id` points to its latest message, which may be a later reply. Use `gws gmail thread <thread-id>` to find the matching message's `id` before acting on it.
- **Workspace Events** ([#239](https://github.com/omriariav/workspace-cli/pull/239), [#240](https://github.com/omriariav/workspace-cli/pull/240)). The scope hint and skills explain that read-only `events` access covers Chat and Meet. For Drive file and permission subscriptions, the hint now suggests `gws auth login --add --services drive --readonly` when Drive access is missing.
- **Meet subscriptions** ([#241](https://github.com/omriariav/workspace-cli/pull/241)). Help now explains that a delegated client granted only `meetings.space.created` can use `--meet-created-scope` to create subscriptions for spaces the app created. Managing them through `gws` requires additional scopes, even for the initial lookup on `update`. The flag leaves stored OAuth grants unchanged.

**Upgrade notes**

- `gws auth login` now reports `full_mailbox`. If you decline the new scope, login can succeed with a warning and `full_mailbox: false`. `gws auth status` shows the field for a stored OAuth login only when scopes were recorded. The Gmail service level `full` alone does not establish permission to delete permanently.
- `--full-mailbox` requires Gmail and conflicts with `--readonly`. After you grant mailbox access, `--add` preserves it.
- For the three permanent delete commands, `--show-scopes` now returns a `login` command with `--full-mailbox` and omits `login_readonly`. The updated `additional_scopes_note` tells agents to ask before requesting this wider access. `--schema` adds `additional_scopes`, `additional_scopes_note` and `login`.
- In `gws auth status`, `read_only: true` means the recorded scopes are all known read-only or sign-in scopes. These can still authorize Workspace Events subscriptions. With service levels but no recorded scopes, the value is `false`. With neither, the field is absent.
- These changes leave the default login scopes and exit codes unchanged.

## v1.44.0

**Agent Safety: Least-Privilege Login, External Tokens, Introspection, Confirmation Gate, Suggest-Time**

- **Least-privilege login** ([#225](https://github.com/omriariav/workspace-cli/issues/225)): `gws auth login --readonly` requests only read-only scopes, and `--add --services X` extends the stored authorization instead of replacing it (same account required; previously granted scopes are re-requested and verified). `gws auth status` reports per-service access (`full`, `readonly`, `partial`, `partial-readonly`). Insufficient-scope errors carry a hint naming the login that grants the missing access.
- **Introspection** ([#226](https://github.com/omriariav/workspace-cli/issues/226)): global `--schema` and `--show-scopes` print JSON describing a command (flags, subcommands, whether the confirmation gate covers it, the scopes `gws auth login` requests for its service) and exit without calling any API or needing credentials.
- **External access token** ([#227](https://github.com/omriariav/workspace-cli/issues/227)): `GWS_ACCESS_TOKEN` / `--access-token` supply an externally managed OAuth token, used as-is (no refresh, nothing stored). A supplied-but-empty token is an error, never a fallback to the stored login. While one is set, the Chat space-cache commands and `auth logout` refuse to run, `chat members` skips its name cache, and session hooks add no Workspace context.
- **Confirmation gate** ([#228](https://github.com/omriariav/workspace-cli/issues/228)): opt-in via `GWS_CONFIRM_SENSITIVE` / `confirm_sensitive`. Commands that send, share, delete or destroy data show the invocation and ask before running; `--yes` skips the prompt; without a terminal they fail with `confirmation required`. A setting that cannot be understood, or a config file that cannot be loaded, stops sensitive commands rather than switching the gate off. Off by default.
- **`gws calendar suggest-time`** ([#229](https://github.com/omriariav/workspace-cli/issues/229)): finds free meeting slots across calendars and attendees inside working hours. Unreadable calendars fail the command unless `--allow-partial` is given.
- **Token refresh and locking**: refreshes of the stored login are serialized across processes with an OS-held lock (`flock` / `LockFileEx`), including refresh-token rotation; older gws versions sharing the config directory are still excluded through the existing `.lock` file. An expired token is no longer refreshed when the lock cannot be taken (for example a read-only config directory): the command fails with a message saying so.
- **`gws auth logout`** returns `"revoked": true` only when Google confirmed the revocation, and `"revoked": false` with instructions otherwise. `gws auth status` reports a token Google rejects as not authenticated.
- **README**: retitled as the unofficial Go CLI for Google Workspace, with a comparison against Google's `gwscli` and `googleworkspace/cli` and a Disclaimer section.
- New direct dependencies `golang.org/x/term` and `golang.org/x/sys` (both already in the module graph).
- All of the above shipped in [#230](https://github.com/omriariav/workspace-cli/pull/230).

**Upgrade notes**

- A blank `GWS_ACCESS_TOKEN=` in a shell profile now makes commands fail with a "set but empty" error until it is unset. Not affected: `gws version`, shell completion, `--help`, and the `--schema` / `--show-scopes` introspection flags, which are answered before the check.
- With a malformed `config.yaml`, sensitive commands are refused until the file is fixed, `GWS_CONFIRM_SENSITIVE` is set, or `--yes` is given.
- Upgrade every gws binary that shares a config directory: the refresh guarantee holds only between copies of this version or later.

## v1.43.1

**Skill Audit, Uniform Skill Versions, Canonical Release Procedure**

- Unified every source skill version with the release version and added a test that anchors both plugin manifests and all `skills/*/SKILL.md` version fields to the Makefile `VERSION`, so `make release-check` enforces skill-version consistency on every release. Codex mirrors remain version-free by design and content-synced via the existing mirror tests.
- `gws-chat` skill now routes push notifications to the `gws-events` skill, clarifies that `service-account-app` credentials cover only individual Chat-space event subscriptions (not send/notify or space management), and points domain-wide-delegation setup at `auth_mode: service-account-dwd`.
- `gws-drive` skill gained a Change Notifications section routing push notifications to Workspace Events subscriptions, with `changes`/`activity` documented as the polling options.
- Added canonical [RELEASE.md](RELEASE.md) with the hard release gates, including the mandatory skills gates (uniform versions, mirror parity, per-release skill capability/scope/exclusion audit, no publish before the plugin bundle passes); CLAUDE.md now points there instead of duplicating the procedure.
- Fixed `gws events subscriptions list --max`: non-positive values (0, negative) are now rejected locally as a usage error before any filter building or API call, with regression tests.
- Hardened the release review gate: automated PR-review results and comments (Codex and GitHub Actions feedback) must be inspected and fully resolved on the latest commit before merge or release — a green check conclusion alone does not satisfy the gate.
- `make release-check` (and therefore `make release`) now rejects a `VERSION` override that differs from the checked-in Makefile version, so an override can no longer bypass the skill/manifest version tests; RELEASE.md clarifies which skill gates are test-enforced versus the mandatory manual content audit.

## v1.42.1

**Claude Plugin Manifest Compatibility**

- Fixed Claude Code marketplace installation by removing duplicate component declarations while keeping `.claude-plugin/plugin.json` as the canonical owner of skills and hooks ([#211](https://github.com/omriariav/workspace-cli/pull/211)).

## v1.42.0

**Slides Validation, Task Reopen, and Opt-In Session Hooks**

- Validated Slides grouping and line command inputs ([#186](https://github.com/omriariav/workspace-cli/issues/186)).
- Added `gws tasks reopen` for completed tasks ([#187](https://github.com/omriariav/workspace-cli/issues/187)).
- Added disabled-by-default GWS session context hooks, including the opt-in current-time provider and guided Claude Code/Codex setup ([#205](https://github.com/omriariav/workspace-cli/issues/205), [#206](https://github.com/omriariav/workspace-cli/issues/206), [#207](https://github.com/omriariav/workspace-cli/issues/207)).

## v1.41.0

**Workspace API Refresh, Chat Send Controls, Drive Approvals**

- Bumped `google.golang.org/api` to `v0.287.1` and raised the project baseline to Go 1.25.
- `gws chat send` now supports quoted messages with `--quote` and optional `--quote-type reply|forward`; the CLI fetches the quoted message to send the current create/update timestamp.
- `gws chat send` accepts `--notify`; `force` and `silent` are rejected until Chat app authentication is supported.
- `gws drive` now exposes file approval workflows:
  - `approvals`, `approval`, `start-approval`, `approve`, `decline`, `reassign-approval`, `cancel-approval`, `comment-approval`.

## v1.18.1

**Chat Member Name Resolution**

- `gws chat members` now auto-resolves display names and emails via People API
  - Persistent cache at `~/.config/gws/user-cache.json` — grows over time, avoids repeat API calls
  - Batch resolution (up to 50 per request) via `people.getBatchGet`
  - Best-effort: gracefully degrades if People API is unavailable
- New `internal/usercache` package for reusable user ID → name caching

## v1.18.0

**Chat Members**

### Chat
- `gws chat members <space-id>` — List all members of a Chat space with display names, roles, and user types
  - Uses `chat.memberships.readonly` scope (added in v1.16.0)
  - Returns `display_name`, `user` (resource name), `type` (HUMAN/BOT), `role`, `joined` (fields omitted when empty)
  - Paginates automatically; `--max` caps total results
  - `--max` flag for pagination (default 100)

## v1.17.0

**Full Calendar Event Fields**

### Calendar
- `gws calendar events` now returns expanded Google Calendar API fields
  - New fields: `description`, `html_link`, `created`, `updated`, `color_id`, `visibility`, `transparency`, `event_type`, `creator`
  - Full `attendees[]` list with `email`, `response_status`, `optional`, `organizer`, `self`
  - `conference` data with `conference_id`, `solution`, `entry_points[]`
  - `attachments[]` with `file_url`, `title`, `mime_type`, `file_id`
  - `recurrence[]` RRULE strings
  - `reminders` with `use_default` and `overrides[]`
- Extracted `mapEventToOutput()` helper for consistent event serialization
- All optional fields use omit-if-empty pattern to keep output compact

### Docs
- Updated calendar skill docs (SKILL.md v1.1.0, commands.md) with full field reference
- Fixed auth setup guide: "all scopes upfront" → scoped auth description (v1.16.0 follow-up)

## v1.16.0

**Security Hardening + Scoped Auth**

### Security
- Atomic token writes: temp-file + `os.Rename` prevents partial/corrupt token files
- File locking: `.lock` file with `O_CREATE|O_EXCL`, age-based stale lock cleanup (30s)
- Refresh token preservation: `MergeToken()` keeps existing refresh token when re-auth omits it
- Server-side token revocation on logout via Google's `/revoke` endpoint (best-effort)

### Scoped Authorization
- New `--services` flag on `gws auth login` — request only the scopes you need (e.g. `--services gmail,calendar,chat`)
- Service-to-scope mapping in `ServiceScopes` map with helpers (`ScopesForServices`, `ServiceForScope`)
- Config file support: set default services in `config.yaml` (`services: [gmail, calendar]`)
- Lazy scope detection: warns at runtime if a command needs scopes not yet authorized
- Backward compatible: omitting `--services` requests all scopes (existing behavior)

### New Scope
- Added `chat.memberships.readonly` — enables future `gws chat members` command

## v1.0.0

**Claude Code Plugin — Workspace Skills**

- `.claude-plugin/plugin.json` manifest for plugin distribution
- 11 per-service skills (gmail, calendar, drive, docs, sheets, slides, tasks, chat, forms, search, auth)
  - Each skill: SKILL.md with YAML frontmatter, quick reference table, detailed usage, output modes, AI agent tips
  - Each service: `references/commands.md` with exhaustive flag documentation
  - Auth skill: `references/setup-guide.md` — step-by-step GCP project + OAuth setup walkthrough
- Cross-referencing test suite (`cmd/skills_test.go`) validates skills match actual CLI commands
- README: added Claude Code Plugin install section
- Unofficial/not-endorsed-by-Google disclaimer on all skill files

## v0.9.0

**Calendar Management**

- `gws calendar update` - Update event fields (`--title`, `--start`, `--end`, `--description`, `--location`, `--add-attendees`)
  - Uses `Events.Patch` to send only changed fields (avoids unnecessary attendee notifications)
  - No-op guard when no update flags specified
- `gws calendar delete` - Delete event from calendar
- `gws calendar rsvp` - Accept/decline/tentative response to invites
  - Finds current user via `Self` attendee field
  - Client-side validation of response values

## v0.8.0

**Gmail Label Management**

- `gws gmail labels` - List all Gmail labels (system + user)
- `gws gmail label` - Add/remove labels by name (`--add`, `--remove`, comma-separated)
  - Case-insensitive label name resolution via `fetchLabelMap` + `resolveFromMap`
  - Single API call for label lookup even with both `--add` and `--remove`
- `gws gmail archive` - Archive message (removes INBOX label)
- `gws gmail trash` - Move message to trash

## v0.7.0

**Drive Write Commands**

- `gws drive create-folder` - Create folder with `--name` and optional `--parent`
- `gws drive move` - Move file to folder with `--to` flag
- `gws drive delete` - Trash file by default, `--permanent` for hard delete

## v0.6.0

**P1 Commands: Sheets, Slides, Docs Management**

### Sheets (10 new commands)
- `insert-rows` / `delete-rows` - Row dimension operations
- `insert-cols` / `delete-cols` - Column dimension operations
- `rename-sheet` / `duplicate-sheet` - Sheet management
- `merge` / `unmerge` - Cell merging
- `sort` - Sort data by column with `--has-header` support
- `find-replace` - Find and replace across sheets

### Slides (4 new commands)
- `add-shape` - Create shapes with position/size and type validation
- `add-image` - Add images from URL
- `add-text` - Insert text into objects
- `replace-text` - Find/replace across presentation

### Docs (2 new commands)
- `delete` - Delete content range
- `add-table` - Insert table at position

### Infrastructure
- Added `getSheetID`, `parseRange`, `parseCellRef`, `columnLetterToIndex`, `getSlideID` helper functions
- Added `validShapeTypes` validation map

## v0.5.0

**P0 Commands: Sheets, Docs, Slides Management**

- `gws sheets add-sheet` - Add sheet with `--name`, `--rows`, `--cols`
- `gws sheets delete-sheet` - Delete sheet by `--name` or `--sheet-id`
- `gws sheets clear` - Clear cell values (keeps formatting)
- `gws docs insert` - Insert text at position
- `gws docs replace` - Find and replace text with `--match-case`
- `gws slides delete-slide` - Delete slide by ID or number
- `gws slides duplicate-slide` - Duplicate slide by ID or number

## v0.4.0

**Sheets Write & Drive Upload**

- `gws sheets create` - Create new spreadsheet with `--title`, `--sheet-names`
- `gws sheets write` - Write cell values with `--values` or `--values-json`
- `gws sheets append` - Append rows with `--values` or `--values-json`
- `gws drive upload` - Upload file with `--folder`, `--name`, `--mime-type` and auto-detection
- Added `spreadsheets` write scope (replaces redundant `spreadsheets.readonly`)

## v0.3.0

**Docs & Slides Write Capabilities**

- `gws docs create` - Create new document with `--title` and optional `--text`
- `gws docs append` - Append text to document with `--text` and `--newline`
- `gws slides create` - Create new presentation with `--title`
- `gws slides add-slide` - Add slide with `--title`, `--body`, `--layout` and layout validation
- Added `documents` and `presentations` write scopes
- Comprehensive mock API tests for Docs and Slides

## v0.2.0

**Drive Comments & Unit Tests**

- `gws drive comments` - List comments and replies on Drive files
  - `--include-resolved`, `--include-deleted`, `--max` flags
- Comprehensive unit tests for internal packages (auth, config, printer)
- Command structure tests for all services

## v0.1.0

**Initial Release**

Core read operations for Google Workspace services:

- **Auth**: `login`, `logout`, `status`
- **Gmail**: `list`, `read`, `send`
- **Calendar**: `list`, `events`, `create`
- **Tasks**: `lists`, `list`, `create`, `complete`
- **Drive**: `list`, `search`, `info`, `download`
- **Docs**: `read`, `info`
- **Sheets**: `info`, `list`, `read`
- **Slides**: `info`, `list`, `read`
- **Chat**: `list`, `messages`, `send`
- **Forms**: `info`, `responses`
- **Search**: web search
- **Version**: `version` command with build-time injection

### Infrastructure
- OAuth2 + PKCE authentication
- Lazy-initialized service client factory
- JSON (default) and text output formats
- Viper-based config (env + YAML)
- GitHub Actions CI workflow
- Makefile with build, test, vet, fmt targets
