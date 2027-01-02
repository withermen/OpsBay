package repository

import (
	"context"
	"errors"
	"fmt"
	"strings"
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
func (s *PostgresStore) Certificates() CertificateRepository {
	return &pgCertificates{s.pool}
}
func (s *PostgresStore) APIKeys() APIKeyRepository { return &pgAPIKeys{s.pool} }
func (s *PostgresStore) Renewals() RenewalRepository {
	return &pgRenewals{s.pool}
}
func (s *PostgresStore) Cron() CronRepository { return &pgCron{s.pool} }
func (s *PostgresStore) Kind() string         { return "postgres" }
func (s *PostgresStore) Close() error         { s.pool.Close(); return nil }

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

// userColumns is the canonical projection for the users table.
const userColumns = `id, username, email, password_hash, role, created_at, updated_at,
	totp_enabled, totp_secret, totp_pending_secret, recovery_code_hashes`

func scanUser(row pgx.Row) (*domain.User, error) {
	var u domain.User
	err := row.Scan(&u.ID, &u.Username, &u.Email, &u.PasswordHash, &u.Role, &u.CreatedAt, &u.UpdatedAt,
		&u.TOTPEnabled, &u.TOTPSecret, &u.TOTPPendingSecret, &u.RecoveryCodeHashes)
	if err != nil {
		return nil, mapPGError(err)
	}
	return &u, nil
}

func (r *pgUsers) Create(ctx context.Context, u *domain.User) error {
	const q = `INSERT INTO users (id, username, email, password_hash, role, created_at, updated_at,
	                             totp_enabled, totp_secret, totp_pending_secret, recovery_code_hashes)
	           VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`
	_, err := r.pool.Exec(ctx, q, u.ID, u.Username, u.Email, u.PasswordHash, u.Role, u.CreatedAt, u.UpdatedAt,
		u.TOTPEnabled, u.TOTPSecret, u.TOTPPendingSecret, u.RecoveryCodeHashes)
	return mapPGError(err)
}

func (r *pgUsers) Update(ctx context.Context, u *domain.User) error {
	const q = `UPDATE users SET username=$2, email=$3, password_hash=$4, role=$5, updated_at=$6,
	               totp_enabled=$7, totp_secret=$8, totp_pending_secret=$9, recovery_code_hashes=$10
	           WHERE id=$1`
	tag, err := r.pool.Exec(ctx, q, u.ID, u.Username, u.Email, u.PasswordHash, u.Role, u.UpdatedAt,
		u.TOTPEnabled, u.TOTPSecret, u.TOTPPendingSecret, u.RecoveryCodeHashes)
	if err != nil {
		return mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *pgUsers) GetByID(ctx context.Context, id string) (*domain.User, error) {
	return scanUser(r.pool.QueryRow(ctx, `SELECT `+userColumns+` FROM users WHERE id=$1`, id))
}

func (r *pgUsers) GetByUsername(ctx context.Context, username string) (*domain.User, error) {
	return scanUser(r.pool.QueryRow(ctx, `SELECT `+userColumns+` FROM users WHERE lower(username)=lower($1)`, username))
}

func (r *pgUsers) List(ctx context.Context) ([]domain.User, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+userColumns+` FROM users ORDER BY created_at ASC`)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()
	out := make([]domain.User, 0, 8)
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *u)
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

// auditWhere builds the shared WHERE clause for audit queries.
func auditWhere(f AuditFilter) (string, []any) {
	clauses := make([]string, 0, 3)
	args := make([]any, 0, 3)
	add := func(clause string, val any) {
		args = append(args, val)
		clauses = append(clauses, fmt.Sprintf(clause, len(args)))
	}
	if f.Actor != "" {
		add("lower(actor) = lower($%d)", f.Actor)
	}
	if f.Action != "" {
		add("action ILIKE $%d", escapeLike(f.Action)+"%")
	}
	if f.Q != "" {
		args = append(args, "%"+escapeLike(f.Q)+"%")
		n := len(args)
		clauses = append(clauses, fmt.Sprintf(
			"(actor ILIKE $%d OR action ILIKE $%d OR target ILIKE $%d OR ip ILIKE $%d)", n, n, n, n))
	}
	if len(clauses) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(clauses, " AND "), args
}

// escapeLike escapes LIKE wildcards so user input matches literally.
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(s)
}

