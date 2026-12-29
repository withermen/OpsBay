package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/opsbay/opsbay/internal/domain"
)

// PostgresStore is a PostgreSQL-backed Store built on pgxpool.
type PostgresStore struct {
	pool *pgxpool.Pool
}

// NewPostgresStore connects to PostgreSQL and verifies connectivity.
func NewPostgresStore(ctx context.Context, dsn string) (*PostgresStore, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	cfg.MaxConns = 10
	cfg.MinConns = 1
	cfg.MaxConnLifetime = time.Hour

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("connect database: %w", err)
	}
	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	return &PostgresStore{pool: pool}, nil
}

func (s *PostgresStore) Users() UserRepository       { return &pgUsers{s.pool} }
func (s *PostgresStore) Domains() DomainRepository   { return &pgDomains{s.pool} }
func (s *PostgresStore) Audit() AuditRepository      { return &pgAudit{s.pool} }
func (s *PostgresStore) Sessions() SessionRepository { return &pgSessions{s.pool} }
func (s *PostgresStore) Metrics() MetricsRepository  { return &pgMetrics{s.pool} }
func (s *PostgresStore) Kind() string                { return "postgres" }
func (s *PostgresStore) Close() error                { s.pool.Close(); return nil }

func (s *PostgresStore) Ping(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return s.pool.Ping(ctx)
}

// mapPGError converts PostgreSQL driver errors into domain errors.
func mapPGError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrNotFound
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505": // unique_violation
			return domain.ErrConflict
		case "23503": // foreign_key_violation
			return domain.ErrInvalid
		case "23514": // check_violation
			return domain.ErrInvalid
		}
	}
	return err
}

// ---- users ----

type pgUsers struct{ pool *pgxpool.Pool }

func (r *pgUsers) Create(ctx context.Context, u *domain.User) error {
	const q = `INSERT INTO users (id, username, email, password_hash, role, created_at, updated_at)
	           VALUES ($1,$2,$3,$4,$5,$6,$7)`
	_, err := r.pool.Exec(ctx, q, u.ID, u.Username, u.Email, u.PasswordHash, u.Role, u.CreatedAt, u.UpdatedAt)
	return mapPGError(err)
}

func (r *pgUsers) GetByID(ctx context.Context, id string) (*domain.User, error) {
	return r.scanOne(ctx, `SELECT id, username, email, password_hash, role, created_at, updated_at FROM users WHERE id=$1`, id)
}

func (r *pgUsers) GetByUsername(ctx context.Context, username string) (*domain.User, error) {
	return r.scanOne(ctx, `SELECT id, username, email, password_hash, role, created_at, updated_at FROM users WHERE lower(username)=lower($1)`, username)
}

func (r *pgUsers) scanOne(ctx context.Context, q string, args ...any) (*domain.User, error) {
	var u domain.User
	err := r.pool.QueryRow(ctx, q, args...).Scan(&u.ID, &u.Username, &u.Email, &u.PasswordHash, &u.Role, &u.CreatedAt, &u.UpdatedAt)
	if err != nil {
		return nil, mapPGError(err)
	}
	return &u, nil
}

func (r *pgUsers) List(ctx context.Context) ([]domain.User, error) {
	rows, err := r.pool.Query(ctx, `SELECT id, username, email, password_hash, role, created_at, updated_at FROM users ORDER BY created_at ASC`)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()
	out := make([]domain.User, 0, 8)
	for rows.Next() {
		var u domain.User
		if err := rows.Scan(&u.ID, &u.Username, &u.Email, &u.PasswordHash, &u.Role, &u.CreatedAt, &u.UpdatedAt); err != nil {
			return nil, mapPGError(err)
		}
		out = append(out, u)
	}
	return out, mapPGError(rows.Err())
}

func (r *pgUsers) Count(ctx context.Context) (int, error) {
	var n int
	err := r.pool.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&n)
	return n, mapPGError(err)
}

