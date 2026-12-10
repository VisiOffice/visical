package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

type TwilioConfig struct {
	AccountSID string
	AuthToken  string
	FromNumber string
	BaseURL    string       // optional override for tests; defaults to https://api.twilio.com
	HTTPClient *http.Client // optional override for tests
}

func (c TwilioConfig) Configured() bool {
	return strings.TrimSpace(c.AccountSID) != "" &&
		strings.TrimSpace(c.AuthToken) != "" &&
		strings.TrimSpace(c.FromNumber) != ""
}

var phoneCleanRe = regexp.MustCompile(`[^\d+]`)

// NormalizePhone strips formatting characters (spaces, parens, hyphens) and validates E.164-like length.
func NormalizePhone(raw string) (string, error) {
	cleaned := phoneCleanRe.ReplaceAllString(strings.TrimSpace(raw), "")
	if cleaned == "" {
		return "", errors.New("phone number is empty")
	}
	if !strings.HasPrefix(cleaned, "+") {
		// Default 10-digit US/Canada numbers to +1; otherwise require + prefix.
		if len(cleaned) == 10 {
			cleaned = "+1" + cleaned
		} else if len(cleaned) == 11 && strings.HasPrefix(cleaned, "1") {
			cleaned = "+" + cleaned
		} else {
			cleaned = "+" + cleaned
		}
	}
	digits := strings.TrimPrefix(cleaned, "+")
	if len(digits) < 7 || len(digits) > 15 || strings.Contains(digits, "+") {
		return "", fmt.Errorf("invalid phone number %q (use E.164 format like +14155551234)", raw)
	}
	return "+" + digits, nil
}

// SendTwilioSMS sends an SMS via Twilio's Messages REST API using HTTP Basic auth (no external SDK).
func SendTwilioSMS(ctx context.Context, cfg TwilioConfig, to, body string) error {
	if !cfg.Configured() {
		return errors.New("twilio credentials not configured")
	}
	toNorm, err := NormalizePhone(to)
	if err != nil {
		return err
	}
	fromNorm, err := NormalizePhone(cfg.FromNumber)
	if err != nil {
		return fmt.Errorf("invalid from number: %w", err)
	}
	msgBody := strings.TrimSpace(body)
	if msgBody == "" {
		return errors.New("sms body cannot be empty")
	}
	if len(msgBody) > 1600 {
		msgBody = msgBody[:1600]
	}

	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		baseURL = "https://api.twilio.com"
	}
	endpoint := fmt.Sprintf("%s/2010-04-01/Accounts/%s/Messages.json", baseURL, url.PathEscape(strings.TrimSpace(cfg.AccountSID)))

	form := url.Values{}
	form.Set("To", toNorm)
	form.Set("From", fromNorm)
	form.Set("Body", msgBody)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.SetBasicAuth(strings.TrimSpace(cfg.AccountSID), strings.TrimSpace(cfg.AuthToken))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("twilio request failed: %w", err)
	}
	defer resp.Body.Close()

	respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	var twErr struct {
		Message string `json:"message"`
		Code    int    `json:"code"`
	}
	if json.Unmarshal(respBytes, &twErr) == nil && twErr.Message != "" {
		return fmt.Errorf("twilio HTTP %d (code %d): %s", resp.StatusCode, twErr.Code, twErr.Message)
	}
	return fmt.Errorf("twilio HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
}
