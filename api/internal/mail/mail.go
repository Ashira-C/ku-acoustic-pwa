// Package mail sends transactional email (OTP codes, later notifications).
// Callers depend on the Mailer interface, so the provider can change
// without touching auth code.
package mail

import (
	"context"
	"log/slog"
)

// Message is a plain-text email.
type Message struct {
	To      string
	Subject string
	Body    string
}

type Mailer interface {
	Send(ctx context.Context, m Message) error
}

// LogMailer does not send anything: it writes the email to the log.
// For local development only; config refuses it in production.
type LogMailer struct {
	logger *slog.Logger
}

func NewLogMailer(logger *slog.Logger) *LogMailer {
	return &LogMailer{logger: logger}
}

func (l *LogMailer) Send(ctx context.Context, m Message) error {
	l.logger.WarnContext(ctx, "DEV MAILER: email not sent, printed here instead",
		slog.String("to", m.To),
		slog.String("subject", m.Subject),
		slog.String("body", m.Body),
	)
	return nil
}
