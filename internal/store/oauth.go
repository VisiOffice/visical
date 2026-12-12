package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

var (
	ErrOAuthCodeReused     = errors.New("oauth authorization code already used")
	ErrOAuthCodeExpired    = errors.New("oauth authorization code expired")
	ErrOAuthTokenRevoked   = errors.New("oauth token revoked")
	ErrOAuthTokenExpired   = errors.New("oauth token expired")
	ErrOAuthRefreshReplay  = errors.New("oauth refresh token replay detected")
	ErrOAuthClientMismatch = errors.New("oauth client mismatch")
)

const (
	OAuthScopeProfileRead      = "profile:read"
	OAuthScopeCalendarRead     = "calendar:read"
	OAuthScopeCalendarWrite    = "calendar:write"
	OAuthScopeBookingsRead     = "bookings:read"
	OAuthScopeBookingsPropose  = "bookings:propose"
	OAuthScopeBookingsWrite    = "bookings:write"
	OAuthScopeSchedulingRead   = "scheduling:read"
	OAuthScopeSchedulingWrite  = "scheduling:write"
	OAuthScopeAutomationsRead  = "automations:read"
	OAuthScopeAutomationsWrite = "automations:write"
)

// AllOAuthScopes returns the canonical sorted list of supported OAuth 2.0 scopes.
func AllOAuthScopes() []string {
	return []string{
		OAuthScopeAutomationsRead,
		OAuthScopeAutomationsWrite,
		OAuthScopeBookingsPropose,
		OAuthScopeBookingsRead,
		OAuthScopeBookingsWrite,
		OAuthScopeCalendarRead,
		OAuthScopeCalendarWrite,
		OAuthScopeProfileRead,
		OAuthScopeSchedulingRead,
		OAuthScopeSchedulingWrite,
	}
}

// DefaultOAuthScopes returns the safe default scope set granted when an OAuth / MCP
// client omits the scope parameter. High-privilege write scopes (automations:write,
// scheduling:write, bookings:write) are excluded unless explicitly requested by name.
func DefaultOAuthScopes() []string {
	return []string{
		OAuthScopeProfileRead,
		OAuthScopeCalendarRead,
		OAuthScopeBookingsRead,
		OAuthScopeSchedulingRead,
		OAuthScopeAutomationsRead,
		OAuthScopeCalendarWrite,
		OAuthScopeBookingsPropose,
	}
}

// IsValidOAuthScope reports whether scope is one of VisiCal's supported OAuth 2.0 scopes.
func IsValidOAuthScope(scope string) bool {
	for _, s := range AllOAuthScopes() {
		if s == scope {
			return true
		}
	}
	return false
}

type OAuthClient struct {
	ID               string   `json:"id"`
	ClientID         string   `json:"client_id"`
	ClientSecretHash string   `json:"-"`
	Name             string   `json:"name"`
	RedirectURIs     []string `json:"redirect_uris"`
	AllowedScopes    string   `json:"allowed_scopes"`
	CreatedAt        int64    `json:"created_at"`
	RevokedAt        int64    `json:"revoked_at,omitempty"`
}

// IsPublic reports whether this OAuth client is a public PKCE client
// (token_endpoint_auth_method="none", no client_secret).
func (c *OAuthClient) IsPublic() bool {
	return c != nil && c.ClientSecretHash == ""
}

type OAuthGrant struct {
	ID         string `json:"id"`
	AccountID  string `json:"account_id"`
	ClientID   string `json:"client_id"`
	ClientName string `json:"client_name,omitempty"`
	Scopes     string `json:"scopes"`
	LastUsedAt int64  `json:"last_used_at,omitempty"`
	CreatedAt  int64  `json:"created_at"`
	UpdatedAt  int64  `json:"updated_at"`
	RevokedAt  int64  `json:"revoked_at,omitempty"`
}

type OAuthAuthCode struct {
	ID                  string
	CodeHash            string
	ClientID            string
	AccountID           string
	GrantID             string
	RedirectURI         string
	Scopes              string
	CodeChallenge       string
	CodeChallengeMethod string
	ExpiresAt           int64
	UsedAt              int64
	CreatedAt           int64
}

