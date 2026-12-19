package service

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"golang.org/x/crypto/bcrypt"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/recovery"
	"remnawave-fusion/internal/repository"
)

var (
	ErrSecondFactorRequired   = errors.New("Введите действующий код из приложения-аутентификатора")
	ErrSecondFactorReused     = errors.New("Этот код уже использован. Дождитесь следующего.")
	ErrSecondFactorEnabled    = errors.New("Второй фактор уже включён")
	ErrSecondFactorEnrollment = errors.New("Проверьте код из приложения")
	ErrCurrentPassword        = errors.New("Неверный текущий пароль")
	ErrNewPassword            = errors.New("Пароль должен содержать от 12 до 72 байт")
	ErrSecurityAction         = errors.New("Неизвестное действие")
)

// Interfaces belong to the consuming use case, not to the HTTP adapter. Tests
// can exercise security policy without HTTP, Redis, SQL mocks or a live clock.
type adminSecurityStore interface {
	AdminMFA(context.Context, int) (*repository.AdminMFARecord, error)
	ConsumeMFACounter(context.Context, int, int64) (bool, error)
	StorePendingMFA(context.Context, int, string) (bool, error)
	EnablePendingMFA(context.Context, int, string, int64) (bool, error)
	DeleteAdminMFA(context.Context, int) error
	ChangeAdminPasswordAndRevoke(context.Context, int, string) error
	RevokeAllSessions(context.Context, string, string) error
}

type adminSecurityUsers interface {
	GetByID(context.Context, int) (*repository.AdminUser, error)
}

type AdminSecurityService struct {
	r1Restrictions bool
	restrictions   *AdminRestrictions
	store          adminSecurityStore
	users          adminSecurityUsers
	keys           *auth.MFAKeyring
	now            func() time.Time
}

func NewAdminSecurityService(store adminSecurityStore, users adminSecurityUsers, keys *auth.MFAKeyring) *AdminSecurityService {
	return &AdminSecurityService{store: store, users: users, keys: keys, now: time.Now}
}

// WithClock binds the same trusted server clock as the restore/session issuer.
func (s *AdminSecurityService) WithClock(now func() time.Time) (*AdminSecurityService, error) {
	if s == nil || now == nil {
		return nil, auth.ErrRestoreSession
	}
	clone := *s
	clone.now = now
	return &clone, nil
}

func (s *AdminSecurityService) Enabled(ctx context.Context, id int) (bool, error) {
	record, err := s.store.AdminMFA(ctx, id)
	return record != nil && record.Enabled, err
}

func (s *AdminSecurityService) VerifySecondFactor(ctx context.Context, id int, code string) error {
	record, err := s.store.AdminMFA(ctx, id)
	if err != nil {
		return fmt.Errorf("load second factor: %w", err)
	}
	if record == nil || !record.Enabled {
		return nil
	}
	secret, err := s.keys.Decrypt(strconv.Itoa(id), record.EncryptedSecret)
	if err != nil {
		return auth.ErrMFARecovery
	}
	counter, valid := auth.ValidateTOTP(secret, code, s.now())
	if err != nil || !valid {
		return ErrSecondFactorRequired
	}
	consumed, err := s.store.ConsumeMFACounter(ctx, id, counter)
	if err != nil {
		return fmt.Errorf("consume second factor: %w", err)
	}
	if !consumed {
		return ErrSecondFactorReused
	}
	return nil
}

type AdminSecurityCommand struct{ Action, Password, NewPassword, Code, ExpectedRevision string }
type MFAEnrollment struct {
	Secret   string `json:"secret,omitempty"`
	URI      string `json:"uri,omitempty"`
	Revision string `json:"revision,omitempty"`
	Success  bool   `json:"success,omitempty"`
}

func (s *AdminSecurityService) authenticateCommand(ctx context.Context, id int, command AdminSecurityCommand) (*repository.AdminUser, error) {
	admin, err := s.users.GetByID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("load administrator: %w", err)
	}
	if admin == nil || bcrypt.CompareHashAndPassword([]byte(admin.PasswordHash), []byte(command.Password)) != nil {
		return nil, ErrCurrentPassword
	}
	if err := s.VerifySecondFactor(ctx, id, command.Code); err != nil {
		return nil, err
	}
	return admin, nil
}

