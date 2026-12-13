package store

import (
	"context"
	"database/sql"
	_ "embed"
	"fmt"
	"strconv"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

//go:embed migrations/postgres/0001_init.sql
var pgMigration0001 string

//go:embed migrations/postgres/0002_branding.sql
var pgMigration0002 string

//go:embed migrations/postgres/0003_solo_parity.sql
var pgMigration0003 string

//go:embed migrations/postgres/0004_native_calendar.sql
var pgMigration0004 string

//go:embed migrations/postgres/0005_routing_workflows.sql
var pgMigration0005 string

//go:embed migrations/postgres/0006_web_sessions.sql
var pgMigration0006 string

//go:embed migrations/postgres/0007_oauth.sql
var pgMigration0007 string

//go:embed migrations/postgres/0008_slot_offers.sql
var pgMigration0008 string

//go:embed migrations/postgres/0009_calendar_prefs.sql
var pgMigration0009 string

//go:embed migrations/postgres/0010_invite_sequence.sql
var pgMigration0010 string

//go:embed migrations/postgres/0011_session_sid.sql
var pgMigration0011 string

type sqlDialect int

const (
	dialectSQLite sqlDialect = iota
	dialectPostgres
)

// Open automatically selects Postgres when dsn starts with postgres:// or postgresql://,
// and pure-Go SQLite otherwise (self-hosting default).
func Open(ctx context.Context, dsn string) (Store, error) {
	lower := strings.ToLower(strings.TrimSpace(dsn))
	if strings.HasPrefix(lower, "postgres://") || strings.HasPrefix(lower, "postgresql://") {
		return OpenPostgres(ctx, dsn)
	}
	return OpenSQLite(dsn)
}

// OpenPostgres connects to PostgreSQL using pure-Go pgx/v5 (no CGO) and applies
// migrations under a PostgreSQL advisory lock so concurrent starts never race.
func OpenPostgres(ctx context.Context, connURL string) (*SQLiteStore, error) {
	db, err := sql.Open("pgx", connURL)
	if err != nil {
		return nil, fmt.Errorf("open postgres: %w", err)
	}
	db.SetMaxOpenConns(10)
	db.SetMaxIdleConns(5)
	db.SetConnMaxIdleTime(5 * time.Minute)

	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping postgres: %w", err)
	}

	s := &SQLiteStore{db: db, dialect: dialectPostgres}
	if err := s.migratePostgres(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate postgres: %w", err)
	}
	return s, nil
}

