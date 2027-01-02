package repository

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/opsbay/opsbay/internal/domain"
)

// MemoryStore is a thread-safe in-memory Store used for tests, previews and
// local development when no PostgreSQL instance is available.
type MemoryStore struct {
	mu           sync.RWMutex
	users        map[string]*domain.User
	domains      map[string]*domain.Domain
	audit        []domain.AuditEvent
	sessions     map[string]*domain.Session
	metrics      []domain.Metrics
	certificates map[string]*domain.Certificate
	apiKeys      map[string]*domain.APIKey
	renewals     []domain.RenewalRecord
	cronJobs     map[string]*domain.CronJob
	cronRuns     []domain.CronRun
}

// NewMemoryStore returns an empty in-memory store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		users:        make(map[string]*domain.User),
		domains:      make(map[string]*domain.Domain),
		sessions:     make(map[string]*domain.Session),
		audit:        make([]domain.AuditEvent, 0, 64),
		metrics:      make([]domain.Metrics, 0, 256),
		certificates: make(map[string]*domain.Certificate),
		apiKeys:      make(map[string]*domain.APIKey),
		cronJobs:     make(map[string]*domain.CronJob),
	}
}

func (s *MemoryStore) Users() UserRepository               { return &memUsers{s} }
func (s *MemoryStore) Domains() DomainRepository           { return &memDomains{s} }
func (s *MemoryStore) Audit() AuditRepository              { return &memAudit{s} }
func (s *MemoryStore) Sessions() SessionRepository         { return &memSessions{s} }
func (s *MemoryStore) Metrics() MetricsRepository          { return &memMetrics{s} }
func (s *MemoryStore) Certificates() CertificateRepository { return &memCertificates{s} }
func (s *MemoryStore) APIKeys() APIKeyRepository           { return &memAPIKeys{s} }
func (s *MemoryStore) Renewals() RenewalRepository         { return &memRenewals{s} }
func (s *MemoryStore) Cron() CronRepository                { return &memCron{s} }
func (s *MemoryStore) Ping(context.Context) error          { return nil }
func (s *MemoryStore) Close() error                        { return nil }
func (s *MemoryStore) Kind() string                        { return "memory" }

// ---- users ----

type memUsers struct{ s *MemoryStore }

func (r *memUsers) Create(_ context.Context, u *domain.User) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	for _, existing := range r.s.users {
		if strings.EqualFold(existing.Username, u.Username) {
			return domain.ErrConflict
		}
		if strings.EqualFold(existing.Email, u.Email) {
			return domain.ErrConflict
		}
	}
	cp := *u
	r.s.users[cp.ID] = &cp
	return nil
}

func (r *memUsers) GetByID(_ context.Context, id string) (*domain.User, error) {
	r.s.mu.RLock()
	defer r.s.mu.RUnlock()
	u, ok := r.s.users[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	cp := *u
	return &cp, nil
}

func (r *memUsers) GetByUsername(_ context.Context, username string) (*domain.User, error) {
	r.s.mu.RLock()
	defer r.s.mu.RUnlock()
	for _, u := range r.s.users {
		if strings.EqualFold(u.Username, username) {
			cp := *u
			return &cp, nil
		}
	}
	return nil, domain.ErrNotFound
}

func (r *memUsers) List(_ context.Context) ([]domain.User, error) {
	r.s.mu.RLock()
	defer r.s.mu.RUnlock()
	out := make([]domain.User, 0, len(r.s.users))
	for _, u := range r.s.users {
		out = append(out, *u)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}

func (r *memUsers) Update(_ context.Context, u *domain.User) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	existing, ok := r.s.users[u.ID]
	if !ok {
		return domain.ErrNotFound
	}
	for id, other := range r.s.users {
		if id == u.ID {
			continue
		}
		if strings.EqualFold(other.Username, u.Username) {
			return domain.ErrConflict
		}
		if strings.EqualFold(other.Email, u.Email) {
			return domain.ErrConflict
		}
	}
	cp := *u
	if existing.CreatedAt.IsZero() {
		cp.CreatedAt = existing.CreatedAt
	}
	r.s.users[cp.ID] = &cp
	return nil
}

func (r *memUsers) Count(_ context.Context) (int, error) {
	r.s.mu.RLock()
	defer r.s.mu.RUnlock()
	return len(r.s.users), nil
}

// ---- domains ----

type memDomains struct{ s *MemoryStore }

func (r *memDomains) Create(_ context.Context, d *domain.Domain) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	for _, existing := range r.s.domains {
		if strings.EqualFold(existing.Name, d.Name) {
			return domain.ErrConflict
		}
	}
	cp := *d
	r.s.domains[cp.ID] = &cp
	return nil
}

