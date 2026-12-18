package mcp

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/spapas/workmail-mcp/internal/config"
	maildomain "github.com/spapas/workmail-mcp/internal/mail"
)

type fakeWriter struct {
	sent    []maildomain.SendRequest
	drafts  []maildomain.DraftRequest
	moved   []maildomain.MoveRequest
	deleted []maildomain.DeleteRequest
	flagged []maildomain.FlagsRequest
}

func (f *fakeWriter) SendMessage(_ context.Context, req maildomain.SendRequest) (maildomain.SendReceipt, error) {
	f.sent = append(f.sent, req)
	return maildomain.SendReceipt{ToCount: len(req.To), Attachments: len(req.Attachments), Subject: req.Subject, MessageID: "<test@example.com>"}, nil
}

func (f *fakeWriter) SaveDraft(_ context.Context, req maildomain.DraftRequest) (maildomain.DraftReceipt, error) {
	f.drafts = append(f.drafts, req)
	return maildomain.DraftReceipt{Folder: "Drafts", UID: 7, Attachments: len(req.Attachments), Subject: req.Subject, MessageID: "<draft@example.com>"}, nil
}

func (f *fakeWriter) MoveMessage(_ context.Context, req maildomain.MoveRequest) (maildomain.MoveResult, error) {
	f.moved = append(f.moved, req)
	return maildomain.MoveResult{Folder: req.Target.Folder, UID: req.Target.UID, ID: req.Target.ID, Dest: req.Dest, Moved: true}, nil
}

func (f *fakeWriter) DeleteMessage(_ context.Context, req maildomain.DeleteRequest) (maildomain.DeleteResult, error) {
	f.deleted = append(f.deleted, req)
	return maildomain.DeleteResult{Folder: req.Target.Folder, UID: req.Target.UID, ID: req.Target.ID, Deleted: true}, nil
}

func (f *fakeWriter) SetFlags(_ context.Context, req maildomain.FlagsRequest) (maildomain.FlagsResult, error) {
	f.flagged = append(f.flagged, req)
	return maildomain.FlagsResult{Folder: req.Target.Folder, UID: req.Target.UID, ID: req.Target.ID, Added: req.Add, Removed: req.Remove}, nil
}

func testToolSet() (*toolSet, *fakeWriter) {
	w := &fakeWriter{}
	ts := &toolSet{
		writer:  w,
		pending: newPendingStore(time.Minute),
		cfg:     config.Config{DefaultFolder: "INBOX", MaxRecipients: 50, MaxBodyBytes: 1 << 20, MaxAttachmentBytes: 1 << 20},
	}
	return ts, w
}

func TestSendRequestConfirmFlow(t *testing.T) {
	ts, w := testToolSet()
	ctx := context.Background()
	req := &mcpsdk.CallToolRequest{}
	_, pending, err := ts.sendRequest(ctx, req, composeInput{To: []string{"a@example.com"}, Subject: "hi", BodyText: "hello"})
	if err != nil {
		t.Fatalf("sendRequest failed: %v", err)
	}
	if pending.PendingID == "" {
		t.Fatal("empty pending ID")
	}
	if len(w.sent) != 0 {
		t.Fatal("request step must not send")
	}
	_, out, err := ts.confirm(ctx, req, confirmInput{PendingID: pending.PendingID})
	if err != nil {
		t.Fatalf("confirm failed: %v", err)
	}
	if out.Send == nil || len(w.sent) != 1 {
		t.Fatalf("confirm did not execute send: %+v", out)
	}
	if _, _, err := ts.confirm(ctx, req, confirmInput{PendingID: pending.PendingID}); err == nil {
		t.Fatal("second confirm must fail (single-use)")
	}
}

func TestSendRequestWithAttachment(t *testing.T) {
	ts, w := testToolSet()
	ctx := context.Background()
	req := &mcpsdk.CallToolRequest{}
	payload := base64.StdEncoding.EncodeToString([]byte("file bytes"))
	_, pending, err := ts.sendRequest(ctx, req, composeInput{
		To:       []string{"a@example.com"},
		Subject:  "hi",
		BodyText: "hello",
		Attachments: []outgoingAttachmentInput{
			{Filename: "note.txt", ContentType: "text/plain", DataBase64: payload},
		},
	})
	if err != nil {
		t.Fatalf("sendRequest failed: %v", err)
	}

	if strings.Contains(pending.Summary, "a.txt") || strings.Contains(pending.Summary, payload) || !strings.Contains(pending.Summary, "1 attachment") {
		t.Fatalf("unexpected summary: %+v", pending)
	}

	if len(w.sent) != 0 {
		t.Fatal("request step must not send")
	}

	_, out, err := ts.confirm(ctx, req, confirmInput{PendingID: pending.PendingID})
	if err != nil {
		t.Fatalf("confirm failed: %v", err)
	}

	if out.Send == nil || out.Send.Attachments != 1 || len(w.sent) != 1 {
		t.Fatalf("confirm did not carry attachment: %+v", out)
	}

	if len(w.sent[0].Attachments) != 1 || string(w.sent[0].Attachments[0].Data) != "file bytes" {
		t.Fatalf("unexpected frozen attachment: %+v", w.sent[0].Attachments)
	}

	// Invalid base64 is rejected before anything is frozen.
	_, _, err = ts.sendRequest(ctx, req, composeInput{
		To:       []string{"a@example.com"},
		Subject:  "hi",
		BodyText: "hello",
		Attachments: []outgoingAttachmentInput{
			{Filename: "note.txt", DataBase64: "not base64!"},
		},
	})
	if err == nil {
		t.Fatal("expected invalid base64 rejection")
	}
}

