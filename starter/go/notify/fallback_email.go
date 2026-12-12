package notify

import (
	"context"
	"errors"
	"fmt"
	"net/smtp"
	"os"
	"strings"

	"github.com/google/uuid"
)

// SMTPConfig is any SMTP account (a transactional provider, your own relay, a workspace mailbox).
type SMTPConfig struct {
	Host     string // smtp.example.com
	Port     string // 587 (STARTTLS) is the usual choice; net/smtp upgrades to TLS when the server offers it
	Username string
	Password string // SECRET
	From     string // "Acme <no-reply@acme.example>" or a bare address
}

func SMTPConfigFromEnv() SMTPConfig {
	port := os.Getenv("SMTP_PORT")
	if port == "" {
		port = "587"
	}
	return SMTPConfig{
		Host: os.Getenv("SMTP_HOST"), Port: port,
		Username: os.Getenv("SMTP_USERNAME"), Password: os.Getenv("SMTP_PASSWORD"),
		From: os.Getenv("SMTP_FROM"),
	}
}

// NewEmailFallback returns a Fallback that emails the notification when push could not reach the user
// (no device, user opted out of push, or every attempt failed).
//
//	lookup  your function: user id -> email address (return "" to say "no address")
//	appURL  base URL for the "open" link, e.g. https://app.example.com
//	only    categories that may be emailed; empty = all. Keep it to what the user must not miss.
//
// Not tested against a live SMTP server in this kit: send yourself a test message before relying on it.
func NewEmailFallback(cfg SMTPConfig, lookup func(ctx context.Context, userID uuid.UUID) (string, error), appURL string, only ...string) Fallback {
	allowed := map[string]bool{}
	for _, c := range only {
		allowed[c] = true
	}
	return func(ctx context.Context, n Notification) error {
		if len(allowed) > 0 && !allowed[n.Category] {
			return errors.New("no fallback for category " + n.Category)
		}
		if cfg.Host == "" || cfg.From == "" {
			return errors.New("smtp is not configured")
		}
		to, err := lookup(ctx, n.UserID)
		if err != nil {
			return fmt.Errorf("lookup email: %w", err)
		}
		if strings.TrimSpace(to) == "" {
			return errors.New("user has no email address")
		}
		link := ""
		if appURL != "" && n.URL != "" {
			link = "\r\n\r\nOpen: " + strings.TrimRight(appURL, "/") + "/" + strings.TrimLeft(n.URL, "/")
		}
		msg := "From: " + header(cfg.From) + "\r\n" +
			"To: " + header(to) + "\r\n" +
			"Subject: " + header(n.Title) + "\r\n" +
			"MIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n" +
			n.Body + link + "\r\n"
		var auth smtp.Auth
		if cfg.Username != "" {
			auth = smtp.PlainAuth("", cfg.Username, cfg.Password, cfg.Host)
		}
		// SendMail runs in this goroutine; the dispatcher already isolates failures per row.
		return smtp.SendMail(cfg.Host+":"+cfg.Port, auth, bareAddress(cfg.From), []string{bareAddress(to)}, []byte(msg))
	}
}

// header removes CR/LF so a title or name can never inject extra headers.
func header(v string) string { return strings.NewReplacer("\r", " ", "\n", " ").Replace(v) }

// bareAddress turns "Name <a@b.c>" into "a@b.c" for the SMTP envelope.
func bareAddress(v string) string {
	v = header(v)
	if i := strings.LastIndex(v, "<"); i >= 0 {
		if j := strings.Index(v[i:], ">"); j > 0 {
			return strings.TrimSpace(v[i+1 : i+j])
		}
	}
	return strings.TrimSpace(v)
}
