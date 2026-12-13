package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const MFACookieName = "visical_mfa"

// TrustedIdentity is the user identity returned by VisiGrid's trusted-app account API.
type TrustedIdentity struct {
	Sub   string `json:"sub"`
	Email string `json:"email"`
	Name  string `json:"name"`
}

// TrustedReply is a parsed response from POST <issuer>/api/apps/auth/<route>.
type TrustedReply struct {
	Status      int
	Code        string
	Description string
	Identity    *TrustedIdentity
	ChallengeID string
	Raw         []byte
}

// Problem translates shared upstream errors (5xx, Turnstile captcha, rate limits)
// into a clean user-facing message and HTTP status.
func (r TrustedReply) Problem() (int, string, bool) {
	switch {
	case r.Status == 0 || r.Status >= 500:
		return http.StatusBadGateway, "Couldn't reach the sign-in service. Try again in a minute.", true
	case r.Status == 422 && strings.HasPrefix(r.Code, "captcha"):
		return http.StatusUnprocessableEntity, "Complete the verification check below, then try again.", true
	case r.Status == 429:
		return http.StatusTooManyRequests, "Too many attempts. Try again in 15 minutes.", true
	}
	return 0, "", false
}

// ValidationMessage extracts a clean validation error from a 400 response.
func (r TrustedReply) ValidationMessage() string {
	var v struct {
		Errors      map[string]any `json:"errors"`
		Description string         `json:"description"`
	}
	_ = json.Unmarshal(r.Raw, &v)
	switch {
	case v.Errors["name"] != nil:
		return "Enter your name (at least 2 characters)."
	case v.Errors["email"] != nil:
		return "Enter a valid email address."
	case v.Errors["password"] != nil:
		return "Use a password of 8 characters or more."
	case strings.TrimSpace(v.Description) != "":
		return strings.TrimSpace(v.Description)
	}
	return "Check the details and try again."
}

// TrustedClient talks to VisiGrid's headless trusted-app account API
// (POST /api/apps/auth/* authenticated with the app's OIDC client ID & secret).
type TrustedClient struct {
	Issuer       string
	ClientID     string
	ClientSecret string
	HTTPClient   *http.Client
}

func (c *TrustedClient) Call(ctx context.Context, route string, body any, turnstileToken string) TrustedReply {
	if c == nil || c.Issuer == "" || c.ClientID == "" || c.ClientSecret == "" {
		return TrustedReply{Status: 0}
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return TrustedReply{Status: 0}
	}
	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	endpoint := strings.TrimRight(c.Issuer, "/") + "/api/apps/auth/" + strings.TrimLeft(route, "/")
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return TrustedReply{Status: 0}
	}
	req.SetBasicAuth(c.ClientID, c.ClientSecret)
	req.Header.Set("Content-Type", "application/json")
	if turnstileToken != "" {
		req.Header.Set("X-Turnstile-Token", turnstileToken)
	}
	hc := c.HTTPClient
	if hc == nil {
		hc = &http.Client{
			Timeout: 15 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	res, err := hc.Do(req)
	if err != nil {
		return TrustedReply{Status: 0}
	}
	defer res.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	reply := TrustedReply{Status: res.StatusCode, Raw: raw}

	var errBody struct {
		Error       string `json:"error"`
		Description string `json:"description"`
	}
	_ = json.Unmarshal(raw, &errBody)
	reply.Code = errBody.Error
	reply.Description = errBody.Description

	switch res.StatusCode {
	case http.StatusOK:
		var id TrustedIdentity
		if json.Unmarshal(raw, &id) == nil && id.Sub != "" && id.Email != "" {
			reply.Identity = &id
		}
	case http.StatusAccepted:
		var chal struct {
			ChallengeID string `json:"challenge_id"`
		}
		if json.Unmarshal(raw, &chal) == nil && len(chal.ChallengeID) > 0 && len(chal.ChallengeID) <= 512 {
			reply.ChallengeID = chal.ChallengeID
		}
	}
	return reply
}

// Handoff mints a single-use suite session handoff URL via POST {issuer}/api/apps/auth/handoff
// (HTTP Basic authenticated), validates that the returned URL stays on the issuer's origin,
// and returns the finish URL alongside an optional OIDC sid when provided by the issuer.
func (c *TrustedClient) Handoff(ctx context.Context, sub, challenge, returnTo string) (string, string, error) {
	if c == nil || c.Issuer == "" || c.ClientID == "" || c.ClientSecret == "" {
		return "", "", ErrTrustedAuthDisabled
	}
	reply := c.Call(ctx, "handoff", map[string]string{
		"sub":       sub,
		"challenge": challenge,
		"return_to": returnTo,
	}, "")
	if reply.Status != http.StatusOK {
		return "", "", errors.New("suite handoff rejected by issuer")
	}
	var out struct {
		URL       string `json:"url"`
		SID       string `json:"sid"`
		ExpiresIn int    `json:"expires_in"`
	}
	if err := json.Unmarshal(reply.Raw, &out); err != nil || strings.TrimSpace(out.URL) == "" {
		return "", "", errors.New("suite handoff returned invalid payload")
	}
	issURL, err := url.Parse(c.Issuer)
	if err != nil || issURL.Scheme == "" || issURL.Host == "" {
		return "", "", errors.New("invalid issuer url")
	}
	targetURL, err := url.Parse(out.URL)
	if err != nil || targetURL.User != nil || targetURL.Scheme != issURL.Scheme || !strings.EqualFold(targetURL.Host, issURL.Host) {
		return "", "", errors.New("suite handoff url is not on issuer origin")
	}
	return out.URL, strings.TrimSpace(out.SID), nil
}

var ErrTrustedAuthDisabled = errors.New("trusted headless auth is not enabled")