func (r *memDomains) GetByID(_ context.Context, id string) (*domain.Domain, error) {
	r.s.mu.RLock()
	defer r.s.mu.RUnlock()
	d, ok := r.s.domains[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	cp := *d
	return &cp, nil
}

func (r *memDomains) GetByName(_ context.Context, name string) (*domain.Domain, error) {
	r.s.mu.RLock()
	defer r.s.mu.RUnlock()
	for _, d := range r.s.domains {
		if strings.EqualFold(d.Name, name) {
			cp := *d
			return &cp, nil
		}
	}
	return nil, domain.ErrNotFound
}

func (r *memDomains) List(_ context.Context) ([]domain.Domain, error) {
	r.s.mu.RLock()
	defer r.s.mu.RUnlock()
	out := make([]domain.Domain, 0, len(r.s.domains))
	for _, d := range r.s.domains {
		out = append(out, *d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (r *memDomains) Update(_ context.Context, d *domain.Domain) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	if _, ok := r.s.domains[d.ID]; !ok {
		return domain.ErrNotFound
	}
	for id, existing := range r.s.domains {
		if id != d.ID && strings.EqualFold(existing.Name, d.Name) {
			return domain.ErrConflict
		}
	}
	cp := *d
	r.s.domains[cp.ID] = &cp
	return nil
}

func (r *memDomains) Delete(_ context.Context, id string) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	if _, ok := r.s.domains[id]; !ok {
		return domain.ErrNotFound
	}
	delete(r.s.domains, id)
	return nil
}

func (r *memDomains) Count(_ context.Context) (int, error) {
	r.s.mu.RLock()
	defer r.s.mu.RUnlock()
	return len(r.s.domains), nil
}

// ---- audit ----

type memAudit struct{ s *MemoryStore }

func (r *memAudit) Create(_ context.Context, e *domain.AuditEvent) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	r.s.audit = append(r.s.audit, *e)
	return nil
}

// auditMatches applies the filter predicates shared by List and Count.
func auditMatches(e domain.AuditEvent, f AuditFilter) bool {
	if f.Actor != "" && !strings.EqualFold(e.Actor, f.Actor) {
		return false
	}
	if f.Action != "" && !strings.HasPrefix(strings.ToLower(e.Action), strings.ToLower(f.Action)) {
		return false
	}
	if f.Q != "" {
		q := strings.ToLower(f.Q)
		hay := strings.ToLower(e.Actor + " " + e.Action + " " + e.Target + " " + e.IP)
		if !strings.Contains(hay, q) {
			return false
		}
	}
	return true
}

// filteredAudit returns matching events newest-first. Caller holds the lock.
func (r *memAudit) filteredAudit(f AuditFilter) []domain.AuditEvent {
	out := make([]domain.AuditEvent, 0, len(r.s.audit))
	for _, e := range r.s.audit {
		if auditMatches(e, f) {
			out = append(out, e)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out
}

func (r *memAudit) List(_ context.Context, f AuditFilter) ([]domain.AuditEvent, error) {
	r.s.mu.RLock()
	defer r.s.mu.RUnlock()
	out := r.filteredAudit(f)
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
	if offset >= len(out) {
		return []domain.AuditEvent{}, nil
	}
	out = out[offset:]
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (r *memAudit) Count(_ context.Context, f AuditFilter) (int, error) {
	r.s.mu.RLock()
	defer r.s.mu.RUnlock()
	return len(r.filteredAudit(f)), nil
}

// ---- api keys ----

type memAPIKeys struct{ s *MemoryStore }

func cloneAPIKey(k *domain.APIKey) *domain.APIKey {
	cp := *k
	if k.LastUsedAt != nil {
		t := *k.LastUsedAt
		cp.LastUsedAt = &t
	}
	if k.ExpiresAt != nil {
		t := *k.ExpiresAt
		cp.ExpiresAt = &t
	}
	if k.RevokedAt != nil {
		t := *k.RevokedAt
		cp.RevokedAt = &t
	}
	return &cp
}

func (r *memAPIKeys) Create(_ context.Context, k *domain.APIKey) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	for _, existing := range r.s.apiKeys {
		if existing.KeyHash == k.KeyHash {
			return domain.ErrConflict
		}
	}
	r.s.apiKeys[k.ID] = cloneAPIKey(k)
	return nil
}

func (r *memAPIKeys) GetByID(_ context.Context, id string) (*domain.APIKey, error) {
	r.s.mu.RLock()
	defer r.s.mu.RUnlock()
	k, ok := r.s.apiKeys[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return cloneAPIKey(k), nil
}

func (r *memAPIKeys) GetByHash(_ context.Context, hash string) (*domain.APIKey, error) {
	r.s.mu.RLock()
	defer r.s.mu.RUnlock()
	for _, k := range r.s.apiKeys {
		if k.KeyHash == hash {
			return cloneAPIKey(k), nil
		}
	}
	return nil, domain.ErrNotFound
}

func (r *memAPIKeys) List(_ context.Context) ([]domain.APIKey, error) {
	r.s.mu.RLock()
	defer r.s.mu.RUnlock()
	out := make([]domain.APIKey, 0, len(r.s.apiKeys))
	for _, k := range r.s.apiKeys {
		out = append(out, *cloneAPIKey(k))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

func (r *memAPIKeys) ListByUser(_ context.Context, userID string) ([]domain.APIKey, error) {
	all, _ := r.List(context.Background())
	out := make([]domain.APIKey, 0, len(all))
	for _, k := range all {
		if k.UserID == userID {
			out = append(out, k)
		}
	}
	return out, nil
}

func (r *memAPIKeys) Touch(_ context.Context, id string, at time.Time) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	k, ok := r.s.apiKeys[id]
	if !ok {
		return domain.ErrNotFound
	}
	t := at
	k.LastUsedAt = &t
	return nil
}

func (r *memAPIKeys) Revoke(_ context.Context, id string, at time.Time) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	k, ok := r.s.apiKeys[id]
	if !ok {
		return domain.ErrNotFound
	}
	if k.RevokedAt == nil {
		t := at
		k.RevokedAt = &t
	}
	return nil
}

func (r *memAPIKeys) Count(_ context.Context) (int, error) {
	r.s.mu.RLock()
	defer r.s.mu.RUnlock()
	return len(r.s.apiKeys), nil
}

// ---- sessions ----

type memSessions struct{ s *MemoryStore }

func (r *memSessions) Create(_ context.Context, s *domain.Session) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	cp := *s
	r.s.sessions[cp.ID] = &cp
	return nil
}

func (r *memSessions) GetByTokenHash(_ context.Context, hash string) (*domain.Session, error) {
	r.s.mu.RLock()
	defer r.s.mu.RUnlock()
	for _, s := range r.s.sessions {
		if s.TokenHash == hash {
			cp := *s
			return &cp, nil
		}
	}
	return nil, domain.ErrNotFound
}

func (r *memSessions) Revoke(_ context.Context, id string, at time.Time) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	s, ok := r.s.sessions[id]
	if !ok {
		return domain.ErrNotFound
	}
	t := at
	s.RevokedAt = &t
	return nil
}

// ---- metrics ----

type memMetrics struct{ s *MemoryStore }

func (r *memMetrics) Create(_ context.Context, m *domain.Metrics) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	r.s.metrics = append(r.s.metrics, *m)
	if len(r.s.metrics) > 2000 {
		r.s.metrics = r.s.metrics[len(r.s.metrics)-2000:]
	}
	return nil
}

func (r *memMetrics) List(_ context.Context, limit int) ([]domain.Metrics, error) {
	r.s.mu.RLock()
	defer r.s.mu.RUnlock()
	out := make([]domain.Metrics, len(r.s.metrics))
	copy(out, r.s.metrics)
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out, nil
}

// ---- certificates ----

type memCertificates struct{ s *MemoryStore }

func cloneCert(c *domain.Certificate) *domain.Certificate {
	cp := *c
	cp.SANs = append([]string(nil), c.SANs...)
	return &cp
}

func (r *memCertificates) Create(_ context.Context, c *domain.Certificate) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	for _, existing := range r.s.certificates {
		if existing.Fingerprint == c.Fingerprint {
			return domain.ErrConflict
		}
	}
	r.s.certificates[c.ID] = cloneCert(c)
	return nil
}

