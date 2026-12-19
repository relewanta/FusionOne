package service

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/repository"
)

type memoryAdminSecurity struct {
	record            *repository.AdminMFARecord
	lastCounter       int64
	failure           error
	deleted           bool
	changedEnrollment bool
}

func (s *memoryAdminSecurity) AdminMFA(context.Context, int) (*repository.AdminMFARecord, error) {
	return s.record, s.failure
}
func (s *memoryAdminSecurity) ConsumeMFACounter(_ context.Context, _ int, n int64) (bool, error) {
	if s.failure != nil {
		return false, s.failure
	}
	if n <= s.lastCounter {
		return false, nil
	}
	s.lastCounter = n
	return true, nil
}
func (s *memoryAdminSecurity) StorePendingMFA(_ context.Context, _ int, key string) (bool, error) {
	s.record = &repository.AdminMFARecord{EncryptedSecret: key}
	return true, nil
}
func (s *memoryAdminSecurity) EnablePendingMFA(context.Context, int, string, int64) (bool, error) {
	return !s.changedEnrollment, nil
}
func (s *memoryAdminSecurity) DeleteAdminMFA(context.Context, int) error {
	s.deleted = true
	return nil
}
func (s *memoryAdminSecurity) ChangeAdminPasswordAndRevoke(context.Context, int, string) error {
	return nil
}
func (s *memoryAdminSecurity) RevokeAllSessions(context.Context, string, string) error { return nil }

type securityUser struct{ admin *repository.AdminUser }

func (u securityUser) GetByID(context.Context, int) (*repository.AdminUser, error) {
	return u.admin, nil
}

func TestSecurityServiceSecondFactorReplayAndStorageFailure(t *testing.T) {
	key, err := auth.NewMFAKeyring("v1", map[string]string{"v1": base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))})
	if err != nil {
		t.Fatal(err)
	}
	secret := "JBSWY3DPEHPK3PXP"
	encrypted, err := key.Encrypt("1", secret)
	if err != nil {
		t.Fatal(err)
	}
	store := &memoryAdminSecurity{record: &repository.AdminMFARecord{EncryptedSecret: encrypted, Enabled: true}, lastCounter: -1}
	service := NewAdminSecurityService(store, nil, key)
	now := time.Unix(1800000000, 0)
	service.now = func() time.Time { return now }
	code, err := auth.TOTP(secret, now.Unix()/30)
	if err != nil {
		t.Fatal(err)
	}
	if err = service.VerifySecondFactor(context.Background(), 1, code); err != nil {
		t.Fatal(err)
	}
	if err = service.VerifySecondFactor(context.Background(), 1, code); !errors.Is(err, ErrSecondFactorReused) {
		t.Fatalf("replayed code accepted: %v", err)
	}
	unavailable := errors.New("storage unavailable")
	store.failure = unavailable
	if err = service.VerifySecondFactor(context.Background(), 1, code); !errors.Is(err, unavailable) {
		t.Fatalf("storage failure must fail closed: %v", err)
	}
}
func TestSecurityServiceProtectsChangesAndStaleEnrollment(t *testing.T) {
	key, err := auth.NewMFAKeyring("v1", map[string]string{"v1": base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))})
	if err != nil {
		t.Fatal(err)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte("correct-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	store := &memoryAdminSecurity{lastCounter: -1}
	service := NewAdminSecurityService(store, securityUser{&repository.AdminUser{Login: "test", PasswordHash: string(hash)}}, key)
	_, err = service.Apply(context.Background(), 1, AdminSecurityCommand{Action: "disable_mfa", Password: "wrong"})
	if !errors.Is(err, ErrCurrentPassword) || store.deleted {
		t.Fatal("mutation allowed without current password")
	}
	enrollment, err := service.Apply(context.Background(), 1, AdminSecurityCommand{Action: "setup_mfa", Password: "correct-password"})
	if err != nil {
		t.Fatal(err)
	}
	if enrollment.Secret == store.record.EncryptedSecret {
		t.Fatal("key persisted without encryption")
	}
	now := time.Unix(1800000000, 0)
	service.now = func() time.Time { return now }
	code, err := auth.TOTP(enrollment.Secret, now.Unix()/30)
	if err != nil {
		t.Fatal(err)
	}
	store.changedEnrollment = true
	_, err = service.Apply(context.Background(), 1, AdminSecurityCommand{Action: "enable_mfa", Password: "correct-password", Code: code})
	if !errors.Is(err, ErrSecondFactorEnrollment) {
		t.Fatalf("stale enrollment reported as enabled: %v", err)
	}
}
