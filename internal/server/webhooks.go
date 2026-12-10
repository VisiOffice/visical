package server

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/VisiOffice/visical/internal/store"
)

func SignWebhookPayload(secret string, timestamp int64, payload []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(strconv.FormatInt(timestamp, 10)))
	mac.Write([]byte("."))
	mac.Write(payload)
	return fmt.Sprintf("t=%d,v1=%s", timestamp, hex.EncodeToString(mac.Sum(nil)))
}

func (s *Server) dispatchWebhookEvent(ctx context.Context, ownerType, ownerID, eventType string, payload any) {
	// Trigger matching user workflows on booking lifecycle changes regardless of whether webhooks are configured.
	if b, ok := payload.(*store.Booking); ok && b != nil {
		switch eventType {
		case "booking.created":
			if b.Status == store.BookingConfirmed {
				s.onBookingLifecycleForWorkflows(ctx, "booking.confirmed", b)
			}
		case "booking.approved":
			s.onBookingLifecycleForWorkflows(ctx, "booking.confirmed", b)
		case "booking.rescheduled", "booking.cancelled", "booking.no_show":
			s.onBookingLifecycleForWorkflows(ctx, eventType, b)
		}
	}

	hooks, err := s.store.ListWebhooks(ctx, ownerType, ownerID)
	if err != nil || len(hooks) == 0 {
		return
	}
	raw, err := json.Marshal(map[string]any{
		"event":     eventType,
		"timestamp": store.NowUnix(),
		"data":      payload,
	})
	if err != nil {
		return
	}
	for _, wh := range hooks {
		if !wh.Active {
			continue
		}
		matched := len(wh.Events) == 0
		for _, ev := range wh.Events {
			if ev == eventType || ev == "*" {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		d := &store.WebhookDelivery{
			WebhookID:   wh.ID,
			EventType:   eventType,
			PayloadJSON: string(raw),
			Status:      "pending",
		}
		_ = s.store.RecordWebhookDelivery(ctx, d)
		go s.deliverWebhook(context.Background(), wh, d)
	}
}

func (s *Server) deliverWebhook(ctx context.Context, wh store.Webhook, d *store.WebhookDelivery) {
	client := s.webhookHTTPClient
	if client == nil {
		client = &http.Client{Timeout: 8 * time.Second}
	}
	ts := store.NowUnix()
	d.Attempts++
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, wh.URL, bytes.NewReader([]byte(d.PayloadJSON)))
	if err != nil {
		d.Status = "failed"
		d.LastError = err.Error()
		_ = s.store.RecordWebhookDelivery(ctx, d)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-VisiCal-Event", d.EventType)
	req.Header.Set("X-VisiCal-Delivery", d.ID)
	req.Header.Set("X-VisiCal-Signature", SignWebhookPayload(wh.Secret, ts, []byte(d.PayloadJSON)))

	resp, err := client.Do(req)
	if err != nil {
		d.Status = "failed"
		d.LastError = err.Error()
		d.NextRetryAt = ts + 60
		_ = s.store.RecordWebhookDelivery(ctx, d)
		return
	}
	defer resp.Body.Close()
	d.LastStatusCode = resp.StatusCode
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		d.Status = "delivered"
		d.LastError = ""
		d.DeliveredAt = ts
	} else {
		d.Status = "failed"
		d.LastError = fmt.Sprintf("HTTP %d", resp.StatusCode)
		d.NextRetryAt = ts + 60
	}
	_ = s.store.RecordWebhookDelivery(ctx, d)
}
