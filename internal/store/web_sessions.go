package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/VisiOffice/webauth"
)

// WebSessionStore extends webauth.SessionStore with account-level session revocation
// ("Sign out everywhere") and live session counting.
type WebSessionStore interface {
	webauth.SessionStore
	DeleteFor(ctx context.Context, issuer, subject string) (int64, error)
	DeleteBySID(ctx context.Context, issuer, subject, sid string) (int64, error)
	CountFor(ctx context.Context, issuer, subject string) (int, error)
}

// WebSessions keeps webauth's browser sessions in SQLite or Postgres, so a deploy
// or restart doesn't sign anyone out. It implements webauth.SessionStore.
type WebSessions struct {
	s   *SQLiteStore
	now func() time.Time
}

// WebSessions returns the store's webauth session store.
func (s *SQLiteStore) WebSessions() WebSessionStore {
	return &WebSessions{s: s, now: time.Now}
}

var _ webauth.SessionStore = (*WebSessions)(nil)
var _ WebSessionStore = (*WebSessions)(nil)

const webSessionCols = `id, owner_issuer, owner_subject, email, name, created_at, expires_at`

func scanWebSession(row interface{ Scan(dest ...any) error }) (*webauth.Session, error) {
	ws := &webauth.Session{}
	var createdNS, expiresNS int64
	err := row.Scan(
		&ws.ID,
		&ws.Identity.Issuer,
		&ws.Identity.Subject,
		&ws.Identity.Email,
		&ws.Identity.Name,
		&createdNS,
		&expiresNS,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	ws.Created = time.Unix(0, createdNS).UTC()
	ws.Expires = time.Unix(0, expiresNS).UTC()
	return ws, nil
}

func (w *WebSessions) currentTime() time.Time {
	if w.now != nil {
		return w.now().UTC()
	}
	return time.Now().UTC()
}

// Get returns the live session for id, or nil, nil when absent or expired.
func (w *WebSessions) Get(ctx context.Context, id string) (*webauth.Session, error) {
	if id == "" {
		return nil, nil
	}
	return scanWebSession(w.s.queryRow(ctx,
		`SELECT `+webSessionCols+` FROM web_sessions WHERE id = ? AND expires_at > ?`,
		id, w.currentTime().UnixNano(),
	))
}

// Put stores ws under ws.ID.
func (w *WebSessions) Put(ctx context.Context, ws *webauth.Session) error {
	if w.s.dialect == dialectSQLite {
		w.s.writeMu.Lock()
		defer w.s.writeMu.Unlock()
	}
	_, err := w.s.exec(ctx, `INSERT INTO web_sessions (`+webSessionCols+`)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			owner_issuer = EXCLUDED.owner_issuer,
			owner_subject = EXCLUDED.owner_subject,
			email = EXCLUDED.email,
			name = EXCLUDED.name,
			created_at = EXCLUDED.created_at,
			expires_at = EXCLUDED.expires_at`,
		ws.ID,
		ws.Identity.Issuer,
		ws.Identity.Subject,
		ws.Identity.Email,
		ws.Identity.Name,
		ws.Created.UTC().UnixNano(),
		ws.Expires.UTC().UnixNano(),
	)
	return err
}

// Delete removes the session for id and returns it, or nil, nil if none.
func (w *WebSessions) Delete(ctx context.Context, id string) (*webauth.Session, error) {
	if id == "" {
		return nil, nil
	}
	if w.s.dialect == dialectSQLite {
		w.s.writeMu.Lock()
		defer w.s.writeMu.Unlock()
	}
	return scanWebSession(w.s.queryRow(ctx,
		`DELETE FROM web_sessions WHERE id = ? RETURNING `+webSessionCols,
		id,
	))
}

// DeleteExpired removes sessions whose expiry is at or before now.
func (w *WebSessions) DeleteExpired(ctx context.Context, now time.Time) error {
	if w.s.dialect == dialectSQLite {
		w.s.writeMu.Lock()
		defer w.s.writeMu.Unlock()
	}
	_, err := w.s.exec(ctx, `DELETE FROM web_sessions WHERE expires_at <= ?`, now.UTC().UnixNano())
	return err
}

// DeleteFor ends every browser session of one person ("Sign out everywhere")
// and returns how many rows were removed.
func (w *WebSessions) DeleteFor(ctx context.Context, issuer, subject string) (int64, error) {
	if w.s.dialect == dialectSQLite {
		w.s.writeMu.Lock()
		defer w.s.writeMu.Unlock()
	}
	res, err := w.s.exec(ctx, `DELETE FROM web_sessions WHERE owner_issuer = ? AND owner_subject = ?`, issuer, subject)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// CountFor returns how many live browser sessions one person currently has.
func (w *WebSessions) CountFor(ctx context.Context, issuer, subject string) (int, error) {
	var n int
	err := w.s.queryRow(ctx,
		`SELECT COUNT(*) FROM web_sessions WHERE owner_issuer = ? AND owner_subject = ? AND expires_at > ?`,
		issuer, subject, w.currentTime().UnixNano(),
	).Scan(&n)
	return n, err
}

// DeleteBySID ends every web_sessions row created from the given OIDC sid
// (scoped to issuer and optionally subject).
func (w *WebSessions) DeleteBySID(ctx context.Context, issuer, subject, sid string) (int64, error) {
	if sid == "" {
		return 0, nil
	}
	if w.s.dialect == dialectSQLite {
		w.s.writeMu.Lock()
		defer w.s.writeMu.Unlock()
	}
	var (
		res sql.Result
		err error
	)
	if subject != "" {
		res, err = w.s.exec(ctx, `DELETE FROM web_sessions WHERE owner_issuer = ? AND owner_subject = ? AND sid = ?`, issuer, subject, sid)
	} else {
		res, err = w.s.exec(ctx, `DELETE FROM web_sessions WHERE owner_issuer = ? AND sid = ?`, issuer, sid)
	}
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// DeleteSessionsByAccount ends every local/headless session row for an account ("Sign out everywhere").
func (s *SQLiteStore) DeleteSessionsByAccount(ctx context.Context, accountID string) (int64, error) {
	if s.dialect == dialectSQLite {
		s.writeMu.Lock()
		defer s.writeMu.Unlock()
	}
	res, err := s.exec(ctx, `DELETE FROM sessions WHERE account_id = ?`, accountID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// DeleteSessionsBySID ends every session row created from the given OIDC sid
// (scoped to issuer and optionally subject).
func (s *SQLiteStore) DeleteSessionsBySID(ctx context.Context, issuer, subject, sid string) (int64, error) {
	if sid == "" {
		return 0, nil
	}
	if s.dialect == dialectSQLite {
		s.writeMu.Lock()
		defer s.writeMu.Unlock()
	}
	var (
		res sql.Result
		err error
	)
	if subject != "" {
		res, err = s.exec(ctx, `
			DELETE FROM sessions
			WHERE sid = ?
			  AND account_id IN (SELECT id FROM accounts WHERE issuer = ? AND subject = ?)`,
			sid, issuer, subject)
	} else {
		res, err = s.exec(ctx, `
			DELETE FROM sessions
			WHERE sid = ?
			  AND account_id IN (SELECT id FROM accounts WHERE issuer = ?)`,
			sid, issuer)
	}
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// DeleteSessionsByIssuerSubject ends every session row belonging to (issuer, subject).
func (s *SQLiteStore) DeleteSessionsByIssuerSubject(ctx context.Context, issuer, subject string) (int64, error) {
	if issuer == "" || subject == "" {
		return 0, nil
	}
	if s.dialect == dialectSQLite {
		s.writeMu.Lock()
		defer s.writeMu.Unlock()
	}
	res, err := s.exec(ctx, `
		DELETE FROM sessions
		WHERE account_id IN (SELECT id FROM accounts WHERE issuer = ? AND subject = ?)`,
		issuer, subject)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