type OAuthAccessToken struct {
	ID        string
	TokenHash string
	GrantID   string
	AccountID string
	ClientID  string
	Scopes    string
	ExpiresAt int64
	RevokedAt int64
	CreatedAt int64
}

type OAuthRefreshToken struct {
	ID              string
	TokenHash       string
	GrantID         string
	AccountID       string
	ClientID        string
	Scopes          string
	ExpiresAt       int64
	RotatedAt       int64
	GraceUntil      int64
	GraceUsedAt     int64
	GracePayloadEnc string
	RevokedAt       int64
	CreatedAt       int64
}

type OAuthRotateResult struct {
	GraceHit        bool
	GracePayloadEnc string
	RefreshToken    *OAuthRefreshToken
}

func (s *SQLiteStore) lockOAuthKeyTx(ctx context.Context, tx *sql.Tx, key string) error {
	if s.dialect != dialectPostgres {
		return nil
	}
	_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, "visical_oauth:"+key)
	return err
}

func (s *SQLiteStore) revokeGrantTx(ctx context.Context, tx *sql.Tx, grantID string, nowUTC int64) error {
	if _, err := s.txExec(ctx, tx, `UPDATE oauth_grants SET revoked_at = ?, updated_at = ? WHERE id = ? AND revoked_at = 0`, nowUTC, nowUTC, grantID); err != nil {
		return err
	}
	if _, err := s.txExec(ctx, tx, `UPDATE oauth_access_tokens SET revoked_at = ? WHERE grant_id = ? AND revoked_at = 0`, nowUTC, grantID); err != nil {
		return err
	}
	if _, err := s.txExec(ctx, tx, `UPDATE oauth_refresh_tokens SET revoked_at = ?, grace_payload_enc = '' WHERE grant_id = ?`, nowUTC, grantID); err != nil {
		return err
	}
	return nil
}

// --- OAuth Clients ---

