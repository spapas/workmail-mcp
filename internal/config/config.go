package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	defaultIMAPPort                 = 993
	defaultSMTPPort                 = 465
	defaultHTTPAddr                 = "127.0.0.1:8787"
	defaultFolder                   = "INBOX"
	defaultMaxResults               = 50
	defaultMaxQueryLength           = 512
	defaultMaxMessageBytes    int64 = 25 << 20
	defaultMaxBodyBytes       int64 = 512 << 10
	defaultMaxAttachmentBytes int64 = 10 << 20
	defaultMaxThreadMessages        = 50
	defaultMaxRecipients            = 50
	defaultOperationTimeout         = 30 * time.Second
	defaultConfirmTTL               = 5 * time.Minute
)

// Config contains runtime settings for the workmail bridge.
type Config struct {
	Backend            string
	IMAPHost           string
	IMAPPort           int
	IMAPUsername       string
	IMAPPassword       string
	SMTPHost           string
	SMTPPort           int
	SMTPUsername       string
	SMTPPassword       string
	SMTPFrom           string
	JMAPURL            string
	JMAPUsername       string
	JMAPPassword       string
	JMAPAccount        string
	HTTPAddr           string
	APIToken           string
	DefaultFolder      string
	MaxResults         int
	MaxQueryLength     int
	MaxMessageBytes    int64
	MaxBodyBytes       int64
	MaxAttachmentBytes int64
	MaxThreadMessages  int
	MaxRecipients      int
	OperationTimeout   time.Duration
	ConfirmTTL         time.Duration

	secretErrs secretErrors
}

// secretErrors defers secret loading failures to the validation for the
// backend that actually needs them, so an unused *_FILE cannot block startup.
type secretErrors struct {
	imapPassword error
	smtpPassword error
	jmapPassword error
	apiToken     error
}

