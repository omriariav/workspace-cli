---
name: gws-events
version: 1.45.0
description: "Google Workspace Events API operations via gws. Use when users need to create or manage event subscriptions for Chat, Drive, or Meet resources (Pub/Sub delivery), renew or reactivate subscriptions, or decode Pub/Sub CloudEvent notifications. Triggers: workspace events, event subscription, subscribe to chat events, drive events, meet events, pubsub notifications, cloudevent."
metadata:
  short-description: Google Workspace Events subscriptions
  compatibility: claude-code, codex-cli
---

# Google Workspace Events (gws events)

`gws events` manages Workspace Events API subscriptions (lifecycle) and decodes
Pub/Sub CloudEvent notifications.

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
| List subscriptions | `gws events subscriptions list --event-type <type> [--target <resource>]` |
| Get a subscription | `gws events subscriptions get <id>` |
| Create a subscription | `gws events subscriptions create --target <resource> --event-types <types> --topic projects/P/topics/T` |
| Update event types / TTL | `gws events subscriptions update <id> --event-types <types> --ttl 86400s` |
| Renew (extend expiration) | `gws events subscriptions renew <id>` (`--ttl 0s` = maximum) |
| Delete | `gws events subscriptions delete <id>` |
| Reactivate a suspended subscription | `gws events subscriptions reactivate <id>` |
| Decode a Pub/Sub notification | `... | gws events decode` (stdin: push envelope or bare message JSON) |

## Output Modes

All commands support `--format json` (default), `--format yaml`, and
`--format text`, plus `--quiet` to suppress output.

## Supported targets (GA only)

| Target | Format | Notes |
|--------|--------|-------|
| Chat space | `//chat.googleapis.com/spaces/SPACE` | user auth, or admin-approved app auth |
| All the user's Chat spaces | `//chat.googleapis.com/spaces/-` | user auth only |
| User (Chat or Meet user events) | `//cloudidentity.googleapis.com/users/USER` | user auth only; Chat membership + read-state, or Meet events |
| Drive file | `//drive.googleapis.com/files/FILE` | file + permission events |
| Shared drive | `//drive.googleapis.com/drives/DRIVE` | file + permission events |
| Meet space | `//meet.googleapis.com/spaces/SPACE` | Meet events |

Customer-wide Chat targets (`//admin.googleapis.com/customers/...`) are
Developer Preview and rejected.

## Supported event types (GA only)

- **Chat:** `google.workspace.chat.{message,reaction,membership,space}.v1.*`
  (created/updated/deleted as applicable) plus
  `google.workspace.chat.spaceReadState.v1.updated` and
  `google.workspace.chat.threadReadState.v1.updated` (user targets, user auth).
- **Drive (baseline):** `google.workspace.drive.file.v3.{added,moved,contentChanged,deleted,renamed,trashed,untrashed}`
  and `google.workspace.drive.permission.v3.{created,edited,deleted}`.
- **Meet:** `google.workspace.meet.{conference,participant,recording,transcript,smartNote}.v2.*`.

Excluded (Developer Preview or unsupported): Drive comment/reply/approval/
access-proposal events, Chat availability events, customer-wide Chat events,
and every `chat.app.all.*` scope. Chat `batch*` events are output-only —
they arrive automatically once the base event is subscribed and can be
decoded, but cannot be requested at creation.

## Pub/Sub topic constraint

The notification topic must **already exist** in the same Cloud project as
the subscription and is immutable: `gws` validates the
`projects/PROJECT/topics/TOPIC` format and never creates, replaces, or
modifies topics. Grant the Workspace Events service publish access to the
topic in Cloud Console.

## Auth modes and scopes

- **OAuth (default):** `gws` reuses the scopes granted at login.
  `gws auth login --services events --readonly` covers Chat and Meet
  (`meetings.space.readonly`). A full `events` login also requests
  `meetings.space.created` and `drive.metadata`. For Drive file and permission
  events, `gws auth login --services drive --readonly` supplies
  `drive.readonly` even without `events`. Use `--add` to keep existing grants.
- **`service-account-dwd`:** acts as the impersonated Workspace user with the
  same targets as OAuth. Create, update, renew and reactivate request scopes
  for the event classes. List, get and delete request the combined default
  scopes for all classes.
- **`service-account-app`:** admin-approved Chat app; **individual Chat
  space subscriptions only**. Read-state and non-Chat targets are rejected
  by `gws`. List, get and delete use `chat.bot`. Create, update, renew and
  reactivate request only the matching `chat.app.*.readonly` scopes.
  Update, renew and reactivate first fetch the subscription with `chat.bot`.

See the auth skill for configuring the modes.

## Renewal and payloads

Subscriptions expire. `--include-resource-data` payloads have **shorter**
maximum expirations — renew explicitly:

```bash
gws events subscriptions renew SUBSCRIPTION_ID          # maximum allowed
gws events subscriptions renew SUBSCRIPTION_ID --ttl 86400s
```

## Decoding notifications

```bash
gcloud pubsub subscriptions pull my-sub --format=json | jq '.[0].message' | gws events decode
```

Output fields: `event_type` (ce-type), `subscription` (ce-source — the
Workspace Events subscription), `target` (ce-subject — the changed
resource), `attributes`, `message_id`, `publish_time`, and the
base64-decoded `data` payload.

## Tips for AI Agents

- The list command requires an event-type filter — a target alone is
  rejected locally before the API is called.
- Always pass the topic as `projects/PROJECT/topics/TOPIC` and confirm it
  already exists; `gws` will not create it.
- In `service-account-dwd` mode, use `--meet-created-scope` on `create` or
  `update` only for Meet spaces the app created. It selects
  `meetings.space.created` instead of `meetings.space.readonly` for that
  write. With only `meetings.space.created`, you can create a subscription
  but cannot manage it afterward. Even `update` first reads the subscription
  with all default event scopes. With OAuth or `GWS_ACCESS_TOKEN`, the
  token and its scopes stay unchanged.
- Renew before expiry: subscriptions with `--include-resource-data` expire
  sooner. `renew` with the default `--ttl 0s` requests the maximum.
- In `service-account-app` mode, stick to individual Chat space targets;
  read-state and non-Chat targets need user credentials (OAuth or DWD).
- Pipe raw Pub/Sub JSON straight into `gws events decode` — it accepts both
  push envelopes and bare messages and base64-decodes the payload for you.
