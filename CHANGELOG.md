# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/).

## [Unreleased]

## [0.8.0] - 2026-12-21

### Changed

- MCP tools publish annotations: read tools are read-only and idempotent,
  `*_request` tools are non-destructive, and `mail_confirm` is destructive.
- Pending confirmation store is bounded to 32 operations and 128 MiB; HTTP
  MCP request bodies are capped at twice `WORKMAIL_MAX_ATTACHMENT_BYTES` plus
  1 MiB.
- Config loading defers `*_FILE` secret errors to the backend that needs them,
  so unused secret files cannot block startup.
- CI runs `go test -race` and weekly `govulncheck`; integration tests use
  GreenMail 2.1.18.
- `SIGTERM` triggers graceful shutdown on Linux.

## [0.7.0] - 2026-12-18

### Added

- `mail_send_request` and `mail_save_draft_request` accept an `attachments`
  array (`filename`, optional `content_type`, base64 `data_base64`), bounded
  to 10 files with each and combined decoded size capped by
  `WORKMAIL_MAX_ATTACHMENT_BYTES`. IMAP renders base64 `multipart/mixed` parts;
  JMAP uploads blobs to the session `uploadUrl` before `Email/set`.

## [0.6.1] - 2026-12-14

### Changed

- Bump Go toolchain to 1.27.5 to clear four standard-library advisories.
- Bump `modelcontextprotocol/go-sdk` to v1.9.1, `go-imap/v2` to
  v2.0.0-beta.10, `jsonschema-go` to v0.4.4, `x/sys` to v0.51.0, and
  `x/text` to v0.45.0.

## [0.6.0] - 2026-12-10

### Added

- `mail_save_draft_request` plus `mail_confirm`: store a composed message in
  the Drafts folder through the two-phase write flow. IMAP appends the message
  with the `\Draft` flag (SPECIAL-USE `\Drafts`, otherwise a folder named
  `Drafts`); JMAP creates it with `Email/set` and the `$draft` keyword.
  Recipients and body are optional while composing, but a subject or body is
  required.

### Fixed

- MCP integration harness now drains server stderr. Audit logs used to fill the
  pipe buffer and stall the suite mid-request.

### Changed

- The 998-character subject cap is a shared `mail.MaxSubjectRunes` constant
  instead of a literal repeated in every backend and tool.

## [0.5.1] - 2026-12-02

### Added

- Deterministic JMAP MCP integration suite (`scripts/integration-test-jmap.sh`
  plus an in-repo RFC 8620/8621 fixture): all twelve tools, id-based refs, the
  full two-phase write flow, and guardrails. Runs in CI without Docker.

### Fixed

- JMAP: derive the `Blob/get` response cap from `WORKMAIL_MAX_ATTACHMENT_BYTES`
  instead of a fixed 8 MiB, which rejected attachments above roughly 6 MiB.
  Decoded attachment bytes are checked against the limit as well.
- JMAP send: include `bodyValues` for HTML parts, so HTML bodies are no longer
  dropped and HTML-only sends are valid.

### Changed

- Document JMAP throughout: README, `docs/WRITE.md`, `docs/CLIENTS.md`,
  `docs/ROADMAP.md`, `SECURITY.md`, `AGENTS.md`, `.env.example`, and the
  `doctor` help text.

## [0.5.0] - 2026-11-19

### Added

- JMAP backend (`WORKMAIL_BACKEND=jmap`) behind the existing
  `mail.Service`/`mail.WriteService` interfaces: all seven reads
  plus the full two-phase write flow against JMAP (verified live
  against Stalwart). Message identity is the server-issued `id`
  used in place of `uid`; `uid` tool inputs are now optional.

## [0.4.3] - 2026-11-19

### Changed

- Update `go-imap/v2` to `v2.0.0-beta.9`: IMAP client robustness
  fixes (COPYUID connection handling, unsolicited LIST, error
  wrapping) plus NOTIFY and RFC 9979 flags support. No API change
  for our use.

## [0.4.2] - 2026-11-19

