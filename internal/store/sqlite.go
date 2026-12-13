package store

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/VisiOffice/visical/internal/core"
	_ "modernc.org/sqlite"
)

//go:embed migrations/0001_init.sql
var migration0001 string

//go:embed migrations/0002_reminders.sql
var migration0002 string

//go:embed migrations/0003_branding.sql
var migration0003 string

//go:embed migrations/0004_solo_parity.sql
var migration0004 string

//go:embed migrations/0005_native_calendar.sql
var migration0005 string

//go:embed migrations/0006_routing_workflows.sql
var migration0006 string

//go:embed migrations/0007_web_sessions.sql
var migration0007 string

//go:embed migrations/0008_oauth.sql
var migration0008 string

//go:embed migrations/0009_slot_offers.sql
var migration0009 string

//go:embed migrations/0010_calendar_prefs.sql
var migration0010 string

//go:embed migrations/0011_invite_sequence.sql
var migration0011 string

//go:embed migrations/0012_session_sid.sql
var migration0012 string

type SQLiteStore struct {
	db      *sql.DB
	dialect sqlDialect
	writeMu sync.Mutex // serializes BEGIN IMMEDIATE writers cleanly in-process on SQLite
}

func OpenSQLite(dsn string) (*SQLiteStore, error) {
	if dsn == "" {
		dsn = "visical.db"
	}
	// Ensure foreign keys & busy timeout on SQLite connection string.
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	fullDSN := dsn + sep + "_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
	if strings.Contains(dsn, ":memory:") {
		fullDSN = "file:memdb_" + NewID("m") + "?mode=memory&cache=shared&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)"
	}

	db, err := sql.Open("sqlite", fullDSN)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1) // SQLite single-writer best practice; eliminates SQLITE_BUSY under high concurrency
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}

	s := &SQLiteStore{db: db}
	if err := s.migrate(context.Background()); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate sqlite: %w", err)
	}
	return s, nil
}

func (s *SQLiteStore) Close() error {
	return s.db.Close()
}

func (s *SQLiteStore) migrate(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, migration0001); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO schema_migrations(version, applied_at) VALUES (1, ?)`, NowUnix()); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, migration0002); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO schema_migrations(version, applied_at) VALUES (2, ?)`, NowUnix()); err != nil {
		return err
	}
	var v3 int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = 3`).Scan(&v3); err != nil {
		return err
	}
	if v3 == 0 {
		if _, err := s.db.ExecContext(ctx, migration0003); err != nil {
			return err
		}
		if _, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO schema_migrations(version, applied_at) VALUES (3, ?)`, NowUnix()); err != nil {
			return err
		}
	}
	var v4 int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = 4`).Scan(&v4); err != nil {
		return err
	}
	if v4 == 0 {
		if _, err := s.db.ExecContext(ctx, migration0004); err != nil {
			return err
		}
		if _, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO schema_migrations(version, applied_at) VALUES (4, ?)`, NowUnix()); err != nil {
			return err
		}
	}
	var v5 int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = 5`).Scan(&v5); err != nil {
		return err
	}
	if v5 == 0 {
		if _, err := s.db.ExecContext(ctx, migration0005); err != nil {
			return err
		}
		if _, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO schema_migrations(version, applied_at) VALUES (5, ?)`, NowUnix()); err != nil {
			return err
		}
	}
	var v6 int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = 6`).Scan(&v6); err != nil {
		return err
	}
	if v6 == 0 {
		if _, err := s.db.ExecContext(ctx, migration0006); err != nil {
			return err
		}
		if _, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO schema_migrations(version, applied_at) VALUES (6, ?)`, NowUnix()); err != nil {
			return err
		}
	}
	var v7 int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = 7`).Scan(&v7); err != nil {
		return err
	}
	if v7 == 0 {
		if _, err := s.db.ExecContext(ctx, migration0007); err != nil {
			return err
		}
		if _, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO schema_migrations(version, applied_at) VALUES (7, ?)`, NowUnix()); err != nil {
			return err
		}
	}
	var v8 int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = 8`).Scan(&v8); err != nil {
		return err
	}
	if v8 == 0 {
		if _, err := s.db.ExecContext(ctx, migration0008); err != nil {
			return err
		}
		if _, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO schema_migrations(version, applied_at) VALUES (8, ?)`, NowUnix()); err != nil {
			return err
		}
	}
	var v9 int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = 9`).Scan(&v9); err != nil {
		return err
	}
	if v9 == 0 {
		if _, err := s.db.ExecContext(ctx, migration0009); err != nil {
			return err
		}
		if _, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO schema_migrations(version, applied_at) VALUES (9, ?)`, NowUnix()); err != nil {
			return err
		}
	}
	var v10 int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = 10`).Scan(&v10); err != nil {
		return err
	}
	if v10 == 0 {
		if _, err := s.db.ExecContext(ctx, migration0010); err != nil {
			return err
		}
		if _, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO schema_migrations(version, applied_at) VALUES (10, ?)`, NowUnix()); err != nil {
			return err
		}
	}
	var v11 int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = 11`).Scan(&v11); err != nil {
		return err
	}
	if v11 == 0 {
		if _, err := s.db.ExecContext(ctx, migration0011); err != nil {
			return err
		}
		if _, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO schema_migrations(version, applied_at) VALUES (11, ?)`, NowUnix()); err != nil {
			return err
		}
	}
	var v12 int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = 12`).Scan(&v12); err != nil {
		return err
	}
	if v12 == 0 {
		if _, err := s.db.ExecContext(ctx, migration0012); err != nil {
			return err
		}
		if _, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO schema_migrations(version, applied_at) VALUES (12, ?)`, NowUnix()); err != nil {
			return err
		}
	}
	return nil
}

func (s *SQLiteStore) beginImmediate(ctx context.Context) (*sql.Tx, error) {
	if s.dialect == dialectSQLite {
		s.writeMu.Lock()
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		if s.dialect == dialectSQLite {
			s.writeMu.Unlock()
		}
		return nil, err
	}
	return tx, nil
}

func (s *SQLiteStore) commitImmediate(tx *sql.Tx) error {
	err := tx.Commit()
	if s.dialect == dialectSQLite {
		s.writeMu.Unlock()
	}
	return err
}

func (s *SQLiteStore) rollbackImmediate(tx *sql.Tx) {
	_ = tx.Rollback()
	if s.dialect == dialectSQLite {
		s.writeMu.Unlock()
	}
}

func (s *SQLiteStore) insertAuditTx(ctx context.Context, tx *sql.Tx, actor Actor, entityType, entityID, action string, beforeObj, afterObj any) error {
	var beforeStr, afterStr string
	if beforeObj != nil {
		b, _ := json.Marshal(beforeObj)
		beforeStr = string(b)
	}
	if afterObj != nil {
		b, _ := json.Marshal(afterObj)
		afterStr = string(b)
	}
	if actor.Type == "" {
		actor.Type = "system"
	}
	_, err := s.txExec(ctx, tx, `
		INSERT INTO audit(id, actor_type, actor_id, account_id, entity_type, entity_id, action, before_json, after_json, undone_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?)`,
		NewID("aud"), actor.Type, actor.ID, actor.AccountID, entityType, entityID, action, beforeStr, afterStr, NowUnix(),
	)
	return err
}

func isUniqueErr(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "UNIQUE constraint failed") || strings.Contains(msg, "duplicate key")
}

// --- Accounts ---

func (s *SQLiteStore) CountAccounts(ctx context.Context) (int, error) {
	var n int
	err := s.queryRow(ctx, `SELECT COUNT(*) FROM accounts`).Scan(&n)
	return n, err
}