func TestSaveDraftRequestConfirmFlow(t *testing.T) {
	ts, w := testToolSet()
	ctx := context.Background()
	req := &mcpsdk.CallToolRequest{}

	// Drafts may omit recipients: composing in stages is the point.
	_, pending, err := ts.saveDraftRequest(ctx, req, composeInput{Subject: "wip", BodyText: "half done"})
	if err != nil {
		t.Fatalf("saveDraftRequest failed: %v", err)
	}
	if pending.Kind != maildomain.PendingKindSaveDraft {
		t.Fatalf("unexpected kind: %+v", pending)
	}
	if len(w.drafts) != 0 {
		t.Fatal("request step must not store a draft")
	}
	_, out, err := ts.confirm(ctx, req, confirmInput{PendingID: pending.PendingID})
	if err != nil {
		t.Fatalf("confirm failed: %v", err)
	}
	if out.Draft == nil || len(w.drafts) != 1 || w.drafts[0].Subject != "wip" {
		t.Fatalf("confirm did not store the draft: %+v", out)
	}
	if _, _, err := ts.confirm(ctx, req, confirmInput{PendingID: pending.PendingID}); err == nil {
		t.Fatal("second confirm must fail (single-use)")
	}

	// An empty draft is rejected before anything is frozen.
	if _, _, err := ts.saveDraftRequest(ctx, req, composeInput{}); err == nil {
		t.Fatal("expected empty draft rejection")
	}
}

func TestDeleteConfirmExecutesFrozenPayload(t *testing.T) {
	ts, w := testToolSet()
	ctx := context.Background()
	req := &mcpsdk.CallToolRequest{}
	_, pending, err := ts.deleteRequest(ctx, req, deleteRequestInput{Folder: "INBOX", UID: 42})
	if err != nil {
		t.Fatalf("deleteRequest failed: %v", err)
	}
	if _, _, err := ts.confirm(ctx, req, confirmInput{PendingID: "nope"}); err == nil {
		t.Fatal("unknown ID must fail")
	}
	if _, _, err := ts.confirm(ctx, req, confirmInput{PendingID: pending.PendingID}); err != nil {
		t.Fatalf("confirm failed: %v", err)
	}
	if len(w.deleted) != 1 || w.deleted[0].Target.UID != 42 {
		t.Fatalf("unexpected delete calls: %+v", w.deleted)
	}
}

func TestDeleteRequestAcceptsID(t *testing.T) {
	ts, w := testToolSet()
	ctx := context.Background()
	req := &mcpsdk.CallToolRequest{}
	_, pending, err := ts.deleteRequest(ctx, req, deleteRequestInput{Folder: "INBOX", ID: "abc"})
	if err != nil {
		t.Fatalf("deleteRequest with id failed: %v", err)
	}
	if _, _, err := ts.confirm(ctx, req, confirmInput{PendingID: pending.PendingID}); err != nil {
		t.Fatalf("confirm failed: %v", err)
	}
	if len(w.deleted) != 1 || w.deleted[0].Target.ID != "abc" {
		t.Fatalf("unexpected delete calls: %+v", w.deleted)
	}
}

func TestRefInputsRejectBothOrNeither(t *testing.T) {
	ts, _ := testToolSet()
	ctx := context.Background()
	req := &mcpsdk.CallToolRequest{}
	if _, _, err := ts.getMessage(ctx, req, getInput{Folder: "INBOX"}); err == nil {
		t.Fatal("expected missing identity error")
	}
	if _, _, err := ts.getMessage(ctx, req, getInput{Folder: "INBOX", UID: 1, ID: "abc"}); err == nil {
		t.Fatal("expected uid+id conflict error")
	}
}

func TestFlagsRequestRejectsDeleted(t *testing.T) {
	ts, _ := testToolSet()
	if _, _, err := ts.setFlagsRequest(context.Background(), &mcpsdk.CallToolRequest{}, setFlagsRequestInput{Folder: "INBOX", UID: 1, Add: []string{"\\Deleted"}}); err == nil {
		t.Fatal("expected \\Deleted rejection")
	}
}