// Load reads configuration from environment variables and optional *_FILE secret sources.
func Load() (Config, error) {
	password, imapErr := readSecret("WORKMAIL_IMAP_PASSWORD", "WORKMAIL_IMAP_PASSWORD_FILE")
	token, tokenErr := readSecret("WORKMAIL_API_TOKEN", "WORKMAIL_API_TOKEN_FILE")
	smtpPassword, smtpErr := readSecret("WORKMAIL_SMTP_PASSWORD", "WORKMAIL_SMTP_PASSWORD_FILE")
	jmapPassword, jmapErr := readSecret("WORKMAIL_JMAP_PASSWORD", "WORKMAIL_JMAP_PASSWORD_FILE")

	cfg := Config{
		Backend:            envOr("WORKMAIL_BACKEND", "imap"),
		IMAPHost:           strings.TrimSpace(os.Getenv("WORKMAIL_IMAP_HOST")),
		IMAPPort:           defaultIMAPPort,
		IMAPUsername:       strings.TrimSpace(os.Getenv("WORKMAIL_IMAP_USERNAME")),
		IMAPPassword:       password,
		SMTPHost:           strings.TrimSpace(os.Getenv("WORKMAIL_SMTP_HOST")),
		SMTPPort:           defaultSMTPPort,
		SMTPUsername:       strings.TrimSpace(os.Getenv("WORKMAIL_SMTP_USERNAME")),
		SMTPPassword:       smtpPassword,
		SMTPFrom:           strings.TrimSpace(os.Getenv("WORKMAIL_SMTP_FROM")),
		JMAPURL:            strings.TrimSpace(os.Getenv("WORKMAIL_JMAP_URL")),
		JMAPUsername:       strings.TrimSpace(os.Getenv("WORKMAIL_JMAP_USERNAME")),
		JMAPPassword:       jmapPassword,
		JMAPAccount:        strings.TrimSpace(os.Getenv("WORKMAIL_JMAP_ACCOUNT")),
		HTTPAddr:           envOr("WORKMAIL_HTTP_ADDR", defaultHTTPAddr),
		APIToken:           token,
		DefaultFolder:      envOr("WORKMAIL_DEFAULT_FOLDER", defaultFolder),
		MaxResults:         defaultMaxResults,
		MaxQueryLength:     defaultMaxQueryLength,
		MaxMessageBytes:    defaultMaxMessageBytes,
		MaxBodyBytes:       defaultMaxBodyBytes,
		MaxAttachmentBytes: defaultMaxAttachmentBytes,
		MaxThreadMessages:  defaultMaxThreadMessages,
		MaxRecipients:      defaultMaxRecipients,
		OperationTimeout:   defaultOperationTimeout,
		ConfirmTTL:         defaultConfirmTTL,
		secretErrs: secretErrors{
			imapPassword: imapErr,
			smtpPassword: smtpErr,
			jmapPassword: jmapErr,
			apiToken:     tokenErr,
		},
	}
	// Zero-config Zimbra default: reuse the IMAP connection identity for SMTP
	// unless explicit SMTP overrides are provided.
	if cfg.SMTPHost == "" {
		cfg.SMTPHost = cfg.IMAPHost
	}
	if cfg.SMTPUsername == "" {
		cfg.SMTPUsername = cfg.IMAPUsername
	}
	if cfg.SMTPPassword == "" && smtpErr == nil {
		cfg.SMTPPassword = cfg.IMAPPassword
		cfg.secretErrs.smtpPassword = imapErr
	}
	if cfg.SMTPFrom == "" {
		cfg.SMTPFrom = cfg.SMTPUsername
	}
	// Zero-config JMAP: reuse the IMAP identity unless explicit
	// WORKMAIL_JMAP_* overrides are provided.
	if cfg.JMAPUsername == "" {
		cfg.JMAPUsername = cfg.IMAPUsername
	}
	if cfg.JMAPPassword == "" && jmapErr == nil {
		cfg.JMAPPassword = cfg.IMAPPassword
		cfg.secretErrs.jmapPassword = imapErr
	}

	if err := loadInt("WORKMAIL_IMAP_PORT", &cfg.IMAPPort); err != nil {
		return Config{}, err
	}
	if err := loadInt("WORKMAIL_SMTP_PORT", &cfg.SMTPPort); err != nil {
		return Config{}, err
	}
	if err := loadInt("WORKMAIL_MAX_RESULTS", &cfg.MaxResults); err != nil {
		return Config{}, err
	}
	if err := loadInt("WORKMAIL_MAX_QUERY_LENGTH", &cfg.MaxQueryLength); err != nil {
		return Config{}, err
	}
	if err := loadInt64("WORKMAIL_MAX_MESSAGE_BYTES", &cfg.MaxMessageBytes); err != nil {
		return Config{}, err
	}
	if err := loadInt64("WORKMAIL_MAX_BODY_BYTES", &cfg.MaxBodyBytes); err != nil {
		return Config{}, err
	}
	if err := loadInt64("WORKMAIL_MAX_ATTACHMENT_BYTES", &cfg.MaxAttachmentBytes); err != nil {
		return Config{}, err
	}
	if err := loadInt("WORKMAIL_MAX_THREAD_MESSAGES", &cfg.MaxThreadMessages); err != nil {
		return Config{}, err
	}
	if err := loadInt("WORKMAIL_MAX_RECIPIENTS", &cfg.MaxRecipients); err != nil {
		return Config{}, err
	}
	if raw := strings.TrimSpace(os.Getenv("WORKMAIL_OPERATION_TIMEOUT")); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil {
			return Config{}, fmt.Errorf("WORKMAIL_OPERATION_TIMEOUT: %w", err)
		}
		cfg.OperationTimeout = d
	}
	if raw := strings.TrimSpace(os.Getenv("WORKMAIL_CONFIRM_TTL")); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil {
			return Config{}, fmt.Errorf("WORKMAIL_CONFIRM_TTL: %w", err)
		}
		cfg.ConfirmTTL = d
	}
	return cfg, cfg.validateLimits()
}

// ValidateIMAP checks settings required for mailbox access.
func (c Config) ValidateIMAP() error {
	var errs []error
	if c.IMAPHost == "" {
		errs = append(errs, errors.New("WORKMAIL_IMAP_HOST is required"))
	}
	if c.IMAPPort < 1 || c.IMAPPort > 65535 {
		errs = append(errs, errors.New("WORKMAIL_IMAP_PORT must be between 1 and 65535"))
	}
	if c.IMAPUsername == "" {
		errs = append(errs, errors.New("WORKMAIL_IMAP_USERNAME is required"))
	}
	if c.secretErrs.imapPassword != nil {
		errs = append(errs, c.secretErrs.imapPassword)
	} else if c.IMAPPassword == "" || strings.EqualFold(c.IMAPPassword, "replace-me") {
		errs = append(errs, errors.New("WORKMAIL_IMAP_PASSWORD or WORKMAIL_IMAP_PASSWORD_FILE is required"))
	}
	if err := validateFolder(c.DefaultFolder); err != nil {
		errs = append(errs, fmt.Errorf("WORKMAIL_DEFAULT_FOLDER: %w", err))
	}
	return errors.Join(errs...)
}

