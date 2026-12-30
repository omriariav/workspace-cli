# gws - Google Workspace CLI

## Project Overview

`gws` is a unified CLI for Google Workspace built in Go (Cobra/Viper). It provides structured JSON output for 14 Google services (Gmail, Calendar, Tasks, Drive, Docs, Sheets, Slides, Chat, Contacts, Groups, Keep, Forms, Workspace Events, Custom Search), designed for AI agents and scripting.

## Architecture

- **Entry point**: `cmd/gws/main.go` (also `main.go` at root for `go run .`)
- **Commands**: `cmd/` — one file per service (gmail.go, calendar.go, etc.)
- **Auth**: `internal/auth/` — OAuth2 + PKCE, token stored at `~/.config/gws/token.json`
- **Clients**: `internal/client/factory.go` — lazy-initialized, mutex-protected service clients
- **Config**: `internal/config/` — Viper-based, reads from env (`GWS_*`) or `~/.config/gws/config.yaml`
- **Output**: `internal/printer/` — JSON (default) or text format via `--format` flag

## Available Commands

| Service | Commands |
|---------|----------|
| `auth` | login (`--services`, `--readonly`, `--add`, `--full-mailbox`), logout, status (OAuth default; `auth_mode` supports service-account-dwd and service-account-app; `GWS_ACCESS_TOKEN` supplies an external token) |
| `gmail` | list, read, links, thread, send, reply, forward, labels, label, archive, trash, event-id, untrash, delete, batch-modify, batch-delete, trash-thread, untrash-thread, delete-thread, label-info, create-label, update-label, delete-label, drafts, draft, create-draft, update-draft, send-draft, delete-draft, attachment |
| `calendar` | list, events, create, update, delete, rsvp, get, quick-add, instances, move, get-calendar, create-calendar, update-calendar, delete-calendar, clear, subscribe, unsubscribe, calendar-info, update-subscription, acl, share, unshare, update-acl, freebusy, suggest-time, colors, settings |
| `tasks` | lists, list, list-info, create, create-list, update, update-list, delete-list, get, delete, complete, reopen, move, clear |
| `drive` | list, search, info, download, upload, create-folder, move, delete, copy, convert, comments, approvals, approval, start-approval, approve, decline, reassign-approval, cancel-approval, comment-approval, permissions, share, unshare, permission, update-permission, revisions, revision, delete-revision, replies, reply, get-reply, delete-reply, comment, add-comment, delete-comment, resolve-comment, unresolve-comment, export, empty-trash, update, shared-drives, shared-drive, create-drive, delete-drive, update-drive, about, changes, activity |
| `docs` | read, info, create, append, insert, replace, replace-content, delete, add-table, format, set-paragraph-style, add-list, remove-list, trash, add-tab, delete-tab, rename-tab, add-image, insert-table-row, delete-table-row, insert-table-col, delete-table-col, merge-cells, unmerge-cells, pin-rows, page-break, section-break, add-header, delete-header, add-footer, delete-footer, add-named-range, delete-named-range, add-footnote, delete-object, replace-image, replace-named-range, update-style, update-section-style, update-table-cell-style, update-table-col-properties, update-table-row-style |
| `sheets` | info, list, read, create, write, append, add-sheet, delete-sheet, clear, insert-rows, delete-rows, insert-cols, delete-cols, rename-sheet, duplicate-sheet, merge, unmerge, sort, find-replace, format, set-column-width, set-row-height, freeze, copy-to, batch-read, batch-write, add-named-range, list-named-ranges, delete-named-range, add-filter, clear-filter, add-filter-view, add-chart, list-charts, delete-chart, add-conditional-format, list-conditional-formats, delete-conditional-format, add-validation, list-validations, delete-validation |
| `slides` | info, list, read, create, add-slide, delete-slide, duplicate-slide, add-shape, add-image, add-text, replace-text, delete-object, delete-text, update-text-style, update-transform, update-slide-background, list-layouts, add-line, group, ungroup, create-table, insert-table-rows, delete-table-row, update-table-cell, update-table-border, update-paragraph-style, add-bullets, remove-bullets, update-shape, reorder-slides, thumbnail |
| `chat` | list, messages, members, send, get, update, delete, reactions, react, unreact, get-space, create-space, delete-space, update-space, search-spaces, find-dm, setup-space, get-member, add-member, remove-member, update-member, read-state, mark-read, thread-read-state, unread, attachment, upload, download, events, event, build-cache, find-group |
| `contacts` | list, search, get, create, delete, update, batch-create, batch-update, batch-delete, directory, directory-search, photo, delete-photo, resolve |
| `groups` | list, members |
| `keep` | list, get, create |
| `forms` | info, get, responses, response, create, update |
| `events` | subscriptions list, subscriptions get, subscriptions create, subscriptions update, subscriptions renew, subscriptions delete, subscriptions reactivate, decode |
| `search` | web search (needs API key) |
| `hooks` | status, enable, configure, disable, test |
| `version` | Show version info |

For Slides `add-bullets` and `remove-bullets`, target a shape with `--object-id` or a table cell with `--table-id`, `--row` and `--col`, as in `add-text`.

