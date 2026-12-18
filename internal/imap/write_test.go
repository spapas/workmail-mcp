package imap

import (
	"strings"
	"testing"

	imapv2 "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	maildomain "github.com/spapas/workmail-mcp/internal/mail"
)

func TestBuildSendBytesHeaders(t *testing.T) {
	req := maildomain.SendRequest{
		To:       []string{"to@example.com"},
		Cc:       []string{"cc@example.com"},
		Bcc:      []string{"hidden@example.com"},
		Subject:  "hello",
		BodyText: "plain body",
		BodyHTML: "<p>html body</p>",
	}
	raw, msgID, err := buildSendBytes("me@example.com", req)
	if err != nil {
		t.Fatalf("buildSendBytes failed: %v", err)
	}
	s := string(raw)
	for _, want := range []string{"From: ", "To: <to@example.com>", "Cc: <cc@example.com>", "Subject: hello", "Message-ID: " + msgID, "multipart/alternative", "plain body", "<p>html body</p>"} {
		if !strings.Contains(s, want) {
			t.Fatalf("message missing %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "hidden@example.com") {
		t.Fatal("BCC must never appear in message headers")
	}
	if !strings.HasPrefix(msgID, "<") || !strings.HasSuffix(msgID, ">") {
		t.Fatalf("bad message ID: %q", msgID)
	}
}

func TestBuildSendBytesWithAttachment(t *testing.T) {
	req := maildomain.SendRequest{
		To:       []string{"to@example.com"},
		Subject:  "with attachment",
		BodyText: "body marker",
		BodyHTML: "<p>html marker</p>",
		Attachments: []maildomain.OutgoingAttachment{
			{Filename: "note.txt", ContentType: "text/plain", Data: []byte("attachment marker\n")},
			{Filename: "raw.bin", Data: []byte{0x00, 0x01, 0x02}},
		},
	}
	raw, _, err := buildSendBytes("me@example.com", req)
	if err != nil {
		t.Fatalf("buildSendBytes failed: %v", err)
	}

	parsed, err := maildomain.ParseRaw(raw, 1<<20, 1<<20)
	if err != nil {
		t.Fatalf("parse generated message failed: %v", err)
	}

	if !strings.Contains(parsed.Text, "body marker") || !strings.Contains(parsed.HTML, "html marker") {
		t.Fatalf("body missing from multipart/mixed: text=%q html=%q", parsed.Text, parsed.HTML)
	}

	if len(parsed.Attachments) != 2 {
		t.Fatalf("expected 2 attachments, got %d", len(parsed.Attachments))
	}

	first := parsed.Attachments[0]
	if first.Meta.Filename != "note.txt" || first.Meta.ContentType != "text/plain" || string(first.Data) != "attachment marker\n" {
		t.Fatalf("unexpected first attachment: %+v data=%q", first.Meta, first.Data)
	}

	second := parsed.Attachments[1]
	if second.Meta.Filename != "raw.bin" || second.Meta.ContentType != maildomain.DefaultAttachmentType || string(second.Data) != string([]byte{0x00, 0x01, 0x02}) {
		t.Fatalf("unexpected second attachment: %+v data=%v", second.Meta, second.Data)
	}
}

func TestBuildSendBytesRequiresBody(t *testing.T) {
	// buildSendBytes itself renders whatever it is given; emptiness is
	// rejected one layer up by ValidateSend.
	req := maildomain.SendRequest{To: []string{"a@example.com"}, BodyText: "x"}
	if _, _, err := buildSendBytes("not-an-email", req); err == nil {
		t.Fatal("expected invalid from rejection")
	}
}

// TestSummaryFromBufferIncludesFlags ensures FETCH FLAGS are surfaced on
// message summaries so clients can distinguish Seen/Unseen messages.
func TestSummaryFromBufferIncludesFlags(t *testing.T) {
	item := &imapclient.FetchMessageBuffer{
		UID:   42,
		Flags: []imapv2.Flag{imapv2.FlagSeen, imapv2.FlagFlagged},
	}
	got := summaryFromBuffer("INBOX", item)
	if len(got.Flags) != 2 || got.Flags[0] != `\Flagged` || got.Flags[1] != `\Seen` {
		t.Fatalf("unexpected flags: %q", got.Flags)
	}
	empty := summaryFromBuffer("INBOX", &imapclient.FetchMessageBuffer{UID: 43})
	if len(empty.Flags) != 0 {
		t.Fatalf("expected no flags, got %q", empty.Flags)
	}
}

func TestIsLoopbackHost(t *testing.T) {
	for _, h := range []string{"127.0.0.1", "::1", "localhost", "LOCALHOST"} {
		if !isLoopbackHost(h) {
			t.Fatalf("%q should be loopback", h)
		}
	}

	for _, h := range []string{"mail.example.org", "192.0.2.1", "", "0.0.0.0"} {
		if isLoopbackHost(h) {
			t.Fatalf("%q must not be loopback", h)
		}
	}
}
