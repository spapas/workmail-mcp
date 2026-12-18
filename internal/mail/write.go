// Package mail defines the transport-independent mailbox domain.
//
// Write operations are always two-phase: a request step validates and freezes
// the exact operation, and a confirm step executes the frozen payload by ID.
// There is intentionally no direct (single-call) write path.
package mail

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"net/mail"
	"strings"
)

// Pending operation kinds. One kind per write capability.
const (
	PendingKindSend      = "send"
	PendingKindSaveDraft = "save_draft"
	PendingKindMove      = "move"
	PendingKindDelete    = "delete"
	PendingKindSetFlag   = "set_flags"
)

// AllowedFlags is the bounded set of IMAP flags mutable through the write tools.
// \Deleted is intentionally excluded: deletion has its own confirmed flow.
var AllowedFlags = []string{"\\Seen", "\\Flagged", "\\Answered", "\\Draft"}

// maxIDChars caps In-Reply-To and each References entry (raw header bytes).
const maxIDChars = 1024

// MaxSubjectRunes caps subject headers (RFC 5322 line limit, conservative).
const MaxSubjectRunes = 998

// MaxAttachments caps the number of files attached to one send or draft.
const MaxAttachments = 10

// DefaultAttachmentType is the media type used when a caller omits content_type.
const DefaultAttachmentType = "application/octet-stream"

// OutgoingAttachment is one file attached to a send or draft request.
type OutgoingAttachment struct {
	Filename    string
	ContentType string
	Data        []byte
}

// SendRequest is a bounded request to send one email message.
type SendRequest struct {
	To          []string
	Cc          []string
	Bcc         []string
	Subject     string
	BodyText    string
	BodyHTML    string
	InReplyTo   string
	References  []string
	Attachments []OutgoingAttachment
}

// SendReceipt is the result of an executed send.
type SendReceipt struct {
	ToCount     int    `json:"to_count"`
	CcCount     int    `json:"cc_count"`
	BccCount    int    `json:"bcc_count"`
	Attachments int    `json:"attachments,omitempty"`
	Subject     string `json:"subject,omitempty"`
	MessageID   string `json:"message_id,omitempty"`
}

// DraftRequest stores a composed message in the Drafts folder. A draft is an
// unsent message, so it reuses the send payload shape.
type DraftRequest = SendRequest

// DraftReceipt is the result of a stored draft.
type DraftReceipt struct {
	Folder      string `json:"folder"`
	UID         uint32 `json:"uid,omitempty"`
	ID          string `json:"id,omitempty"`
	Attachments int    `json:"attachments,omitempty"`
	Subject     string `json:"subject,omitempty"`
	MessageID   string `json:"message_id,omitempty"`
}

// MoveRequest moves one message to another existing folder.
type MoveRequest struct {
	Target Ref
	Dest   string
}

// MoveResult is the result of an executed move.
type MoveResult struct {
	Folder string `json:"folder"`
	UID    uint32 `json:"uid"`
	Dest   string `json:"dest"`
	Moved  bool   `json:"moved"`
	ID     string `json:"id,omitempty"`
}

// DeleteRequest permanently deletes one message (STORE \Deleted + expunge).
type DeleteRequest struct {
	Target Ref
}

// DeleteResult is the result of an executed delete.
type DeleteResult struct {
	Folder  string `json:"folder"`
	UID     uint32 `json:"uid"`
	Deleted bool   `json:"deleted"`
	ID      string `json:"id,omitempty"`
}

// FlagsRequest adds and/or removes IMAP flags on one message.
type FlagsRequest struct {
	Target Ref
	Add    []string
	Remove []string
}

// FlagsResult is the result of an executed flag mutation.
type FlagsResult struct {
	Folder  string   `json:"folder"`
	UID     uint32   `json:"uid"`
	Added   []string `json:"added,omitempty"`
	Removed []string `json:"removed,omitempty"`
	ID      string   `json:"id,omitempty"`
}

// WriteService is the write capability surface. Every method executes an
// already-confirmed (frozen) payload; validation happens before the pending
// operation is created, and implementations must re-validate defensively.
type WriteService interface {
	SendMessage(ctx context.Context, req SendRequest) (SendReceipt, error)
	SaveDraft(ctx context.Context, req DraftRequest) (DraftReceipt, error)
	MoveMessage(ctx context.Context, req MoveRequest) (MoveResult, error)
	DeleteMessage(ctx context.Context, req DeleteRequest) (DeleteResult, error)
	SetFlags(ctx context.Context, req FlagsRequest) (FlagsResult, error)
}