func (r *pgAudit) List(ctx context.Context, f AuditFilter) ([]domain.AuditEvent, error) {
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}
	where, args := auditWhere(f)
	args = append(args, limit, offset)
	q := fmt.Sprintf(`SELECT id, actor, action, target, ip, created_at FROM audit_events%s
	                  ORDER BY created_at DESC LIMIT $%d OFFSET $%d`, where, len(args)-1, len(args))
	rows, err := r.pool.Query(ctx, q, args...)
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

func (r *pgAudit) Count(ctx context.Context, f AuditFilter) (int, error) {
	where, args := auditWhere(f)
	var n int
	err := r.pool.QueryRow(ctx, `SELECT count(*) FROM audit_events`+where, args...).Scan(&n)
	return n, mapPGError(err)
}

// ---- api keys ----

type pgAPIKeys struct{ pool *pgxpool.Pool }

const apiKeyColumns = `id, name, prefix, key_hash, user_id, username, role, created_at,
	last_used_at, expires_at, revoked_at`

func scanAPIKey(row pgx.Row) (*domain.APIKey, error) {
	var k domain.APIKey
	err := row.Scan(&k.ID, &k.Name, &k.Prefix, &k.KeyHash, &k.UserID, &k.Username, &k.Role,
		&k.CreatedAt, &k.LastUsedAt, &k.ExpiresAt, &k.RevokedAt)
	if err != nil {
		return nil, mapPGError(err)
	}
	return &k, nil
}

func (r *pgAPIKeys) Create(ctx context.Context, k *domain.APIKey) error {
	const q = `INSERT INTO api_keys (` + apiKeyColumns + `)
	           VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`
	_, err := r.pool.Exec(ctx, q, k.ID, k.Name, k.Prefix, k.KeyHash, k.UserID, k.Username, k.Role,
		k.CreatedAt, k.LastUsedAt, k.ExpiresAt, k.RevokedAt)
	return mapPGError(err)
}

func (r *pgAPIKeys) GetByID(ctx context.Context, id string) (*domain.APIKey, error) {
	return scanAPIKey(r.pool.QueryRow(ctx, `SELECT `+apiKeyColumns+` FROM api_keys WHERE id=$1`, id))
}

func (r *pgAPIKeys) GetByHash(ctx context.Context, hash string) (*domain.APIKey, error) {
	return scanAPIKey(r.pool.QueryRow(ctx, `SELECT `+apiKeyColumns+` FROM api_keys WHERE key_hash=$1`, hash))
}

func (r *pgAPIKeys) List(ctx context.Context) ([]domain.APIKey, error) {
	return r.list(ctx, `SELECT `+apiKeyColumns+` FROM api_keys ORDER BY created_at DESC`)
}

func (r *pgAPIKeys) ListByUser(ctx context.Context, userID string) ([]domain.APIKey, error) {
	return r.list(ctx, `SELECT `+apiKeyColumns+` FROM api_keys WHERE user_id=$1 ORDER BY created_at DESC`, userID)
}

func (r *pgAPIKeys) list(ctx context.Context, q string, args ...any) ([]domain.APIKey, error) {
	rows, err := r.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()
	out := make([]domain.APIKey, 0, 8)
	for rows.Next() {
		k, err := scanAPIKey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *k)
	}
	return out, mapPGError(rows.Err())
}

func (r *pgAPIKeys) Touch(ctx context.Context, id string, at time.Time) error {
	_, err := r.pool.Exec(ctx, `UPDATE api_keys SET last_used_at=$2 WHERE id=$1`, id, at)
	return mapPGError(err)
}

func (r *pgAPIKeys) Revoke(ctx context.Context, id string, at time.Time) error {
	tag, err := r.pool.Exec(ctx, `UPDATE api_keys SET revoked_at=$2 WHERE id=$1 AND revoked_at IS NULL`, id, at)
	if err != nil {
		return mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		// Either missing or already revoked — distinguish for the caller.
		if _, gerr := r.GetByID(ctx, id); gerr != nil {
			return gerr
		}
	}
	return nil
}

