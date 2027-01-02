# Gmail Commands Reference

Complete flag and option reference for `gws gmail` commands.

> **Disclaimer:** `gws` is not the official Google CLI. This is an independent, open-source project not endorsed by or affiliated with Google.

## Global Flags

These flags apply to all `gws gmail` commands:

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--config` | string | `~/.config/gws/config.yaml` | Config file path |
| `--format` | string | `json` | Output format: `json`, `yaml`, or `text` |
| `--rate-limit` | string | off | Space Google API requests per process, in requests per second (`N/s`) or minute (`N/m`) |
| `--quiet` | bool | `false` | Suppress output (useful for scripted actions) |
| `--jq` | string | | Filter JSON output with a jq expression |
| `--template` | string | | Format JSON output with a Go template |

---

## gws gmail list

Lists recent threads across your mailbox, including sent and archived mail.
By default, Gmail excludes Spam and Trash. Use `gws gmail list --query "in:inbox"`
to list only threads with a message in the inbox.

```
Usage: gws gmail list [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--max` | int | 10 | Maximum number of results (use `--all` for unlimited) |
| `--all` | bool | false | Fetch all matching results (may take time for large result sets) |
| `--query` | string | | Gmail search query |
| `--include-labels` | bool | false | Include Gmail label IDs in output |
| `--raw` | bool | false | Emit unmodified `users.messages.list` response JSON (switches the underlying call from `threads.list` to `messages.list`) |
| `--params` | string | | With `--raw`, a JSON object mapped to `users.messages.list` request parameters (`q`, `maxResults` [per-page], `pageToken`, `includeSpamTrash`, `labelIds`). Overrides equivalent CLI flags. |

### Output Fields (JSON)

The default output shows one result per thread. If a thread disappears between listing and reading it (HTTP 404), its ID appears in `not_found_thread_ids`. A 404 on an individual lookup does not cause failure. `count` includes only returned threads.

Check the exit code before using results, including with `--all`. For other unresolved thread lookups, `status` is `incomplete`, `threads` and `count` cover the successful reads, and `incomplete_thread_ids` and `incomplete_count` cover failed or unattempted lookups. The command exits nonzero and reports the first failure on stderr. Access errors stop further reads immediately. An initial access denial or a failed listing page returns an error without a list.

All pages and lookups share up to 12 retries and three minutes of waiting. This covers HTTP 429, Gmail's `rateLimitExceeded` and `userRateLimitExceeded` 403 responses, and HTTP 5xx. Permission errors and daily quota 403s fail immediately. `--raw` keeps the Gmail message response shape.

The first unresolved HTTP error determines the exit code. HTTP 429 and 403 responses with only the two rate-limit reasons above give exit 4 and `error_type: rate_limit`. A 403 reporting only exhausted quota or daily limits gives exit 1 and `error_type: quota_exceeded`. Check the quota or wait for a reset. Other 403s and 401s give exit 3. Server errors (5xx) give exit 4. For limits and 5xx errors, stderr includes `retry_after_seconds` only when Google supplies a usable `Retry-After` header.

- `thread_id` — Thread ID (use with `gws gmail thread`)
- `message_id` — ID of the latest message. If an earlier message matched `--query`,
  use `gws gmail thread <thread-id>` to find the matching message's `id`.
- `message_count` — Number of messages in the thread
- `subject` — Thread subject
- `from` — Original sender
- `date` — Date of first message
- `snippet` — Preview text
- `labels` — Array of label IDs (only when `--include-labels` is used)

### Gmail Search Query Syntax

Use these Gmail search operators with `--query`.

| Operator | Example | Description |
|----------|---------|-------------|
| `is:unread` | `--query "is:unread"` | Unread messages |
| `is:starred` | `--query "is:starred"` | Starred messages |
| `is:important` | `--query "is:important"` | Important messages |
| `from:` | `--query "from:user@example.com"` | From a specific sender |
| `to:` | `--query "to:user@example.com"` | To a specific recipient |
| `subject:` | `--query "subject:meeting"` | Subject contains |
| `has:attachment` | `--query "has:attachment"` | Has attachments |
| `after:` | `--query "after:2024/01/01"` | After a date |
| `before:` | `--query "before:2024/12/31"` | Before a date |
| `label:` | `--query "label:work"` | Has a specific label |
| `in:inbox` | `--query "in:inbox"` | Messages in the inbox |
| `in:anywhere` | `--raw --params '{"includeSpamTrash":true}' --query "in:anywhere search"` | Search individual messages including Spam and Trash |
| Combined | `--query "from:boss is:unread after:2024/01/01"` | Multiple conditions |

---

## gws gmail read

Reads and displays the content of a specific email message.

```
Usage: gws gmail read <message-id>
```

No additional flags. For the latest message, use `message_id` from `gws gmail list`. To read a specific match, use its `id` from `gws gmail thread <thread-id>`.

### Output Fields (JSON)

- `id` — Message ID
- `headers` — Object with `subject`, `from`, `to`, `date`, `cc`, `bcc`
- `body` — Message body text
- `labels` — Applied label IDs
- `attachments` — Array (omitted when empty). Each entry:
  - `filename` — Attachment file name
  - `mime_type` — MIME type
  - `size` — Size in bytes
  - `attachment_id` — Pass to `gws gmail attachment --id <id>`
  - `part_id` — Gmail part identifier

---

## gws gmail thread

Reads and displays all messages in a Gmail thread (conversation).

```
Usage: gws gmail thread [thread-id]
```

Use the `thread_id` from `gws gmail list` output.

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--raw` | bool | false | Emit unmodified `users.threads.get` response JSON (full payload tree, base64 `parts[*].body.data`, `headers` as `{name,value}` arrays, `internalDate`, `labelIds`, `snippet`) |
| `--params` | string | | JSON object mapped to `users.threads.get` request parameters (`id`, `format`, `metadataHeaders`). Overrides equivalent CLI flags. |

### Output Fields (JSON)

Default ergonomic output:
- `thread_id` — Thread ID
- `message_count` — Number of messages in thread
- `messages` — Array of messages, each with:
  - `id` — Message ID
  - `headers` — Object with `subject`, `from`, `to`, `date`, `cc`, `bcc`
  - `body` — Message body text
  - `labels` — Applied label IDs
  - `attachments` — Array (omitted when empty); same shape as `gws gmail read`

Under `--raw` the response shape matches Google's `users.threads.get` reference exactly.

---

## gws gmail send

Sends a new email message. Supports replying within an existing thread.

```
Usage: gws gmail send [flags]
```

| Flag | Type | Default | Required | Description |
|------|------|---------|----------|-------------|
| `--to` | string | | Yes | Recipient email address |
| `--subject` | string | | Yes | Email subject |
| `--body` | string | | Yes | Email body |
| `--cc` | string | | No | CC recipients (comma-separated) |
| `--bcc` | string | | No | BCC recipients (comma-separated) |
| `--thread-id` | string | | No | Thread ID to reply in |
| `--reply-to-message-id` | string | | No | Message ID to reply to (sets In-Reply-To/References headers) |
| `--attachment` | stringArray | | No | File path to attach (repeatable) |

---

## gws gmail reply

Replies to an existing email message within its thread.

```
Usage: gws gmail reply <message-id> [flags]
```

| Flag | Type | Default | Required | Description |
|------|------|---------|----------|-------------|
| `--body` | string | | Yes | Reply body |
| `--cc` | string | | No | CC recipients (comma-separated) |
| `--bcc` | string | | No | BCC recipients (comma-separated) |
| `--all` | bool | false | No | Reply to all recipients |

### Output Fields (JSON)

- `status` — Always `"sent"`
- `message_id` — New reply message ID
- `thread_id` — Thread ID
- `in_reply_to` — Original message ID

---

## gws gmail forward

Forwards an existing email message to new recipients. Preserves the original message content and attachments.

```
Usage: gws gmail forward <message-id> [flags]
```

| Flag | Type | Default | Required | Description |
|------|------|---------|----------|-------------|
| `--to` | string | | Yes | Recipient email addresses (comma-separated) |
| `--body` | string | | No | Optional note above the forwarded content |
| `--cc` | string | | No | CC recipients (comma-separated) |
| `--bcc` | string | | No | BCC recipients (comma-separated) |

### Output Fields (JSON)

- `status` — Always `"forwarded"`
- `message_id` — New forwarded message ID
- `thread_id` — Thread ID
- `forwarded_to` — Recipient addresses
- `original_id` — Original message ID

---

## gws gmail event-id

Extracts the Google Calendar event ID from a calendar invite email.

```
Usage: gws gmail event-id <message-id>
```

No additional flags. Parses the `eid` parameter from Google Calendar URLs in the email body and base64 decodes it.

### Output Fields (JSON)

- `message_id` — Source message ID
- `event_id` — Extracted calendar event ID
- `subject` — Email subject (for context)

---

## gws gmail labels

Lists all Gmail labels in the account.

```
Usage: gws gmail labels
```

No additional flags.

### Output Fields (JSON)

Returns an array of labels, each with:
- `id` — Label ID (e.g., `INBOX`, `SENT`, `Label_123`)
- `name` — Label name
- `type` — Label type (`system` or `user`)

---

## gws gmail label

Adds or removes labels from a Gmail message.

```
Usage: gws gmail label <message-id> [flags]
```

| Flag | Type | Default | Description |
|------|------|---------|-------------|
| `--add` | string | | Label names to add (comma-separated) |
| `--remove` | string | | Label names to remove (comma-separated) |

At least one of `--add` or `--remove` is required.

### Label Name Resolution

Label names are resolved case-insensitively. Use `gws gmail labels` to see available names. Both system labels (`INBOX`, `STARRED`, `IMPORTANT`, `UNREAD`) and user-created labels are supported.

### Common Patterns

| Action | Command |
|--------|---------|
| Star a message | `gws gmail label <id> --add "STARRED"` |
| Mark as read | `gws gmail label <id> --remove "UNREAD"` |
| Mark as unread | `gws gmail label <id> --add "UNREAD"` |
| Mark important | `gws gmail label <id> --add "IMPORTANT"` |
| Move to inbox | `gws gmail label <id> --add "INBOX"` |
| Remove from inbox | `gws gmail label <id> --remove "INBOX"` |

---

## gws gmail archive

Archives a Gmail message by removing the INBOX label.

```
Usage: gws gmail archive <message-id>
```

No additional flags. Equivalent to `gws gmail label <id> --remove "INBOX"`.

---

## gws gmail archive-thread

Archives all messages in a Gmail thread by removing the INBOX label and marking all messages as read.

```
Usage: gws gmail archive-thread <thread-id>
```

No additional flags. Use the `thread_id` from `gws gmail list` output. The command attempts each message update once. Check the exit code and the `archived`, `failed` and `total` counts, even on failure. If any update fails, the command exits nonzero and reports the first error on stderr. The status is `partial` for a mix of successes and failures, or `failed` if every update failed. Successful updates remain in effect.

### Output Fields (JSON)

- `status` — `"archived"`, `"partial"` or `"failed"`
- `thread_id` — Thread ID
- `archived` — Number of messages successfully archived
- `failed` — Number of messages that failed to archive
- `total` — Total messages in the thread

---

## gws gmail trash

Moves a Gmail message to the trash.

```
Usage: gws gmail trash <message-id>
```

No additional flags. Messages in trash are permanently deleted after 30 days.

---

## gws gmail untrash

Removes a Gmail message from the trash.

```
Usage: gws gmail untrash <message-id>
```

No additional flags. Restores the message to its previous location.

---

## gws gmail delete

This command, `batch-delete` and `delete-thread` require
[restricted full mailbox access](https://developers.google.com/workspace/gmail/api/auth/scopes)
(`https://mail.google.com/`). Prefer `trash` or `trash-thread`.
Ask the user for permission before running
`gws auth login --add --services gmail --full-mailbox`. It also requests
the standard Gmail scopes. For a read-only Gmail user, approval adds
permission to send mail, modify messages and manage Gmail settings.

Permanently deletes a Gmail message. This action cannot be undone.

```
Usage: gws gmail delete <message-id>
```

No additional flags.

---

## gws gmail batch-modify

Modifies labels on multiple Gmail messages at once.

```
Usage: gws gmail batch-modify [flags]
```

| Flag | Type | Default | Required | Description |
|------|------|---------|----------|-------------|
| `--ids` | string | | Yes | Comma-separated message IDs |
| `--add-labels` | string | | No | Label names to add (comma-separated) |
| `--remove-labels` | string | | No | Label names to remove (comma-separated) |

At least one of `--add-labels` or `--remove-labels` is required.

---

## gws gmail batch-delete

Permanently deletes multiple Gmail messages at once. This action cannot be undone.

```
Usage: gws gmail batch-delete [flags]
```

| Flag | Type | Default | Required | Description |
|------|------|---------|----------|-------------|
| `--ids` | string | | Yes | Comma-separated message IDs |

---

## gws gmail trash-thread

Moves all messages in a Gmail thread to the trash.

```
Usage: gws gmail trash-thread <thread-id>
```

No additional flags.

---

## gws gmail untrash-thread

Removes all messages in a Gmail thread from the trash.

```
Usage: gws gmail untrash-thread <thread-id>
```

No additional flags.

---

## gws gmail delete-thread

Permanently deletes all messages in a Gmail thread. This action cannot be undone.

```
Usage: gws gmail delete-thread <thread-id>
```

No additional flags.

---

## gws gmail label-info

Gets detailed information about a specific Gmail label.

```
Usage: gws gmail label-info [flags]
```

| Flag | Type | Default | Required | Description |
|------|------|---------|----------|-------------|
| `--id` | string | | Yes | Label ID |

### Output Fields (JSON)

- `id` — Label ID
- `name` — Label name
- `type` — Label type (`system` or `user`)
- `message_list_visibility` — Visibility in message list
- `label_list_visibility` — Visibility in label list
- `messages_total` — Total messages with this label
- `messages_unread` — Unread messages with this label
- `threads_total` — Total threads with this label
- `threads_unread` — Unread threads with this label

---

## gws gmail create-label

Creates a new Gmail label.

```
Usage: gws gmail create-label [flags]
```

| Flag | Type | Default | Required | Description |
|------|------|---------|----------|-------------|
| `--name` | string | | Yes | Label name |
| `--visibility` | string | | No | Message visibility: `labelShow`, `labelShowIfUnread`, `labelHide` |
| `--list-visibility` | string | | No | Label list visibility: `labelShow`, `labelHide` |

---

## gws gmail update-label

Updates an existing Gmail label.

```
Usage: gws gmail update-label [flags]
```

| Flag | Type | Default | Required | Description |
|------|------|---------|----------|-------------|
| `--id` | string | | Yes | Label ID |
| `--name` | string | | No | New label name |
| `--visibility` | string | | No | Message visibility: `labelShow`, `labelShowIfUnread`, `labelHide` |
| `--list-visibility` | string | | No | Label list visibility: `labelShow`, `labelHide` |

---

## gws gmail delete-label

Permanently deletes a Gmail label. Messages with this label are not deleted.

```
Usage: gws gmail delete-label [flags]
```

| Flag | Type | Default | Required | Description |
|------|------|---------|----------|-------------|
| `--id` | string | | Yes | Label ID |

---

## gws gmail drafts

Lists Gmail drafts.

```
Usage: gws gmail drafts [flags]
```

| Flag | Type | Default | Required | Description |
|------|------|---------|----------|-------------|
| `--max` | int | 10 | No | Maximum number of results |
| `--query` | string | | No | Gmail search query |

### Output Fields (JSON)

- `drafts` — Array of drafts, each with:
  - `id` — Draft ID
  - `message_id` — Associated message ID
- `count` — Total number of drafts returned

---

## gws gmail draft

Gets the content of a specific Gmail draft.

```
Usage: gws gmail draft [flags]
```

| Flag | Type | Default | Required | Description |
|------|------|---------|----------|-------------|
| `--id` | string | | Yes | Draft ID |

### Output Fields (JSON)

- `id` — Draft ID
- `message_id` — Associated message ID
- `headers` — Object with `subject`, `from`, `to`, `date`, `cc`, `bcc`
- `body` — Draft body text

---

## gws gmail create-draft

Creates a new Gmail draft message.

```
Usage: gws gmail create-draft [flags]
```

| Flag | Type | Default | Required | Description |
|------|------|---------|----------|-------------|
| `--to` | string | | Yes | Recipient email address |
| `--subject` | string | | No | Email subject |
| `--body` | string | | No | Email body |
| `--cc` | string | | No | CC recipients (comma-separated) |
| `--bcc` | string | | No | BCC recipients (comma-separated) |
| `--thread-id` | string | | No | Thread ID for reply draft |
| `--attachment` | stringArray | | No | File path to attach (repeatable) |

---

## gws gmail update-draft

Replaces the content of an existing Gmail draft.

```
Usage: gws gmail update-draft [flags]
```

| Flag | Type | Default | Required | Description |
|------|------|---------|----------|-------------|
| `--id` | string | | Yes | Draft ID |
| `--to` | string | | No | Recipient email address |
| `--subject` | string | | No | Email subject |
| `--body` | string | | No | Email body |
| `--cc` | string | | No | CC recipients (comma-separated) |
| `--bcc` | string | | No | BCC recipients (comma-separated) |

---

## gws gmail send-draft

Sends an existing Gmail draft.

```
Usage: gws gmail send-draft [flags]
```

| Flag | Type | Default | Required | Description |
|------|------|---------|----------|-------------|
| `--id` | string | | Yes | Draft ID |

### Output Fields (JSON)

- `status` — Always `"sent"`
- `message_id` — Sent message ID
- `thread_id` — Thread ID

---

## gws gmail delete-draft

Permanently deletes a Gmail draft.

```
Usage: gws gmail delete-draft [flags]
```

| Flag | Type | Default | Required | Description |
|------|------|---------|----------|-------------|
| `--id` | string | | Yes | Draft ID |

---

## gws gmail attachment

Downloads a Gmail message attachment to a local file.

```
Usage: gws gmail attachment [flags]
```

| Flag | Type | Default | Required | Description |
|------|------|---------|----------|-------------|
| `--message-id` | string | | Yes | Message ID |
| `--id` | string | | Yes | Attachment ID (from the `attachments` array on `gws gmail read` / `gws gmail thread`) |
| `--output` | string | | Yes | Output file path |

### Output Fields (JSON)

- `status` — Always `"downloaded"`
- `file` — Output file path
- `size` — File size in bytes

## gws gmail links

Fetches the full message and extracts `<a href>` anchors from `text/html` MIME parts. Read-only; no Gmail state is modified.

```
Usage: gws gmail links <message-id>
```

No flags beyond global flags.

### Output Fields (JSON)

- `message_id` — Message ID
- `links` — Array of anchor objects in document order (empty array when no anchors found)

Each link object:

| Field | Type | Description |
|-------|------|-------------|
| `text` | string | Visible anchor text |
| `href` | string | Full URL |
| `mime_part` | string | Always `"text/html"` |
| `google_docs_id` | string | (Google Docs only) document ID from URL path |
| `query` | string | (Google Docs only) raw query string |
| `fragment` | string | (Google Docs only) URL fragment including `#` |
| `tab_id` | string | (Google Docs only) `tab` query parameter value |

All non-empty `href` anchors are returned, including `mailto:` links. Google Docs metadata fields are omitted when not applicable.
