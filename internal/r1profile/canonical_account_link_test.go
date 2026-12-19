package r1profile

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/auth"
)

type accountLinkOTP struct {
	email string
	code  string
	epoch string
}

func (o *accountLinkOTP) Send(_ context.Context, email string) error {
	o.email, o.code = email, "314159"
	return nil
}

func (o *accountLinkOTP) Verify(_ context.Context, email, code string) (string, error) {
	if email != o.email || code != o.code || o.epoch == "" {
		return "", auth.ErrRestoreSession
	}
	return o.epoch, nil
}

func TestCanonicalAccountEmailLinkRoutesUseAuthenticatedUserClaims(t *testing.T) {
	otp := &accountLinkOTP{}
	f := newCanonicalAuthFixtureConfig(t, func(c *CanonicalAuthConfig) { c.OTP = otp })
	var epoch string
	require.NoError(t, f.f.DB.QueryRow(`SELECT restore_epoch FROM security_recovery_state WHERE singleton`).Scan(&epoch))
	otp.epoch = epoch
	cookie, _ := f.mini(t, 774419)
	email := "linked-774419@example.test"
	request, err := json.Marshal(map[string]string{"email": email})
	require.NoError(t, err)
	sent := f.request(http.MethodPost, "/api/user/email/send-code", string(request), cookie)
	require.Equal(t, http.StatusOK, sent.Code, sent.Body.String())
	require.Equal(t, email, otp.email)
	verification, err := json.Marshal(map[string]string{"email": email, "code": otp.code})
	require.NoError(t, err)
	verified := f.request(http.MethodPost, "/api/user/email/verify", string(verification), cookie)
	require.Equal(t, http.StatusOK, verified.Code, verified.Body.String())
	profile := f.request(http.MethodGet, "/api/user/me", "", cookie)
	require.Equal(t, http.StatusOK, profile.Code, profile.Body.String())
	require.Contains(t, profile.Body.String(), email)
}
