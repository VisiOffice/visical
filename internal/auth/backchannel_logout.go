package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/go-jose/go-jose/v4"
)

const (
	BackchannelLogoutPath     = "/auth/backchannel-logout"
	BackchannelLogoutEventURI = "http://schemas.openid.net/event/backchannel-logout"

	maxLogoutTokenBytes  = 16 << 10
	logoutClockSkew      = 60 * time.Second
	logoutJTIMinCacheTTL = 5 * time.Minute
	logoutJTIMaxEntries  = 100000
)

var (
	// ErrInvalidLogoutToken indicates a logout_token failed OIDC Back-Channel Logout 1.0
	// verification (HTTP 400 — issuer must not retry).
	ErrInvalidLogoutToken = errors.New("invalid logout_token")
	// ErrBackchannelUnavailable indicates a transient discovery/JWKS failure
	// (HTTP 503 — issuer should retry).
	ErrBackchannelUnavailable = errors.New("backchannel logout verification temporarily unavailable")
)

// BackchannelLogoutClaims holds the verified claims of an OIDC Back-Channel Logout token.
type BackchannelLogoutClaims struct {
	Issuer    string
	Subject   string
	SID       string
	JTI       string
	IssuedAt  time.Time
	ExpiresAt time.Time
}

// VerifyLogoutToken verifies an OIDC Back-Channel Logout 1.0 logout_token JWT:
//   - RS256 signature against the issuer's published JWKS ({issuer}/oidc/jwks)
//   - header typ == "logout+jwt"
//   - iss == configured issuer, aud contains configured client_id
//   - iat and exp present and current
//   - events contains "http://schemas.openid.net/event/backchannel-logout" (JSON object)
//   - no nonce claim
//   - sub and/or sid present
//   - jti present and not replayed within the replay window
func (m *Manager) VerifyLogoutToken(ctx context.Context, rawToken string) (*BackchannelLogoutClaims, error) {
	if m.suite == nil {
		return nil, fmt.Errorf("%w: OIDC issuer not configured", ErrInvalidLogoutToken)
	}
	rawToken = strings.TrimSpace(rawToken)
	if rawToken == "" || len(rawToken) > maxLogoutTokenBytes {
		return nil, fmt.Errorf("%w: empty or oversized token", ErrInvalidLogoutToken)
	}

	// Strictly enforce RS256 JWS with a single signature and header typ == "logout+jwt".
	sig, err := jose.ParseSigned(rawToken, []jose.SignatureAlgorithm{jose.RS256})
	if err != nil || len(sig.Signatures) != 1 {
		return nil, fmt.Errorf("%w: malformed or unsupported JWS", ErrInvalidLogoutToken)
	}
	hdr := sig.Signatures[0].Header
	if hdr.Algorithm != string(jose.RS256) {
		return nil, fmt.Errorf("%w: alg must be RS256", ErrInvalidLogoutToken)
	}
	typ, _ := hdr.ExtraHeaders[jose.HeaderType].(string)
	if typ != "logout+jwt" {
		return nil, fmt.Errorf("%w: typ must be logout+jwt", ErrInvalidLogoutToken)
	}

	disc, err := m.suite.ensureDiscovered(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBackchannelUnavailable, err)
	}

	verifyCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	payload, err := disc.keySet.VerifySignature(verifyCtx, rawToken)
	if err != nil {
		if isTransientJWKSError(err) {
			return nil, fmt.Errorf("%w: %v", ErrBackchannelUnavailable, err)
		}
		return nil, fmt.Errorf("%w: signature verification failed: %v", ErrInvalidLogoutToken, err)
	}

	var raw struct {
		Issuer   string                     `json:"iss"`
		Subject  string                     `json:"sub"`
		Audience json.RawMessage            `json:"aud"`
		IssuedAt *float64                   `json:"iat"`
		Expires  *float64                   `json:"exp"`
		JTI      string                     `json:"jti"`
		SID      string                     `json:"sid"`
		Nonce    json.RawMessage            `json:"nonce"`
		Events   map[string]json.RawMessage `json:"events"`
	}
	if err := json.Unmarshal(payload, &raw); err != nil {
		return nil, fmt.Errorf("%w: unreadable claims", ErrInvalidLogoutToken)
	}

	if raw.Issuer != disc.issuer {
		return nil, fmt.Errorf("%w: iss mismatch", ErrInvalidLogoutToken)
	}
	if !audienceContains(raw.Audience, m.cfg.OIDCClientID) {
		return nil, fmt.Errorf("%w: aud does not contain client_id", ErrInvalidLogoutToken)
	}
	if raw.IssuedAt == nil || raw.Expires == nil || *raw.IssuedAt <= 0 || *raw.Expires <= 0 {
		return nil, fmt.Errorf("%w: missing or invalid iat or exp", ErrInvalidLogoutToken)
	}

	now := m.suite.currentNow()
	iat := time.Unix(int64(*raw.IssuedAt), 0).UTC()
	exp := time.Unix(int64(*raw.Expires), 0).UTC()
	if !now.Before(exp) {
		return nil, fmt.Errorf("%w: token expired", ErrInvalidLogoutToken)
	}
	if iat.After(now.Add(logoutClockSkew)) || iat.After(exp) {
		return nil, fmt.Errorf("%w: invalid iat", ErrInvalidLogoutToken)
	}

	if len(raw.Nonce) > 0 {
		return nil, fmt.Errorf("%w: nonce claim is forbidden", ErrInvalidLogoutToken)
	}
	evRaw, ok := raw.Events[BackchannelLogoutEventURI]
	if !ok {
		return nil, fmt.Errorf("%w: missing backchannel-logout event", ErrInvalidLogoutToken)
	}
	var evObj map[string]any
	if err := json.Unmarshal(evRaw, &evObj); err != nil || evObj == nil {
		return nil, fmt.Errorf("%w: backchannel-logout event must be a JSON object", ErrInvalidLogoutToken)
	}

	sub := strings.TrimSpace(raw.Subject)
	sid := strings.TrimSpace(raw.SID)
	if sub == "" && sid == "" {
		return nil, fmt.Errorf("%w: token must include sub or sid", ErrInvalidLogoutToken)
	}

	jti := strings.TrimSpace(raw.JTI)
	if jti == "" {
		return nil, fmt.Errorf("%w: missing jti", ErrInvalidLogoutToken)
	}

	// Atomically check & record jti only after signature and all claims are valid.
	cacheUntil := exp.Add(time.Minute)
	if minUntil := now.Add(logoutJTIMinCacheTTL); cacheUntil.Before(minUntil) {
		cacheUntil = minUntil
	}
	if !m.suite.markJTISeen(jti, now, cacheUntil) {
		return nil, fmt.Errorf("%w: replayed jti", ErrInvalidLogoutToken)
	}

	return &BackchannelLogoutClaims{
		Issuer:    raw.Issuer,
		Subject:   sub,
		SID:       sid,
		JTI:       jti,
		IssuedAt:  iat,
		ExpiresAt: exp,
	}, nil
}

