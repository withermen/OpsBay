package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/opsbay/opsbay/internal/auth"
	"github.com/opsbay/opsbay/internal/domain"
)

// Two-factor authentication (TOTP) errors surfaced to the API layer.
var (
	// ErrTOTPRequired signals that the account has 2FA enabled and the login
	// request carried no code.
	ErrTOTPRequired = errors.New("totp required")
	// ErrInvalidTOTP signals a wrong or expired authenticator code.
	ErrInvalidTOTP = errors.New("invalid totp code")
	// ErrTOTPNotSetup signals that no pending setup exists to confirm.
	ErrTOTPNotSetup = errors.New("totp not set up")
	// ErrTOTPAlreadyEnabled signals that 2FA is already active.
	ErrTOTPAlreadyEnabled = errors.New("totp already enabled")
	// ErrInvalidPassword signals a failed password re-check.
	ErrInvalidPassword = errors.New("invalid password")
)

// TOTPStatus reports the two-factor state of the calling account.
type TOTPStatus struct {
	Enabled bool `json:"enabled"`
	Pending bool `json:"pending"`
}

// TOTPSetup is returned when a new TOTP secret has been generated.
type TOTPSetup struct {
	Secret        string   `json:"secret"`
	OTPAuthURL    string   `json:"otpauth_url"`
	RecoveryCodes []string `json:"recovery_codes"`
}

// TOTPEnabled is returned once a code has confirmed the pending secret.
type TOTPEnabled struct {
	RecoveryCodes []string `json:"recovery_codes"`
}

// TOTPStatusFor returns the two-factor state of a user.
func (s *Service) TOTPStatusFor(ctx context.Context, userID string) (*TOTPStatus, error) {
	u, err := s.store.Users().GetByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	return &TOTPStatus{Enabled: u.TOTPEnabled, Pending: u.TOTPPendingSecret != ""}, nil
}

// TOTPSetup generates a pending TOTP secret for the user. The secret is not
// active until the operator proves possession by submitting a valid code.
func (s *Service) TOTPSetup(ctx context.Context, userID, actor, ip string) (*TOTPSetup, error) {
	u, err := s.store.Users().GetByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if u.TOTPEnabled {
		return nil, fmt.Errorf("%w: %w", domain.ErrConflict, ErrTOTPAlreadyEnabled)
	}
	secret, err := auth.GenerateTOTPSecret()
	if err != nil {
		return nil, err
	}
	u.TOTPPendingSecret = secret
	u.UpdatedAt = s.now().UTC()
	if err := s.store.Users().Update(ctx, u); err != nil {
		return nil, err
	}
	s.RecordAudit(ctx, actor, "auth.2fa.setup", u.Username, ip)
	return &TOTPSetup{
		Secret:        secret,
		OTPAuthURL:    auth.OTPAuthURL("OpsBay", u.Username, secret),
		RecoveryCodes: []string{},
	}, nil
}

// TOTPEnable confirms the pending secret with a valid code, activates 2FA and
// returns a fresh set of single-use recovery codes.
func (s *Service) TOTPEnable(ctx context.Context, userID, code, actor, ip string) (*TOTPEnabled, error) {
	u, err := s.store.Users().GetByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if u.TOTPEnabled {
		return nil, fmt.Errorf("%w: %w", domain.ErrConflict, ErrTOTPAlreadyEnabled)
	}
	if u.TOTPPendingSecret == "" {
		return nil, fmt.Errorf("%w: %w", domain.ErrConflict, ErrTOTPNotSetup)
	}
	if !auth.ValidateTOTP(u.TOTPPendingSecret, code, s.now()) {
		s.RecordAudit(ctx, actor, "auth.2fa.enable_failed", u.Username, ip)
		return nil, ErrInvalidTOTP
	}
	codes, err := auth.GenerateRecoveryCodes(auth.RecoveryCodeCount)
	if err != nil {
		return nil, err
	}
	hashes := make([]string, 0, len(codes))
	for _, c := range codes {
		hashes = append(hashes, auth.HashRecoveryCode(c))
	}
	u.TOTPEnabled = true
	u.TOTPSecret = u.TOTPPendingSecret
	u.TOTPPendingSecret = ""
	u.RecoveryCodeHashes = auth.EncodeRecoveryHashes(hashes)
	u.UpdatedAt = s.now().UTC()
	if err := s.store.Users().Update(ctx, u); err != nil {
		return nil, err
	}
	s.RecordAudit(ctx, actor, "auth.2fa.enabled", u.Username, ip)
	return &TOTPEnabled{RecoveryCodes: codes}, nil
}

// TOTPDisable turns 2FA off after re-checking the account password.
func (s *Service) TOTPDisable(ctx context.Context, userID, password, actor, ip string) error {
	u, err := s.store.Users().GetByID(ctx, userID)
	if err != nil {
		return err
	}
	ok, verr := auth.VerifyPassword(password, u.PasswordHash)
	if verr != nil || !ok {
		s.RecordAudit(ctx, actor, "auth.2fa.disable_failed", u.Username, ip)
		return ErrInvalidPassword
	}
	u.TOTPEnabled = false
	u.TOTPSecret = ""
	u.TOTPPendingSecret = ""
	u.RecoveryCodeHashes = ""
	u.UpdatedAt = s.now().UTC()
	if err := s.store.Users().Update(ctx, u); err != nil {
		return err
	}
	s.RecordAudit(ctx, actor, "auth.2fa.disabled", u.Username, ip)
	return nil
}

// verifySecondFactor checks a submitted TOTP code or recovery code. Recovery
// codes are single-use: a match consumes (removes) the stored hash.
func (s *Service) verifySecondFactor(ctx context.Context, u *domain.User, code string) (bool, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return false, nil
	}
	if auth.ValidateTOTP(u.TOTPSecret, code, s.now()) {
		return true, nil
	}
	// Fall back to recovery codes.
	want := auth.HashRecoveryCode(code)
	stored := auth.DecodeRecoveryHashes(u.RecoveryCodeHashes)
	for i, h := range stored {
		if h == want {
			remaining := append(append([]string{}, stored[:i]...), stored[i+1:]...)
			u.RecoveryCodeHashes = auth.EncodeRecoveryHashes(remaining)
			u.UpdatedAt = s.now().UTC()
			if err := s.store.Users().Update(ctx, u); err != nil {
				return false, err
			}
			return true, nil
		}
	}
	return false, nil
}

// totpNow exposes the service clock for tests.
func (s *Service) totpNow() time.Time { return s.now() }