func scanOAuthClient(row interface{ Scan(dest ...any) error }) (*OAuthClient, error) {
	var c OAuthClient
	var urisJSON string
	if err := row.Scan(
		&c.ID, &c.ClientID, &c.ClientSecretHash, &c.Name,
		&urisJSON, &c.AllowedScopes, &c.CreatedAt, &c.RevokedAt,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	_ = json.Unmarshal([]byte(urisJSON), &c.RedirectURIs)
	if c.RedirectURIs == nil {
		c.RedirectURIs = []string{}
	}
	return &c, nil
}

func (s *SQLiteStore) CreateOAuthClient(ctx context.Context, c *OAuthClient) error {
	if c.ID == "" {
		c.ID = NewID("oac")
	}
	if c.ClientID == "" {
		c.ClientID = "vco_" + NewSecretToken()[:24]
	}
	if c.AllowedScopes == "" {
		c.AllowedScopes = OAuthScopeCalendarRead + " " + OAuthScopeCalendarWrite
	}
	if c.CreatedAt == 0 {
		c.CreatedAt = NowUnix()
	}
	urisJSON, _ := json.Marshal(c.RedirectURIs)
	if s.dialect == dialectSQLite {
		s.writeMu.Lock()
		defer s.writeMu.Unlock()
	}
	_, err := s.exec(ctx, `
		INSERT INTO oauth_clients(id, client_id, client_secret_hash, name, redirect_uris_json, allowed_scopes, created_at, revoked_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, 0)`,
		c.ID, c.ClientID, c.ClientSecretHash, c.Name, string(urisJSON), c.AllowedScopes, c.CreatedAt)
	return err
}

func (s *SQLiteStore) GetOAuthClientByClientID(ctx context.Context, clientID string) (*OAuthClient, error) {
	return scanOAuthClient(s.queryRow(ctx, `
		SELECT id, client_id, client_secret_hash, name, redirect_uris_json, allowed_scopes, created_at, revoked_at
		FROM oauth_clients
		WHERE client_id = ? AND revoked_at = 0`, clientID))
}

func (s *SQLiteStore) ListOAuthClients(ctx context.Context) ([]OAuthClient, error) {
	rows, err := s.query(ctx, `
		SELECT id, client_id, client_secret_hash, name, redirect_uris_json, allowed_scopes, created_at, revoked_at
		FROM oauth_clients
		WHERE revoked_at = 0
		ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []OAuthClient{}
	for rows.Next() {
		c, err := scanOAuthClient(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) RevokeOAuthClient(ctx context.Context, clientID string, nowUTC int64) error {
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	res, err := s.txExec(ctx, tx, `UPDATE oauth_clients SET revoked_at = ? WHERE client_id = ? AND revoked_at = 0`, nowUTC, clientID)
	if err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		s.rollbackImmediate(tx)
		return ErrNotFound
	}
	if _, err := s.txExec(ctx, tx, `UPDATE oauth_grants SET revoked_at = ?, updated_at = ? WHERE client_id = ? AND revoked_at = 0`, nowUTC, nowUTC, clientID); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	if _, err := s.txExec(ctx, tx, `UPDATE oauth_access_tokens SET revoked_at = ? WHERE client_id = ? AND revoked_at = 0`, nowUTC, clientID); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	if _, err := s.txExec(ctx, tx, `UPDATE oauth_refresh_tokens SET revoked_at = ?, grace_payload_enc = '' WHERE client_id = ?`, nowUTC, clientID); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

// --- OAuth Grants ---

func (s *SQLiteStore) GetActiveOAuthGrant(ctx context.Context, accountID, clientID string) (*OAuthGrant, error) {
	var g OAuthGrant
	err := s.queryRow(ctx, `
		SELECT g.id, g.account_id, g.client_id, c.name, g.scopes, g.last_used_at, g.created_at, g.updated_at, g.revoked_at
		FROM oauth_grants g
		JOIN oauth_clients c ON c.client_id = g.client_id
		WHERE g.account_id = ? AND g.client_id = ? AND g.revoked_at = 0 AND c.revoked_at = 0
		ORDER BY g.created_at DESC LIMIT 1`, accountID, clientID).
		Scan(&g.ID, &g.AccountID, &g.ClientID, &g.ClientName, &g.Scopes, &g.LastUsedAt, &g.CreatedAt, &g.UpdatedAt, &g.RevokedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &g, err
}

func (s *SQLiteStore) CreateOAuthGrant(ctx context.Context, g *OAuthGrant) error {
	if g.ID == "" {
		g.ID = NewID("og")
	}
	if g.CreatedAt == 0 {
		g.CreatedAt = NowUnix()
	}
	if g.UpdatedAt == 0 {
		g.UpdatedAt = g.CreatedAt
	}
	if s.dialect == dialectSQLite {
		s.writeMu.Lock()
		defer s.writeMu.Unlock()
	}
	_, err := s.exec(ctx, `
		INSERT INTO oauth_grants(id, account_id, client_id, scopes, last_used_at, created_at, updated_at, revoked_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, 0)`,
		g.ID, g.AccountID, g.ClientID, g.Scopes, g.LastUsedAt, g.CreatedAt, g.UpdatedAt)
	return err
}

func (s *SQLiteStore) UpdateOAuthGrantScopes(ctx context.Context, grantID, scopes string, nowUTC int64) error {
	if s.dialect == dialectSQLite {
		s.writeMu.Lock()
		defer s.writeMu.Unlock()
	}
	_, err := s.exec(ctx, `UPDATE oauth_grants SET scopes = ?, updated_at = ? WHERE id = ? AND revoked_at = 0`, scopes, nowUTC, grantID)
	return err
}

func (s *SQLiteStore) ListOAuthGrantsByAccount(ctx context.Context, accountID string) ([]OAuthGrant, error) {
	rows, err := s.query(ctx, `
		SELECT g.id, g.account_id, g.client_id, c.name, g.scopes, g.last_used_at, g.created_at, g.updated_at, g.revoked_at
		FROM oauth_grants g
		JOIN oauth_clients c ON c.client_id = g.client_id
		WHERE g.account_id = ? AND g.revoked_at = 0 AND c.revoked_at = 0
		ORDER BY g.created_at DESC`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []OAuthGrant{}
	for rows.Next() {
		var g OAuthGrant
		if err := rows.Scan(&g.ID, &g.AccountID, &g.ClientID, &g.ClientName, &g.Scopes, &g.LastUsedAt, &g.CreatedAt, &g.UpdatedAt, &g.RevokedAt); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) TouchOAuthGrant(ctx context.Context, grantID string, nowUTC int64) error {
	if s.dialect == dialectSQLite {
		s.writeMu.Lock()
		defer s.writeMu.Unlock()
	}
	_, err := s.exec(ctx, `UPDATE oauth_grants SET last_used_at = ? WHERE id = ? AND revoked_at = 0`, nowUTC, grantID)
	return err
}

func (s *SQLiteStore) RevokeOAuthGrant(ctx context.Context, grantID, accountID string, nowUTC int64) error {
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	var existingID string
	err = tx.QueryRowContext(ctx, s.rebind(`SELECT id FROM oauth_grants WHERE id = ? AND account_id = ? AND revoked_at = 0`), grantID, accountID).Scan(&existingID)
	if errors.Is(err, sql.ErrNoRows) {
		s.rollbackImmediate(tx)
		return ErrNotFound
	}
	if err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	if err := s.revokeGrantTx(ctx, tx, grantID, nowUTC); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

// --- OAuth Authorization Codes ---

func (s *SQLiteStore) CreateOAuthAuthCode(ctx context.Context, c *OAuthAuthCode) error {
	if c.ID == "" {
		c.ID = NewID("oacode")
	}
	if c.CreatedAt == 0 {
		c.CreatedAt = NowUnix()
	}
	if s.dialect == dialectSQLite {
		s.writeMu.Lock()
		defer s.writeMu.Unlock()
	}
	_, err := s.exec(ctx, `
		INSERT INTO oauth_auth_codes(id, code_hash, client_id, account_id, grant_id, redirect_uri, scopes, code_challenge, code_challenge_method, expires_at, used_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?)`,
		c.ID, c.CodeHash, c.ClientID, c.AccountID, c.GrantID, c.RedirectURI, c.Scopes,
		c.CodeChallenge, c.CodeChallengeMethod, c.ExpiresAt, c.CreatedAt)
	return err
}

// ExchangeOAuthAuthCodeAtomic validates and consumes a single-use authorization code.
// If the code was already redeemed, it revokes the entire grant and all issued tokens.
func (s *SQLiteStore) ExchangeOAuthAuthCodeAtomic(
	ctx context.Context,
	codeHash string,
	nowUTC int64,
	verify func(c *OAuthAuthCode) error,
	buildTokens func(c *OAuthAuthCode) (*OAuthAccessToken, *OAuthRefreshToken, error),
) (*OAuthAuthCode, error) {
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.lockOAuthKeyTx(ctx, tx, "code:"+codeHash); err != nil {
		s.rollbackImmediate(tx)
		return nil, err
	}

	var c OAuthAuthCode
	err = tx.QueryRowContext(ctx, s.rebind(`
		SELECT id, code_hash, client_id, account_id, grant_id, redirect_uri, scopes, code_challenge, code_challenge_method, expires_at, used_at, created_at
		FROM oauth_auth_codes
		WHERE code_hash = ?`), codeHash).
		Scan(&c.ID, &c.CodeHash, &c.ClientID, &c.AccountID, &c.GrantID, &c.RedirectURI, &c.Scopes,
			&c.CodeChallenge, &c.CodeChallengeMethod, &c.ExpiresAt, &c.UsedAt, &c.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		s.rollbackImmediate(tx)
		return nil, ErrNotFound
	}
	if err != nil {
		s.rollbackImmediate(tx)
		return nil, err
	}

	// Reused authorization code -> revoke the entire grant (and every token it issued).
	if c.UsedAt > 0 {
		if err := s.revokeGrantTx(ctx, tx, c.GrantID, nowUTC); err != nil {
			s.rollbackImmediate(tx)
			return nil, err
		}
		if err := s.commitImmediate(tx); err != nil {
			return nil, err
		}
		return &c, ErrOAuthCodeReused
	}

	if c.ExpiresAt <= nowUTC {
		_, _ = s.txExec(ctx, tx, `UPDATE oauth_auth_codes SET used_at = ? WHERE id = ?`, nowUTC, c.ID)
		_ = s.commitImmediate(tx)
		return &c, ErrOAuthCodeExpired
	}

	// Verify parent grant is still active.
	var grantRevoked int64
	if err := tx.QueryRowContext(ctx, s.rebind(`SELECT revoked_at FROM oauth_grants WHERE id = ?`), c.GrantID).Scan(&grantRevoked); err != nil {
		s.rollbackImmediate(tx)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrOAuthTokenRevoked
		}
		return nil, err
	}
	if grantRevoked > 0 {
		s.rollbackImmediate(tx)
		return nil, ErrOAuthTokenRevoked
	}

	if err := verify(&c); err != nil {
		s.rollbackImmediate(tx)
		return nil, err
	}

	at, rt, err := buildTokens(&c)
	if err != nil {
		s.rollbackImmediate(tx)
		return nil, err
	}
	if at.ID == "" {
		at.ID = NewID("oat")
	}
	if at.CreatedAt == 0 {
		at.CreatedAt = nowUTC
	}
	if rt.ID == "" {
		rt.ID = NewID("ort")
	}
	if rt.CreatedAt == 0 {
		rt.CreatedAt = nowUTC
	}

	if _, err := s.txExec(ctx, tx, `UPDATE oauth_auth_codes SET used_at = ? WHERE id = ?`, nowUTC, c.ID); err != nil {
		s.rollbackImmediate(tx)
		return nil, err
	}
	if _, err := s.txExec(ctx, tx, `
		INSERT INTO oauth_access_tokens(id, token_hash, grant_id, account_id, client_id, scopes, expires_at, revoked_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, 0, ?)`,
		at.ID, at.TokenHash, at.GrantID, at.AccountID, at.ClientID, at.Scopes, at.ExpiresAt, at.CreatedAt); err != nil {
		s.rollbackImmediate(tx)
		return nil, err
	}
	if _, err := s.txExec(ctx, tx, `
		INSERT INTO oauth_refresh_tokens(id, token_hash, grant_id, account_id, client_id, scopes, expires_at, rotated_at, grace_until, grace_used_at, grace_payload_enc, revoked_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, 0, 0, 0, '', 0, ?)`,
		rt.ID, rt.TokenHash, rt.GrantID, rt.AccountID, rt.ClientID, rt.Scopes, rt.ExpiresAt, rt.CreatedAt); err != nil {
		s.rollbackImmediate(tx)
		return nil, err
	}
	if _, err := s.txExec(ctx, tx, `UPDATE oauth_grants SET last_used_at = ?, updated_at = ? WHERE id = ?`, nowUTC, nowUTC, c.GrantID); err != nil {
		s.rollbackImmediate(tx)
		return nil, err
	}

	if err := s.commitImmediate(tx); err != nil {
		return nil, err
	}
	return &c, nil
}

// --- OAuth Access & Refresh Tokens ---

func (s *SQLiteStore) GetOAuthAccessTokenByHash(ctx context.Context, hash string, nowUTC int64) (*OAuthAccessToken, error) {
	var t OAuthAccessToken
	err := s.queryRow(ctx, `
		SELECT at.id, at.token_hash, at.grant_id, at.account_id, at.client_id, at.scopes, at.expires_at, at.revoked_at, at.created_at
		FROM oauth_access_tokens at
		JOIN oauth_grants g ON g.id = at.grant_id
		JOIN oauth_clients c ON c.client_id = at.client_id
		WHERE at.token_hash = ?
		  AND at.revoked_at = 0
		  AND g.revoked_at = 0
		  AND c.revoked_at = 0
		  AND at.expires_at > ?`, hash, nowUTC).
		Scan(&t.ID, &t.TokenHash, &t.GrantID, &t.AccountID, &t.ClientID, &t.Scopes, &t.ExpiresAt, &t.RevokedAt, &t.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &t, err
}

// RotateOAuthRefreshTokenAtomic performs single-use refresh token rotation with a
// graceWindowSec window where the just-replaced token may succeed once more and
// return the exact same new token pair. Any replay after the window (or a 3rd use
// inside the window) revokes the entire grant and all its tokens.
func (s *SQLiteStore) RotateOAuthRefreshTokenAtomic(
	ctx context.Context,
	tokenHash string,
	clientID string,
	nowUTC int64,
	graceWindowSec int64,
	buildNext func(rt *OAuthRefreshToken) (*OAuthAccessToken, *OAuthRefreshToken, string, error),
) (*OAuthRotateResult, error) {
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.lockOAuthKeyTx(ctx, tx, "rt:"+tokenHash); err != nil {
		s.rollbackImmediate(tx)
		return nil, err
	}

	var rt OAuthRefreshToken
	err = tx.QueryRowContext(ctx, s.rebind(`
		SELECT id, token_hash, grant_id, account_id, client_id, scopes, expires_at,
		       rotated_at, grace_until, grace_used_at, grace_payload_enc, revoked_at, created_at
		FROM oauth_refresh_tokens
		WHERE token_hash = ?`), tokenHash).
		Scan(&rt.ID, &rt.TokenHash, &rt.GrantID, &rt.AccountID, &rt.ClientID, &rt.Scopes, &rt.ExpiresAt,
			&rt.RotatedAt, &rt.GraceUntil, &rt.GraceUsedAt, &rt.GracePayloadEnc, &rt.RevokedAt, &rt.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		s.rollbackImmediate(tx)
		return nil, ErrNotFound
	}
	if err != nil {
		s.rollbackImmediate(tx)
		return nil, err
	}

	if rt.ClientID != clientID {
		s.rollbackImmediate(tx)
		return nil, ErrOAuthClientMismatch
	}

	var grantRevoked int64
	if err := tx.QueryRowContext(ctx, s.rebind(`SELECT revoked_at FROM oauth_grants WHERE id = ?`), rt.GrantID).Scan(&grantRevoked); err != nil {
		s.rollbackImmediate(tx)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrOAuthTokenRevoked
		}
		return nil, err
	}
	if rt.RevokedAt > 0 || grantRevoked > 0 {
		s.rollbackImmediate(tx)
		return nil, ErrOAuthTokenRevoked
	}

	// Already rotated: allow exactly one replay within the grace window returning the same pair;
	// any replay after the grace window (or a second replay inside it) revokes the entire grant.
	if rt.RotatedAt > 0 {
		if nowUTC <= rt.GraceUntil && rt.GraceUsedAt == 0 && rt.GracePayloadEnc != "" {
			savedPayload := rt.GracePayloadEnc
			if _, err := s.txExec(ctx, tx, `UPDATE oauth_refresh_tokens SET grace_used_at = ?, grace_payload_enc = '' WHERE id = ?`, nowUTC, rt.ID); err != nil {
				s.rollbackImmediate(tx)
				return nil, err
			}
			if _, err := s.txExec(ctx, tx, `UPDATE oauth_grants SET last_used_at = ? WHERE id = ?`, nowUTC, rt.GrantID); err != nil {
				s.rollbackImmediate(tx)
				return nil, err
			}
			if err := s.commitImmediate(tx); err != nil {
				return nil, err
			}
			return &OAuthRotateResult{
				GraceHit:        true,
				GracePayloadEnc: savedPayload,
				RefreshToken:    &rt,
			}, nil
		}

		if err := s.revokeGrantTx(ctx, tx, rt.GrantID, nowUTC); err != nil {
			s.rollbackImmediate(tx)
			return nil, err
		}
		if err := s.commitImmediate(tx); err != nil {
			return nil, err
		}
		return nil, ErrOAuthRefreshReplay
	}

	if rt.ExpiresAt <= nowUTC {
		s.rollbackImmediate(tx)
		return nil, ErrOAuthTokenExpired
	}

	newAT, newRT, gracePayloadEnc, err := buildNext(&rt)
	if err != nil {
		s.rollbackImmediate(tx)
		return nil, err
	}
	if newAT.ID == "" {
		newAT.ID = NewID("oat")
	}
	if newAT.CreatedAt == 0 {
		newAT.CreatedAt = nowUTC
	}
	if newRT.ID == "" {
		newRT.ID = NewID("ort")
	}
	if newRT.CreatedAt == 0 {
		newRT.CreatedAt = nowUTC
	}

	if _, err := s.txExec(ctx, tx, `
		UPDATE oauth_refresh_tokens
		SET rotated_at = ?, grace_until = ?, grace_payload_enc = ?
		WHERE id = ?`,
		nowUTC, nowUTC+graceWindowSec, gracePayloadEnc, rt.ID); err != nil {
		s.rollbackImmediate(tx)
		return nil, err
	}
	if _, err := s.txExec(ctx, tx, `
		INSERT INTO oauth_access_tokens(id, token_hash, grant_id, account_id, client_id, scopes, expires_at, revoked_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, 0, ?)`,
		newAT.ID, newAT.TokenHash, newAT.GrantID, newAT.AccountID, newAT.ClientID, newAT.Scopes, newAT.ExpiresAt, newAT.CreatedAt); err != nil {
		s.rollbackImmediate(tx)
		return nil, err
	}
	if _, err := s.txExec(ctx, tx, `
		INSERT INTO oauth_refresh_tokens(id, token_hash, grant_id, account_id, client_id, scopes, expires_at, rotated_at, grace_until, grace_used_at, grace_payload_enc, revoked_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, 0, 0, 0, '', 0, ?)`,
		newRT.ID, newRT.TokenHash, newRT.GrantID, newRT.AccountID, newRT.ClientID, newRT.Scopes, newRT.ExpiresAt, newRT.CreatedAt); err != nil {
		s.rollbackImmediate(tx)
		return nil, err
	}
	if _, err := s.txExec(ctx, tx, `UPDATE oauth_grants SET last_used_at = ?, updated_at = ? WHERE id = ?`, nowUTC, nowUTC, rt.GrantID); err != nil {
		s.rollbackImmediate(tx)
		return nil, err
	}

	if err := s.commitImmediate(tx); err != nil {
		return nil, err
	}
	return &OAuthRotateResult{RefreshToken: &rt}, nil
}

// RevokeOAuthTokenByHash implements RFC 7009 revocation: if the token matches an
// access or refresh token belonging to clientID, it immediately revokes the entire
// grant (all access and refresh tokens). Unknown tokens return nil per RFC 7009.
func (s *SQLiteStore) RevokeOAuthTokenByHash(ctx context.Context, clientID, tokenHash string, nowUTC int64) error {
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	var grantID string
	err = tx.QueryRowContext(ctx, s.rebind(`SELECT grant_id FROM oauth_refresh_tokens WHERE token_hash = ? AND client_id = ?`), tokenHash, clientID).Scan(&grantID)
	if errors.Is(err, sql.ErrNoRows) {
		err = tx.QueryRowContext(ctx, s.rebind(`SELECT grant_id FROM oauth_access_tokens WHERE token_hash = ? AND client_id = ?`), tokenHash, clientID).Scan(&grantID)
	}
	if errors.Is(err, sql.ErrNoRows) {
		s.rollbackImmediate(tx)
		return nil
	}
	if err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	if err := s.revokeGrantTx(ctx, tx, grantID, nowUTC); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}