// ---- domains ----

type pgDomains struct{ pool *pgxpool.Pool }

func (r *pgDomains) Create(ctx context.Context, d *domain.Domain) error {
	const q = `INSERT INTO domains (id, name, document_root, php_version, ssl_enabled, status, created_at, updated_at)
	           VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`
	_, err := r.pool.Exec(ctx, q, d.ID, d.Name, d.DocumentRoot, d.PHPVersion, d.SSLEnabled, d.Status, d.CreatedAt, d.UpdatedAt)
	return mapPGError(err)
}

func (r *pgDomains) GetByID(ctx context.Context, id string) (*domain.Domain, error) {
	return r.scanOne(ctx, `SELECT id, name, document_root, php_version, ssl_enabled, status, created_at, updated_at FROM domains WHERE id=$1`, id)
}

func (r *pgDomains) GetByName(ctx context.Context, name string) (*domain.Domain, error) {
	return r.scanOne(ctx, `SELECT id, name, document_root, php_version, ssl_enabled, status, created_at, updated_at FROM domains WHERE lower(name)=lower($1)`, name)
}

func (r *pgDomains) scanOne(ctx context.Context, q string, args ...any) (*domain.Domain, error) {
	var d domain.Domain
	err := r.pool.QueryRow(ctx, q, args...).Scan(&d.ID, &d.Name, &d.DocumentRoot, &d.PHPVersion, &d.SSLEnabled, &d.Status, &d.CreatedAt, &d.UpdatedAt)
	if err != nil {
		return nil, mapPGError(err)
	}
	return &d, nil
}

func (r *pgDomains) List(ctx context.Context) ([]domain.Domain, error) {
	rows, err := r.pool.Query(ctx, `SELECT id, name, document_root, php_version, ssl_enabled, status, created_at, updated_at FROM domains ORDER BY name ASC`)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()
	out := make([]domain.Domain, 0, 8)
	for rows.Next() {
		var d domain.Domain
		if err := rows.Scan(&d.ID, &d.Name, &d.DocumentRoot, &d.PHPVersion, &d.SSLEnabled, &d.Status, &d.CreatedAt, &d.UpdatedAt); err != nil {
			return nil, mapPGError(err)
		}
		out = append(out, d)
	}
	return out, mapPGError(rows.Err())
}

