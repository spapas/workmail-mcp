package mail

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"
)

func TestValidateSend(t *testing.T) {
	ok := SendRequest{To: []string{"a@example.com"}, Subject: "hi", BodyText: "hello"}
	if err := ValidateSend(&ok, 50, 1<<20, 1<<20, 998); err != nil {
		t.Fatalf("valid send rejected: %v", err)
	}
	noRecipient := SendRequest{Subject: "hi", BodyText: "x"}
	if err := ValidateSend(&noRecipient, 50, 1<<20, 1<<20, 998); err == nil {
		t.Fatal("expected recipient error")
	}
	bad := SendRequest{To: []string{"not-an-email"}, BodyText: "x"}
	if err := ValidateSend(&bad, 50, 1<<20, 1<<20, 998); err == nil {
		t.Fatal("expected address error")
	}
	big := SendRequest{To: []string{"a@example.com"}, BodyText: strings.Repeat("x", 100)}
	if err := ValidateSend(&big, 50, 10, 1<<20, 998); err == nil {
		t.Fatal("expected body limit error")
	}
	inject := SendRequest{To: []string{"a@example.com"}, Subject: "a\r\nBcc: x", BodyText: "x"}
	if err := ValidateSend(&inject, 50, 1<<20, 1<<20, 998); err == nil {
		t.Fatal("expected subject injection error")
	}
}

func TestValidateSendRejectsIDInjection(t *testing.T) {
	// In-Reply-To / References render as raw headers: CRLF must fail.
	base := SendRequest{To: []string{"a@example.com"}, Subject: "hi", BodyText: "x"}

	withCRLF := base
	withCRLF.InReplyTo = "<id@example.com>\r\nBcc: evil@example.com"
	if err := ValidateSend(&withCRLF, 50, 1<<20, 1<<20, 998); err == nil {
		t.Fatal("expected In-Reply-To injection error")
	}

	withRef := base
	withRef.References = []string{"<ok@example.com>", "bad\r\nHeader: x"}
	if err := ValidateSend(&withRef, 50, 1<<20, 1<<20, 998); err == nil {
		t.Fatal("expected References injection error")
	}

	tooLong := base
	tooLong.InReplyTo = "<" + strings.Repeat("a", 2048) + ">"
	if err := ValidateSend(&tooLong, 50, 1<<20, 1<<20, 998); err == nil {
		t.Fatal("expected overlong In-Reply-To error")
	}
}

func TestValidateDraft(t *testing.T) {
	// A draft may have no recipients and no body, as long as one field says
	// what it is about.
	noRecipient := DraftRequest{Subject: "later"}
	if err := ValidateDraft(&noRecipient, 50, 1<<20, 1<<20, MaxSubjectRunes); err != nil {
		t.Fatalf("recipient-less draft rejected: %v", err)
	}
	subjectOnly := DraftRequest{To: []string{"a@example.com"}}
	if err := ValidateDraft(&subjectOnly, 50, 1<<20, 1<<20, MaxSubjectRunes); err == nil {
		t.Fatal("expected empty subject and body error")
	}
	bad := DraftRequest{To: []string{"not-an-email"}, Subject: "x"}
	if err := ValidateDraft(&bad, 50, 1<<20, 1<<20, MaxSubjectRunes); err == nil {
		t.Fatal("expected address error")
	}
	big := DraftRequest{Subject: "x", BodyText: strings.Repeat("x", 100)}
	if err := ValidateDraft(&big, 50, 10, 1<<20, MaxSubjectRunes); err == nil {
		t.Fatal("expected body limit error")
	}
	inject := DraftRequest{Subject: "a\r\nBcc: x@example.com", BodyText: "x"}
	if err := ValidateDraft(&inject, 50, 1<<20, 1<<20, MaxSubjectRunes); err == nil {
		t.Fatal("expected subject injection error")
	}
}

