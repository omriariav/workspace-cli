# gws events — Command Reference

Workspace Events API subscription lifecycle and CloudEvent decoding.

> **Disclaimer:** `gws` is not the official Google CLI. This is an independent, open-source project not endorsed by or affiliated with Google.

## Global flags

All commands accept the standard `gws` global flags:

| Flag | Description |
|------|-------------|
| `--format <fmt>` | Output format: `json`, `yaml`, or `text` (default `json`) |
| `--rate-limit <rate>` | Space Google API requests per process, in requests per second (`N/s`) or minute (`N/m`). Off by default. |
| `--quiet` | Suppress output |
| `--jq` | Filter JSON output with a jq expression |
| `--template` | Format JSON output with a Go template |
| `--config <path>` | Alternate config file |

Subscription IDs may be passed bare (`abc123`) or as the full resource name
(`subscriptions/abc123`).

## gws events subscriptions list

Lists subscriptions. The API **requires** at least one `event_types` clause,
so `--event-type` (or a raw `--filter` containing `event_types`) is
mandatory; `--target` is an optional additional AND clause.

| Flag | Description |
|------|-------------|
| `--event-type <type>` | Filter by event type (required unless `--filter` is given) |
| `--target <resource>` | Additionally filter by target resource |
| `--filter <expr>` | Raw filter expression; must contain an `event_types` clause |
| `--max <n>` | Maximum subscriptions to return (default 50) |

Output: `{"count": N, "subscriptions": [...]}` with full subscription
objects (name, target, event types, state, expire time, etc.).

```bash
gws events subscriptions list --event-type google.workspace.chat.message.v1.created
gws events subscriptions list \
  --event-type google.workspace.chat.message.v1.created \
  --target //chat.googleapis.com/spaces/AAA
```

## gws events subscriptions get

```bash
gws events subscriptions get SUBSCRIPTION_ID
```

Output: the subscription object, including `state`
(`ACTIVE`/`SUSPENDED`/`DELETED`), `suspensionReason`, `expireTime`,
`targetResource`, `eventTypes`, and the Pub/Sub `notificationEndpoint`.

## gws events subscriptions create