func (r *memCertificates) GetByID(_ context.Context, id string) (*domain.Certificate, error) {
	r.s.mu.RLock()
	defer r.s.mu.RUnlock()
	c, ok := r.s.certificates[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return cloneCert(c), nil
}

func (r *memCertificates) GetByFingerprint(_ context.Context, fp string) (*domain.Certificate, error) {
	r.s.mu.RLock()
	defer r.s.mu.RUnlock()
	for _, c := range r.s.certificates {
		if c.Fingerprint == fp {
			return cloneCert(c), nil
		}
	}
	return nil, domain.ErrNotFound
}

func (r *memCertificates) List(_ context.Context, filter CertificateFilter) ([]domain.Certificate, error) {
	r.s.mu.RLock()
	defer r.s.mu.RUnlock()
	out := make([]domain.Certificate, 0, len(r.s.certificates))
	for _, c := range r.s.certificates {
		if filter.Status != "" && c.Status != filter.Status {
			continue
		}
		if filter.DomainID != "" && c.DomainID != filter.DomainID {
			continue
		}
		out = append(out, *cloneCert(c))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].NotAfter.Equal(out[j].NotAfter) {
			return out[i].CommonName < out[j].CommonName
		}
		return out[i].NotAfter.Before(out[j].NotAfter)
	})
	return out, nil
}