## Building & Running

```bash
make build          # ./bin/gws
go run ./cmd/gws    # or go run .
```

## Credentials

- Client ID/Secret: env vars `GWS_CLIENT_ID`, `GWS_CLIENT_SECRET` or config file
- Token: `~/.config/gws/token.json` (auto-refreshes)
- OAuth login selects scopes from `internal/auth/scopes.go` by service and access level. Adding full Gmail mailbox access requires `--full-mailbox`. `--add` preserves existing grants.
- Groups requires Admin SDK API enabled + Workspace admin privileges
- Keep requires Keep API enabled + Workspace Enterprise plan

## Current Version

**v1.46.0** - Gmail reports incomplete thread lists and failed archives. Sheets supports data validation and Slides supports native lists. Long-running commands can follow multiple refresh token rotations.

## Roadmap

See [ROADMAP.md](ROADMAP.md) for planned features. Remaining items:
- Gmail: Settings API — vacation, filters, forwarding, send-as (#104)
- Classroom: courses, assignments, submissions (#121)
- Apps Script: list, get, run (#122)
- Infrastructure: keychain storage, multi-account, Homebrew, jq filtering

## Implementation Patterns

When adding new commands:

1. Add command definition and `runXxx` function to `cmd/{service}.go`
2. Register in `init()` with flags
3. Add tests to `cmd/{service}_test.go` using `httptest.Server`
4. Add command name to `TestXxxCommands` in `cmd/commands_test.go`
5. Update README.md command table
6. Do not bump Makefile VERSION or CLAUDE.md Current Version in feature PRs; update both in the dedicated release PR after all feature PRs merge

## Development Workflow

Every feature/fix follows this flow:

1. **Branch** — Create a feature branch from `main` (e.g. `feat/chat-api-params`)
2. **Implement & commit** — Make changes, commit with clear messages
3. **Open PR** — Push branch and open a PR against `main`
4. **Codex review loop** — Codex CI reviews automatically; iterate on warnings/issues until the review is clean (no warnings, no critical/suggestion items that need fixing)
5. **Merge** — `gh pr merge <N> --squash` only after Codex approves
6. **Release** — Follow the release checklist below immediately after merge
7. **Tweet** — `/tweet` announcing the new version and key changes

## Release Checklist

The canonical release procedure lives in [RELEASE.md](RELEASE.md) — follow
it step by step. Non-negotiable safety rules:

- Release changes are PR-only. Never push release commits, version bumps,
  tags, or GitHub releases directly from local `main`.
- Do not run `make release` unless every hard gate in RELEASE.md holds:
  release PR merged, CI green, every automated PR-review result/comment on
  the latest commit (Codex and GitHub Actions feedback comments alike)
  inspected with zero unresolved actionable findings — a green check
  status alone is not enough — `make release-check` passing, and no
  pre-existing tag/draft/release for the version.
- Skills are a release gate: source skill versions must equal the release
  version and Codex mirrors must stay version-free and content-synced
  (test-enforced via release-check, whose version preflight also rejects a
  mismatched VERSION override); affected skills must additionally be
  audited by a human for capability/scope/exclusion accuracy before
  publishing — that audit is procedural, not test-enforced (details in
  RELEASE.md).
- If release automation started from an unreviewed commit, stop it, delete
  any draft release/tag it created, restore `main` with a revert if needed,
  and route the release through a PR.
- **Never use `go install ./cmd/gws` directly** — always `make install`.

## Parallel Agent Sprints

For large multi-service features, use Claude Code agent teams with git worktrees:

1. **Pre-commit shared changes** on `main` before branching (e.g. scopes.go) to avoid merge conflicts
2. **Create worktrees** — `git worktree add /tmp/{agent}-work feat/{service}` — one per agent so they don't clobber each other's working directory
3. **Spawn agents** with `cwd` pointing to their worktree
4. **Each agent**: implement → test → commit → push → open PR
5. **Codex CI reviews** each PR automatically; agent fixes findings and pushes
6. **Merge sequentially** (simplest first), rebase later PRs on updated main
7. **Version bump** after all PRs merge

Lesson learned (v1.22.0): agents sharing one working directory causes git branch switches to wipe uncommitted work. Always use separate worktrees.

Lesson learned (v1.26.0): when branching from main with shared test expectations (e.g. expected subcommands list), each branch must only expect its own new commands — the full list is restored after merge.

## PR Review Policy

**No PR may be merged without a passing Codex review.**

### Automated review (CI)
- `openai/codex-action` runs automatically on every PR open/update
- Codex posts review comments on the PR
- Review prompt lives in `.github/codex/prompts/review.md`

### Agent team workflow
1. Implementation agent: branch > implement > test > commit > push > `gh pr create`
2. CI triggers Codex review automatically
3. If changes requested: implementation agent fixes issues, pushes (triggers re-review)
4. Only merge after reviewer approves: `gh pr merge <N> --squash`

### Rules
- NEVER run `gh pr merge` without a prior review on the latest commit
- Implementation agent must NOT self-review (Codex provides independent review)
- For local pre-flight review: run `/code-review` before pushing