func TestValidateAttachments(t *testing.T) {
	base := SendRequest{To: []string{"a@example.com"}, BodyText: "x"}
	withAttachment := base
	withAttachment.Attachments = []OutgoingAttachment{{Filename: "report.pdf", ContentType: "application/pdf", Data: []byte("pdf")}}
	if err := ValidateSend(&withAttachment, 50, 1<<20, 1<<20, 998); err != nil {
		t.Fatalf("valid attachment rejected: %v", err)
	}

	emptyType := base
	emptyType.Attachments = []OutgoingAttachment{{Filename: "file.bin", Data: []byte("x")}}
	if err := ValidateSend(&emptyType, 50, 1<<20, 1<<20, 998); err != nil {
		t.Fatalf("empty content_type should default: %v", err)
	}

	tooMany := base
	for i := 0; i <= MaxAttachments; i++ {
		tooMany.Attachments = append(tooMany.Attachments, OutgoingAttachment{Filename: "a.txt", Data: []byte("x")})
	}
	if err := ValidateSend(&tooMany, 50, 1<<20, 1<<20, 998); err == nil {
		t.Fatal("expected attachment count error")
	}

	for _, name := range []string{"", "evil\r\nHeader: x", "dir/file.txt", "dir\\file.txt"} {
		bad := base
		bad.Attachments = []OutgoingAttachment{{Filename: name, Data: []byte("x")}}
		if err := ValidateSend(&bad, 50, 1<<20, 1<<20, 998); err == nil {
			t.Fatalf("expected filename rejection for %q", name)
		}
	}

	badType := base
	badType.Attachments = []OutgoingAttachment{{Filename: "a.bin", ContentType: "multipart/mixed", Data: []byte("x")}}
	if err := ValidateSend(&badType, 50, 1<<20, 1<<20, 998); err == nil {
		t.Fatal("expected multipart content_type rejection")
	}

	oversize := base
	oversize.Attachments = []OutgoingAttachment{{Filename: "big.bin", Data: bytes.Repeat([]byte("x"), 11)}}
	if err := ValidateSend(&oversize, 50, 1<<20, 10, 998); err == nil {
		t.Fatal("expected attachment size error")
	}

	combined := base
	combined.Attachments = []OutgoingAttachment{
		{Filename: "a.bin", Data: bytes.Repeat([]byte("x"), 6)},
		{Filename: "b.bin", Data: bytes.Repeat([]byte("x"), 5)},
	}
	if err := ValidateSend(&combined, 50, 1<<20, 10, 998); err == nil {
		t.Fatal("expected combined attachment size error")
	}
}

func TestDecodeAttachment(t *testing.T) {
	data, err := DecodeAttachment(base64.StdEncoding.EncodeToString([]byte("hello")), 10)
	if err != nil || string(data) != "hello" {
		t.Fatalf("valid base64 rejected: %q %v", data, err)
	}
	if _, err := DecodeAttachment("not base64!", 10); err == nil {
		t.Fatal("expected invalid base64 error")
	}
	if _, err := DecodeAttachment(base64.StdEncoding.EncodeToString([]byte("toolong")), 4); err == nil {
		t.Fatal("expected decoded size error")
	}
	if _, err := DecodeAttachment(strings.Repeat("A", 400), 4); err == nil {
		t.Fatal("expected encoded size error")
	}
}

func TestNormalizeFlags(t *testing.T) {
	add, remove, err := NormalizeFlags([]string{"seen", "\\Flagged"}, []string{"draft"})
	if err != nil {
		t.Fatalf("valid flags rejected: %v", err)
	}
	if len(add) != 2 || len(remove) != 1 {
		t.Fatalf("unexpected normalization: %v / %v", add, remove)
	}
	if _, _, err := NormalizeFlags([]string{"\\Deleted"}, nil); err == nil {
		t.Fatal("expected \\Deleted rejection")
	}
	if _, _, err := NormalizeFlags([]string{"\\Seen"}, []string{"seen"}); err == nil {
		t.Fatal("expected add/remove conflict error")
	}
	if _, _, err := NormalizeFlags(nil, nil); err == nil {
		t.Fatal("expected empty flags error")
	}
}

func TestNormalizeFolder(t *testing.T) {
	got, err := NormalizeFolder("", "INBOX")
	if err != nil || got != "INBOX" {
		t.Fatalf("default folder failed: %q %v", got, err)
	}
	if _, err := NormalizeFolder("a\r\nb", "INBOX"); err == nil {
		t.Fatal("expected control character rejection")
	}
	if err := ValidateUID(0); err == nil {
		t.Fatal("expected zero UID rejection")
	}
}
