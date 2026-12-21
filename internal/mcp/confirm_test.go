package mcp

import (
	"testing"
	"time"

	maildomain "github.com/spapas/workmail-mcp/internal/mail"
)

func TestPendingStoreSingleUse(t *testing.T) {
	s := newPendingStore(time.Minute)
	id, _, err := s.create(pendingPayload{Kind: "delete", Summary: "x"})
	if err != nil || id == "" {
		t.Fatalf("create failed: %v", err)
	}
	if _, err := s.claim(id); err != nil {
		t.Fatalf("first claim failed: %v", err)
	}
	if _, err := s.claim(id); err == nil {
		t.Fatal("second claim should fail (single-use)")
	}
}

func TestPendingStoreExpiry(t *testing.T) {
	s := newPendingStore(-time.Second)
	id, _, err := s.create(pendingPayload{Kind: "send"})
	if err != nil {
		t.Fatal(err)
	}
	// Force expiry: negative TTL is normalized to 5m, so expire manually.
	s.mu.Lock()
	e := s.items[id]
	e.expiresAt = time.Now().Add(-time.Second)
	s.items[id] = e
	s.mu.Unlock()
	if _, err := s.claim(id); err == nil {
		t.Fatal("expired claim should fail")
	}
}

func TestPendingStoreEntryLimit(t *testing.T) {
	s := newPendingStore(time.Minute)
	for i := 0; i < maxPendingEntries; i++ {
		if _, _, err := s.create(pendingPayload{Kind: "delete", Summary: "x"}); err != nil {
			t.Fatalf("entry %d: %v", i, err)
		}
	}
	if _, _, err := s.create(pendingPayload{Kind: "delete", Summary: "x"}); err == nil {
		t.Fatal("entry over limit should fail")
	}
}

func TestPendingStoreByteLimit(t *testing.T) {
	s := newPendingStore(time.Minute)
	s.maxBytes = 10
	big := &maildomain.SendRequest{Attachments: []maildomain.OutgoingAttachment{{Data: make([]byte, 6)}}}
	if _, _, err := s.create(pendingPayload{Kind: "send", Send: big}); err != nil {
		t.Fatalf("first staged send failed: %v", err)
	}
	if _, _, err := s.create(pendingPayload{Kind: "send", Send: big}); err == nil {
		t.Fatal("staged send over byte limit should fail")
	}
}

func TestPendingStoreInvalidID(t *testing.T) {
	s := newPendingStore(time.Minute)
	for _, id := range []string{"", "a b", "x\r\ny"} {
		if _, err := s.claim(id); err == nil {
			t.Fatalf("id %q should be rejected", id)
		}
	}
}