### Fixed

- `ValidateSend`: reject header injection via `In-Reply-To`/`References`
  (control characters rejected, length bounded).
- SMTP: require verified TLS (implicit TLS on 465, else mandatory
  STARTTLS); plaintext kept only for loopback test delivery without
  AUTH. Closes STRIPTLS fallback.
- Expunge: require UIDPLUS (`UIDExpunge` only); drop global `Expunge`
  fallback that could delete unrelated `\Deleted` messages.
- `GetThread`: skip mailbox-derived IDs exceeding `MaxQueryLength`.
- MIME: rune-aligned body truncation (no split UTF-8).
- Config: `validateLimits` rejects bad `WORKMAIL_IMAP_PORT`.
- Docs: fix stale read-only claim in `ARCHITECTURE.md`; clarify SMTP
  TLS in `README.md` and `docs/WRITE.md`.

## [0.4.1] - 2026-11-04

### Fixed

- `README.md`: manual `tools/list` smoke test now documents all twelve tools
  (seven reads plus the two-phase write flow) instead of only the seven reads.
- `docs/ROADMAP.md`: mark OpenCode MCP stdio end-to-end validation on the
  owner's Windows machine (`mail_list_folders`, `mail_search`, `mail_get`,
  `mail_stats` against Zimbra); remaining Zimbra items are `mail_recent`,
  `mail_get_attachment`, and `mail_get_thread`.

## [0.4.0] - 2026-10-13

### Added

- Read-only `mail_stats` tool: total/unseen counts per folder via IMAP
  STATUS (counts only, no message content, no flag changes).

## [0.3.0] - 2026-10-12

### Added

- IMAP flags (`\Seen`, `\Flagged`, `\Answered`, `\Draft`, `\Deleted`) in
  message summaries returned by `mail_search`, `mail_recent`, `mail_get`,
  and `mail_get_thread` (via `FETCH FLAGS`, read-only; reading still never
  sets `\Seen`).

## [0.2.0] - 2026-10-10

### Added

- Starter governance: `LICENSE` (MIT), `CONTRIBUTING.md`, this changelog, `.editorconfig`, `.gitattributes`.
- Agent-oriented `AGENTS.md` sections: quick commands, repo map, definition of done.
- Two-phase write operations with mandatory confirmation (`docs/WRITE.md`):
  `mail_send_request`, `mail_move_request`, `mail_delete_request`,
  `mail_set_flags_request` plus `mail_confirm` (single-use expiring IDs, frozen
  payloads, no direct write path). Verified-TLS SMTP send with IMAP-identity
  defaults; IMAP move (MOVE or COPY fallback), delete (STORE `\Deleted` +
  expunge), and allowlisted flag mutation; new SMTP config, `WORKMAIL_MAX_RECIPIENTS`,
   and `WORKMAIL_CONFIRM_TTL` bounds.
- GreenMail IMAPS integration coverage for the write flow
  (`integration/mcp_write.py`): request + confirm for flags, move, delete,
  and send, plus guardrail assertions (validation rejections, single-use and
  unknown confirmation IDs).

## [0.1.1] - 2026-10-10

### Added

- GreenMail IMAPS integration suite (read tools), `doctor --latest-subject`
  probe, and manual MCP stdio smoke tests.
- MCP Go SDK 1.7.0.

## [0.1.0] - 2026-10-10

### Added

- Read-only IMAPS bridge with six MCP tools: `mail_list_folders`, `mail_search`, `mail_recent`, `mail_get`, `mail_get_attachment`, `mail_get_thread`.
- MCP stdio transport (Hermes) and loopback-only authenticated HTTP transport (ChatGPT Secure MCP Tunnel path).
- Env-only config with `*_FILE` secrets, `doctor`, `token`, `version` commands.
- Deterministic GreenMail IMAPS integration suite covering all six tools.
- Docs: `README.md`, `docs/ARCHITECTURE.md`, `docs/CLIENTS.md`, `docs/ROADMAP.md`, `SECURITY.md`.