// ValidateHTTP checks settings required for localhost HTTP MCP mode.
func (c Config) ValidateHTTP() error {
	var errs []error
	if strings.EqualFold(c.Backend, "jmap") {
		if err := c.ValidateJMAP(); err != nil {
			errs = append(errs, err)
		}
	} else if err := c.ValidateIMAP(); err != nil {
		errs = append(errs, err)
	}
	if err := ValidateLoopbackAddr(c.HTTPAddr); err != nil {
		errs = append(errs, err)
	}
	if c.secretErrs.apiToken != nil {
		errs = append(errs, c.secretErrs.apiToken)
	} else if len(c.APIToken) < 32 || strings.HasPrefix(strings.ToLower(c.APIToken), "replace-") {
		errs = append(errs, errors.New("WORKMAIL_API_TOKEN or WORKMAIL_API_TOKEN_FILE must contain a non-placeholder token of at least 32 characters"))
	}
	return errors.Join(errs...)
}

// ValidateSMTP checks settings required for sending mail.
func (c Config) ValidateSMTP() error {
	var errs []error
	if c.SMTPHost == "" {
		errs = append(errs, errors.New("WORKMAIL_SMTP_HOST is required (defaults to WORKMAIL_IMAP_HOST)"))
	}
	if c.SMTPPort < 1 || c.SMTPPort > 65535 {
		errs = append(errs, errors.New("WORKMAIL_SMTP_PORT must be between 1 and 65535"))
	}
	if c.SMTPUsername == "" {
		errs = append(errs, errors.New("WORKMAIL_SMTP_USERNAME is required (defaults to WORKMAIL_IMAP_USERNAME)"))
	}
	if c.secretErrs.smtpPassword != nil {
		errs = append(errs, c.secretErrs.smtpPassword)
	} else if c.SMTPPassword == "" {
		errs = append(errs, errors.New("WORKMAIL_SMTP_PASSWORD or WORKMAIL_SMTP_PASSWORD_FILE is required (defaults to the IMAP password)"))
	}
	if strings.TrimSpace(c.SMTPFrom) == "" {
		errs = append(errs, errors.New("WORKMAIL_SMTP_FROM is required (defaults to the SMTP username)"))
	}
	return errors.Join(errs...)
}

// ValidateJMAP checks settings required for JMAP backend access.
func (c Config) ValidateJMAP() error {
	var errs []error
	if strings.TrimSpace(c.JMAPURL) == "" {
		errs = append(errs, errors.New("WORKMAIL_JMAP_URL is required (for example http://127.0.0.1:8080)"))
	} else if err := validateJMAPURL(c.JMAPURL); err != nil {
		errs = append(errs, err)
	}
	if c.JMAPUsername == "" {
		errs = append(errs, errors.New("WORKMAIL_JMAP_USERNAME is required (defaults to WORKMAIL_IMAP_USERNAME)"))
	}
	if c.secretErrs.jmapPassword != nil {
		errs = append(errs, c.secretErrs.jmapPassword)
	} else if c.JMAPPassword == "" {
		errs = append(errs, errors.New("WORKMAIL_JMAP_PASSWORD or WORKMAIL_JMAP_PASSWORD_FILE is required (defaults to the IMAP password)"))
	}
	if err := validateFolder(c.DefaultFolder); err != nil {
		errs = append(errs, fmt.Errorf("WORKMAIL_DEFAULT_FOLDER: %w", err))
	}
	return errors.Join(errs...)
}

// validateJMAPURL requires http(s) URLs, with plain http limited to
// loopback hosts. Plain http to non-loopback hosts would expose the
// account password on the network.
func validateJMAPURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("WORKMAIL_JMAP_URL: %w", err)
	}

	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("WORKMAIL_JMAP_URL must use http or https, got %q", u.Scheme)
	}

	if u.Host == "" {
		return fmt.Errorf("WORKMAIL_JMAP_URL must include a host")
	}

	if u.Scheme == "http" {
		host := u.Hostname()
		if strings.EqualFold(host, "localhost") {
			return nil
		}

		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			return nil
		}

		return fmt.Errorf("WORKMAIL_JMAP_URL plain http is allowed only for loopback hosts, got %q", host)
	}

	return nil
}

