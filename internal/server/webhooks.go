package server

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/VisiOffice/visical/internal/auth"
	"github.com/VisiOffice/visical/internal/store"
)

const (
	webhookMaxAttempts         = 5
	webhookReplayTolerance     = 5 * time.Minute
)

var webhookRetryBackoffs = []int64{
	60,        // attempt 1 -> retry in 1m
	5 * 60,    // attempt 2 -> retry in 5m
	15 * 60,   // attempt 3 -> retry in 15m
	60 * 60,   // attempt 4 -> retry in 1h
	6 * 3600,  // attempt 5 -> exhausted (unused)
}

func SignWebhookPayload(secret string, timestamp int64, payload []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(strconv.FormatInt(timestamp, 10)))
	mac.Write([]byte("."))
	mac.Write(payload)
	return fmt.Sprintf("t=%d,v1=%s", timestamp, hex.EncodeToString(mac.Sum(nil)))
}

// VerifyWebhookSignature validates an X-VisiCal-Signature header in constant time
// and enforces replay tolerance around now.
func VerifyWebhookSignature(secret, header string, payload []byte, now time.Time, tolerance time.Duration) bool {
	if secret == "" || header == "" {
		return false
	}
	if tolerance <= 0 {
		tolerance = webhookReplayTolerance
	}
	var ts int64
	var sig string
	for _, part := range strings.Split(header, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		switch k {
		case "t":
			if parsed, err := strconv.ParseInt(v, 10, 64); err == nil {
				ts = parsed
			}
		case "v1":
			sig = v
		}
	}
	if ts <= 0 || sig == "" {
		return false
	}
	diff := now.UTC().Sub(time.Unix(ts, 0).UTC())
	if diff < 0 {
		diff = -diff
	}
	if diff > tolerance {
		return false
	}
	expected := SignWebhookPayload(secret, ts, payload)
	_, expSig, _ := strings.Cut(expected, "v1=")
	return subtle.ConstantTimeCompare([]byte(sig), []byte(expSig)) == 1
}

// ValidateWebhookURL checks that a webhook destination is a valid http(s) URL
// and in production blocks SSRF targets (non-HTTPS, loopback, private RFC1918, link-local/metadata).
func ValidateWebhookURL(rawURL string, production bool) error {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return errors.New("valid http(s) url required")
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return errors.New("valid http(s) url required")
	}
	if !production {
		return nil
	}
	if u.Scheme != "https" {
		return errors.New("webhook url must use https in production")
	}
	host := strings.ToLower(u.Hostname())
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return errors.New("webhook url cannot target local or internal hosts in production")
	}
	if ip := net.ParseIP(host); ip != nil {
		if isBlockedWebhookIP(ip) {
			return errors.New("webhook url cannot target private, loopback, or link-local IP addresses")
		}
	}
	return nil
}

func isBlockedWebhookIP(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast()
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
	ts := s.nowFunc().Unix()
	raw, err := json.Marshal(map[string]any{
		"event":     eventType,
		"timestamp": ts,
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
			CreatedAt:   ts,
		}
		_ = s.store.RecordWebhookDelivery(ctx, d)
		go s.deliverWebhook(context.Background(), wh, d)
	}
}

func nextWebhookBackoffSec(attempts int) int64 {
	if attempts <= 0 {
		return webhookRetryBackoffs[0]
	}
	idx := attempts - 1
	if idx >= len(webhookRetryBackoffs) {
		idx = len(webhookRetryBackoffs) - 1
	}
	return webhookRetryBackoffs[idx]
}

func (s *Server) markWebhookFailure(d *store.WebhookDelivery, ts int64, statusCode int, errMsg string) {
	d.LastStatusCode = statusCode
	d.LastError = errMsg
	if d.Attempts >= webhookMaxAttempts {
		d.Status = "exhausted"
		d.NextRetryAt = 0
		return
	}
	d.Status = "failed"
	d.NextRetryAt = ts + nextWebhookBackoffSec(d.Attempts)
}

func (s *Server) deliverWebhook(ctx context.Context, wh store.Webhook, d *store.WebhookDelivery) {
	client := s.webhookHTTPClient
	if client == nil {
		client = &http.Client{Timeout: 8 * time.Second}
	}
	ts := s.nowFunc().Unix()
	d.Attempts++
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, wh.URL, bytes.NewReader([]byte(d.PayloadJSON)))
	if err != nil {
		s.markWebhookFailure(d, ts, 0, err.Error())
		_ = s.store.RecordWebhookDelivery(ctx, d)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-VisiCal-Event", d.EventType)
	req.Header.Set("X-VisiCal-Delivery", d.ID)
	req.Header.Set("X-VisiCal-Signature", SignWebhookPayload(wh.Secret, ts, []byte(d.PayloadJSON)))

	resp, err := client.Do(req)
	if err != nil {
		s.markWebhookFailure(d, ts, 0, err.Error())
		_ = s.store.RecordWebhookDelivery(ctx, d)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		d.LastStatusCode = resp.StatusCode
		d.Status = "delivered"
		d.LastError = ""
		d.NextRetryAt = 0
		d.DeliveredAt = ts
	} else {
		s.markWebhookFailure(d, ts, resp.StatusCode, fmt.Sprintf("HTTP %d", resp.StatusCode))
	}
	_ = s.store.RecordWebhookDelivery(ctx, d)
}

// ProcessDueWebhookDeliveries retries failed webhook deliveries whose backoff timer has elapsed.
func (s *Server) ProcessDueWebhookDeliveries(ctx context.Context) (int, error) {
	now := s.nowFunc().Unix()
	due, err := s.store.ListDueWebhookDeliveries(ctx, now, 50)
	if err != nil {
		return 0, err
	}
	processed := 0
	for i := range due {
		d := due[i]
		wh, err := s.store.GetWebhookByID(ctx, d.WebhookID)
		if err != nil || !wh.Active {
			d.Status = "exhausted"
			d.NextRetryAt = 0
			_ = s.store.RecordWebhookDelivery(ctx, &d)
			continue
		}
		s.deliverWebhook(ctx, *wh, &d)
		processed++
	}
	return processed, nil
}

func (s *Server) handleTestWebhook(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
	wh, err := s.store.GetWebhookByID(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "webhook not found")
		return
	}
	// Verify caller owns the account or resource attached to this webhook.
	if wh.OwnerType == store.OwnerAccount {
		if wh.OwnerID != p.Account.ID {
			writeErr(w, http.StatusNotFound, "webhook not found")
			return
		}
	} else if wh.OwnerType == store.OwnerResource {
		if _, _, err := s.resolveOwner(r.Context(), p, wh.OwnerID); err != nil {
			writeErr(w, http.StatusNotFound, "webhook not found")
			return
		}
	}

	ts := s.nowFunc().Unix()
	raw, _ := json.Marshal(map[string]any{
		"event":     "webhook.test",
		"timestamp": ts,
		"data": map[string]any{
			"webhook_id": wh.ID,
			"message":    "VisiCal test webhook delivery",
		},
	})
	d := &store.WebhookDelivery{
		WebhookID:   wh.ID,
		EventType:   "webhook.test",
		PayloadJSON: string(raw),
		Status:      "pending",
		CreatedAt:   ts,
	}
	_ = s.store.RecordWebhookDelivery(r.Context(), d)
	s.deliverWebhook(r.Context(), *wh, d)
	writeJSON(w, http.StatusOK, d)
}
