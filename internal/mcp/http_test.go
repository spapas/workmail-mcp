package mcp

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/spapas/workmail-mcp/internal/config"
)

func TestMaxRequestBodyScalesWithAttachmentLimit(t *testing.T) {
	cfg := config.Config{MaxAttachmentBytes: 10 << 20}
	if got, want := maxRequestBody(cfg), int64(21<<20); got != want {
		t.Fatalf("maxRequestBody = %d, want %d", got, want)
	}
}

func TestLimitBodyRejectsOversized(t *testing.T) {
	var readErr error
	handler := limitBody(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, readErr = io.ReadAll(r.Body)
	}), 8)

	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader("123456789"))
	handler.ServeHTTP(httptest.NewRecorder(), req)
	if readErr == nil {
		t.Fatal("oversized body should fail to read")
	}
}
