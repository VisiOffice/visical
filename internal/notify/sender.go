package notify

import (
	"context"
	"log"
)

type Attachment struct {
	Filename    string
	ContentType string
	Content     []byte
}

type Message struct {
	From        string
	To          string
	ReplyTo     string
	Subject     string
	Text        string
	HTML        string
	Attachments []Attachment
}

// Sender delivers transactional emails (Resend for OSS/self-hosted, AWS SES v2 API for hosted).
type Sender interface {
	Name() string
	Send(ctx context.Context, msg Message) error
}

// LogSender logs email subjects and recipients without sending (fallback when no email provider is configured).
type LogSender struct{}

func (LogSender) Name() string { return "log" }

func (LogSender) Send(_ context.Context, msg Message) error {
	log.Printf("[visical email dry-run] to=%s subject=%q attachments=%d", msg.To, msg.Subject, len(msg.Attachments))
	return nil
}