func (s *SQLiteStore) CreateAccount(ctx context.Context, a *Account) error {
	if a.ID == "" {
		a.ID = NewID("acc")
	}
	now := NowUnix()
	if a.CreatedAt == 0 {
		a.CreatedAt = now
	}
	a.UpdatedAt = now
	if a.Timezone == "" {
		a.Timezone = "UTC"
	}
	if a.BrandColor == "" {
		a.BrandColor = "#14b8a6"
	}
	if a.BookingTheme == "" {
		a.BookingTheme = "auto"
	}
	if a.TimeFormat == "" {
		a.TimeFormat = "12h"
	}
	if a.CalendarPrefs.Zoom == 0 && a.CalendarPrefs.EventLayout == "" && a.CalendarPrefs.DefaultMeetingMin == 0 {
		a.CalendarPrefs = DefaultCalendarPrefs()
	} else {
		a.CalendarPrefs = NormalizeCalendarPrefs(a.CalendarPrefs)
	}
	prefsJSON, _ := json.Marshal(a.CalendarPrefs)
	isOwner := 0
	if a.IsOwner {
		isOwner = 1
	}
	hideBranding := 0
	if a.HideBranding {
		hideBranding = 1
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.exec(ctx, `
		INSERT INTO accounts(id, issuer, subject, slug, email, name, timezone, welcome_message, brand_color, booking_theme, hide_branding, logo_url, time_format, calendar_prefs_json, password_hash, is_owner, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.ID, a.Issuer, a.Subject, a.Slug, a.Email, a.Name, a.Timezone, a.WelcomeMessage, a.BrandColor, a.BookingTheme, hideBranding, a.LogoURL, a.TimeFormat, string(prefsJSON), a.PasswordHash, isOwner, a.CreatedAt, a.UpdatedAt,
	)
	if isUniqueErr(err) {
		return ErrConflict
	}
	return err
}

const accountColumns = `id, issuer, subject, slug, email, name, timezone, welcome_message, brand_color, booking_theme, hide_branding, logo_url, time_format, calendar_prefs_json, password_hash, is_owner, created_at, updated_at`

func scanAccount(row interface{ Scan(dest ...any) error }) (*Account, error) {
	var a Account
	var hideBranding, isOwner int
	var prefsJSON string
	if err := row.Scan(&a.ID, &a.Issuer, &a.Subject, &a.Slug, &a.Email, &a.Name, &a.Timezone, &a.WelcomeMessage, &a.BrandColor, &a.BookingTheme, &hideBranding, &a.LogoURL, &a.TimeFormat, &prefsJSON, &a.PasswordHash, &isOwner, &a.CreatedAt, &a.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	a.HideBranding = hideBranding != 0
	a.IsOwner = isOwner != 0
	if a.BrandColor == "" {
		a.BrandColor = "#14b8a6"
	}
	if a.BookingTheme == "" {
		a.BookingTheme = "auto"
	}
	if a.TimeFormat == "" {
		a.TimeFormat = "12h"
	}
	prefs := DefaultCalendarPrefs()
	if strings.TrimSpace(prefsJSON) != "" && strings.TrimSpace(prefsJSON) != "{}" {
		_ = json.Unmarshal([]byte(prefsJSON), &prefs)
	}
	a.CalendarPrefs = NormalizeCalendarPrefs(prefs)
	return &a, nil
}

func (s *SQLiteStore) GetAccountByID(ctx context.Context, id string) (*Account, error) {
	return scanAccount(s.queryRow(ctx, `SELECT `+accountColumns+` FROM accounts WHERE id = ?`, id))
}

func (s *SQLiteStore) GetAccountBySlug(ctx context.Context, slug string) (*Account, error) {
	return scanAccount(s.queryRow(ctx, `SELECT `+accountColumns+` FROM accounts WHERE slug = ?`, slug))
}

func (s *SQLiteStore) GetAccountByEmail(ctx context.Context, email string) (*Account, error) {
	return scanAccount(s.queryRow(ctx, `SELECT `+accountColumns+` FROM accounts WHERE LOWER(email) = LOWER(?)`, email))
}

func (s *SQLiteStore) GetAccountByIssuerSubject(ctx context.Context, issuer, subject string) (*Account, error) {
	return scanAccount(s.queryRow(ctx, `SELECT `+accountColumns+` FROM accounts WHERE issuer = ? AND subject = ?`, issuer, subject))
}

func (s *SQLiteStore) UpdateAccount(ctx context.Context, a *Account, actor Actor) error {
	before, err := s.GetAccountByID(ctx, a.ID)
	if err != nil {
		return err
	}
	a.UpdatedAt = NowUnix()
	hideBranding := 0
	if a.HideBranding {
		hideBranding = 1
	}
	a.CalendarPrefs = NormalizeCalendarPrefs(a.CalendarPrefs)
	prefsJSON, _ := json.Marshal(a.CalendarPrefs)
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	_, err = s.txExec(ctx, tx, `
		UPDATE accounts
		SET slug = ?, name = ?, timezone = ?, welcome_message = ?, brand_color = ?, booking_theme = ?, hide_branding = ?, logo_url = ?, time_format = ?, calendar_prefs_json = ?, updated_at = ?
		WHERE id = ?`,
		a.Slug, a.Name, a.Timezone, a.WelcomeMessage, a.BrandColor, a.BookingTheme, hideBranding, a.LogoURL, a.TimeFormat, string(prefsJSON), a.UpdatedAt, a.ID)
	if err != nil {
		s.rollbackImmediate(tx)
		if isUniqueErr(err) {
			return ErrConflict
		}
		return err
	}
	if err := s.insertAuditTx(ctx, tx, actor, "account", a.ID, "update", before, a); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

// --- Sessions ---

func (s *SQLiteStore) CreateSession(ctx context.Context, sess *Session) error {
	if sess.ID == "" {
		sess.ID = NewID("ses")
	}
	if sess.CreatedAt == 0 {
		sess.CreatedAt = NowUnix()
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.exec(ctx, `INSERT INTO sessions(id, account_id, token_hash, sid, expires_at, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		sess.ID, sess.AccountID, sess.TokenHash, sess.SID, sess.ExpiresAt, sess.CreatedAt)
	return err
}

func (s *SQLiteStore) GetSessionByTokenHash(ctx context.Context, hash string) (*Session, error) {
	var sess Session
	err := s.queryRow(ctx, `SELECT id, account_id, token_hash, sid, expires_at, created_at FROM sessions WHERE token_hash = ?`, hash).
		Scan(&sess.ID, &sess.AccountID, &sess.TokenHash, &sess.SID, &sess.ExpiresAt, &sess.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &sess, err
}

func (s *SQLiteStore) UpdateSessionSIDByTokenHash(ctx context.Context, hash, sid string) error {
	if hash == "" || sid == "" {
		return nil
	}
	if s.dialect == dialectSQLite {
		s.writeMu.Lock()
		defer s.writeMu.Unlock()
	}
	_, err := s.exec(ctx, `UPDATE sessions SET sid = ? WHERE token_hash = ?`, sid, hash)
	return err
}

func (s *SQLiteStore) DeleteSessionByTokenHash(ctx context.Context, hash string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.exec(ctx, `DELETE FROM sessions WHERE token_hash = ?`, hash)
	return err
}

// --- Resources ---

func (s *SQLiteStore) CreateResource(ctx context.Context, r *Resource, actor Actor) error {
	if r.ID == "" {
		r.ID = NewID("res")
	}
	now := NowUnix()
	r.CreatedAt = now
	r.UpdatedAt = now
	if r.Timezone == "" {
		r.Timezone = "UTC"
	}
	meta := "{}"
	if r.Metadata != nil {
		b, _ := json.Marshal(r.Metadata)
		meta = string(b)
	}
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	_, err = s.txExec(ctx, tx, `
		INSERT INTO resources(id, owner_type, owner_id, slug, name, timezone, metadata_json, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.OwnerType, r.OwnerID, r.Slug, r.Name, r.Timezone, meta, r.CreatedAt, r.UpdatedAt)
	if err != nil {
		s.rollbackImmediate(tx)
		if isUniqueErr(err) {
			return ErrConflict
		}
		return err
	}
	if err := s.insertAuditTx(ctx, tx, actor, "resource", r.ID, "create", nil, r); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

func scanResource(row interface{ Scan(dest ...any) error }) (*Resource, error) {
	var r Resource
	var meta string
	if err := row.Scan(&r.ID, &r.OwnerType, &r.OwnerID, &r.Slug, &r.Name, &r.Timezone, &meta, &r.CreatedAt, &r.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	_ = json.Unmarshal([]byte(meta), &r.Metadata)
	return &r, nil
}

func (s *SQLiteStore) ListResources(ctx context.Context, ownerType, ownerID string) ([]Resource, error) {
	rows, err := s.query(ctx, `SELECT id, owner_type, owner_id, slug, name, timezone, metadata_json, created_at, updated_at FROM resources WHERE owner_type = ? AND owner_id = ? ORDER BY created_at ASC`, ownerType, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Resource{}
	for rows.Next() {
		r, err := scanResource(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) GetResourceByID(ctx context.Context, id string) (*Resource, error) {
	return scanResource(s.queryRow(ctx, `SELECT id, owner_type, owner_id, slug, name, timezone, metadata_json, created_at, updated_at FROM resources WHERE id = ?`, id))
}

func (s *SQLiteStore) GetResourceBySlug(ctx context.Context, slug string) (*Resource, error) {
	return scanResource(s.queryRow(ctx, `SELECT id, owner_type, owner_id, slug, name, timezone, metadata_json, created_at, updated_at FROM resources WHERE slug = ?`, slug))
}

func (s *SQLiteStore) UpdateResource(ctx context.Context, r *Resource, actor Actor) error {
	before, err := s.GetResourceByID(ctx, r.ID)
	if err != nil {
		return err
	}
	r.UpdatedAt = NowUnix()
	meta := "{}"
	if r.Metadata != nil {
		b, _ := json.Marshal(r.Metadata)
		meta = string(b)
	}
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	_, err = s.txExec(ctx, tx, `UPDATE resources SET slug = ?, name = ?, timezone = ?, metadata_json = ?, updated_at = ? WHERE id = ?`,
		r.Slug, r.Name, r.Timezone, meta, r.UpdatedAt, r.ID)
	if err != nil {
		s.rollbackImmediate(tx)
		if isUniqueErr(err) {
			return ErrConflict
		}
		return err
	}
	if err := s.insertAuditTx(ctx, tx, actor, "resource", r.ID, "update", before, r); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

func (s *SQLiteStore) DeleteResource(ctx context.Context, id string, actor Actor) error {
	before, err := s.GetResourceByID(ctx, id)
	if err != nil {
		return err
	}
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	if _, err := s.txExec(ctx, tx, `DELETE FROM resources WHERE id = ?`, id); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	if err := s.insertAuditTx(ctx, tx, actor, "resource", id, "delete", before, nil); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

// --- Schedules ---

func (s *SQLiteStore) CreateSchedule(ctx context.Context, sch *Schedule, actor Actor) error {
	if sch.ID == "" {
		sch.ID = NewID("sch")
	}
	now := NowUnix()
	sch.CreatedAt = now
	sch.UpdatedAt = now
	if sch.Timezone == "" {
		sch.Timezone = "UTC"
	}
	if sch.Weekly == nil {
		sch.Weekly = []core.WeeklyWindow{}
	}
	if sch.Overrides == nil {
		sch.Overrides = []core.DateOverride{}
	}
	wj, _ := json.Marshal(sch.Weekly)
	oj, _ := json.Marshal(sch.Overrides)
	isDef := 0
	if sch.IsDefault {
		isDef = 1
	}

	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	if sch.IsDefault {
		_, _ = s.txExec(ctx, tx, `UPDATE schedules SET is_default = 0 WHERE owner_type = ? AND owner_id = ?`, sch.OwnerType, sch.OwnerID)
	}
	_, err = s.txExec(ctx, tx, `
		INSERT INTO schedules(id, owner_type, owner_id, name, timezone, is_default, weekly_json, overrides_json, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sch.ID, sch.OwnerType, sch.OwnerID, sch.Name, sch.Timezone, isDef, string(wj), string(oj), sch.CreatedAt, sch.UpdatedAt)
	if err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	if err := s.insertAuditTx(ctx, tx, actor, "schedule", sch.ID, "create", nil, sch); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

func scanSchedule(row interface{ Scan(dest ...any) error }) (*Schedule, error) {
	var sch Schedule
	var isDef int
	var wj, oj string
	if err := row.Scan(&sch.ID, &sch.OwnerType, &sch.OwnerID, &sch.Name, &sch.Timezone, &isDef, &wj, &oj, &sch.CreatedAt, &sch.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	sch.IsDefault = isDef != 0
	_ = json.Unmarshal([]byte(wj), &sch.Weekly)
	_ = json.Unmarshal([]byte(oj), &sch.Overrides)
	if sch.Weekly == nil {
		sch.Weekly = []core.WeeklyWindow{}
	}
	if sch.Overrides == nil {
		sch.Overrides = []core.DateOverride{}
	}
	return &sch, nil
}

func (s *SQLiteStore) ListSchedules(ctx context.Context, ownerType, ownerID string) ([]Schedule, error) {
	rows, err := s.query(ctx, `SELECT id, owner_type, owner_id, name, timezone, is_default, weekly_json, overrides_json, created_at, updated_at FROM schedules WHERE owner_type = ? AND owner_id = ? ORDER BY is_default DESC, created_at ASC`, ownerType, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Schedule{}
	for rows.Next() {
		sch, err := scanSchedule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *sch)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) GetScheduleByID(ctx context.Context, id string) (*Schedule, error) {
	return scanSchedule(s.queryRow(ctx, `SELECT id, owner_type, owner_id, name, timezone, is_default, weekly_json, overrides_json, created_at, updated_at FROM schedules WHERE id = ?`, id))
}

func (s *SQLiteStore) UpdateSchedule(ctx context.Context, sch *Schedule, actor Actor) error {
	before, err := s.GetScheduleByID(ctx, sch.ID)
	if err != nil {
		return err
	}
	sch.UpdatedAt = NowUnix()
	wj, _ := json.Marshal(sch.Weekly)
	oj, _ := json.Marshal(sch.Overrides)
	isDef := 0
	if sch.IsDefault {
		isDef = 1
	}

	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	if sch.IsDefault {
		_, _ = s.txExec(ctx, tx, `UPDATE schedules SET is_default = 0 WHERE owner_type = ? AND owner_id = ? AND id != ?`, sch.OwnerType, sch.OwnerID, sch.ID)
	}
	_, err = s.txExec(ctx, tx, `UPDATE schedules SET name = ?, timezone = ?, is_default = ?, weekly_json = ?, overrides_json = ?, updated_at = ? WHERE id = ?`,
		sch.Name, sch.Timezone, isDef, string(wj), string(oj), sch.UpdatedAt, sch.ID)
	if err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	if err := s.insertAuditTx(ctx, tx, actor, "schedule", sch.ID, "update", before, sch); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

func (s *SQLiteStore) DeleteSchedule(ctx context.Context, id string, actor Actor) error {
	before, err := s.GetScheduleByID(ctx, id)
	if err != nil {
		return err
	}
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	if _, err := s.txExec(ctx, tx, `DELETE FROM schedules WHERE id = ?`, id); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	if err := s.insertAuditTx(ctx, tx, actor, "schedule", id, "delete", before, nil); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

// --- Event types ---

func (s *SQLiteStore) CreateEventType(ctx context.Context, et *EventType, actor Actor) error {
	if et.ID == "" {
		et.ID = NewID("evt")
	}
	now := NowUnix()
	et.CreatedAt = now
	et.UpdatedAt = now
	if et.Questions == nil {
		et.Questions = []Question{}
	}
	if et.ReminderOffsetsMin == nil {
		et.ReminderOffsetsMin = []int32{1440, 60}
	}
	if et.HoldExpiryMin <= 0 {
		et.HoldExpiryMin = 1440
	}
	qj, _ := json.Marshal(et.Questions)
	rj, _ := json.Marshal(et.ReminderOffsetsMin)
	reqApp, active := 0, 0
	if et.RequiresApproval {
		reqApp = 1
	}
	if et.Active {
		active = 1
	}

	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	_, err = s.txExec(ctx, tx, `
		INSERT INTO event_types(id, owner_type, owner_id, schedule_id, slug, name, description, duration_min, step_min, buffer_before_min, buffer_after_min, min_notice_min, max_advance_days, max_bookings_per_day, location_type, location_value, questions_json, requires_approval, hold_expiry_min, reminder_offsets_json, followup_offset_min, redirect_url, active, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		et.ID, et.OwnerType, et.OwnerID, et.ScheduleID, et.Slug, et.Name, et.Description,
		et.DurationMin, et.StepMin, et.BufferBeforeMin, et.BufferAfterMin, et.MinNoticeMin,
		et.MaxAdvanceDays, et.MaxBookingsPerDay, et.LocationType, et.LocationValue, string(qj),
		reqApp, et.HoldExpiryMin, string(rj), et.FollowupOffsetMin, et.RedirectURL, active, et.CreatedAt, et.UpdatedAt)
	if err != nil {
		s.rollbackImmediate(tx)
		if isUniqueErr(err) {
			return ErrConflict
		}
		return err
	}
	// Populate unified event_type_hosts row from day one.
	_, err = s.txExec(ctx, tx, `
		INSERT INTO event_type_hosts(event_type_id, host_type, host_id, role, priority)
		VALUES (?, ?, ?, 'required', 0) ON CONFLICT DO NOTHING`, et.ID, et.OwnerType, et.OwnerID)
	if err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	if err := s.insertAuditTx(ctx, tx, actor, "event_type", et.ID, "create", nil, et); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

func scanEventType(row interface{ Scan(dest ...any) error }) (*EventType, error) {
	var et EventType
	var qj, rj string
	var reqApp, active int
	if err := row.Scan(
		&et.ID, &et.OwnerType, &et.OwnerID, &et.ScheduleID, &et.Slug, &et.Name, &et.Description,
		&et.DurationMin, &et.StepMin, &et.BufferBeforeMin, &et.BufferAfterMin, &et.MinNoticeMin,
		&et.MaxAdvanceDays, &et.MaxBookingsPerDay, &et.LocationType, &et.LocationValue, &qj,
		&reqApp, &et.HoldExpiryMin, &rj, &et.FollowupOffsetMin, &et.RedirectURL, &active, &et.CreatedAt, &et.UpdatedAt,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	et.RequiresApproval = reqApp != 0
	et.Active = active != 0
	_ = json.Unmarshal([]byte(qj), &et.Questions)
	if et.Questions == nil {
		et.Questions = []Question{}
	}
	_ = json.Unmarshal([]byte(rj), &et.ReminderOffsetsMin)
	if et.ReminderOffsetsMin == nil {
		et.ReminderOffsetsMin = []int32{}
	}
	return &et, nil
}

const eventTypeCols = `id, owner_type, owner_id, schedule_id, slug, name, description, duration_min, step_min, buffer_before_min, buffer_after_min, min_notice_min, max_advance_days, max_bookings_per_day, location_type, location_value, questions_json, requires_approval, hold_expiry_min, reminder_offsets_json, followup_offset_min, redirect_url, active, created_at, updated_at`

func (s *SQLiteStore) ListEventTypes(ctx context.Context, ownerType, ownerID string) ([]EventType, error) {
	rows, err := s.query(ctx, `SELECT `+eventTypeCols+` FROM event_types WHERE owner_type = ? AND owner_id = ? ORDER BY created_at ASC`, ownerType, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EventType{}
	for rows.Next() {
		et, err := scanEventType(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *et)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) GetEventTypeByID(ctx context.Context, id string) (*EventType, error) {
	return scanEventType(s.queryRow(ctx, `SELECT `+eventTypeCols+` FROM event_types WHERE id = ?`, id))
}

func (s *SQLiteStore) GetEventTypeByOwnerSlug(ctx context.Context, ownerType, ownerID, slug string) (*EventType, error) {
	return scanEventType(s.queryRow(ctx, `SELECT `+eventTypeCols+` FROM event_types WHERE owner_type = ? AND owner_id = ? AND slug = ?`, ownerType, ownerID, slug))
}

func (s *SQLiteStore) UpdateEventType(ctx context.Context, et *EventType, actor Actor) error {
	before, err := s.GetEventTypeByID(ctx, et.ID)
	if err != nil {
		return err
	}
	et.UpdatedAt = NowUnix()
	if et.ReminderOffsetsMin == nil {
		et.ReminderOffsetsMin = []int32{}
	}
	qj, _ := json.Marshal(et.Questions)
	rj, _ := json.Marshal(et.ReminderOffsetsMin)
	reqApp, active := 0, 0
	if et.RequiresApproval {
		reqApp = 1
	}
	if et.Active {
		active = 1
	}
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	_, err = s.txExec(ctx, tx, `
		UPDATE event_types SET schedule_id = ?, slug = ?, name = ?, description = ?, duration_min = ?, step_min = ?, buffer_before_min = ?, buffer_after_min = ?, min_notice_min = ?, max_advance_days = ?, max_bookings_per_day = ?, location_type = ?, location_value = ?, questions_json = ?, requires_approval = ?, hold_expiry_min = ?, reminder_offsets_json = ?, followup_offset_min = ?, redirect_url = ?, active = ?, updated_at = ?
		WHERE id = ?`,
		et.ScheduleID, et.Slug, et.Name, et.Description, et.DurationMin, et.StepMin, et.BufferBeforeMin,
		et.BufferAfterMin, et.MinNoticeMin, et.MaxAdvanceDays, et.MaxBookingsPerDay, et.LocationType,
		et.LocationValue, string(qj), reqApp, et.HoldExpiryMin, string(rj), et.FollowupOffsetMin, et.RedirectURL, active, et.UpdatedAt, et.ID)
	if err != nil {
		s.rollbackImmediate(tx)
		if isUniqueErr(err) {
			return ErrConflict
		}
		return err
	}
	if err := s.insertAuditTx(ctx, tx, actor, "event_type", et.ID, "update", before, et); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

func (s *SQLiteStore) DeleteEventType(ctx context.Context, id string, actor Actor) error {
	before, err := s.GetEventTypeByID(ctx, id)
	if err != nil {
		return err
	}
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	if _, err := s.txExec(ctx, tx, `DELETE FROM event_types WHERE id = ?`, id); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	if err := s.insertAuditTx(ctx, tx, actor, "event_type", id, "delete", before, nil); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

// --- Bookings ---

const bookingCols = `id, event_type_id, owner_type, owner_id, start_utc, end_utc, host_timezone, invitee_timezone, status, hold_expires_at, cancel_token, reschedule_token, external_event_id, external_calendar_id, meeting_url, client_id, external_ref, answers_json, notes, created_at, updated_at`

func scanBooking(row interface{ Scan(dest ...any) error }) (*Booking, error) {
	var b Booking
	var aj string
	if err := row.Scan(
		&b.ID, &b.EventTypeID, &b.OwnerType, &b.OwnerID, &b.StartUTC, &b.EndUTC,
		&b.HostTimezone, &b.InviteeTimezone, &b.Status, &b.HoldExpiresAt,
		&b.CancelToken, &b.RescheduleToken, &b.ExternalEventID, &b.ExternalCalendarID, &b.MeetingURL,
		&b.ClientID, &b.ExternalRef, &aj, &b.Notes, &b.CreatedAt, &b.UpdatedAt,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	_ = json.Unmarshal([]byte(aj), &b.Answers)
	if b.Answers == nil {
		b.Answers = map[string]string{}
	}
	b.Attendees = []Attendee{}
	return &b, nil
}

func (s *SQLiteStore) loadAttendees(ctx context.Context, bookingID string) ([]Attendee, error) {
	rows, err := s.query(ctx, `SELECT id, booking_id, name, email, timezone, status, created_at FROM attendees WHERE booking_id = ? ORDER BY created_at ASC`, bookingID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Attendee{}
	for rows.Next() {
		var a Attendee
		if err := rows.Scan(&a.ID, &a.BookingID, &a.Name, &a.Email, &a.Timezone, &a.Status, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) expireStaleHoldsTx(ctx context.Context, tx *sql.Tx, ownerType, ownerID string, nowUTC int64) error {
	_, err := s.txExec(ctx, tx, `
		UPDATE bookings SET status = ?, updated_at = ?
		WHERE owner_type = ? AND owner_id = ?
		  AND status IN (?, ?, ?)
		  AND hold_expires_at > 0 AND hold_expires_at <= ?`,
		BookingCancelled, nowUTC, ownerType, ownerID,
		BookingPendingApproval, BookingAwaitingPayment, BookingAwaitingSignature, nowUTC)
	return err
}

func (s *SQLiteStore) listActiveBookingsTx(ctx context.Context, tx *sql.Tx, ownerType, ownerID string, excludeID string, startUTC, endUTC, nowUTC int64) ([]Booking, error) {
	rows, err := s.txQuery(ctx, tx, `
		SELECT `+bookingCols+` FROM bookings
		WHERE owner_type = ? AND owner_id = ?
		  AND id != ?
		  AND status IN (?, ?, ?, ?)
		  AND (hold_expires_at = 0 OR hold_expires_at > ?)
		  AND start_utc < ? AND end_utc > ?
		ORDER BY start_utc ASC`,
		ownerType, ownerID, excludeID,
		BookingConfirmed, BookingPendingApproval, BookingAwaitingPayment, BookingAwaitingSignature,
		nowUTC, endUTC, startUTC)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Booking{}
	for rows.Next() {
		b, err := scanBooking(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *b)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) CreateBookingAtomic(
	ctx context.Context,
	b *Booking,
	attendees []Attendee,
	bufferBeforeSec int64,
	bufferAfterSec int64,
	nowUTC int64,
	recheck func(ctx context.Context, existingActive []Booking) error,
	actor Actor,
) error {
	if b.ID == "" {
		b.ID = NewID("bkg")
	}
	if b.CancelToken == "" {
		b.CancelToken = NewSecretToken()
	}
	if b.RescheduleToken == "" {
		b.RescheduleToken = NewSecretToken()
	}
	b.CreatedAt = nowUTC
	b.UpdatedAt = nowUTC
	aj, _ := json.Marshal(b.Answers)

	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}

	if err := s.lockOwnerTx(ctx, tx, b.OwnerType, b.OwnerID); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	if err := s.expireStaleHoldsTx(ctx, tx, b.OwnerType, b.OwnerID, nowUTC); err != nil {
		s.rollbackImmediate(tx)
		return err
	}

	// Fetch all active bookings around the candidate day for recheck (covers daily caps & buffers).
	windowStart := b.StartUTC - 86400 - bufferBeforeSec
	windowEnd := b.EndUTC + 86400 + bufferAfterSec
	existing, err := s.listActiveBookingsTx(ctx, tx, b.OwnerType, b.OwnerID, "", windowStart, windowEnd, nowUTC)
	if err != nil {
		s.rollbackImmediate(tx)
		return err
	}

	// Hard DB-side overlap check including buffers.
	guardStart := b.StartUTC - bufferBeforeSec
	guardEnd := b.EndUTC + bufferAfterSec
	for _, ex := range existing {
		if guardStart < ex.EndUTC && guardEnd > ex.StartUTC {
			s.rollbackImmediate(tx)
			return ErrSlotConflict
		}
	}

	if recheck != nil {
		if err := recheck(ctx, existing); err != nil {
			s.rollbackImmediate(tx)
			return err
		}
	}

	_, err = s.txExec(ctx, tx, `
		INSERT INTO bookings(id, event_type_id, owner_type, owner_id, start_utc, end_utc, host_timezone, invitee_timezone, status, hold_expires_at, cancel_token, reschedule_token, external_event_id, external_calendar_id, meeting_url, client_id, external_ref, answers_json, notes, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		b.ID, b.EventTypeID, b.OwnerType, b.OwnerID, b.StartUTC, b.EndUTC,
		b.HostTimezone, b.InviteeTimezone, b.Status, b.HoldExpiresAt,
		b.CancelToken, b.RescheduleToken, b.ExternalEventID, b.ExternalCalendarID, b.MeetingURL,
		b.ClientID, b.ExternalRef, string(aj), b.Notes, b.CreatedAt, b.UpdatedAt)
	if err != nil {
		s.rollbackImmediate(tx)
		return err
	}

	b.Attendees = make([]Attendee, 0, len(attendees))
	for _, a := range attendees {
		if a.ID == "" {
			a.ID = NewID("att")
		}
		a.BookingID = b.ID
		a.CreatedAt = nowUTC
		if a.Status == "" {
			a.Status = "accepted"
		}
		_, err = s.txExec(ctx, tx, `INSERT INTO attendees(id, booking_id, name, email, timezone, status, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			a.ID, a.BookingID, a.Name, a.Email, a.Timezone, a.Status, a.CreatedAt)
		if err != nil {
			s.rollbackImmediate(tx)
			return err
		}
		b.Attendees = append(b.Attendees, a)
	}

	if err := s.insertAuditTx(ctx, tx, actor, "booking", b.ID, "create", nil, b); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

func (s *SQLiteStore) ListActiveBookingsInRange(ctx context.Context, ownerType, ownerID string, startUTC, endUTC, nowUTC int64) ([]Booking, error) {
	rows, err := s.query(ctx, `
		SELECT `+bookingCols+` FROM bookings
		WHERE owner_type = ? AND owner_id = ?
		  AND status IN (?, ?, ?, ?)
		  AND (hold_expires_at = 0 OR hold_expires_at > ?)
		  AND start_utc < ? AND end_utc > ?
		ORDER BY start_utc ASC`,
		ownerType, ownerID,
		BookingConfirmed, BookingPendingApproval, BookingAwaitingPayment, BookingAwaitingSignature,
		nowUTC, endUTC, startUTC)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Booking{}
	for rows.Next() {
		b, err := scanBooking(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *b)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) ListBookings(ctx context.Context, ownerType, ownerID string, status string) ([]Booking, error) {
	query := `SELECT ` + bookingCols + ` FROM bookings WHERE owner_type = ? AND owner_id = ?`
	args := []any{ownerType, ownerID}
	if status != "" {
		query += ` AND status = ?`
		args = append(args, status)
	}
	query += ` ORDER BY start_utc ASC`

	rows, err := s.query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Booking{}
	for rows.Next() {
		b, err := scanBooking(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *b)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		atts, err := s.loadAttendees(ctx, out[i].ID)
		if err != nil {
			return nil, err
		}
		out[i].Attendees = atts
	}
	return out, nil
}

func (s *SQLiteStore) GetBookingByID(ctx context.Context, id string) (*Booking, error) {
	b, err := scanBooking(s.queryRow(ctx, `SELECT `+bookingCols+` FROM bookings WHERE id = ?`, id))
	if err != nil {
		return nil, err
	}
	b.Attendees, err = s.loadAttendees(ctx, b.ID)
	return b, err
}

func (s *SQLiteStore) GetBookingByCancelToken(ctx context.Context, token string) (*Booking, error) {
	b, err := scanBooking(s.queryRow(ctx, `SELECT `+bookingCols+` FROM bookings WHERE cancel_token = ?`, token))
	if err != nil {
		return nil, err
	}
	b.Attendees, err = s.loadAttendees(ctx, b.ID)
	return b, err
}

func (s *SQLiteStore) GetBookingByRescheduleToken(ctx context.Context, token string) (*Booking, error) {
	b, err := scanBooking(s.queryRow(ctx, `SELECT `+bookingCols+` FROM bookings WHERE reschedule_token = ?`, token))
	if err != nil {
		return nil, err
	}
	b.Attendees, err = s.loadAttendees(ctx, b.ID)
	return b, err
}

func (s *SQLiteStore) UpdateBookingStatus(ctx context.Context, id, status string, actor Actor) (*Booking, error) {
	before, err := s.GetBookingByID(ctx, id)
	if err != nil {
		return nil, err
	}
	after := *before
	after.Status = status
	if status == BookingConfirmed {
		after.HoldExpiresAt = 0
	}
	after.UpdatedAt = NowUnix()

	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return nil, err
	}
	_, err = s.txExec(ctx, tx, `UPDATE bookings SET status = ?, hold_expires_at = ?, updated_at = ? WHERE id = ?`,
		after.Status, after.HoldExpiresAt, after.UpdatedAt, id)
	if err != nil {
		s.rollbackImmediate(tx)
		return nil, err
	}
	if err := s.insertAuditTx(ctx, tx, actor, "booking", id, "status:"+status, before, &after); err != nil {
		s.rollbackImmediate(tx)
		return nil, err
	}
	if err := s.commitImmediate(tx); err != nil {
		return nil, err
	}
	return &after, nil
}

func (s *SQLiteStore) RescheduleBookingAtomic(
	ctx context.Context,
	id string,
	newStartUTC, newEndUTC int64,
	bufferBeforeSec, bufferAfterSec, nowUTC int64,
	recheck func(ctx context.Context, existingActive []Booking) error,
	actor Actor,
) (*Booking, error) {
	before, err := s.GetBookingByID(ctx, id)
	if err != nil {
		return nil, err
	}
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.lockOwnerTx(ctx, tx, before.OwnerType, before.OwnerID); err != nil {
		s.rollbackImmediate(tx)
		return nil, err
	}
	if err := s.expireStaleHoldsTx(ctx, tx, before.OwnerType, before.OwnerID, nowUTC); err != nil {
		s.rollbackImmediate(tx)
		return nil, err
	}

	windowStart := newStartUTC - 86400 - bufferBeforeSec
	windowEnd := newEndUTC + 86400 + bufferAfterSec
	existing, err := s.listActiveBookingsTx(ctx, tx, before.OwnerType, before.OwnerID, id, windowStart, windowEnd, nowUTC)
	if err != nil {
		s.rollbackImmediate(tx)
		return nil, err
	}
	guardStart := newStartUTC - bufferBeforeSec
	guardEnd := newEndUTC + bufferAfterSec
	for _, ex := range existing {
		if guardStart < ex.EndUTC && guardEnd > ex.StartUTC {
			s.rollbackImmediate(tx)
			return nil, ErrSlotConflict
		}
	}
	if recheck != nil {
		if err := recheck(ctx, existing); err != nil {
			s.rollbackImmediate(tx)
			return nil, err
		}
	}

	after := *before
	after.StartUTC = newStartUTC
	after.EndUTC = newEndUTC
	after.UpdatedAt = nowUTC
	_, err = s.txExec(ctx, tx, `UPDATE bookings SET start_utc = ?, end_utc = ?, updated_at = ? WHERE id = ?`,
		after.StartUTC, after.EndUTC, after.UpdatedAt, id)
	if err != nil {
		s.rollbackImmediate(tx)
		return nil, err
	}
	if err := s.insertAuditTx(ctx, tx, actor, "booking", id, "reschedule", before, &after); err != nil {
		s.rollbackImmediate(tx)
		return nil, err
	}
	if err := s.commitImmediate(tx); err != nil {
		return nil, err
	}
	return &after, nil
}

// --- Agent tokens ---

func (s *SQLiteStore) CreateAgentToken(ctx context.Context, tok *AgentToken, actor Actor) error {
	if tok.ID == "" {
		tok.ID = NewID("tok")
	}
	tok.CreatedAt = NowUnix()
	if tok.EventTypeIDs == nil {
		tok.EventTypeIDs = []string{}
	}
	ej, _ := json.Marshal(tok.EventTypeIDs)
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	_, err = s.txExec(ctx, tx, `
		INSERT INTO tokens(id, account_id, name, token_hash, scope, event_type_ids_json, last_used_at, created_at, revoked_at)
		VALUES (?, ?, ?, ?, ?, ?, 0, ?, 0)`,
		tok.ID, tok.AccountID, tok.Name, tok.TokenHash, tok.Scope, string(ej), tok.CreatedAt)
	if err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	if err := s.insertAuditTx(ctx, tx, actor, "token", tok.ID, "create", nil, tok); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

func scanAgentToken(row interface{ Scan(dest ...any) error }) (*AgentToken, error) {
	var t AgentToken
	var ej string
	if err := row.Scan(&t.ID, &t.AccountID, &t.Name, &t.TokenHash, &t.Scope, &ej, &t.LastUsedAt, &t.CreatedAt, &t.RevokedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	_ = json.Unmarshal([]byte(ej), &t.EventTypeIDs)
	if t.EventTypeIDs == nil {
		t.EventTypeIDs = []string{}
	}
	return &t, nil
}

func (s *SQLiteStore) ListAgentTokens(ctx context.Context, accountID string) ([]AgentToken, error) {
	rows, err := s.query(ctx, `SELECT id, account_id, name, token_hash, scope, event_type_ids_json, last_used_at, created_at, revoked_at FROM tokens WHERE account_id = ? ORDER BY created_at DESC`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AgentToken{}
	for rows.Next() {
		t, err := scanAgentToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) GetAgentTokenByHash(ctx context.Context, hash string) (*AgentToken, error) {
	return scanAgentToken(s.queryRow(ctx, `SELECT id, account_id, name, token_hash, scope, event_type_ids_json, last_used_at, created_at, revoked_at FROM tokens WHERE token_hash = ? AND revoked_at = 0`, hash))
}

func (s *SQLiteStore) TouchAgentToken(ctx context.Context, id string, nowUTC int64) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.exec(ctx, `UPDATE tokens SET last_used_at = ? WHERE id = ?`, nowUTC, id)
	return err
}

func (s *SQLiteStore) RevokeAgentToken(ctx context.Context, id, accountID string, actor Actor) error {
	now := NowUnix()
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	res, err := s.txExec(ctx, tx, `UPDATE tokens SET revoked_at = ? WHERE id = ? AND account_id = ? AND revoked_at = 0`, now, id, accountID)
	if err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		s.rollbackImmediate(tx)
		return ErrNotFound
	}
	if err := s.insertAuditTx(ctx, tx, actor, "token", id, "revoke", nil, map[string]any{"revoked_at": now}); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

// --- Embed clients ---

func (s *SQLiteStore) CreateEmbedClient(ctx context.Context, c *EmbedClient, actor Actor) error {
	if c.ID == "" {
		c.ID = NewID("cli")
	}
	c.CreatedAt = NowUnix()
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	_, err = s.txExec(ctx, tx, `INSERT INTO clients(id, owner_account_id, name, client_id, client_secret_hash, created_at, revoked_at) VALUES (?, ?, ?, ?, ?, ?, 0)`,
		c.ID, c.OwnerAccountID, c.Name, c.ClientID, c.ClientSecretHash, c.CreatedAt)
	if err != nil {
		s.rollbackImmediate(tx)
		if isUniqueErr(err) {
			return ErrConflict
		}
		return err
	}
	if err := s.insertAuditTx(ctx, tx, actor, "client", c.ID, "create", nil, c); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

func (s *SQLiteStore) ListEmbedClients(ctx context.Context, ownerAccountID string) ([]EmbedClient, error) {
	rows, err := s.query(ctx, `SELECT id, owner_account_id, name, client_id, client_secret_hash, created_at, revoked_at FROM clients WHERE owner_account_id = ? ORDER BY created_at DESC`, ownerAccountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EmbedClient{}
	for rows.Next() {
		var c EmbedClient
		if err := rows.Scan(&c.ID, &c.OwnerAccountID, &c.Name, &c.ClientID, &c.ClientSecretHash, &c.CreatedAt, &c.RevokedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) GetEmbedClientByClientID(ctx context.Context, clientID string) (*EmbedClient, error) {
	var c EmbedClient
	err := s.queryRow(ctx, `SELECT id, owner_account_id, name, client_id, client_secret_hash, created_at, revoked_at FROM clients WHERE client_id = ? AND revoked_at = 0`, clientID).
		Scan(&c.ID, &c.OwnerAccountID, &c.Name, &c.ClientID, &c.ClientSecretHash, &c.CreatedAt, &c.RevokedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &c, err
}

func (s *SQLiteStore) RevokeEmbedClient(ctx context.Context, id, ownerAccountID string, actor Actor) error {
	now := NowUnix()
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	res, err := s.txExec(ctx, tx, `UPDATE clients SET revoked_at = ? WHERE id = ? AND owner_account_id = ? AND revoked_at = 0`, now, id, ownerAccountID)
	if err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		s.rollbackImmediate(tx)
		return ErrNotFound
	}
	if err := s.insertAuditTx(ctx, tx, actor, "client", id, "revoke", nil, map[string]any{"revoked_at": now}); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

// --- Webhooks & custom domains ---

func (s *SQLiteStore) CreateWebhook(ctx context.Context, wh *Webhook, actor Actor) error {
	if wh.ID == "" {
		wh.ID = NewID("whk")
	}
	if wh.Secret == "" {
		wh.Secret = "whsec_" + NewSecretToken()
	}
	now := NowUnix()
	wh.CreatedAt = now
	wh.UpdatedAt = now
	if wh.Events == nil {
		wh.Events = []string{"booking.created", "booking.rescheduled", "booking.cancelled", "booking.no_show"}
	}
	ej, _ := json.Marshal(wh.Events)
	active := 0
	if wh.Active {
		active = 1
	}
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	_, err = s.txExec(ctx, tx, `INSERT INTO webhooks(id, owner_type, owner_id, url, secret, events_json, active, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		wh.ID, wh.OwnerType, wh.OwnerID, wh.URL, wh.Secret, string(ej), active, wh.CreatedAt, wh.UpdatedAt)
	if err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	if err := s.insertAuditTx(ctx, tx, actor, "webhook", wh.ID, "create", nil, wh); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

func (s *SQLiteStore) ListWebhooks(ctx context.Context, ownerType, ownerID string) ([]Webhook, error) {
	rows, err := s.query(ctx, `SELECT id, owner_type, owner_id, url, secret, events_json, active, created_at, updated_at FROM webhooks WHERE owner_type = ? AND owner_id = ? ORDER BY created_at ASC`, ownerType, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Webhook{}
	for rows.Next() {
		var wh Webhook
		var ej string
		var active int
		if err := rows.Scan(&wh.ID, &wh.OwnerType, &wh.OwnerID, &wh.URL, &wh.Secret, &ej, &active, &wh.CreatedAt, &wh.UpdatedAt); err != nil {
			return nil, err
		}
		wh.Active = active != 0
		_ = json.Unmarshal([]byte(ej), &wh.Events)
		out = append(out, wh)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) DeleteWebhook(ctx context.Context, id string, actor Actor) error {
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	res, err := s.txExec(ctx, tx, `DELETE FROM webhooks WHERE id = ?`, id)
	if err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		s.rollbackImmediate(tx)
		return ErrNotFound
	}
	if err := s.insertAuditTx(ctx, tx, actor, "webhook", id, "delete", nil, nil); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

func (s *SQLiteStore) RecordWebhookDelivery(ctx context.Context, d *WebhookDelivery) error {
	if d.ID == "" {
		d.ID = NewID("whd")
	}
	if d.CreatedAt == 0 {
		d.CreatedAt = NowUnix()
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.exec(ctx, `
		INSERT INTO webhook_deliveries(id, webhook_id, event_type, payload_json, status, attempts, last_status_code, last_error, next_retry_at, created_at, delivered_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET status=excluded.status, attempts=excluded.attempts, last_status_code=excluded.last_status_code, last_error=excluded.last_error, next_retry_at=excluded.next_retry_at, delivered_at=excluded.delivered_at`,
		d.ID, d.WebhookID, d.EventType, d.PayloadJSON, d.Status, d.Attempts, d.LastStatusCode, d.LastError, d.NextRetryAt, d.CreatedAt, d.DeliveredAt)
	return err
}

func (s *SQLiteStore) ListWebhookDeliveries(ctx context.Context, webhookID string) ([]WebhookDelivery, error) {
	rows, err := s.query(ctx, `SELECT id, webhook_id, event_type, payload_json, status, attempts, last_status_code, last_error, next_retry_at, created_at, delivered_at FROM webhook_deliveries WHERE webhook_id = ? ORDER BY created_at DESC LIMIT 100`, webhookID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WebhookDelivery{}
	for rows.Next() {
		var d WebhookDelivery
		if err := rows.Scan(&d.ID, &d.WebhookID, &d.EventType, &d.PayloadJSON, &d.Status, &d.Attempts, &d.LastStatusCode, &d.LastError, &d.NextRetryAt, &d.CreatedAt, &d.DeliveredAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) GetWebhookByID(ctx context.Context, id string) (*Webhook, error) {
	var wh Webhook
	var eventsJSON string
	var active int
	err := s.queryRow(ctx, `SELECT id, owner_type, owner_id, url, secret, events_json, active, created_at, updated_at FROM webhooks WHERE id = ?`, id).
		Scan(&wh.ID, &wh.OwnerType, &wh.OwnerID, &wh.URL, &wh.Secret, &eventsJSON, &active, &wh.CreatedAt, &wh.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(eventsJSON), &wh.Events)
	wh.Active = active != 0
	return &wh, nil
}

func (s *SQLiteStore) ListDueWebhookDeliveries(ctx context.Context, nowUTC int64, limit int) ([]WebhookDelivery, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.query(ctx, `
		SELECT id, webhook_id, event_type, payload_json, status, attempts, last_status_code, last_error, next_retry_at, created_at, delivered_at
		FROM webhook_deliveries
		WHERE status = 'failed' AND next_retry_at > 0 AND next_retry_at <= ?
		ORDER BY next_retry_at ASC
		LIMIT ?`, nowUTC, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WebhookDelivery{}
	for rows.Next() {
		var d WebhookDelivery
		if err := rows.Scan(&d.ID, &d.WebhookID, &d.EventType, &d.PayloadJSON, &d.Status, &d.Attempts, &d.LastStatusCode, &d.LastError, &d.NextRetryAt, &d.CreatedAt, &d.DeliveredAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) GetWebhookDeliveryByID(ctx context.Context, id string) (*WebhookDelivery, error) {
	var d WebhookDelivery
	err := s.queryRow(ctx, `SELECT id, webhook_id, event_type, payload_json, status, attempts, last_status_code, last_error, next_retry_at, created_at, delivered_at FROM webhook_deliveries WHERE id = ?`, id).
		Scan(&d.ID, &d.WebhookID, &d.EventType, &d.PayloadJSON, &d.Status, &d.Attempts, &d.LastStatusCode, &d.LastError, &d.NextRetryAt, &d.CreatedAt, &d.DeliveredAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &d, err
}

func (s *SQLiteStore) CreateCustomDomain(ctx context.Context, cd *CustomDomain, actor Actor) error {
	if cd.ID == "" {
		cd.ID = NewID("dom")
	}
	cd.Domain = strings.ToLower(strings.TrimSpace(cd.Domain))
	cd.CreatedAt = NowUnix()
	ver, hide := 0, 0
	if cd.Verified {
		ver = 1
	}
	if cd.HideBranding {
		hide = 1
	}
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	_, err = s.txExec(ctx, tx, `INSERT INTO custom_domains(id, owner_type, owner_id, domain, verified, hide_branding, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		cd.ID, cd.OwnerType, cd.OwnerID, cd.Domain, ver, hide, cd.CreatedAt)
	if err != nil {
		s.rollbackImmediate(tx)
		if isUniqueErr(err) {
			return ErrConflict
		}
		return err
	}
	if err := s.insertAuditTx(ctx, tx, actor, "custom_domain", cd.ID, "create", nil, cd); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

func (s *SQLiteStore) ListCustomDomains(ctx context.Context, ownerType, ownerID string) ([]CustomDomain, error) {
	rows, err := s.query(ctx, `SELECT id, owner_type, owner_id, domain, verified, hide_branding, created_at FROM custom_domains WHERE owner_type = ? AND owner_id = ? ORDER BY created_at ASC`, ownerType, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CustomDomain{}
	for rows.Next() {
		var cd CustomDomain
		var ver, hide int
		if err := rows.Scan(&cd.ID, &cd.OwnerType, &cd.OwnerID, &cd.Domain, &ver, &hide, &cd.CreatedAt); err != nil {
			return nil, err
		}
		cd.Verified = ver != 0
		cd.HideBranding = hide != 0
		out = append(out, cd)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) GetCustomDomain(ctx context.Context, domain string) (*CustomDomain, error) {
	var cd CustomDomain
	var ver, hide int
	err := s.queryRow(ctx, `SELECT id, owner_type, owner_id, domain, verified, hide_branding, created_at FROM custom_domains WHERE domain = ?`, strings.ToLower(strings.TrimSpace(domain))).
		Scan(&cd.ID, &cd.OwnerType, &cd.OwnerID, &cd.Domain, &ver, &hide, &cd.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	cd.Verified = ver != 0
	cd.HideBranding = hide != 0
	return &cd, err
}

func (s *SQLiteStore) DeleteCustomDomain(ctx context.Context, id string, actor Actor) error {
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	res, err := s.txExec(ctx, tx, `DELETE FROM custom_domains WHERE id = ?`, id)
	if err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		s.rollbackImmediate(tx)
		return ErrNotFound
	}
	if err := s.insertAuditTx(ctx, tx, actor, "custom_domain", id, "delete", nil, nil); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

// --- Calendar connections & calendars ---

func (s *SQLiteStore) CreateConnection(ctx context.Context, c *Connection, actor Actor) error {
	if c.ID == "" {
		c.ID = NewID("con")
	}
	now := NowUnix()
	c.CreatedAt = now
	c.UpdatedAt = now
	if c.Status == "" {
		c.Status = "active"
	}
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	_, err = s.txExec(ctx, tx, `
		INSERT INTO connections(id, account_id, provider, provider_email, encrypted_tokens, status, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		c.ID, c.AccountID, c.Provider, c.ProviderEmail, c.EncryptedTokens, c.Status, c.CreatedAt, c.UpdatedAt)
	if err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	// Audit without ever recording EncryptedTokens (struct tag json:"-" also protects it).
	if err := s.insertAuditTx(ctx, tx, actor, "connection", c.ID, "create", nil, c); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

func scanConnection(row interface{ Scan(dest ...any) error }) (*Connection, error) {
	var c Connection
	if err := row.Scan(&c.ID, &c.AccountID, &c.Provider, &c.ProviderEmail, &c.EncryptedTokens, &c.Status, &c.CreatedAt, &c.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &c, nil
}

func scanCalendar(row interface{ Scan(dest ...any) error }) (*Calendar, error) {
	var cal Calendar
	var chk, wrt int
	if err := row.Scan(&cal.ID, &cal.ConnectionID, &cal.ExternalID, &cal.Name, &chk, &wrt, &cal.SyncToken, &cal.WebhookChannelID, &cal.WebhookExpiresAt, &cal.CreatedAt, &cal.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	cal.CheckConflicts = chk != 0
	cal.WriteBookings = wrt != 0
	return &cal, nil
}

const calendarCols = `id, connection_id, external_id, name, check_conflicts, write_bookings, sync_token, webhook_channel_id, webhook_expires_at, created_at, updated_at`

func (s *SQLiteStore) ListConnections(ctx context.Context, accountID string) ([]Connection, error) {
	rows, err := s.query(ctx, `SELECT id, account_id, provider, provider_email, encrypted_tokens, status, created_at, updated_at FROM connections WHERE account_id = ? ORDER BY created_at ASC`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Connection{}
	for rows.Next() {
		c, err := scanConnection(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		cals, err := s.ListCalendarsByConnection(ctx, out[i].ID)
		if err != nil {
			return nil, err
		}
		out[i].Calendars = cals
	}
	return out, nil
}

func (s *SQLiteStore) ListAllActiveConnections(ctx context.Context) ([]Connection, error) {
	rows, err := s.query(ctx, `SELECT id, account_id, provider, provider_email, encrypted_tokens, status, created_at, updated_at FROM connections WHERE status = 'active' ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Connection{}
	for rows.Next() {
		c, err := scanConnection(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		cals, err := s.ListCalendarsByConnection(ctx, out[i].ID)
		if err != nil {
			return nil, err
		}
		out[i].Calendars = cals
	}
	return out, nil
}

func (s *SQLiteStore) GetConnectionByID(ctx context.Context, id string) (*Connection, error) {
	c, err := scanConnection(s.queryRow(ctx, `SELECT id, account_id, provider, provider_email, encrypted_tokens, status, created_at, updated_at FROM connections WHERE id = ?`, id))
	if err != nil {
		return nil, err
	}
	c.Calendars, err = s.ListCalendarsByConnection(ctx, c.ID)
	return c, err
}

func (s *SQLiteStore) UpdateConnectionTokens(ctx context.Context, id, encryptedTokens, status string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.exec(ctx, `UPDATE connections SET encrypted_tokens = ?, status = ?, updated_at = ? WHERE id = ?`,
		encryptedTokens, status, NowUnix(), id)
	return err
}

func (s *SQLiteStore) DeleteConnection(ctx context.Context, id, accountID string, actor Actor) error {
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	res, err := s.txExec(ctx, tx, `DELETE FROM connections WHERE id = ? AND account_id = ?`, id, accountID)
	if err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		s.rollbackImmediate(tx)
		return ErrNotFound
	}
	if err := s.insertAuditTx(ctx, tx, actor, "connection", id, "delete", nil, nil); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

func (s *SQLiteStore) UpsertCalendar(ctx context.Context, cal *Calendar) error {
	if cal.ID == "" {
		cal.ID = NewID("cal")
	}
	now := NowUnix()
	if cal.CreatedAt == 0 {
		cal.CreatedAt = now
	}
	cal.UpdatedAt = now
	chk, wrt := 0, 0
	if cal.CheckConflicts {
		chk = 1
	}
	if cal.WriteBookings {
		wrt = 1
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.exec(ctx, `
		INSERT INTO calendars(id, connection_id, external_id, name, check_conflicts, write_bookings, sync_token, webhook_channel_id, webhook_expires_at, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(connection_id, external_id) DO UPDATE SET name=excluded.name, updated_at=excluded.updated_at`,
		cal.ID, cal.ConnectionID, cal.ExternalID, cal.Name, chk, wrt, cal.SyncToken, cal.WebhookChannelID, cal.WebhookExpiresAt, cal.CreatedAt, cal.UpdatedAt)
	if err != nil {
		return err
	}
	// Reload canonical ID/flags in case ON CONFLICT updated an existing row.
	existing, err := scanCalendar(s.queryRow(ctx, `SELECT `+calendarCols+` FROM calendars WHERE connection_id = ? AND external_id = ?`, cal.ConnectionID, cal.ExternalID))
	if err == nil {
		*cal = *existing
	}
	return nil
}

func (s *SQLiteStore) ListCalendarsByConnection(ctx context.Context, connectionID string) ([]Calendar, error) {
	rows, err := s.query(ctx, `SELECT `+calendarCols+` FROM calendars WHERE connection_id = ? ORDER BY write_bookings DESC, created_at ASC`, connectionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Calendar{}
	for rows.Next() {
		cal, err := scanCalendar(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *cal)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) ListCalendarsByAccount(ctx context.Context, accountID string) ([]Calendar, error) {
	rows, err := s.query(ctx, `
		SELECT c.id, c.connection_id, c.external_id, c.name, c.check_conflicts, c.write_bookings, c.sync_token, c.webhook_channel_id, c.webhook_expires_at, c.created_at, c.updated_at
		FROM calendars c
		JOIN connections cn ON cn.id = c.connection_id
		WHERE cn.account_id = ?
		ORDER BY c.write_bookings DESC, c.created_at ASC`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Calendar{}
	for rows.Next() {
		cal, err := scanCalendar(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *cal)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) GetCalendarByID(ctx context.Context, id string) (*Calendar, error) {
	return scanCalendar(s.queryRow(ctx, `SELECT `+calendarCols+` FROM calendars WHERE id = ?`, id))
}

func (s *SQLiteStore) GetCalendarByWebhookChannel(ctx context.Context, channelID string) (*Calendar, error) {
	return scanCalendar(s.queryRow(ctx, `SELECT `+calendarCols+` FROM calendars WHERE webhook_channel_id = ?`, channelID))
}

func (s *SQLiteStore) UpdateCalendarSettings(ctx context.Context, id, accountID string, checkConflicts, writeBookings bool, actor Actor) (*Calendar, error) {
	cal, err := s.GetCalendarByID(ctx, id)
	if err != nil {
		return nil, err
	}
	conn, err := s.GetConnectionByID(ctx, cal.ConnectionID)
	if err != nil || conn.AccountID != accountID {
		return nil, ErrNotFound
	}
	before := *cal
	cal.CheckConflicts = checkConflicts
	cal.WriteBookings = writeBookings
	cal.UpdatedAt = NowUnix()

	chk, wrt := 0, 0
	if checkConflicts {
		chk = 1
	}
	if writeBookings {
		wrt = 1
	}

	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return nil, err
	}
	if writeBookings {
		// Ensure at most one write_bookings calendar per account.
		_, err = s.txExec(ctx, tx, `
			UPDATE calendars SET write_bookings = 0
			WHERE id != ? AND connection_id IN (SELECT id FROM connections WHERE account_id = ?)`, id, accountID)
		if err != nil {
			s.rollbackImmediate(tx)
			return nil, err
		}
	}
	_, err = s.txExec(ctx, tx, `UPDATE calendars SET check_conflicts = ?, write_bookings = ?, updated_at = ? WHERE id = ?`,
		chk, wrt, cal.UpdatedAt, id)
	if err != nil {
		s.rollbackImmediate(tx)
		return nil, err
	}
	if err := s.insertAuditTx(ctx, tx, actor, "calendar", id, "update", &before, cal); err != nil {
		s.rollbackImmediate(tx)
		return nil, err
	}
	if err := s.commitImmediate(tx); err != nil {
		return nil, err
	}
	return cal, nil
}

func (s *SQLiteStore) UpdateCalendarSyncState(ctx context.Context, id, syncToken, channelID string, expiresAt int64) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.exec(ctx, `UPDATE calendars SET sync_token = ?, webhook_channel_id = ?, webhook_expires_at = ?, updated_at = ? WHERE id = ?`,
		syncToken, channelID, expiresAt, NowUnix(), id)
	return err
}

func (s *SQLiteStore) SetBookingExternalEvent(ctx context.Context, bookingID, externalEventID, externalCalendarID, meetingURL string) error {
	if s.dialect == dialectSQLite {
		s.writeMu.Lock()
		defer s.writeMu.Unlock()
	}
	_, err := s.exec(ctx, `UPDATE bookings SET external_event_id = ?, external_calendar_id = ?, meeting_url = ?, updated_at = ? WHERE id = ?`,
		externalEventID, externalCalendarID, meetingURL, NowUnix(), bookingID)
	return err
}

func (s *SQLiteStore) ListFutureExternalBookings(ctx context.Context, accountID, externalCalendarID string, nowUTC int64) ([]Booking, error) {
	query := `
		SELECT ` + bookingCols + ` FROM bookings
		WHERE owner_type = ? AND owner_id = ?
		  AND external_event_id != ''
		  AND status IN (?, ?)
		  AND end_utc >= ?`
	args := []any{OwnerAccount, accountID, BookingConfirmed, BookingPendingApproval, nowUTC}
	if externalCalendarID != "" {
		query += ` AND external_calendar_id = ?`
		args = append(args, externalCalendarID)
	}
	query += ` ORDER BY start_utc ASC`

	rows, err := s.query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Booking{}
	for rows.Next() {
		b, err := scanBooking(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *b)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) SyncBookingTimesFromCalendar(ctx context.Context, bookingID string, newStartUTC, newEndUTC int64, actor Actor) (*Booking, error) {
	before, err := s.GetBookingByID(ctx, bookingID)
	if err != nil {
		return nil, err
	}
	after := *before
	after.StartUTC = newStartUTC
	after.EndUTC = newEndUTC
	after.UpdatedAt = NowUnix()

	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return nil, err
	}
	_, err = s.txExec(ctx, tx, `UPDATE bookings SET start_utc = ?, end_utc = ?, updated_at = ? WHERE id = ?`,
		after.StartUTC, after.EndUTC, after.UpdatedAt, bookingID)
	if err != nil {
		s.rollbackImmediate(tx)
		return nil, err
	}
	if err := s.insertAuditTx(ctx, tx, actor, "booking", bookingID, "calendar_move", before, &after); err != nil {
		s.rollbackImmediate(tx)
		return nil, err
	}
	if err := s.commitImmediate(tx); err != nil {
		return nil, err
	}
	return &after, nil
}

// --- Reminders ---

func (s *SQLiteStore) ListDueReminderBookings(ctx context.Context, windowStartUTC, windowEndUTC int64) ([]Booking, error) {
	rows, err := s.query(ctx, `
		SELECT `+bookingCols+` FROM bookings
		WHERE status = ? AND start_utc > ? AND start_utc <= ?
		ORDER BY start_utc ASC`,
		BookingConfirmed, windowStartUTC, windowEndUTC)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Booking{}
	for rows.Next() {
		b, err := scanBooking(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *b)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		atts, err := s.loadAttendees(ctx, out[i].ID)
		if err != nil {
			return nil, err
		}
		out[i].Attendees = atts
	}
	return out, nil
}

// ListEndedConfirmedBookings returns confirmed bookings that finished within (windowStartUTC, windowEndUTC].
func (s *SQLiteStore) ListEndedConfirmedBookings(ctx context.Context, windowStartUTC, windowEndUTC int64) ([]Booking, error) {
	rows, err := s.query(ctx, `
		SELECT `+bookingCols+` FROM bookings
		WHERE status = ? AND end_utc > ? AND end_utc <= ?
		ORDER BY end_utc ASC`,
		BookingConfirmed, windowStartUTC, windowEndUTC)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Booking{}
	for rows.Next() {
		b, err := scanBooking(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *b)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		atts, err := s.loadAttendees(ctx, out[i].ID)
		if err != nil {
			return nil, err
		}
		out[i].Attendees = atts
	}
	return out, nil
}

// TryClaimReminder atomically records a reminder delivery key and returns true only on the first claim.
func (s *SQLiteStore) TryClaimReminder(ctx context.Context, bookingID, reminderKey string, sentAt int64) (bool, error) {
	if s.dialect == dialectSQLite {
		s.writeMu.Lock()
		defer s.writeMu.Unlock()
	}
	res, err := s.exec(ctx, `INSERT INTO reminder_deliveries(booking_id, reminder_key, sent_at) VALUES (?, ?, ?) ON CONFLICT DO NOTHING`,
		bookingID, reminderKey, sentAt)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// --- Single-use booking links ---

func scanSingleUseLink(row interface{ Scan(dest ...any) error }) (*SingleUseLink, error) {
	var l SingleUseLink
	if err := row.Scan(
		&l.ID, &l.EventTypeID, &l.OwnerType, &l.OwnerID, &l.Token,
		&l.ExpiresAt, &l.UsedBookingID, &l.UsedAt, &l.CreatedAt,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &l, nil
}

const singleUseLinkCols = `id, event_type_id, owner_type, owner_id, token, expires_at, used_booking_id, used_at, created_at`

func (s *SQLiteStore) CreateSingleUseLink(ctx context.Context, link *SingleUseLink, actor Actor) error {
	if link.ID == "" {
		link.ID = NewID("sul")
	}
	if link.Token == "" {
		link.Token = "su_" + NewSecretToken()[:32]
	}
	link.CreatedAt = NowUnix()
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	_, err = s.txExec(ctx, tx, `
		INSERT INTO single_use_links(id, event_type_id, owner_type, owner_id, token, expires_at, used_booking_id, used_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, '', 0, ?)`,
		link.ID, link.EventTypeID, link.OwnerType, link.OwnerID, link.Token, link.ExpiresAt, link.CreatedAt)
	if err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	if err := s.insertAuditTx(ctx, tx, actor, "single_use_link", link.ID, "create", nil, link); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

func (s *SQLiteStore) ListSingleUseLinks(ctx context.Context, eventTypeID string) ([]SingleUseLink, error) {
	rows, err := s.query(ctx, `SELECT `+singleUseLinkCols+` FROM single_use_links WHERE event_type_id = ? ORDER BY created_at DESC LIMIT 100`, eventTypeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SingleUseLink{}
	for rows.Next() {
		l, err := scanSingleUseLink(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *l)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) GetSingleUseLinkByID(ctx context.Context, id string) (*SingleUseLink, error) {
	return scanSingleUseLink(s.queryRow(ctx, `SELECT `+singleUseLinkCols+` FROM single_use_links WHERE id = ?`, id))
}

func (s *SQLiteStore) GetSingleUseLinkByToken(ctx context.Context, token string) (*SingleUseLink, error) {
	return scanSingleUseLink(s.queryRow(ctx, `SELECT `+singleUseLinkCols+` FROM single_use_links WHERE token = ?`, token))
}

// ConsumeSingleUseLink atomically marks an unused, non-expired single-use link as used.
// Returns true iff the link was valid and claimed by this booking.
func (s *SQLiteStore) ConsumeSingleUseLink(ctx context.Context, token, eventTypeID, bookingID string, nowUTC int64) (bool, error) {
	if s.dialect == dialectSQLite {
		s.writeMu.Lock()
		defer s.writeMu.Unlock()
	}
	res, err := s.exec(ctx, `
		UPDATE single_use_links
		SET used_booking_id = ?, used_at = ?
		WHERE token = ? AND event_type_id = ? AND used_at = 0 AND (expires_at = 0 OR expires_at > ?)`,
		bookingID, nowUTC, token, eventTypeID, nowUTC)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *SQLiteStore) DeleteSingleUseLink(ctx context.Context, id string, actor Actor) error {
	before, err := s.GetSingleUseLinkByID(ctx, id)
	if err != nil {
		return err
	}
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	if _, err := s.txExec(ctx, tx, `DELETE FROM single_use_links WHERE id = ?`, id); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	if err := s.insertAuditTx(ctx, tx, actor, "single_use_link", id, "delete", before, nil); err != nil {
		s.rollbackImmediate(tx)
		return err
	}
	return s.commitImmediate(tx)
}

// --- Audit & Undo ---

func (s *SQLiteStore) ListAudit(ctx context.Context, accountID string, limit int) ([]AuditEntry, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.query(ctx, `SELECT id, actor_type, actor_id, account_id, entity_type, entity_id, action, before_json, after_json, undone_at, created_at FROM audit WHERE account_id = ? ORDER BY created_at DESC LIMIT ?`, accountID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AuditEntry{}
	for rows.Next() {
		var a AuditEntry
		if err := rows.Scan(&a.ID, &a.ActorType, &a.ActorID, &a.AccountID, &a.EntityType, &a.EntityID, &a.Action, &a.BeforeJSON, &a.AfterJSON, &a.UndoneAt, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) UndoAudit(ctx context.Context, auditID, accountID string, actor Actor) (*AuditEntry, error) {
	var a AuditEntry
	err := s.queryRow(ctx, `SELECT id, actor_type, actor_id, account_id, entity_type, entity_id, action, before_json, after_json, undone_at, created_at FROM audit WHERE id = ? AND account_id = ?`, auditID, accountID).
		Scan(&a.ID, &a.ActorType, &a.ActorID, &a.AccountID, &a.EntityType, &a.EntityID, &a.Action, &a.BeforeJSON, &a.AfterJSON, &a.UndoneAt, &a.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if a.UndoneAt != 0 {
		return nil, ErrAlreadyUndone
	}

	now := NowUnix()
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return nil, err
	}

	switch a.EntityType {
	case "schedule":
		if a.Action == "create" {
			_, err = s.txExec(ctx, tx, `DELETE FROM schedules WHERE id = ?`, a.EntityID)
		} else if a.BeforeJSON != "" {
			var sch Schedule
			if err = json.Unmarshal([]byte(a.BeforeJSON), &sch); err == nil {
				wj, _ := json.Marshal(sch.Weekly)
				oj, _ := json.Marshal(sch.Overrides)
				isDef := 0
				if sch.IsDefault {
					isDef = 1
				}
				_, err = s.txExec(ctx, tx, `
					INSERT INTO schedules(id, owner_type, owner_id, name, timezone, is_default, weekly_json, overrides_json, created_at, updated_at)
					VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
					ON CONFLICT(id) DO UPDATE SET name=excluded.name, timezone=excluded.timezone, is_default=excluded.is_default, weekly_json=excluded.weekly_json, overrides_json=excluded.overrides_json, updated_at=excluded.updated_at`,
					sch.ID, sch.OwnerType, sch.OwnerID, sch.Name, sch.Timezone, isDef, string(wj), string(oj), sch.CreatedAt, now)
			}
		}
	case "event_type":
		if a.Action == "create" {
			_, err = s.txExec(ctx, tx, `DELETE FROM event_types WHERE id = ?`, a.EntityID)
		} else if a.BeforeJSON != "" {
			var et EventType
			if err = json.Unmarshal([]byte(a.BeforeJSON), &et); err == nil {
				qj, _ := json.Marshal(et.Questions)
				if et.ReminderOffsetsMin == nil {
					et.ReminderOffsetsMin = []int32{1440, 60}
				}
				rj, _ := json.Marshal(et.ReminderOffsetsMin)
				reqApp, active := 0, 0
				if et.RequiresApproval {
					reqApp = 1
				}
				if et.Active {
					active = 1
				}
				_, err = s.txExec(ctx, tx, `
					INSERT INTO event_types(id, owner_type, owner_id, schedule_id, slug, name, description, duration_min, step_min, buffer_before_min, buffer_after_min, min_notice_min, max_advance_days, max_bookings_per_day, location_type, location_value, questions_json, requires_approval, hold_expiry_min, reminder_offsets_json, followup_offset_min, redirect_url, active, created_at, updated_at)
					VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
					ON CONFLICT(id) DO UPDATE SET schedule_id=excluded.schedule_id, slug=excluded.slug, name=excluded.name, description=excluded.description, duration_min=excluded.duration_min, step_min=excluded.step_min, buffer_before_min=excluded.buffer_before_min, buffer_after_min=excluded.buffer_after_min, min_notice_min=excluded.min_notice_min, max_advance_days=excluded.max_advance_days, max_bookings_per_day=excluded.max_bookings_per_day, location_type=excluded.location_type, location_value=excluded.location_value, questions_json=excluded.questions_json, requires_approval=excluded.requires_approval, hold_expiry_min=excluded.hold_expiry_min, reminder_offsets_json=excluded.reminder_offsets_json, followup_offset_min=excluded.followup_offset_min, redirect_url=excluded.redirect_url, active=excluded.active, updated_at=excluded.updated_at`,
					et.ID, et.OwnerType, et.OwnerID, et.ScheduleID, et.Slug, et.Name, et.Description,
					et.DurationMin, et.StepMin, et.BufferBeforeMin, et.BufferAfterMin, et.MinNoticeMin,
					et.MaxAdvanceDays, et.MaxBookingsPerDay, et.LocationType, et.LocationValue, string(qj),
					reqApp, et.HoldExpiryMin, string(rj), et.FollowupOffsetMin, et.RedirectURL, active, et.CreatedAt, now)
			}
		}
	case "resource":
		if a.Action == "create" {
			_, err = s.txExec(ctx, tx, `DELETE FROM resources WHERE id = ?`, a.EntityID)
		} else if a.BeforeJSON != "" {
			var r Resource
			if err = json.Unmarshal([]byte(a.BeforeJSON), &r); err == nil {
				meta, _ := json.Marshal(r.Metadata)
				_, err = s.txExec(ctx, tx, `
					INSERT INTO resources(id, owner_type, owner_id, slug, name, timezone, metadata_json, created_at, updated_at)
					VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
					ON CONFLICT(id) DO UPDATE SET slug=excluded.slug, name=excluded.name, timezone=excluded.timezone, metadata_json=excluded.metadata_json, updated_at=excluded.updated_at`,
					r.ID, r.OwnerType, r.OwnerID, r.Slug, r.Name, r.Timezone, string(meta), r.CreatedAt, now)
			}
		}
	default:
		s.rollbackImmediate(tx)
		return nil, fmt.Errorf("undo not supported for entity %q (bookings revert via cancel/reschedule)", a.EntityType)
	}

	if err != nil {
		s.rollbackImmediate(tx)
		return nil, err
	}

	a.UndoneAt = now
	if _, err := s.txExec(ctx, tx, `UPDATE audit SET undone_at = ? WHERE id = ?`, now, a.ID); err != nil {
		s.rollbackImmediate(tx)
		return nil, err
	}
	if err := s.insertAuditTx(ctx, tx, actor, a.EntityType, a.EntityID, "undo:"+a.ID, nil, nil); err != nil {
		s.rollbackImmediate(tx)
		return nil, err
	}
	if err := s.commitImmediate(tx); err != nil {
		return nil, err
	}
	return &a, nil
}