// ValidateLoopbackAddr rejects addresses that can expose the HTTP server beyond localhost.
func ValidateLoopbackAddr(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("WORKMAIL_HTTP_ADDR must be host:port: %w", err)
	}
	if port == "" {
		return errors.New("WORKMAIL_HTTP_ADDR requires a port")
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("WORKMAIL_HTTP_ADDR must use a loopback IP such as 127.0.0.1 or ::1, got %q", host)
	}
	return nil
}

func (c Config) validateLimits() error {
	if c.Backend != "" && c.Backend != "imap" && c.Backend != "jmap" {
		return fmt.Errorf("WORKMAIL_BACKEND must be imap or jmap, got %q", c.Backend)
	}
	if c.IMAPPort < 1 || c.IMAPPort > 65535 {
		return errors.New("WORKMAIL_IMAP_PORT must be between 1 and 65535")
	}
	if c.MaxResults < 1 || c.MaxResults > 500 {
		return errors.New("WORKMAIL_MAX_RESULTS must be between 1 and 500")
	}
	if c.MaxQueryLength < 1 || c.MaxQueryLength > 8192 {
		return errors.New("WORKMAIL_MAX_QUERY_LENGTH must be between 1 and 8192")
	}
	if c.MaxMessageBytes < 1024 || c.MaxMessageBytes > 100<<20 {
		return errors.New("WORKMAIL_MAX_MESSAGE_BYTES must be between 1024 and 104857600")
	}
	if c.MaxBodyBytes < 1024 || c.MaxBodyBytes > c.MaxMessageBytes {
		return errors.New("WORKMAIL_MAX_BODY_BYTES must be at least 1024 and no greater than WORKMAIL_MAX_MESSAGE_BYTES")
	}
	if c.MaxAttachmentBytes < 1024 || c.MaxAttachmentBytes > c.MaxMessageBytes {
		return errors.New("WORKMAIL_MAX_ATTACHMENT_BYTES must be at least 1024 and no greater than WORKMAIL_MAX_MESSAGE_BYTES")
	}
	if c.MaxThreadMessages < 1 || c.MaxThreadMessages > 200 {
		return errors.New("WORKMAIL_MAX_THREAD_MESSAGES must be between 1 and 200")
	}
	if c.MaxRecipients < 1 || c.MaxRecipients > 100 {
		return errors.New("WORKMAIL_MAX_RECIPIENTS must be between 1 and 100")
	}
	if c.ConfirmTTL < time.Minute || c.ConfirmTTL > 30*time.Minute {
		return errors.New("WORKMAIL_CONFIRM_TTL must be between 1m and 30m")
	}
	if c.SMTPPort < 1 || c.SMTPPort > 65535 {
		return errors.New("WORKMAIL_SMTP_PORT must be between 1 and 65535")
	}
	if c.OperationTimeout < time.Second || c.OperationTimeout > 5*time.Minute {
		return errors.New("WORKMAIL_OPERATION_TIMEOUT must be between 1s and 5m")
	}
	return nil
}

func validateFolder(folder string) error {
	if strings.TrimSpace(folder) == "" {
		return errors.New("folder must not be empty")
	}
	if len(folder) > 1024 || strings.ContainsAny(folder, "\x00\r\n") {
		return errors.New("folder name is invalid")
	}
	return nil
}

func readSecret(valueVar, fileVar string) (string, error) {
	value := strings.TrimSpace(os.Getenv(valueVar))
	path := strings.TrimSpace(os.Getenv(fileVar))
	if value != "" && path != "" {
		return "", fmt.Errorf("set only one of %s or %s", valueVar, fileVar)
	}
	if path == "" {
		return value, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", fileVar, err)
	}
	return strings.TrimSpace(string(b)), nil
}

func envOr(name, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v
	}
	return fallback
}

func loadInt(name string, dst *int) error {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	*dst = v
	return nil
}

func loadInt64(name string, dst *int64) error {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return nil
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	*dst = v
	return nil
}