// RevokeBackchannelLogout terminates matching browser sessions for a verified
// logout_token: by sid when present, or all sessions for (issuer, sub) when sid is absent.
func (m *Manager) RevokeBackchannelLogout(ctx context.Context, claims *BackchannelLogoutClaims) error {
	if claims == nil {
		return nil
	}
	if claims.SID != "" {
		if _, err := m.store.DeleteSessionsBySID(ctx, claims.Issuer, claims.Subject, claims.SID); err != nil {
			return err
		}
		if _, err := m.store.WebSessions().DeleteBySID(ctx, claims.Issuer, claims.Subject, claims.SID); err != nil {
			return err
		}
		return nil
	}
	if claims.Subject != "" {
		if _, err := m.store.DeleteSessionsByIssuerSubject(ctx, claims.Issuer, claims.Subject); err != nil {
			return err
		}
		if _, err := m.store.WebSessions().DeleteFor(ctx, claims.Issuer, claims.Subject); err != nil {
			return err
		}
	}
	return nil
}

func audienceContains(raw json.RawMessage, clientID string) bool {
	if len(raw) == 0 || clientID == "" {
		return false
	}
	var single string
	if err := json.Unmarshal(raw, &single); err == nil {
		return single == clientID
	}
	var list []string
	if err := json.Unmarshal(raw, &list); err == nil {
		for _, a := range list {
			if a == clientID {
				return true
			}
		}
	}
	return false
}

func isTransientJWKSError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	return strings.Contains(err.Error(), "get keys failed")
}