| Flag | Description |
|------|-------------|
| `--target <resource>` | Target resource (required; see targets below) |
| `--event-types <t1,t2>` | Comma-separated GA event types (required) |
| `--topic projects/P/topics/T` | Existing Pub/Sub topic (required; validated, never created) |
| `--include-resource-data` | Include the changed resource in payloads (shorter max expiration) |
| `--ttl <dur>` | TTL, e.g. `86400s`; empty/`0s` = maximum allowed |
| `--meet-created-scope` | In `service-account-dwd` mode, request `meetings.space.created` for spaces the app created. [This grant alone only supports creation in gws.](#auth-modes-and-scopes) |

Output: `{"status":"created","operation":{...},"scopes":[...]}` — the
long-running operation and the scopes `gws` planned for the event types.
With OAuth, `scopes` can differ from the grants on the token.

```bash
gws events subscriptions create \
  --target //chat.googleapis.com/spaces/AAA \
  --event-types google.workspace.chat.message.v1.created \
  --topic projects/my-project/topics/chat-events
```

## gws events subscriptions update / renew

`update` changes event types and/or TTL (at least one required):

| Flag | Description |
|------|-------------|
| `--event-types <t1,t2>` | Replace the event-type list |
| `--ttl <dur>` | New TTL; `0s` = maximum allowed |
| `--meet-created-scope` | `update` only. In `service-account-dwd` mode, request `meetings.space.created` for the write. The [initial lookup](#auth-modes-and-scopes) still needs the default scopes. |

`renew` is the TTL-only shortcut (`--ttl` defaults to `0s` = maximum).
Subscriptions with resource data in payloads expire sooner — renew them
explicitly.

Both first read the subscription to get its target and event types.
Service accounts request scopes for the replacement event types if supplied,
or the existing types otherwise. In app mode the read uses `chat.bot`.

```bash
gws events subscriptions renew SUBSCRIPTION_ID
gws events subscriptions update SUBSCRIPTION_ID --ttl 86400s
```

Output: `{"status":"updated","operation":{...},"scopes":[...]}`.

## gws events subscriptions delete

```bash
gws events subscriptions delete SUBSCRIPTION_ID
```

Output: `{"status":"deleted","operation":{...}}`.

## gws events subscriptions reactivate

Reactivates a `SUSPENDED` subscription after fixing the suspension reason
(for example restoring the Pub/Sub topic permission).

```bash
gws events subscriptions reactivate SUBSCRIPTION_ID
```

Output: `{"status":"reactivated","operation":{...},"scopes":[...]}`.

## gws events decode

Reads a Pub/Sub message JSON from stdin — either a push-delivery envelope
(`{"message": {...}, "subscription": "..."}`) or a bare message object —
and decodes the CloudEvent attributes plus the base64 `data` payload.

```bash
gcloud pubsub subscriptions pull my-sub --format=json | jq '.[0].message' | gws events decode
cat push-body.json | gws events decode
```

Output fields:

| Field | Source |
|-------|--------|
| `event_type` | `ce-type` attribute |
| `subscription` | `ce-source` attribute (the Workspace Events subscription) |
| `target` | `ce-subject` attribute (the changed target resource) |
| `time` | `ce-time` attribute |
| `attributes` | All Pub/Sub attributes |
| `message_id`, `publish_time` | Pub/Sub message metadata |
| `pubsub_subscription` | Push envelope `subscription` (the Pub/Sub subscription) |
| `data` | Base64-decoded event payload (JSON passthrough; non-JSON re-encoded as a JSON string) |

Batch event types (`*.batchCreated` etc.) are output-only: decode accepts
them, but they cannot be requested at subscription creation.

## Accepted targets (GA)

| Target | Event classes |
|--------|---------------|
| `//chat.googleapis.com/spaces/SPACE` | Chat space/membership/message/reaction |
| `//chat.googleapis.com/spaces/-` (user auth only) | same, across the user's spaces |
| `//cloudidentity.googleapis.com/users/USER` | Chat membership, spaceReadState/threadReadState, or Meet events |
| `//drive.googleapis.com/files/FILE` | Drive file + permission |
| `//drive.googleapis.com/drives/DRIVE` | Drive file + permission |
| `//meet.googleapis.com/spaces/SPACE` | Meet events |

Rejected: customer-wide Chat targets (`//admin.googleapis.com/customers/…`,
Developer Preview), prefix-only targets with an empty resource ID.

## Accepted event types (GA)

- Chat: `google.workspace.chat.message.v1.{created,updated,deleted}`,
  `google.workspace.chat.reaction.v1.{created,deleted}`,
  `google.workspace.chat.membership.v1.{created,updated,deleted}`,
  `google.workspace.chat.space.v1.{updated,deleted}`,
  `google.workspace.chat.spaceReadState.v1.updated`,
  `google.workspace.chat.threadReadState.v1.updated`
- Drive: `google.workspace.drive.file.v3.{added,moved,contentChanged,deleted,renamed,trashed,untrashed}`,
  `google.workspace.drive.permission.v3.{created,edited,deleted}`
- Meet: `google.workspace.meet.conference.v2.{started,ended}`,
  `google.workspace.meet.participant.v2.{joined,left}`,
  `google.workspace.meet.{recording,transcript,smartNote}.v2.{started,ended,fileGenerated}`

Rejected with explanatory errors: Drive comment/reply/approval/
access-proposal events, Chat availability events (all Developer Preview or
unsupported), and Chat batch events (output-only).

## Pub/Sub topic constraint

`--topic` must name an **existing** topic in the same Cloud project as the
subscription, in `projects/PROJECT/topics/TOPIC` form. `gws` validates the
format and never creates, replaces, or modifies topics. The Workspace
Events service account needs publish permission on the topic.

## Auth modes and scopes

| Mode | Behavior |
|------|----------|
| OAuth (default) | Reuses the stored token with the scopes granted at login. `GWS_ACCESS_TOKEN` overrides any configured mode and supplies its own scopes. |
| `service-account-dwd` | Impersonates a user. List, get and delete request the combined default scopes for all event classes. Create, update, renew and reactivate request scopes for the subscription's event types. |
| `service-account-app` | Individual Chat spaces only. List, get and delete use `chat.bot`. Create, update, renew and reactivate use matching `chat.app.*.readonly` scopes. `gws` rejects read-state events. |

`gws auth login --services events --readonly` covers Chat and Meet.
A full `events` login also requests `drive.metadata` and `meetings.space.created`.

- **Chat:** The `events` login requests `chat.spaces.readonly`,
  `chat.memberships.readonly`, `chat.messages.readonly`,
  `chat.messages.reactions.readonly` and `chat.users.readstate.readonly`.
- **Drive:** For file and permission events, `service-account-dwd` requests
  `drive.metadata`. Google also accepts `drive.readonly`, which
  `gws auth login --services drive --readonly` requests even without
  `events`. To keep existing grants, run
  `gws auth login --add --services drive --readonly`.
  [Google's scope table](https://developers.google.com/workspace/events/guides/auth)
  lists `drive.metadata.readonly` for permission events and omits it for file events.
- **Meet:** Read-only `events` requests `meetings.space.readonly`.
  In `service-account-dwd` mode, `--meet-created-scope` switches the
  `create` or `update` write to `meetings.space.created` for
  [spaces the app created](https://developers.google.com/workspace/meet/api/guides/authenticate-authorize).
  The flag leaves stored OAuth tokens, external tokens and their scopes unchanged.

With only `meetings.space.created` delegated, `gws` can create a subscription
with the flag but cannot list, get, update, renew, reactivate or delete it.
List, get, delete and the initial lookup for update, renew and reactivate
request all five Chat scopes above plus `drive.metadata` and
`meetings.space.readonly`. Renew and reactivate also use
`meetings.space.readonly` for the Meet write.
