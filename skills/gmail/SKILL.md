---
name: gws-gmail
version: 1.47.1
description: "Google Gmail CLI operations via gws. Use when users need to list emails, read messages, send email, manage labels, drafts, attachments, batch operations, or trash messages. Triggers: gmail, email, inbox, send email, mail, labels, archive, trash, drafts, attachments."
metadata:
  short-description: Google Gmail CLI operations
  compatibility: claude-code, codex-cli
---

# Google Gmail (gws gmail)

`gws gmail` provides CLI access to Gmail with structured JSON output.

> **Disclaimer:** `gws` is not the official Google CLI. This is an independent, open-source project not endorsed by or affiliated with Google.

## Dependency Check

**Before executing any `gws` command**, verify the CLI is installed:
```bash
gws version
```

If not found, install: `go install github.com/omriariav/workspace-cli/cmd/gws@latest`

## Authentication

Requires OAuth2 credentials. Run `gws auth status` to check.
If not authenticated: `gws auth login` (opens browser for OAuth consent).
For initial setup, see the `gws-auth` skill.

Prefer `gws gmail trash` or `gws gmail trash-thread` for recoverable deletion.
`delete`, `batch-delete` and `delete-thread` bypass Trash and require
`https://mail.google.com/`. Google treats this as a [restricted scope](https://developers.google.com/workspace/gmail/api/auth/scopes).
It gives full access to the mailbox, including reading, sending and permanently
deleting mail. Only request it with the user's explicit approval.

For stored OAuth logins, `gws auth status` shows `full_mailbox` only when
the scope list is recorded.
Standard Gmail access excludes this scope. To opt in while preserving other
services, use `gws auth login --add --services gmail --full-mailbox`.
This also requests the standard Gmail scopes. For a read-only Gmail user,
approving them adds permission to send mail, modify messages and manage settings.
The flag conflicts with `--readonly`. If the user declines, stop.

## Quick Command Reference

| Task | Command |
|------|---------|
| List recent emails | `gws gmail list` |
| List with labels | `gws gmail list --include-labels` |
| List all matches | `gws gmail list --query "label:work" --all` |
| List unread emails | `gws gmail list --query "is:unread"` |
| Search emails | `gws gmail list --query "from:user@example.com"` |
| Read a message | `gws gmail read <message-id>` |
| Extract HTML links | `gws gmail links <message-id>` |
| Read full thread | `gws gmail thread <thread-id>` |
| Send an email | `gws gmail send --to user@example.com --subject "Hi" --body "Hello"` |
| List all labels | `gws gmail labels` |
| Get label details | `gws gmail label-info --id Label_1` |
| Create a label | `gws gmail create-label --name "MyLabel"` |
| Update a label | `gws gmail update-label --id Label_1 --name "NewName"` |
| Delete a label | `gws gmail delete-label --id Label_1` |
| Add labels | `gws gmail label <message-id> --add "STARRED"` |
| Remove labels | `gws gmail label <message-id> --remove "UNREAD"` |
| Batch modify labels | `gws gmail batch-modify --ids "msg1,msg2" --add-labels "STARRED"` |
| Archive a message | `gws gmail archive <message-id>` |
| Archive a thread | `gws gmail archive-thread <thread-id>` |
| Trash a message | `gws gmail trash <message-id>` |
| Untrash a message | `gws gmail untrash <message-id>` |
| Delete a message | `gws gmail delete <message-id>` |
| Batch delete | `gws gmail batch-delete --ids "msg1,msg2"` |
| Trash a thread | `gws gmail trash-thread <thread-id>` |
| Untrash a thread | `gws gmail untrash-thread <thread-id>` |
| Delete a thread | `gws gmail delete-thread <thread-id>` |
| Reply to a message | `gws gmail reply <message-id> --body "Thanks!"` |
| Reply to all | `gws gmail reply <message-id> --body "Got it" --all` |
| Forward a message | `gws gmail forward <message-id> --to "user@example.com"` |
| Extract event ID | `gws gmail event-id <message-id>` |
| List drafts | `gws gmail drafts` |
| Get a draft | `gws gmail draft --id <draft-id>` |
| Create a draft | `gws gmail create-draft --to user@example.com --subject "Hi" --body "Hello"` |
| Update a draft | `gws gmail update-draft --id <draft-id> --body "Updated body"` |
| Send a draft | `gws gmail send-draft --id <draft-id>` |
| Delete a draft | `gws gmail delete-draft --id <draft-id>` |
| Download attachment | `gws gmail attachment --message-id <msg-id> --id <att-id> --output file.pdf` |

## Detailed Usage

### list — List recent messages/threads

```bash
gws gmail list [flags]
```

Lists recent threads across your mailbox, including sent and archived mail.
By default, Gmail excludes Spam and Trash. Use `gws gmail list --query "in:inbox"`
to list only threads with a message in the inbox.

The default output shows one result per thread. If a thread disappears between listing and reading it (HTTP 404), its ID appears in `not_found_thread_ids`. A 404 on an individual lookup does not cause failure. `count` includes only returned threads.

Check the exit code before using results, including with `--all`. For other unresolved thread lookups, `status` is `incomplete`, `threads` and `count` cover the successful reads, and `incomplete_thread_ids` and `incomplete_count` cover failed or unattempted lookups. The command exits nonzero and reports the first failure on stderr. Access errors stop further reads immediately. An initial access denial or a failed listing page returns an error without a list.

Use the global `--rate-limit N/s` or `--rate-limit N/m` flag to space requests per second or minute. The first request starts immediately. Every page, lookup and retry counts. Separate `gws` processes do not share a limit. By default, requests run without extra spacing.

All pages and lookups share up to 12 retries and three minutes of retry delays. Time spent waiting for `--rate-limit` does not use this budget. The CLI retries HTTP 429, Gmail's `rateLimitExceeded` and `userRateLimitExceeded` 403 responses, and HTTP 5xx. Permission errors and daily quota 403s fail immediately. `--raw` keeps the Gmail message response shape.

The first unresolved HTTP error determines the exit code. HTTP 429 and 403 responses with only the two rate-limit reasons above give exit 4 and `error_type: rate_limit`. A 403 reporting only exhausted quota or daily limits gives exit 1 and `error_type: quota_exceeded`. Check the quota or wait for a reset. Other 403s and 401s give exit 3. Server errors (5xx) give exit 4. For limits and 5xx errors, stderr includes `retry_after_seconds` only when Google supplies a usable `Retry-After` header.

- `thread_id` — Thread ID (use with `gws gmail thread`)
- `message_id` — ID of the latest message. If an earlier message matched `--query`,
  use `gws gmail thread <thread-id>` to find the matching message's `id`.
- `message_count` — Number of messages in the thread

**Flags:**
- `--max int` — Maximum number of results (default 10, use `--all` for unlimited)
- `--all` — Fetch all matching results (may take time for large result sets)
- `--query string` — Gmail search query (e.g., `is:unread`, `from:someone@example.com`)
- `--include-labels` — Include Gmail label IDs in the output for each thread

**Examples:**
```bash
gws gmail list --max 5
gws gmail list --query "is:unread"
gws gmail list --query "from:boss@company.com subject:urgent"
gws gmail list --query "after:2024/01/01 has:attachment"
gws gmail list --include-labels
gws gmail list --query "label:work" --all --rate-limit 5/s
```

### thread — Read a full thread

```bash
gws gmail thread <thread-id>
```

Reads and displays all messages in a Gmail thread (conversation). Use the `thread_id` from `gws gmail list` output. Returns all messages with headers, body, labels, and `attachments` (when present) — each entry exposes `filename`, `mime_type`, `size`, `attachment_id`, and `part_id`.

### read — Read a message

```bash
gws gmail read <message-id>
```

Reads and displays the content of a specific email message. For the latest message, use `message_id` from `gws gmail list`. To read a specific match, use its `id` from `gws gmail thread <thread-id>`. When the message has attachments, the response includes an `attachments` array. Each entry has `filename`, `mime_type`, `size`, `attachment_id`, and `part_id`; pass `attachment_id` to `gws gmail attachment --id <id>` to download.

```bash
ATT_ID=$(gws gmail read <msg-id> --format json | jq -r '.attachments[0].attachment_id')
gws gmail attachment --message-id <msg-id> --id "$ATT_ID" --output file.pdf
```

### send — Send an email

```bash
gws gmail send --to <email> --subject <subject> --body <body> [flags]
```

**Flags:**
- `--to string` — Recipient email address (required)
- `--subject string` — Email subject (required)
- `--body string` — Email body (required)
- `--cc string` — CC recipients (comma-separated)
- `--bcc string` — BCC recipients (comma-separated)
- `--attachment string` — File path to attach (repeatable)

**Examples:**
```bash
gws gmail send --to user@example.com --subject "Meeting" --body "Let's meet at 3pm"
gws gmail send --to user@example.com --cc team@example.com --subject "Update" --body "Status update"
gws gmail send --to user@example.com --subject "Report" --body "See attached" --attachment /tmp/report.pdf
gws gmail send --to user@example.com --subject "Files" --body "Multiple" --attachment /tmp/a.pdf --attachment /tmp/b.png
```

### labels — List all labels

```bash
gws gmail labels
```

Lists all Gmail labels in the account, including system labels (INBOX, SENT, etc.) and user-created labels.

### label — Add or remove labels

```bash
gws gmail label <message-id> [flags]
```

**Flags:**
- `--add string` — Label names to add (comma-separated)
- `--remove string` — Label names to remove (comma-separated)

Use `gws gmail labels` to see available label names.

**Examples:**
```bash
gws gmail label 18abc123 --add "STARRED"
gws gmail label 18abc123 --add "ActionNeeded,IMPORTANT" --remove "INBOX"
gws gmail label 18abc123 --remove "UNREAD"
```

### archive — Archive a message

```bash
gws gmail archive <message-id>
```

Archives a Gmail message by removing the INBOX label. The message remains accessible via search and labels.

### archive-thread — Archive all messages in a thread

```bash
gws gmail archive-thread <thread-id>
```

Archives all messages in a Gmail thread by removing the INBOX label and marking all messages as read. Use the `thread_id` from `gws gmail list` output. The command attempts each message update once. Check the exit code and the `archived`, `failed` and `total` counts, even on failure. If any update fails, the command exits nonzero and reports the first error on stderr. The status is `partial` for a mix of successes and failures, or `failed` if every update failed. Successful updates remain in effect.

### trash — Trash a message

```bash
gws gmail trash <message-id>
```

Moves a Gmail message to the trash. Messages in trash are permanently deleted after 30 days.

### reply — Reply to a message

```bash
gws gmail reply <message-id> --body <body> [flags]
```

Replies to an existing email message within its thread. Automatically sets threading headers (In-Reply-To, References), thread ID, and Re: subject prefix.

**Flags:**
- `--body string` — Reply body (required)
- `--cc string` — CC recipients (comma-separated)
- `--bcc string` — BCC recipients (comma-separated)
- `--all` — Reply to all recipients

**Examples:**
```bash
gws gmail reply 18abc123 --body "Thanks, got it!"
gws gmail reply 18abc123 --body "Adding someone" --cc extra@example.com
gws gmail reply 18abc123 --body "Sounds good" --all
```

### forward — Forward a message

```bash
gws gmail forward <message-id> --to <recipients> [flags]
```

Forwards an existing email message to new recipients. Preserves the original message content and attachments. Adds a "Fwd:" prefix to the subject.

**Flags:**
- `--to string` — Recipient email addresses (comma-separated, required)
- `--body string` — Optional note above the forwarded content
- `--cc string` — CC recipients (comma-separated)
- `--bcc string` — BCC recipients (comma-separated)

**Examples:**
```bash
gws gmail forward 18abc123 --to "user@example.com"
gws gmail forward 18abc123 --to "user1@example.com,user2@example.com" --body "FYI"
gws gmail forward 18abc123 --to "user@example.com" --cc "manager@example.com"
```

### event-id — Extract calendar event ID from an invite email

```bash
gws gmail event-id <message-id>
```

Extracts the Google Calendar event ID from a calendar invite email by parsing the `eid` parameter from Google Calendar URLs in the email body and base64 decoding it.

**Examples:**
```bash
gws gmail event-id 19c041be3fcd1b79
gws gmail event-id 19c041be3fcd1b79 | jq -r '.event_id' | xargs -I{} gws calendar rsvp {} --response accepted
```

## Output Modes

```bash
gws gmail list --format json    # Structured JSON (default)
gws gmail list --format yaml    # YAML format
gws gmail list --format text    # Human-readable text
```

### untrash — Remove a message from trash

```bash
gws gmail untrash <message-id>
```

Removes a Gmail message from the trash, restoring it to its previous location.

### delete — Permanently delete a message

```bash
gws gmail delete <message-id>
```

Permanently deletes a Gmail message. This action cannot be undone.

### batch-modify — Modify labels on multiple messages

```bash
gws gmail batch-modify --ids <comma-separated-ids> [flags]
```

**Flags:**
- `--ids string` — Comma-separated message IDs (required)
- `--add-labels string` — Label names to add (comma-separated)
- `--remove-labels string` — Label names to remove (comma-separated)

**Examples:**
```bash
gws gmail batch-modify --ids "msg1,msg2,msg3" --add-labels "STARRED"
gws gmail batch-modify --ids "msg1,msg2" --remove-labels "INBOX,UNREAD"
gws gmail batch-modify --ids "msg1,msg2" --add-labels "ActionNeeded" --remove-labels "INBOX"
```

### batch-delete — Permanently delete multiple messages

```bash
gws gmail batch-delete --ids <comma-separated-ids>
```

**Flags:**
- `--ids string` — Comma-separated message IDs (required)

### trash-thread — Move a thread to trash

```bash
gws gmail trash-thread <thread-id>
```

Moves all messages in a Gmail thread to the trash.

### untrash-thread — Remove a thread from trash

```bash
gws gmail untrash-thread <thread-id>
```

Removes all messages in a Gmail thread from the trash.

### delete-thread — Permanently delete a thread

```bash
gws gmail delete-thread <thread-id>
```

Permanently deletes all messages in a Gmail thread. This action cannot be undone.

### label-info — Get label details

```bash
gws gmail label-info --id <label-id>
```

**Flags:**
- `--id string` — Label ID (required)

Returns detailed information including message/thread counts and visibility settings.

### create-label — Create a new label

```bash
gws gmail create-label --name <label-name> [flags]
```

**Flags:**
- `--name string` — Label name (required)
- `--visibility string` — Message visibility: `labelShow`, `labelShowIfUnread`, `labelHide`
- `--list-visibility string` — Label list visibility: `labelShow`, `labelHide`

**Examples:**
```bash
gws gmail create-label --name "ProjectX"
gws gmail create-label --name "Archive/2024" --visibility labelHide
```

### update-label — Update a label

```bash
gws gmail update-label --id <label-id> [flags]
```

**Flags:**
- `--id string` — Label ID (required)
- `--name string` — New label name
- `--visibility string` — Message visibility: `labelShow`, `labelShowIfUnread`, `labelHide`
- `--list-visibility string` — Label list visibility: `labelShow`, `labelHide`

### delete-label — Delete a label

```bash
gws gmail delete-label --id <label-id>
```

**Flags:**
- `--id string` — Label ID (required)

Permanently deletes a Gmail label. Messages with this label are not deleted.

### drafts — List drafts

```bash
gws gmail drafts [flags]
```

**Flags:**
- `--max int` — Maximum number of results (default 10)
- `--query string` — Gmail search query

### draft — Get a draft by ID

```bash
gws gmail draft --id <draft-id>
```

**Flags:**
- `--id string` — Draft ID (required)

Returns full draft content including headers and body.

### create-draft — Create a draft

```bash
gws gmail create-draft --to <email> [flags]
```

**Flags:**
- `--to string` — Recipient email address (required)
- `--subject string` — Email subject
- `--body string` — Email body
- `--cc string` — CC recipients (comma-separated)
- `--bcc string` — BCC recipients (comma-separated)
- `--thread-id string` — Thread ID for reply draft
- `--attachment string` — File path to attach (repeatable)

**Examples:**
```bash
gws gmail create-draft --to user@example.com --subject "Draft" --body "Work in progress"
gws gmail create-draft --to user@example.com --subject "Re: Topic" --thread-id thread123
gws gmail create-draft --to user@example.com --subject "Draft" --body "See attached" --attachment /tmp/file.pdf
```

### update-draft — Update a draft

```bash
gws gmail update-draft --id <draft-id> [flags]
```

**Flags:**
- `--id string` — Draft ID (required)
- `--to string` — Recipient email address
- `--subject string` — Email subject
- `--body string` — Email body
- `--cc string` — CC recipients (comma-separated)
- `--bcc string` — BCC recipients (comma-separated)

### send-draft — Send an existing draft

```bash
gws gmail send-draft --id <draft-id>
```

**Flags:**
- `--id string` — Draft ID (required)

### delete-draft — Delete a draft

```bash
gws gmail delete-draft --id <draft-id>
```

**Flags:**
- `--id string` — Draft ID (required)

### attachment — Download an attachment

```bash
gws gmail attachment --message-id <msg-id> --id <attachment-id> --output <file-path>
```

**Flags:**
- `--message-id string` — Message ID (required)
- `--id string` — Attachment ID (required)
- `--output string` — Output file path (required)

Discover the `--id` value from the `attachments` array on `gws gmail read` or `gws gmail thread` output. Each entry includes `filename`, `mime_type`, `size`, `attachment_id`, and `part_id`.

**Examples:**
```bash
gws gmail attachment --message-id 18abc123 --id ANGjdJ9x --output report.pdf

# End-to-end: discover the attachment ID and download it.
ATT_ID=$(gws gmail read 18abc123 --format json | jq -r '.attachments[0].attachment_id')
gws gmail attachment --message-id 18abc123 --id "$ATT_ID" --output report.pdf
```

### links — Extract HTML anchor links from a message

```bash
gws gmail links <message-id>
```

Fetches the full message and extracts `<a href>` anchors from `text/html` MIME parts. Useful when a message's plain text body contains visible labels like "Notes by Gemini" or "Open meeting notes" but the underlying URL is only present in the HTML part.

Returns `message_id` and a `links` array in document order. Each entry has:
- `text` — Visible anchor text
- `href` — Full URL
- `mime_part` — Always `"text/html"`
- `google_docs_id` — (Google Docs only) document ID parsed from the URL path
- `query` — (Google Docs only) raw query string, e.g. `usp=sharing`
- `fragment` — (Google Docs only) URL fragment including `#`, e.g. `#heading=h.abc`
- `tab_id` — (Google Docs only) tab ID from the `tab` query parameter, e.g. `t.0`

All non-empty `href` anchors are returned, including `mailto:` links. Google Docs metadata fields are only present when applicable.

**Examples:**
```bash
gws gmail links 18abc123 --format json

# Gemini Notes flow: find the Google Doc URL in a Gemini Notes email.
DOC_URL=$(gws gmail links 18abc123 --format json | jq -r '.links[] | select(.text == "Notes by Gemini") | .href')
DOC_ID=$(gws gmail links 18abc123 --format json | jq -r '.links[] | select(.google_docs_id) | .google_docs_id' | head -1)
gws docs read "$DOC_ID"
```

## Tips for AI Agents

- Always use `--format json` (the default) for programmatic parsing
- To search your sent mail broadly, use a bare address in the query, as in
  `gws gmail list --query "from:me user@example.com"`. To search the To
  and Cc fields explicitly, use `--query "from:me {to:user@example.com cc:user@example.com}"`.
- By default, `gws gmail list` shows one `message_id` per thread. It identifies
  the last message, which may be someone else's reply. Pass `thread_id` to
  `gws gmail thread <thread-id>` to read the whole conversation. Find the
  matching message's `id` before using `read`, `label`, `archive` or `trash`.
- Gmail search query syntax supports operators like `is:`, `from:`, `to:`, `subject:`, `after:`, `before:`, `has:`, `label:`
- When managing labels, run `gws gmail labels` first to see available label names and IDs
- Archive is a shortcut for `gws gmail label <id> --remove "INBOX"`
- Use `gws gmail archive-thread <thread-id>` to archive all messages in a conversation at once (archives + marks read)
- To mark as read: `gws gmail label <id> --remove "UNREAD"`
- To star a message: `gws gmail label <id> --add "STARRED"`
- Use `--include-labels` with `list` to see which Gmail labels are applied to each thread
- Use `--all` with `list` to fetch every matching result (bypasses the default 10 limit)
- Use `--quiet` on any command to suppress JSON output (useful for scripted archive/label actions)