// NormalizeFolder trims and validates a folder name, falling back to def when empty.
func NormalizeFolder(folder, def string) (string, error) {
	folder = strings.TrimSpace(folder)
	if folder == "" {
		folder = def
	}
	if folder == "" || len(folder) > 1024 || strings.ContainsAny(folder, "\x00\r\n") {
		return "", errors.New("invalid folder name")
	}
	return folder, nil
}

// ValidateUID requires a non-zero IMAP UID.
func ValidateUID(uid uint32) error {
	if uid == 0 {
		return errors.New("uid must be greater than zero")
	}
	return nil
}

// ParseAddresses parses and validates a recipient list. Empty entries are
// dropped; each remaining entry must be a valid RFC 5322 address.
func ParseAddresses(list []string) ([]string, error) {
	out := make([]string, 0, len(list))
	for _, raw := range list {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		addr, err := mail.ParseAddress(raw)
		if err != nil {
			return nil, fmt.Errorf("invalid recipient %q: %w", raw, err)
		}
		out = append(out, addr.String())
	}
	return out, nil
}

// composeBody states whether the caller must provide a body.
type composeBody int

const (
	bodyRequired composeBody = iota
	bodyOptional
)

// ValidateSend checks a send request against bounded limits. maxRecipients
// caps To+Cc+Bcc, maxBodyBytes caps BodyText+BodyHTML, maxAttachmentBytes caps
// each attachment and their combined size, maxSubjectRunes caps subject.
func ValidateSend(req *SendRequest, maxRecipients int, maxBodyBytes, maxAttachmentBytes int64, maxSubjectRunes int) error {
	if len(req.To)+len(req.Cc)+len(req.Bcc) == 0 {
		return errors.New("at least one recipient in to, cc, or bcc is required")
	}
	return validateCompose(req, maxRecipients, maxBodyBytes, maxAttachmentBytes, maxSubjectRunes, bodyRequired)
}

// ValidateDraft checks a draft request against bounded limits. Drafts may omit
// recipients, but must carry a subject or a body so a stored draft is usable.
func ValidateDraft(req *DraftRequest, maxRecipients int, maxBodyBytes, maxAttachmentBytes int64, maxSubjectRunes int) error {
	return validateCompose(req, maxRecipients, maxBodyBytes, maxAttachmentBytes, maxSubjectRunes, bodyOptional)
}

func validateCompose(req *SendRequest, maxRecipients int, maxBodyBytes, maxAttachmentBytes int64, maxSubjectRunes int, body composeBody) error {
	if len(req.To)+len(req.Cc)+len(req.Bcc) > maxRecipients {
		return fmt.Errorf("recipient count exceeds limit %d", maxRecipients)
	}
	for name, list := range map[string][]string{"to": req.To, "cc": req.Cc, "bcc": req.Bcc} {
		for _, raw := range list {
			if len(raw) > 1024 {
				return fmt.Errorf("%s recipient exceeds 1024 characters", name)
			}
			if strings.ContainsAny(raw, "\x00\r\n") {
				return fmt.Errorf("%s recipient contains invalid control characters", name)
			}
		}
	}
	if _, err := ParseAddresses(append(append(append([]string{}, req.To...), req.Cc...), req.Bcc...)); err != nil {
		return err
	}
	if strings.ContainsAny(req.Subject, "\x00\r\n") {
		return errors.New("subject contains invalid control characters")
	}
	if len([]rune(req.Subject)) > maxSubjectRunes {
		return fmt.Errorf("subject exceeds %d characters", maxSubjectRunes)
	}
	if err := checkMsgIDs(req.InReplyTo, req.References); err != nil {
		return err
	}
	if int64(len(req.BodyText)+len(req.BodyHTML)) > maxBodyBytes {
		return fmt.Errorf("body exceeds limit %d", maxBodyBytes)
	}
	emptyBody := strings.TrimSpace(req.BodyText) == "" && strings.TrimSpace(req.BodyHTML) == ""
	if body == bodyRequired && emptyBody {
		return errors.New("body_text or body_html is required")
	}
	if body == bodyOptional && emptyBody && strings.TrimSpace(req.Subject) == "" {
		return errors.New("subject or body_text/body_html is required")
	}
	if err := checkAttachments(req.Attachments, maxAttachmentBytes); err != nil {
		return err
	}
	return nil
}

// checkAttachments validates each outgoing attachment and caps both the
// per-file and combined payload at maxBytes.
func checkAttachments(list []OutgoingAttachment, maxBytes int64) error {
	if len(list) > MaxAttachments {
		return fmt.Errorf("attachment count exceeds limit %d", MaxAttachments)
	}

	var total int64
	for _, att := range list {
		if err := checkAttachment(att); err != nil {
			return err
		}

		size := int64(len(att.Data))
		if size > maxBytes {
			return fmt.Errorf("attachment %q exceeds limit %d", att.Filename, maxBytes)
		}

		total += size
		if total > maxBytes {
			return fmt.Errorf("attachments exceed combined limit %d", maxBytes)
		}
	}

	return nil
}

