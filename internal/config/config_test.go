package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestValidateLoopbackAddr(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:8787", "[::1]:8787"} {
		if err := ValidateLoopbackAddr(addr); err != nil {
			t.Fatalf("%s should be accepted: %v", addr, err)
		}
	}
	for _, addr := range []string{"0.0.0.0:8787", "192.0.2.1:8787", "localhost:8787"} {
		if err := ValidateLoopbackAddr(addr); err == nil {
			t.Fatalf("%s should be rejected", addr)
		}
	}
}

func TestLoadSecretFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "password.txt")
	if err := os.WriteFile(path, []byte("secret-value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WORKMAIL_IMAP_PASSWORD", "")
	t.Setenv("WORKMAIL_IMAP_PASSWORD_FILE", path)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.IMAPPassword != "secret-value" {
		t.Fatalf("unexpected secret: %q", cfg.IMAPPassword)
	}
}

func TestLoadRejectsAmbiguousSecretOnValidate(t *testing.T) {
	t.Setenv("WORKMAIL_IMAP_HOST", "imap.example.test")
	t.Setenv("WORKMAIL_IMAP_USERNAME", "user@example.test")
	t.Setenv("WORKMAIL_IMAP_PASSWORD", "secret")
	t.Setenv("WORKMAIL_HTTP_ADDR", "127.0.0.1:8787")
	t.Setenv("WORKMAIL_API_TOKEN", "one")
	t.Setenv("WORKMAIL_API_TOKEN_FILE", "two")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load should defer secret errors: %v", err)
	}
	if err := cfg.ValidateHTTP(); err == nil {
		t.Fatal("expected ambiguous secret error from ValidateHTTP")
	}
}

func TestLoadIgnoresUnusedSecretFileError(t *testing.T) {
	t.Setenv("WORKMAIL_IMAP_HOST", "imap.example.test")
	t.Setenv("WORKMAIL_IMAP_USERNAME", "user@example.test")
	t.Setenv("WORKMAIL_IMAP_PASSWORD", "secret")
	t.Setenv("WORKMAIL_SMTP_PASSWORD_FILE", filepath.Join(t.TempDir(), "missing"))
	t.Setenv("WORKMAIL_JMAP_PASSWORD_FILE", filepath.Join(t.TempDir(), "missing"))
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load should defer secret errors: %v", err)
	}
	if err := cfg.ValidateIMAP(); err != nil {
		t.Fatalf("unused secret files should not break IMAP validation: %v", err)
	}
	if err := cfg.ValidateSMTP(); err == nil {
		t.Fatal("SMTP validation should report the missing secret file")
	}
}

func TestLoadReportsUsedSecretFileError(t *testing.T) {
	t.Setenv("WORKMAIL_IMAP_HOST", "imap.example.test")
	t.Setenv("WORKMAIL_IMAP_USERNAME", "user@example.test")
	t.Setenv("WORKMAIL_IMAP_PASSWORD", "")
	t.Setenv("WORKMAIL_IMAP_PASSWORD_FILE", filepath.Join(t.TempDir(), "missing"))
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load should defer secret errors: %v", err)
	}
	if err := cfg.ValidateIMAP(); err == nil {
		t.Fatal("IMAP validation should report the missing secret file")
	}
}

func TestValidateLimitsRejectsBadIMAPPort(t *testing.T) {
	cfg := validLimitsConfig()
	cfg.IMAPPort = 0
	if err := cfg.validateLimits(); err == nil {
		t.Fatal("expected IMAP port range error")
	}
}

func TestValidateLimitsRejectsBadBackend(t *testing.T) {
	cfg := validLimitsConfig()
	cfg.Backend = "smtp"
	if err := cfg.validateLimits(); err == nil {
		t.Fatal("expected backend error")
	}
}

func TestValidateJMAPRequiresURL(t *testing.T) {
	cfg := validLimitsConfig()
	cfg.Backend = "jmap"
	cfg.JMAPURL = ""
	if err := cfg.ValidateJMAP(); err == nil {
		t.Fatal("expected JMAP URL error")
	}
}

func TestValidateJMAPRejectsRemoteHTTP(t *testing.T) {
	cfg := validLimitsConfig()
	cfg.Backend = "jmap"
	cfg.JMAPURL = "http://mail.example.org/jmap"
	if err := cfg.ValidateJMAP(); err == nil {
		t.Fatal("expected remote http rejection")
	}
}

func TestValidateJMAPAcceptsLoopbackHTTP(t *testing.T) {
	cfg := validLimitsConfig()
	cfg.Backend = "jmap"
	cfg.JMAPURL = "http://127.0.0.1:8080/jmap"
	if err := cfg.ValidateJMAP(); err != nil {
		t.Fatalf("loopback http should pass: %v", err)
	}
}

func validLimitsConfig() Config {
	return Config{
		Backend:            "imap",
		IMAPUsername:       "user@example.test",
		IMAPPassword:       "secret",
		JMAPUsername:       "user@example.test",
		JMAPPassword:       "secret",
		DefaultFolder:      "INBOX",
		IMAPPort:           993,
		SMTPPort:           465,
		MaxResults:         50,
		MaxQueryLength:     512,
		MaxMessageBytes:    1024,
		MaxBodyBytes:       1024,
		MaxAttachmentBytes: 1024,
		MaxThreadMessages:  50,
		MaxRecipients:      50,
		ConfirmTTL:         5 * time.Minute,
		OperationTimeout:   30 * time.Second,
	}
}