func (r *memCertificates) Update(_ context.Context, c *domain.Certificate) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	if _, ok := r.s.certificates[c.ID]; !ok {
		return domain.ErrNotFound
	}
	for id, existing := range r.s.certificates {
		if id != c.ID && existing.Fingerprint == c.Fingerprint {
			return domain.ErrConflict
		}
	}
	r.s.certificates[c.ID] = cloneCert(c)
	return nil
}

func (r *memCertificates) Delete(_ context.Context, id string) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	if _, ok := r.s.certificates[id]; !ok {
		return domain.ErrNotFound
	}
	delete(r.s.certificates, id)
	return nil
}

func (r *memCertificates) Count(_ context.Context) (int, error) {
	r.s.mu.RLock()
	defer r.s.mu.RUnlock()
	return len(r.s.certificates), nil
}

// ---- certificate renewals ----

type memRenewals struct{ s *MemoryStore }

func (r *memRenewals) Create(_ context.Context, rec *domain.RenewalRecord) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	r.s.renewals = append(r.s.renewals, *rec)
	return nil
}

// renewalMatches applies the filter predicates shared by List and Count.
func renewalMatches(rec *domain.RenewalRecord, f RenewalFilter) bool {
	if f.CertificateID != "" && rec.CertificateID != f.CertificateID {
		return false
	}
	if f.Outcome != "" && rec.Outcome != f.Outcome {
		return false
	}
	return true
}

func (r *memRenewals) List(_ context.Context, f RenewalFilter) ([]domain.RenewalRecord, error) {
	r.s.mu.RLock()
	defer r.s.mu.RUnlock()
	matched := make([]domain.RenewalRecord, 0, len(r.s.renewals))
	for i := range r.s.renewals {
		if renewalMatches(&r.s.renewals[i], f) {
			matched = append(matched, r.s.renewals[i])
		}
	}
	// Newest first; ties broken by insertion order (later index wins).
	sort.SliceStable(matched, func(i, j int) bool {
		return matched[i].CreatedAt.After(matched[j].CreatedAt)
	})
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}
	if offset >= len(matched) {
		return []domain.RenewalRecord{}, nil
	}
	end := offset + limit
	if end > len(matched) {
		end = len(matched)
	}
	out := make([]domain.RenewalRecord, end-offset)
	copy(out, matched[offset:end])
	return out, nil
}

func (r *memRenewals) Count(_ context.Context, f RenewalFilter) (int, error) {
	r.s.mu.RLock()
	defer r.s.mu.RUnlock()
	n := 0
	for i := range r.s.renewals {
		if renewalMatches(&r.s.renewals[i], f) {
			n++
		}
	}
	return n, nil
}

// ---- cron jobs & runs ----

type memCron struct{ s *MemoryStore }

func (r *memCron) CreateJob(_ context.Context, j *domain.CronJob) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	for _, existing := range r.s.cronJobs {
		if strings.EqualFold(existing.Name, j.Name) {
			return domain.ErrConflict
		}
	}
	cp := *j
	r.s.cronJobs[cp.ID] = &cp
	return nil
}