func (s *SQLiteStore) migratePostgres(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('visical_migrations'))`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY, applied_at BIGINT NOT NULL)`); err != nil {
		return err
	}
	var applied int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = 1`).Scan(&applied); err != nil {
		return err
	}
	if applied == 0 {
		if _, err := tx.ExecContext(ctx, pgMigration0001); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version, applied_at) VALUES (1, $1) ON CONFLICT DO NOTHING`, NowUnix()); err != nil {
			return err
		}
	}
	var v2 int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = 2`).Scan(&v2); err != nil {
		return err
	}
	if v2 == 0 {
		if _, err := tx.ExecContext(ctx, pgMigration0002); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version, applied_at) VALUES (2, $1) ON CONFLICT DO NOTHING`, NowUnix()); err != nil {
			return err
		}
	}
	var v3 int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = 3`).Scan(&v3); err != nil {
		return err
	}
	if v3 == 0 {
		if _, err := tx.ExecContext(ctx, pgMigration0003); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version, applied_at) VALUES (3, $1) ON CONFLICT DO NOTHING`, NowUnix()); err != nil {
			return err
		}
	}
	var v4 int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = 4`).Scan(&v4); err != nil {
		return err
	}
	if v4 == 0 {
		if _, err := tx.ExecContext(ctx, pgMigration0004); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version, applied_at) VALUES (4, $1) ON CONFLICT DO NOTHING`, NowUnix()); err != nil {
			return err
		}
	}
	var v5 int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = 5`).Scan(&v5); err != nil {
		return err
	}
	if v5 == 0 {
		if _, err := tx.ExecContext(ctx, pgMigration0005); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version, applied_at) VALUES (5, $1) ON CONFLICT DO NOTHING`, NowUnix()); err != nil {
			return err
		}
	}
	var v6 int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = 6`).Scan(&v6); err != nil {
		return err
	}
	if v6 == 0 {
		if _, err := tx.ExecContext(ctx, pgMigration0006); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version, applied_at) VALUES (6, $1) ON CONFLICT DO NOTHING`, NowUnix()); err != nil {
			return err
		}
	}
	var v7 int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = 7`).Scan(&v7); err != nil {
		return err
	}
	if v7 == 0 {
		if _, err := tx.ExecContext(ctx, pgMigration0007); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version, applied_at) VALUES (7, $1) ON CONFLICT DO NOTHING`, NowUnix()); err != nil {
			return err
		}
	}
	var v8 int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = 8`).Scan(&v8); err != nil {
		return err
	}
	if v8 == 0 {
		if _, err := tx.ExecContext(ctx, pgMigration0008); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version, applied_at) VALUES (8, $1) ON CONFLICT DO NOTHING`, NowUnix()); err != nil {
			return err
		}
	}
	var v9 int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = 9`).Scan(&v9); err != nil {
		return err
	}
	if v9 == 0 {
		if _, err := tx.ExecContext(ctx, pgMigration0009); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version, applied_at) VALUES (9, $1) ON CONFLICT DO NOTHING`, NowUnix()); err != nil {
			return err
		}
	}
	var v10 int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = 10`).Scan(&v10); err != nil {
		return err
	}
	if v10 == 0 {
		if _, err := tx.ExecContext(ctx, pgMigration0010); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version, applied_at) VALUES (10, $1) ON CONFLICT DO NOTHING`, NowUnix()); err != nil {
			return err
		}
	}
	var v11 int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = 11`).Scan(&v11); err != nil {
		return err
	}
	if v11 == 0 {
		if _, err := tx.ExecContext(ctx, pgMigration0011); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version, applied_at) VALUES (11, $1) ON CONFLICT DO NOTHING`, NowUnix()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// rebind rewrites SQLite-style '?' placeholders to PostgreSQL '$1, $2, ...' placeholders.
// Skips question marks inside single-quoted string literals.
func (s *SQLiteStore) rebind(query string) string {
	if s.dialect != dialectPostgres {
		return query
	}
	var b strings.Builder
	b.Grow(len(query) + 16)
	argIdx := 1
	inSingle := false
	for i := 0; i < len(query); i++ {
		c := query[i]
		if c == '\'' {
			inSingle = !inSingle
			b.WriteByte(c)
			continue
		}
		if c == '?' && !inSingle {
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(argIdx))
			argIdx++
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

func (s *SQLiteStore) exec(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return s.db.ExecContext(ctx, s.rebind(query), args...)
}

func (s *SQLiteStore) query(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return s.db.QueryContext(ctx, s.rebind(query), args...)
}

func (s *SQLiteStore) queryRow(ctx context.Context, query string, args ...any) *sql.Row {
	return s.db.QueryRowContext(ctx, s.rebind(query), args...)
}

func (s *SQLiteStore) txExec(ctx context.Context, tx *sql.Tx, query string, args ...any) (sql.Result, error) {
	return tx.ExecContext(ctx, s.rebind(query), args...)
}

func (s *SQLiteStore) txQuery(ctx context.Context, tx *sql.Tx, query string, args ...any) (*sql.Rows, error) {
	return tx.QueryContext(ctx, s.rebind(query), args...)
}

// lockOwnerTx serializes concurrent booking transactions per (owner_type, owner_id)
// on Postgres via a transaction-scoped advisory lock (on SQLite, writeMu + single writer serializes).
func (s *SQLiteStore) lockOwnerTx(ctx context.Context, tx *sql.Tx, ownerType, ownerID string) error {
	if s.dialect != dialectPostgres {
		return nil
	}
	_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, "visical_owner:"+ownerType+":"+ownerID)
	return err
}