func (r *pgAPIKeys) Count(ctx context.Context) (int, error) {
	var n int
	err := r.pool.QueryRow(ctx, `SELECT count(*) FROM api_keys`).Scan(&n)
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

// ---- certificates ----

type pgCertificates struct{ pool *pgxpool.Pool }

const certColumns = `id, domain_id, common_name, sans, issuer, serial, key_type, fingerprint,
	cert_pem, key_pem, not_before, not_after, status, source, auto_renew, created_at, updated_at`

func (r *pgCertificates) Create(ctx context.Context, c *domain.Certificate) error {
	const q = `INSERT INTO certificates (id, domain_id, common_name, sans, issuer, serial, key_type,
	               fingerprint, cert_pem, key_pem, not_before, not_after, status, source, auto_renew,
	               created_at, updated_at)
	           VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)`
	_, err := r.pool.Exec(ctx, q, c.ID, c.DomainID, c.CommonName, c.SANs, c.Issuer, c.Serial, c.KeyType,
		c.Fingerprint, c.CertPEM, c.KeyPEM, c.NotBefore, c.NotAfter, c.Status, c.Source, c.AutoRenew,
		c.CreatedAt, c.UpdatedAt)
	return mapPGError(err)
}

func (r *pgCertificates) GetByID(ctx context.Context, id string) (*domain.Certificate, error) {
	return r.scanOne(ctx, `SELECT `+certColumns+` FROM certificates WHERE id=$1`, id)
}

func (r *pgCertificates) GetByFingerprint(ctx context.Context, fp string) (*domain.Certificate, error) {
	return r.scanOne(ctx, `SELECT `+certColumns+` FROM certificates WHERE fingerprint=$1`, fp)
}

func (r *pgCertificates) scanOne(ctx context.Context, q string, args ...any) (*domain.Certificate, error) {
	row := r.pool.QueryRow(ctx, q, args...)
	c, err := scanCert(row)
	if err != nil {
		return nil, mapPGError(err)
	}
	return c, nil
}

func scanCert(row pgx.Row) (*domain.Certificate, error) {
	var c domain.Certificate
	err := row.Scan(&c.ID, &c.DomainID, &c.CommonName, &c.SANs, &c.Issuer, &c.Serial, &c.KeyType,
		&c.Fingerprint, &c.CertPEM, &c.KeyPEM, &c.NotBefore, &c.NotAfter, &c.Status, &c.Source,
		&c.AutoRenew, &c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		return nil, err
	}
	if c.SANs == nil {
		c.SANs = []string{}
	}
	return &c, nil
}

func (r *pgCertificates) List(ctx context.Context, filter CertificateFilter) ([]domain.Certificate, error) {
	q := `SELECT ` + certColumns + ` FROM certificates WHERE 1=1`
	args := make([]any, 0, 2)
	if filter.Status != "" {
		args = append(args, filter.Status)
		q += fmt.Sprintf(" AND status=$%d", len(args))
	}
	if filter.DomainID != "" {
		args = append(args, filter.DomainID)
		q += fmt.Sprintf(" AND domain_id=$%d", len(args))
	}
	q += " ORDER BY not_after ASC, common_name ASC"
	rows, err := r.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()
	out := make([]domain.Certificate, 0, 8)
	for rows.Next() {
		c, err := scanCert(rows)
		if err != nil {
			return nil, mapPGError(err)
		}
		out = append(out, *c)
	}
	return out, mapPGError(rows.Err())
}

func (r *pgCertificates) Update(ctx context.Context, c *domain.Certificate) error {
	const q = `UPDATE certificates SET domain_id=$2, common_name=$3, sans=$4, issuer=$5, serial=$6,
	               key_type=$7, fingerprint=$8, cert_pem=$9, key_pem=$10, not_before=$11, not_after=$12,
	               status=$13, source=$14, auto_renew=$15, updated_at=$16
	           WHERE id=$1`
	tag, err := r.pool.Exec(ctx, q, c.ID, c.DomainID, c.CommonName, c.SANs, c.Issuer, c.Serial,
		c.KeyType, c.Fingerprint, c.CertPEM, c.KeyPEM, c.NotBefore, c.NotAfter, c.Status, c.Source,
		c.AutoRenew, c.UpdatedAt)
	if err != nil {
		return mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *pgCertificates) Delete(ctx context.Context, id string) error {
	tag, err := r.pool.Exec(ctx, `DELETE FROM certificates WHERE id=$1`, id)
	if err != nil {
		return mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *pgCertificates) Count(ctx context.Context) (int, error) {
	var n int
	err := r.pool.QueryRow(ctx, `SELECT count(*) FROM certificates`).Scan(&n)
	return n, mapPGError(err)
}

// ---- certificate renewals ----

type pgRenewals struct{ pool *pgxpool.Pool }

const renewalColumns = `id, certificate_id, common_name, source, trigger, outcome, message,
	not_before, not_after, days_added, actor, created_at`

func scanRenewal(row pgx.Row) (*domain.RenewalRecord, error) {
	var r domain.RenewalRecord
	err := row.Scan(&r.ID, &r.CertificateID, &r.CommonName, &r.Source, &r.Trigger, &r.Outcome,
		&r.Message, &r.NotBefore, &r.NotAfter, &r.DaysAdded, &r.Actor, &r.CreatedAt)
	if err != nil {
		return nil, mapPGError(err)
	}
	return &r, nil
}

func (r *pgRenewals) Create(ctx context.Context, rec *domain.RenewalRecord) error {
	const q = `INSERT INTO certificate_renewals (` + renewalColumns + `)
	           VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`
	_, err := r.pool.Exec(ctx, q, rec.ID, rec.CertificateID, rec.CommonName, rec.Source, rec.Trigger,
		rec.Outcome, rec.Message, rec.NotBefore, rec.NotAfter, rec.DaysAdded, rec.Actor, rec.CreatedAt)
	return mapPGError(err)
}

func renewalWhere(f RenewalFilter) (string, []any) {
	where := " WHERE 1=1"
	args := make([]any, 0, 3)
	if f.CertificateID != "" {
		args = append(args, f.CertificateID)
		where += fmt.Sprintf(" AND certificate_id=$%d", len(args))
	}
	if f.Outcome != "" {
		args = append(args, f.Outcome)
		where += fmt.Sprintf(" AND outcome=$%d", len(args))
	}
	return where, args
}

func (r *pgRenewals) List(ctx context.Context, f RenewalFilter) ([]domain.RenewalRecord, error) {
	where, args := renewalWhere(f)
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}
	args = append(args, limit, offset)
	q := `SELECT ` + renewalColumns + ` FROM certificate_renewals` + where +
		fmt.Sprintf(" ORDER BY created_at DESC, id DESC LIMIT $%d OFFSET $%d", len(args)-1, len(args))
	rows, err := r.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()
	out := make([]domain.RenewalRecord, 0, limit)
	for rows.Next() {
		rec, err := scanRenewal(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *rec)
	}
	return out, mapPGError(rows.Err())
}

func (r *pgRenewals) Count(ctx context.Context, f RenewalFilter) (int, error) {
	where, args := renewalWhere(f)
	var n int
	err := r.pool.QueryRow(ctx, `SELECT count(*) FROM certificate_renewals`+where, args...).Scan(&n)
	return n, mapPGError(err)
}

// ---- cron jobs & runs ----

type pgCron struct{ pool *pgxpool.Pool }

const cronJobColumns = `id, name, description, schedule, command, working_dir, timeout_seconds,
	enabled, created_by, created_at, updated_at, last_run_at, last_status, last_duration_ms,
	run_count, fail_count`

func scanCronJob(row pgx.Row) (*domain.CronJob, error) {
	var j domain.CronJob
	err := row.Scan(&j.ID, &j.Name, &j.Description, &j.Schedule, &j.Command, &j.WorkingDir,
		&j.TimeoutSeconds, &j.Enabled, &j.CreatedBy, &j.CreatedAt, &j.UpdatedAt, &j.LastRunAt,
		&j.LastStatus, &j.LastDurationMs, &j.RunCount, &j.FailCount)
	if err != nil {
		return nil, mapPGError(err)
	}
	return &j, nil
}

func (r *pgCron) CreateJob(ctx context.Context, j *domain.CronJob) error {
	const q = `INSERT INTO cron_jobs (` + cronJobColumns + `)
	           VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`
	_, err := r.pool.Exec(ctx, q, j.ID, j.Name, j.Description, j.Schedule, j.Command, j.WorkingDir,
		j.TimeoutSeconds, j.Enabled, j.CreatedBy, j.CreatedAt, j.UpdatedAt, j.LastRunAt,
		j.LastStatus, j.LastDurationMs, j.RunCount, j.FailCount)
	return mapPGError(err)
}

func (r *pgCron) GetJob(ctx context.Context, id string) (*domain.CronJob, error) {
	q := `SELECT ` + cronJobColumns + ` FROM cron_jobs WHERE id=$1`
	return scanCronJob(r.pool.QueryRow(ctx, q, id))
}

func (r *pgCron) GetJobByName(ctx context.Context, name string) (*domain.CronJob, error) {
	q := `SELECT ` + cronJobColumns + ` FROM cron_jobs WHERE lower(name)=lower($1)`
	return scanCronJob(r.pool.QueryRow(ctx, q, name))
}

func (r *pgCron) ListJobs(ctx context.Context) ([]domain.CronJob, error) {
	q := `SELECT ` + cronJobColumns + ` FROM cron_jobs ORDER BY lower(name), id`
	rows, err := r.pool.Query(ctx, q)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()
	out := make([]domain.CronJob, 0, 16)
	for rows.Next() {
		j, err := scanCronJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *j)
	}
	return out, mapPGError(rows.Err())
}

func (r *pgCron) UpdateJob(ctx context.Context, j *domain.CronJob) error {
	const q = `UPDATE cron_jobs SET name=$2, description=$3, schedule=$4, command=$5,
	           working_dir=$6, timeout_seconds=$7, enabled=$8, updated_at=$9, last_run_at=$10,
	           last_status=$11, last_duration_ms=$12, run_count=$13, fail_count=$14
	           WHERE id=$1`
	tag, err := r.pool.Exec(ctx, q, j.ID, j.Name, j.Description, j.Schedule, j.Command,
		j.WorkingDir, j.TimeoutSeconds, j.Enabled, j.UpdatedAt, j.LastRunAt, j.LastStatus,
		j.LastDurationMs, j.RunCount, j.FailCount)
	if err != nil {
		return mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *pgCron) DeleteJob(ctx context.Context, id string) error {
	tag, err := r.pool.Exec(ctx, `DELETE FROM cron_jobs WHERE id=$1`, id)
	if err != nil {
		return mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

const cronRunColumns = `id, job_id, job_name, trigger, status, exit_code, started_at,
	finished_at, duration_ms, stdout, stderr, truncated, actor`

func scanCronRun(row pgx.Row) (*domain.CronRun, error) {
	var run domain.CronRun
	err := row.Scan(&run.ID, &run.JobID, &run.JobName, &run.Trigger, &run.Status, &run.ExitCode,
		&run.StartedAt, &run.FinishedAt, &run.DurationMs, &run.Stdout, &run.Stderr,
		&run.Truncated, &run.Actor)
	if err != nil {
		return nil, mapPGError(err)
	}
	return &run, nil
}

func (r *pgCron) CreateRun(ctx context.Context, run *domain.CronRun) error {
	const q = `INSERT INTO cron_runs (` + cronRunColumns + `)
	           VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`
	_, err := r.pool.Exec(ctx, q, run.ID, run.JobID, run.JobName, run.Trigger, run.Status,
		run.ExitCode, run.StartedAt, run.FinishedAt, run.DurationMs, run.Stdout, run.Stderr,
		run.Truncated, run.Actor)
	return mapPGError(err)
}

func (r *pgCron) GetRun(ctx context.Context, id string) (*domain.CronRun, error) {
	q := `SELECT ` + cronRunColumns + ` FROM cron_runs WHERE id=$1`
	return scanCronRun(r.pool.QueryRow(ctx, q, id))
}

func cronRunWhere(f CronRunFilter) (string, []any) {
	where := " WHERE 1=1"
	args := make([]any, 0, 3)
	if f.JobID != "" {
		args = append(args, f.JobID)
		where += fmt.Sprintf(" AND job_id=$%d", len(args))
	}
	if f.Status != "" {
		args = append(args, f.Status)
		where += fmt.Sprintf(" AND status=$%d", len(args))
	}
	return where, args
}

func (r *pgCron) ListRuns(ctx context.Context, f CronRunFilter) ([]domain.CronRun, error) {
	where, args := cronRunWhere(f)
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}
	args = append(args, limit, offset)
	q := `SELECT ` + cronRunColumns + ` FROM cron_runs` + where +
		fmt.Sprintf(" ORDER BY started_at DESC, id DESC LIMIT $%d OFFSET $%d", len(args)-1, len(args))
	rows, err := r.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()
	out := make([]domain.CronRun, 0, limit)
	for rows.Next() {
		run, err := scanCronRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *run)
	}
	return out, mapPGError(rows.Err())
}

func (r *pgCron) CountRuns(ctx context.Context, f CronRunFilter) (int, error) {
	where, args := cronRunWhere(f)
	var n int
	err := r.pool.QueryRow(ctx, `SELECT count(*) FROM cron_runs`+where, args...).Scan(&n)
	return n, mapPGError(err)
}