func (r *pgDomains) Update(ctx context.Context, d *domain.Domain) error {
	const q = `UPDATE domains SET name=$2, document_root=$3, php_version=$4, ssl_enabled=$5, status=$6, updated_at=$7 WHERE id=$1`
	tag, err := r.pool.Exec(ctx, q, d.ID, d.Name, d.DocumentRoot, d.PHPVersion, d.SSLEnabled, d.Status, d.UpdatedAt)
	if err != nil {
		return mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *pgDomains) Delete(ctx context.Context, id string) error {
	tag, err := r.pool.Exec(ctx, `DELETE FROM domains WHERE id=$1`, id)
	if err != nil {
		return mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *pgDomains) Count(ctx context.Context) (int, error) {
	var n int
	err := r.pool.QueryRow(ctx, `SELECT count(*) FROM domains`).Scan(&n)
	return n, mapPGError(err)
}

// ---- audit ----

type pgAudit struct{ pool *pgxpool.Pool }

func (r *pgAudit) Create(ctx context.Context, e *domain.AuditEvent) error {
	const q = `INSERT INTO audit_events (id, actor, action, target, ip, created_at) VALUES ($1,$2,$3,$4,$5,$6)`
	_, err := r.pool.Exec(ctx, q, e.ID, e.Actor, e.Action, e.Target, e.IP, e.CreatedAt)
	return mapPGError(err)
}

func (r *pgAudit) List(ctx context.Context, limit int) ([]domain.AuditEvent, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	rows, err := r.pool.Query(ctx, `SELECT id, actor, action, target, ip, created_at FROM audit_events ORDER BY created_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()
	out := make([]domain.AuditEvent, 0, limit)
	for rows.Next() {
		var e domain.AuditEvent
		if err := rows.Scan(&e.ID, &e.Actor, &e.Action, &e.Target, &e.IP, &e.CreatedAt); err != nil {
			return nil, mapPGError(err)
		}
		out = append(out, e)
	}
	return out, mapPGError(rows.Err())
}

func (r *pgAudit) Count(ctx context.Context) (int, error) {
	var n int
	err := r.pool.QueryRow(ctx, `SELECT count(*) FROM audit_events`).Scan(&n)
	return n, mapPGError(err)
}

// ---- sessions ----

type pgSessions struct{ pool *pgxpool.Pool }

func (r *pgSessions) Create(ctx context.Context, s *domain.Session) error {
	const q = `INSERT INTO sessions (id, user_id, token_hash, expires_at, created_at) VALUES ($1,$2,$3,$4,$5)`
	_, err := r.pool.Exec(ctx, q, s.ID, s.UserID, s.TokenHash, s.ExpiresAt, s.CreatedAt)
	return mapPGError(err)
}

func (r *pgSessions) GetByTokenHash(ctx context.Context, hash string) (*domain.Session, error) {
	var s domain.Session
	err := r.pool.QueryRow(ctx, `SELECT id, user_id, token_hash, expires_at, revoked_at, created_at FROM sessions WHERE token_hash=$1`, hash).
		Scan(&s.ID, &s.UserID, &s.TokenHash, &s.ExpiresAt, &s.RevokedAt, &s.CreatedAt)
	if err != nil {
		return nil, mapPGError(err)
	}
	return &s, nil
}

func (r *pgSessions) Revoke(ctx context.Context, id string, at time.Time) error {
	tag, err := r.pool.Exec(ctx, `UPDATE sessions SET revoked_at=$2 WHERE id=$1 AND revoked_at IS NULL`, id, at)
	if err != nil {
		return mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// ---- metrics ----

type pgMetrics struct{ pool *pgxpool.Pool }

func (r *pgMetrics) Create(ctx context.Context, m *domain.Metrics) error {
	const q = `INSERT INTO metric_samples (cpu_percent, mem_used_bytes, mem_total_bytes, disk_used_bytes, disk_total_bytes, net_rx_bytes, net_tx_bytes, created_at)
	           VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`
	_, err := r.pool.Exec(ctx, q, m.CPUPercent, int64(m.MemUsedBytes), int64(m.MemTotalBytes), int64(m.DiskUsedBytes), int64(m.DiskTotalBytes), int64(m.NetRxBytes), int64(m.NetTxBytes), m.Timestamp)
	return mapPGError(err)
}

func (r *pgMetrics) List(ctx context.Context, limit int) ([]domain.Metrics, error) {
	if limit <= 0 || limit > 1000 {
		limit = 60
	}
	rows, err := r.pool.Query(ctx, `SELECT cpu_percent, mem_used_bytes, mem_total_bytes, disk_used_bytes, disk_total_bytes, net_rx_bytes, net_tx_bytes, created_at
	                                FROM metric_samples ORDER BY created_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()
	out := make([]domain.Metrics, 0, limit)
	for rows.Next() {
		var m domain.Metrics
		var memUsed, memTotal, diskUsed, diskTotal, rx, tx int64
		if err := rows.Scan(&m.CPUPercent, &memUsed, &memTotal, &diskUsed, &diskTotal, &rx, &tx, &m.Timestamp); err != nil {
			return nil, mapPGError(err)
		}
		m.MemUsedBytes, m.MemTotalBytes = uint64(memUsed), uint64(memTotal)
		m.DiskUsedBytes, m.DiskTotalBytes = uint64(diskUsed), uint64(diskTotal)
		m.NetRxBytes, m.NetTxBytes = uint64(rx), uint64(tx)
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, mapPGError(err)
	}
	// reverse to chronological order
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}
