# Write operations (two-phase confirmation)

Owner decision (October 2026): the bridge is no longer read-only. All five
write capabilities — send, save draft, move, delete, flag mutation — are
available through MCP, but **every write requires a confirmation step, always**.
There is no direct (single-call) write path.

## Flow

```text
1. client calls mail_*_request  -> server validates + freezes exact payload
                                -> returns {pending_id, expires_at, summary}
2. user reviews summary
3. client calls mail_confirm {pending_id} -> server executes frozen payload once
```

Rules:

- `pending_id` values are random 128-bit IDs (base64url), single-use, and
  expire after `WORKMAIL_CONFIRM_TTL` (default 5m, range 1m–30m).
- The pending store is bounded to 32 operations and 128 MiB of staged bodies
  and attachments; new requests fail until pending operations are confirmed or
  expire.
- Confirm executes **exactly the frozen payload**: clients cannot change
  recipients, folders, message ids, or flags at confirm time.
- Unknown, reused, or expired IDs fail; the client must re-request.
- Bodies and their attachment contents are never echoed in request summaries or logs.
- BCC recipients travel in the submission envelope only, never in message headers.

## Tools

| Tool | Effect |
| --- | --- |
| `mail_send_request` | Stage an email send (To/Cc/Bcc, subject, text/HTML body, optional base64 attachments) |
| `mail_save_draft_request` | Stage storing a composed message in the Drafts folder; recipients and body are optional, attachments optional |
| `mail_move_request` | Stage moving one message to an existing folder |
| `mail_delete_request` | Stage permanent delete of one message |
| `mail_set_flags_request` | Stage flag update; allowlist: `\Seen`, `\Flagged`, `\Answered`, `\Draft` (`\Deleted` rejected — use the delete flow) |
| `mail_confirm` | Execute one staged operation by `pending_id` |

## Transports

Message references are backend-specific: IMAP tools take `uid`, JMAP tools take
the server-issued `id`. All other inputs and outputs are identical.

IMAP backend:

- Move/delete/flags use IMAPS with a `ReadOnly: false` SELECT, only inside the
  confirm step. Read paths still select `ReadOnly: true`.
- Save draft uses IMAP `APPEND` to the drafts mailbox with the `\Draft` flag:
  the `\Drafts` SPECIAL-USE mailbox when advertised, otherwise a folder named
  `Drafts`. The Bcc header is stored so the draft round-trips to a mail client.
- Send uses SMTP with verified TLS: implicit TLS on port 465, otherwise
  mandatory STARTTLS. TLS 1.2+, hostname verification, no bypass, except
  loopback test delivery without AUTH (GreenMail). Attachments are rendered as
  base64 `multipart/mixed` parts under the text/HTML body.
- SMTP identity defaults to the IMAP identity (`WORKMAIL_SMTP_HOST` defaults
  to `WORKMAIL_IMAP_HOST`, credentials and From default likewise) so a typical
  Zimbra setup needs no extra config; explicit `WORKMAIL_SMTP_*` overrides win.

JMAP backend (`WORKMAIL_BACKEND=jmap`):

- Move rewrites `mailboxIds` through `Email/set`; delete destroys the email;
  flags patch keywords (`$seen`, `$flagged`, `$answered`, `$draft`).
- Send creates a draft in the Drafts mailbox, submits it with
  `EmailSubmission` (the envelope carries Bcc), then files the draft in Sent.
- Save draft creates an `Email/set` entry in the drafts mailbox with the
  `$draft` keyword and never submits it.
- Attachments are uploaded to the session `uploadUrl` (RFC 8620 §6.1) as
  blobs before `Email/set`; the advertised `uploadUrl` host is never trusted,
  scheme and host come from `WORKMAIL_JMAP_URL`.
- `WORKMAIL_SMTP_*` is unused.

## Limits

- Recipients: `WORKMAIL_MAX_RECIPIENTS` (default 50, max 100).
- Bodies: bounded by `WORKMAIL_MAX_BODY_BYTES`; subject capped at 998 chars,
  control characters rejected (header-injection safe).
- Drafts: recipients optional, but subject or body required; same bounds as send.
- Attachments: up to 10 files; each file and their combined decoded size are
  bounded by `WORKMAIL_MAX_ATTACHMENT_BYTES`. Filenames must be 1–255 bytes
  without control characters or path separators; `content_type` defaults to
  `application/octet-stream` and cannot be `multipart/*`. `data_base64` is
  decoded with the size bound checked before the payload is frozen.
- Flags: allowlisted, Add/Remove conflicts rejected.
- Folders/destination: trimmed, max 1024 chars, control characters rejected.
- Every operation runs under `WORKMAIL_OPERATION_TIMEOUT`.

## Audit

Request and confirm steps log operation name, duration, and status only — no
recipients, subjects, bodies, attachment contents, folders, passwords, or tokens.
