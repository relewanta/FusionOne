package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"golang.org/x/crypto/bcrypt"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/repository"
)

var ErrOwnerMFARecovery = errors.New("Ссылка восстановления недействительна или истекла")

type ownerMFARecoveryStore interface {
	TakeOwnerMFARecoveryAttempt(context.Context, string, string) (int, string, bool, error)
	BeginOwnerMFARecoveryStage(context.Context, int, string, string, string) (bool, error)
	OwnerMFARecoveryStage(context.Context, string) (int, string, bool, error)
	FailOwnerMFARecoveryCode(context.Context, string) error
	CompleteOwnerMFARecovery(context.Context, int, string, string, int64) (bool, error)
}

type OwnerMFARecoveryEnrollment struct {
	StageToken string `json:"stage_token"`
	Secret     string `json:"secret"`
	URI        string `json:"uri"`
}

func mfaRecoveryHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// StartOwnerMFARecovery validates the root-issued bearer token and Owner
// password, then creates only a time-limited MFA enrollment stage. It issues no
// admin JWT or cookie.
func (s *AdminSecurityService) StartOwnerMFARecovery(ctx context.Context, store ownerMFARecoveryStore, token, login, password string) (*OwnerMFARecoveryEnrollment, error) {
	if len(token) != 43 || strings.TrimSpace(login) == "" || password == "" {
		return nil, ErrOwnerMFARecovery
	}
	if _, err := base64.RawURLEncoding.DecodeString(token); err != nil {
		return nil, ErrOwnerMFARecovery
	}
	id, passwordHash, ok, err := store.TakeOwnerMFARecoveryAttempt(ctx, mfaRecoveryHash(token), strings.TrimSpace(login))
	if err != nil {
		return nil, err
	}
	if !ok || bcrypt.CompareHashAndPassword([]byte(passwordHash), []byte(password)) != nil {
		return nil, ErrOwnerMFARecovery
	}
	secret, err := auth.NewTOTPSecret()
	if err != nil {
		return nil, err
	}
	encrypted, err := s.keys.Encrypt(strconv.Itoa(id), secret)
	if err != nil {
		return nil, err
	}
	rawStage := make([]byte, 32)
	if _, err = rand.Read(rawStage); err != nil {
		return nil, err
	}
	stage := base64.RawURLEncoding.EncodeToString(rawStage)
	stored, err := store.BeginOwnerMFARecoveryStage(ctx, id, mfaRecoveryHash(token), mfaRecoveryHash(stage), encrypted)
	if err != nil {
		return nil, err
	}
	if !stored {
		return nil, ErrOwnerMFARecovery
	}
	admin, err := s.users.GetByID(ctx, id)
	if err != nil || admin == nil || admin.Role != "admin" {
		return nil, ErrOwnerMFARecovery
	}
	return &OwnerMFARecoveryEnrollment{StageToken: stage, Secret: secret, URI: "otpauth://totp/" + url.PathEscape("Fusion:"+admin.Login) + "?issuer=Fusion&secret=" + secret}, nil
}

// CompleteOwnerMFARecovery confirms TOTP, atomically consumes the recovery
// capability and enables MFA. It deliberately creates no authenticated session.
func (s *AdminSecurityService) CompleteOwnerMFARecovery(ctx context.Context, store ownerMFARecoveryStore, stage, code string) error {
	if len(stage) != 43 {
		return ErrOwnerMFARecovery
	}
	if _, err := base64.RawURLEncoding.DecodeString(stage); err != nil {
		return ErrOwnerMFARecovery
	}
	hash := mfaRecoveryHash(stage)
	id, encrypted, ok, err := store.OwnerMFARecoveryStage(ctx, hash)
	if err != nil {
		return err
	}
	if !ok {
		return ErrOwnerMFARecovery
	}
	secret, err := s.keys.Decrypt(strconv.Itoa(id), encrypted)
	if err != nil {
		return ErrOwnerMFARecovery
	}
	counter, valid := auth.ValidateTOTP(secret, code, s.now())
	if !valid {
		if err = store.FailOwnerMFARecoveryCode(ctx, hash); err != nil {
			return err
		}
		return ErrSecondFactorEnrollment
	}
	completed, err := store.CompleteOwnerMFARecovery(ctx, id, hash, encrypted, counter)
	if err != nil {
		return err
	}
	if !completed {
		return ErrOwnerMFARecovery
	}
	return nil
}

// Keep the concrete repository dependency explicit at the HTTP composition edge.
var _ ownerMFARecoveryStore = (*repository.Repository)(nil)