func checkAttachment(att OutgoingAttachment) error {
	name := strings.TrimSpace(att.Filename)
	if name == "" || len(name) > 255 {
		return errors.New("attachment filename is required and must be at most 255 bytes")
	}

	for _, r := range name {
		if r < 0x20 || r == 0x7f || r == '/' || r == '\\' {
			return fmt.Errorf("attachment filename %q contains invalid characters", att.Filename)
		}
	}

	raw := strings.TrimSpace(att.ContentType)
	if raw == "" {
		return nil
	}

	if len(raw) > 255 {
		return fmt.Errorf("attachment %q content_type exceeds 255 bytes", name)
	}

	ct, _, err := mime.ParseMediaType(raw)
	if err != nil {
		return fmt.Errorf("attachment %q has invalid content_type: %w", name, err)
	}

	if strings.HasPrefix(strings.ToLower(ct), "multipart/") {
		return fmt.Errorf("attachment %q content_type cannot be multipart", name)
	}

	return nil
}

// AttachmentMediaType returns the base media type used on the wire,
// falling back to DefaultAttachmentType.
func AttachmentMediaType(raw string) string {
	ct, _, err := mime.ParseMediaType(strings.TrimSpace(raw))
	if err != nil || ct == "" {
		return DefaultAttachmentType
	}

	return ct
}

// DecodeAttachment decodes one base64 attachment payload bounded by maxBytes.
func DecodeAttachment(dataBase64 string, maxBytes int64) ([]byte, error) {
	raw := strings.TrimSpace(dataBase64)
	if int64(len(raw)) > int64(base64.StdEncoding.EncodedLen(int(maxBytes))) {
		return nil, fmt.Errorf("attachment exceeds limit %d", maxBytes)
	}

	data, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return nil, fmt.Errorf("attachment data_base64: %w", err)
	}

	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("attachment exceeds limit %d", maxBytes)
	}

	return data, nil
}

// checkMsgIDs rejects header injection via In-Reply-To/References.
// IDs render as raw headers, so CRLF is forbidden and length is bounded.
func checkMsgIDs(reply string, refs []string) error {
	if strings.ContainsAny(reply, "\x00\r\n") {
		return errors.New("in_reply_to contains invalid control characters")
	}

	if len([]rune(reply)) > maxIDChars {
		return fmt.Errorf("in_reply_to exceeds %d characters", maxIDChars)
	}

	if len(refs) > maxIDChars {
		return fmt.Errorf("too many references (limit %d)", maxIDChars)
	}

	for _, r := range refs {
		if strings.ContainsAny(r, "\x00\r\n") {
			return errors.New("references contains invalid control characters")
		}

		if len([]rune(r)) > maxIDChars {
			return fmt.Errorf("reference exceeds %d characters", maxIDChars)
		}
	}

	return nil
}

// NormalizeFlags validates flag names against the allowlist and returns them
// in canonical "\Seen" form, deduplicated with Add/Remove conflicts rejected.
func NormalizeFlags(add, remove []string) (normAdd, normRemove []string, err error) {
	norm := func(list []string) ([]string, error) {
		out := []string{}
		seen := map[string]bool{}
		for _, raw := range list {
			raw = strings.TrimSpace(raw)
			if raw == "" {
				continue
			}
			canon := "\\" + strings.TrimPrefix(strings.TrimSpace(raw), "\\")
			matched := false
			for _, allowed := range AllowedFlags {
				if strings.EqualFold(canon, allowed) {
					canon = allowed
					matched = true
					break
				}
			}
			if !matched {
				return nil, fmt.Errorf("flag %q is not allowed", raw)
			}
			if !seen[canon] {
				seen[canon] = true
				out = append(out, canon)
			}
		}
		return out, nil
	}
	normAdd, err = norm(add)
	if err != nil {
		return nil, nil, err
	}
	normRemove, err = norm(remove)
	if err != nil {
		return nil, nil, err
	}
	for _, a := range normAdd {
		for _, r := range normRemove {
			if strings.EqualFold(a, r) {
				return nil, nil, fmt.Errorf("flag %q cannot be both added and removed", a)
			}
		}
	}
	if len(normAdd) == 0 && len(normRemove) == 0 {
		return nil, nil, errors.New("at least one flag in add or remove is required")
	}
	return normAdd, normRemove, nil
}
