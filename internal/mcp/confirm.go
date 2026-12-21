package mcp

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"
	"sync"
	"time"

	maildomain "github.com/spapas/workmail-mcp/internal/mail"
)

// pendingPayload is a frozen, already-validated write operation. The confirm
// step executes exactly this payload: clients cannot alter parameters at
// confirm time, they can only approve or abandon the pending ID.
type pendingPayload struct {
	Kind    string
	Summary string
	Send    *maildomain.SendRequest
	Draft   *maildomain.DraftRequest
	Move    *maildomain.MoveRequest
	Delete  *maildomain.DeleteRequest
	Flags   *maildomain.FlagsRequest
}

const (
	maxPendingEntries       = 32
	maxPendingBytes   int64 = 128 << 20
)

type pendingEntry struct {
	payload   pendingPayload
	expiresAt time.Time
	size      int64
}

// pendingStore holds unconfirmed write operations. Entries are single-use and
// expire after a bounded TTL; expired or unknown IDs must be re-requested.
// Count and total payload bytes are capped so staged attachments cannot grow
// memory without limit.
type pendingStore struct {
	mu         sync.Mutex
	items      map[string]pendingEntry
	ttl        time.Duration
	maxBytes   int64
	totalBytes int64
}

// newPendingStore creates a store with the given TTL (5 minutes when non-positive).
func newPendingStore(ttl time.Duration) *pendingStore {
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	return &pendingStore{items: map[string]pendingEntry{}, ttl: ttl, maxBytes: maxPendingBytes}
}

// create freezes a validated payload and returns its single-use ID and expiry.
func (s *pendingStore) create(payload pendingPayload) (id string, expiresAt time.Time, err error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", time.Time{}, errors.New("generate confirmation id: " + err.Error())
	}
	id = base64.RawURLEncoding.EncodeToString(b[:])
	expiresAt = time.Now().Add(s.ttl)
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for k, e := range s.items {
		if !e.expiresAt.After(now) {
			delete(s.items, k)
			s.totalBytes -= e.size
		}
	}
	if len(s.items) >= maxPendingEntries {
		return "", time.Time{}, errors.New("too many pending operations; confirm or wait for expiry")
	}
	size := payloadSize(payload)
	if s.totalBytes+size > s.maxBytes {
		return "", time.Time{}, errors.New("pending operations exceed size limit; confirm or wait for expiry")
	}
	s.items[id] = pendingEntry{payload: payload, expiresAt: expiresAt, size: size}
	s.totalBytes += size
	return id, expiresAt, nil
}

// payloadSize estimates memory held by staged bodies and attachment bytes.
func payloadSize(p pendingPayload) int64 {
	var req *maildomain.SendRequest
	switch {
	case p.Send != nil:
		req = p.Send
	case p.Draft != nil:
		req = p.Draft
	default:
		return 0
	}
	size := int64(len(req.BodyText) + len(req.BodyHTML))
	for _, att := range req.Attachments {
		size += int64(len(att.Data))
	}
	return size
}

// claim returns and deletes the frozen payload for id. The second claim of the
// same ID, an unknown ID, or an expired ID all fail and require a fresh request.
func (s *pendingStore) claim(id string) (pendingPayload, error) {
	id = strings.TrimSpace(id)
	if id == "" || len(id) > 128 || strings.ContainsAny(id, "\x00\r\n ") {
		return pendingPayload{}, errors.New("invalid pending id")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.items[id]
	if !ok {
		return pendingPayload{}, errors.New("unknown or already used confirmation id; re-request the operation")
	}
	delete(s.items, id)
	s.totalBytes -= entry.size
	if !entry.expiresAt.After(time.Now()) {
		return pendingPayload{}, errors.New("confirmation expired; re-request the operation")
	}
	return entry.payload, nil
}
