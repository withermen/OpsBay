package domain

import (
	"fmt"
	"time"
)

// Renewal outcomes recorded for every renewal attempt.
const (
	RenewalOutcomeSuccess = "success"
	RenewalOutcomeFailed  = "failed"
	RenewalOutcomeSkipped = "skipped"
)

// Renewal triggers describe what initiated a renewal attempt.
const (
	RenewalTriggerScheduler = "scheduler"
	RenewalTriggerManual    = "manual"
	RenewalTriggerAPI       = "api"
)

// RenewalWindowDays is the default number of days before not_after at which a
// certificate becomes eligible for automatic renewal.
const RenewalWindowDays = 30

// RenewalRecord is one entry in a certificate's renewal history. It is
// append-only: every sweep, manual renewal or skipped certificate produces a
// row so operators can audit exactly what the scheduler did.
type RenewalRecord struct {
	ID            string    `json:"id"`
	CertificateID string    `json:"certificate_id"`
	CommonName    string    `json:"common_name"`
	Source        string    `json:"source"`
	Trigger       string    `json:"trigger"`
	Outcome       string    `json:"outcome"`
	Message       string    `json:"message"`
	NotBefore     time.Time `json:"not_before"`
	NotAfter      time.Time `json:"not_after"`
	DaysAdded     int       `json:"days_added"`
	Actor         string    `json:"actor"`
	CreatedAt     time.Time `json:"created_at"`
}

// RenewalSummary aggregates the result of one renewal sweep.
type RenewalSummary struct {
	RanAt      time.Time       `json:"ran_at"`
	WindowDays int             `json:"window_days"`
	Scanned    int             `json:"scanned"`
	Renewed    int             `json:"renewed"`
	Failed     int             `json:"failed"`
	Skipped    int             `json:"skipped"`
	Items      []RenewalRecord `json:"items"`
}

// ValidateRenewalOutcome checks a renewal outcome filter value.
func ValidateRenewalOutcome(s string) error {
	switch s {
	case RenewalOutcomeSuccess, RenewalOutcomeFailed, RenewalOutcomeSkipped:
		return nil
	default:
		return fmt.Errorf("%w: unknown renewal outcome %q", ErrInvalid, s)
	}
}

// ValidateRenewalTrigger checks a renewal trigger value.
func ValidateRenewalTrigger(s string) error {
	switch s {
	case RenewalTriggerScheduler, RenewalTriggerManual, RenewalTriggerAPI:
		return nil
	default:
		return fmt.Errorf("%w: unknown renewal trigger %q", ErrInvalid, s)
	}
}

// Renewable reports whether a certificate source can be re-issued by OpsBay.
// Imported certificates carry operator-managed keys and are never touched.
func Renewable(source string) bool {
	return source == CertSourceSelfSigned || source == CertSourceACME
}

// DueForRenewal reports whether a certificate should be renewed when the
// renewal window is windowDays. A certificate is due when it is renewable,
// auto_renew is enabled and it has fewer than windowDays of validity left.
func (c *Certificate) DueForRenewal(windowDays int) bool {
	if !c.AutoRenew || !Renewable(c.Source) {
		return false
	}
	if windowDays <= 0 {
		windowDays = RenewalWindowDays
	}
	return c.DaysLeft <= windowDays
}