func (r *memCron) GetJob(_ context.Context, id string) (*domain.CronJob, error) {
	r.s.mu.RLock()
	defer r.s.mu.RUnlock()
	j, ok := r.s.cronJobs[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	cp := *j
	return &cp, nil
}

func (r *memCron) GetJobByName(_ context.Context, name string) (*domain.CronJob, error) {
	r.s.mu.RLock()
	defer r.s.mu.RUnlock()
	for _, j := range r.s.cronJobs {
		if strings.EqualFold(j.Name, name) {
			cp := *j
			return &cp, nil
		}
	}
	return nil, domain.ErrNotFound
}

func (r *memCron) ListJobs(_ context.Context) ([]domain.CronJob, error) {
	r.s.mu.RLock()
	defer r.s.mu.RUnlock()
	out := make([]domain.CronJob, 0, len(r.s.cronJobs))
	for _, j := range r.s.cronJobs {
		out = append(out, *j)
	}
	sort.Slice(out, func(i, k int) bool {
		a, b := strings.ToLower(out[i].Name), strings.ToLower(out[k].Name)
		if a == b {
			return out[i].ID < out[k].ID
		}
		return a < b
	})
	return out, nil
}

func (r *memCron) UpdateJob(_ context.Context, j *domain.CronJob) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	if _, ok := r.s.cronJobs[j.ID]; !ok {
		return domain.ErrNotFound
	}
	for id, existing := range r.s.cronJobs {
		if id != j.ID && strings.EqualFold(existing.Name, j.Name) {
			return domain.ErrConflict
		}
	}
	cp := *j
	r.s.cronJobs[cp.ID] = &cp
	return nil
}

func (r *memCron) DeleteJob(_ context.Context, id string) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	if _, ok := r.s.cronJobs[id]; !ok {
		return domain.ErrNotFound
	}
	delete(r.s.cronJobs, id)
	// Cascade: drop the job's run history.
	kept := r.s.cronRuns[:0]
	for _, run := range r.s.cronRuns {
		if run.JobID != id {
			kept = append(kept, run)
		}
	}
	r.s.cronRuns = kept
	return nil
}

func (r *memCron) CreateRun(_ context.Context, run *domain.CronRun) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	r.s.cronRuns = append(r.s.cronRuns, *run)
	return nil
}

func (r *memCron) GetRun(_ context.Context, id string) (*domain.CronRun, error) {
	r.s.mu.RLock()
	defer r.s.mu.RUnlock()
	for i := range r.s.cronRuns {
		if r.s.cronRuns[i].ID == id {
			cp := r.s.cronRuns[i]
			return &cp, nil
		}
	}
	return nil, domain.ErrNotFound
}

// cronRunMatches applies the filter predicates shared by ListRuns and CountRuns.
func cronRunMatches(run *domain.CronRun, f CronRunFilter) bool {
	if f.JobID != "" && run.JobID != f.JobID {
		return false
	}
	if f.Status != "" && run.Status != f.Status {
		return false
	}
	return true
}

func (r *memCron) ListRuns(_ context.Context, f CronRunFilter) ([]domain.CronRun, error) {
	r.s.mu.RLock()
	defer r.s.mu.RUnlock()
	matched := make([]domain.CronRun, 0, len(r.s.cronRuns))
	for i := range r.s.cronRuns {
		if cronRunMatches(&r.s.cronRuns[i], f) {
			matched = append(matched, r.s.cronRuns[i])
		}
	}
	sort.SliceStable(matched, func(i, j int) bool {
		return matched[i].StartedAt.After(matched[j].StartedAt)
	})
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}
	if offset >= len(matched) {
		return []domain.CronRun{}, nil
	}
	end := offset + limit
	if end > len(matched) {
		end = len(matched)
	}
	out := make([]domain.CronRun, end-offset)
	copy(out, matched[offset:end])
	return out, nil
}

func (r *memCron) CountRuns(_ context.Context, f CronRunFilter) (int, error) {
	r.s.mu.RLock()
	defer r.s.mu.RUnlock()
	n := 0
	for i := range r.s.cronRuns {
		if cronRunMatches(&r.s.cronRuns[i], f) {
			n++
		}
	}
	return n, nil
}