func (s *AdminSecurityService) Apply(ctx context.Context, id int, command AdminSecurityCommand) (*MFAEnrollment, error) {
	if root, ok := s.store.(*repository.Repository); ok {
		bound := *s
		var admin *repository.AdminUser
		var result *MFAEnrollment
		var intent recovery.SecurityIntent
		var state repository.StaffSecurityState
		run := func(commandCtx context.Context) error {
			var commandErr error
			state, commandErr = root.StaffSecurityCommand(commandCtx, id, command.ExpectedRevision, command.Action, func(tx *repository.Repository) error {
				bound.store = tx
				bound.users = tx.AdminUser
				var err error
				admin, err = bound.authenticateCommand(commandCtx, id, command)
				return err
			}, func(tx *repository.Repository) error {
				if s.r1Restrictions {
					var e error
					intent, e = bound.recordAdminRestriction(commandCtx, admin, command)
					if e != nil {
						return e
					}
				}
				var err error
				result, err = bound.applyCommand(commandCtx, id, admin, command)
				return err
			})
			return commandErr
		}
		var err error
		if s.restrictions != nil && s.restrictions.Source != nil {
			policy, e := s.restrictions.Source.ReadSessionPolicy(ctx)
			if e != nil || policy.Available(s.now()) != nil {
				return nil, auth.ErrRestoreSession
			}
			err = s.restrictions.Source.WithCurrentEpoch(ctx, policy.Epoch, s.now(), run)
		} else {
			err = run(ctx)
		}
		if err != nil && intent.OperationID != "" {
			return nil, s.emergencyAdminRestriction(ctx, root, admin, intent, errors.Join(err, recovery.ErrSecurityResolution))
		}
		if errors.Is(err, repository.ErrStaffSecurityAction) {
			return nil, ErrSecurityAction
		}
		if err != nil {
			return nil, err
		}
		if result == nil {
			result = &MFAEnrollment{Success: true}
		}
		result.Revision = state.Revision
		return result, nil
	}
	if s.r1Restrictions {
		return nil, recovery.ErrPolicyRequired
	}
	// In-memory contract tests exercise the same password/MFA policy, never SQL proof.
	admin, err := s.authenticateCommand(ctx, id, command)
	if err != nil {
		return nil, err
	}
	return s.applyCommand(ctx, id, admin, command)
}
func (s *AdminSecurityService) applyCommand(ctx context.Context, id int, admin *repository.AdminUser, command AdminSecurityCommand) (*MFAEnrollment, error) {
	switch command.Action {
	case "setup_mfa":
		secret, err := auth.NewTOTPSecret()
		if err != nil {
			return nil, err
		}
		encrypted, err := s.keys.Encrypt(strconv.Itoa(id), secret)
		if err != nil {
			return nil, err
		}
		stored, err := s.store.StorePendingMFA(ctx, id, encrypted)
		if err != nil {
			return nil, err
		}
		if !stored {
			return nil, ErrSecondFactorEnabled
		}
		return &MFAEnrollment{Secret: secret, URI: "otpauth://totp/" + url.PathEscape("Fusion:"+admin.Login) + "?issuer=Fusion&secret=" + secret}, nil
	case "enable_mfa":
		record, counter, err := s.validatePendingMFAEnable(ctx, id, command.Code)
		if err != nil {
			return nil, err
		}
		enabled, err := s.store.EnablePendingMFA(ctx, id, record.EncryptedSecret, counter)
		if err != nil {
			return nil, err
		}
		if !enabled {
			return nil, ErrSecondFactorEnrollment
		}
		// The R1 service runs this inside the same staff-security transaction.
		// Password-only sessions must not survive enabling the second factor.
		if s.r1Restrictions {
			port, ok := s.store.(interface {
				RevokeAllSessionsAt(context.Context, string, string, time.Time) error
			})
			if !ok {
				return nil, recovery.ErrPolicyRequired
			}
			return nil, port.RevokeAllSessionsAt(ctx, "admin", strconv.Itoa(id), s.now())
		}
	case "disable_mfa":
		return nil, s.store.DeleteAdminMFA(ctx, id)
	case "password":
		if len(command.NewPassword) < 12 || len(command.NewPassword) > 72 {
			return nil, ErrNewPassword
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(command.NewPassword), bcrypt.DefaultCost)
		if err != nil {
			return nil, err
		}
		if s.r1Restrictions {
			port, ok := s.store.(interface {
				ChangeAdminPasswordAndRevokeAt(context.Context, int, string, time.Time) error
			})
			if !ok {
				return nil, recovery.ErrPolicyRequired
			}
			return nil, port.ChangeAdminPasswordAndRevokeAt(ctx, id, string(hash), s.now())
		}
		return nil, s.store.ChangeAdminPasswordAndRevoke(ctx, id, string(hash))
	case "revoke_all":
		if s.r1Restrictions {
			port, ok := s.store.(interface {
				RevokeAllSessionsAt(context.Context, string, string, time.Time) error
			})
			if !ok {
				return nil, recovery.ErrPolicyRequired
			}
			return nil, port.RevokeAllSessionsAt(ctx, "admin", strconv.Itoa(id), s.now())
		}
		return nil, s.store.RevokeAllSessions(ctx, "admin", strconv.Itoa(id))
	default:
		return nil, ErrSecurityAction
	}
	return nil, nil
}

// Read-only enrollment proof. The actual CAS consumes/enables once after record.
func (s *AdminSecurityService) validatePendingMFAEnable(ctx context.Context, id int, code string) (*repository.AdminMFARecord, int64, error) {
	record, err := s.store.AdminMFA(ctx, id)
	if err != nil {
		return nil, 0, err
	}
	if record == nil || record.Enabled {
		return nil, 0, ErrSecondFactorEnrollment
	}
	if s.keys == nil {
		return nil, 0, auth.ErrMFARecovery
	}
	secret, err := s.keys.Decrypt(strconv.Itoa(id), record.EncryptedSecret)
	if err != nil {
		return nil, 0, ErrSecondFactorEnrollment
	}
	counter, valid := auth.ValidateTOTP(secret, code, s.now())
	if !valid {
		return nil, 0, ErrSecondFactorEnrollment
	}
	return record, counter, nil
}
