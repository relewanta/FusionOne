package r1profile

import (
	"database/sql"
	"net/http"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/bot"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/db/v1candidate"
	apphttp "remnawave-fusion/internal/http"
	"remnawave-fusion/internal/http/admin"
	"remnawave-fusion/internal/http/web"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/recovery"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"time"
)

type SessionConfig struct {
	SnapshotRestore bool
	SecurityJournal *recovery.SecurityJournal
	Primary         *sql.DB
	VerifiedSkew    *time.Duration
	Now             func() time.Time
	Config          *config.Config
	Repo            *repository.Repository
	Web             *web.Handler
	Admin           *admin.Handler
	Bot             *bot.Handler
	Auth            *service.AuthService
	Links           *service.AccountLinkService
}

type Sessions struct {
	journal *recovery.SecurityJournal
	now     func() time.Time
	HTTP    http.Handler
	Bot     *bot.Handler
	Reader  *v1candidate.RestoreSessionReader
}

// AssembleSessions is opt-in startup assembly, before serving/polling. All
// issuers, links, bot consumers and the all-path gate share one primary reader.
// Ordinary restart only reads state. BeginRestore and trusted hold release are
// deliberately absent; neither successful construction nor Register is recovery.
func AssembleSessions(c SessionConfig) (*Sessions, error) {
	if c.SnapshotRestore && c.SecurityJournal != nil {
		return nil, auth.ErrRestoreSession
	}
	if c.Primary == nil || c.Repo == nil || c.Config == nil || c.Now == nil || c.Web == nil || c.Admin == nil || c.Bot == nil || c.Auth == nil || c.Links == nil {
		return nil, auth.ErrRestoreSession
	}
	reader, err := v1candidate.NewRestoreSessionReader(c.Primary, c.VerifiedSkew)
	if err != nil {
		return nil, err
	}
	gate, err := middleware.RestoreSessionGate(reader, c.Config.JWTAdminSecret, c.Config.JWTUserSecret, c.Now)
	if err != nil {
		return nil, err
	}
	otp, err := service.NewRestoreOTP(c.Auth, reader, c.Now)
	if err != nil {
		return nil, err
	}
	w, err := c.Web.WithR1RestoreSessions(reader, otp, c.Now)
	if err != nil {
		return nil, err
	}
	w, err = w.WithR1AccountLinks(c.Links)
	if err != nil {
		return nil, err
	}
	a, err := c.Admin.WithR1RestoreSessions(reader, c.Now)
	if err != nil {
		return nil, err
	}
	a, err = a.WithR1Restrictions(&service.AdminRestrictions{SnapshotRestore: c.SnapshotRestore, Journal: c.SecurityJournal, Emergency: reader.EmergencySecurity, Source: reader, Now: c.Now})
	if err != nil {
		return nil, err
	}
	revocations, err := service.NewSessionRevocations(c.Repo, reader, c.SecurityJournal, reader.EmergencySecurity, c.Config.JWTAdminSecret, c.Config.JWTUserSecret, c.Now)
	if err != nil {
		return nil, err
	}
	if c.SnapshotRestore {
		revocations, err = revocations.WithSnapshotRestore()
		if err != nil {
			return nil, err
		}
	}
	w, err = w.WithR1SessionRevocations(revocations)
	if err != nil {
		return nil, err
	}
	a, err = a.WithR1SessionRevocations(revocations)
	if err != nil {
		return nil, err
	}
	b, err := c.Bot.WithR1RestoreSessions(reader, c.Links, c.Now)
	if err != nil {
		return nil, err
	}
	h := gate(middleware.SecurityRestrictions(c.Repo, c.Config.JWTAdminSecret, c.Config.JWTUserSecret)(apphttp.R1Routes(c.Config, c.Repo, w, a)))
	// Last step mutates the owned telebot registry; all fallible bindings precede it.
	b.Register()
	return &Sessions{HTTP: h, Bot: b, Reader: reader, now: c.Now, journal: c.SecurityJournal}, nil
}

// VPNDriver must be used when constructing this candidate's canonical queue.
// NewSources rejects a queue bound to any other restore reader.
func (s *Sessions) VPNDriver(base v1candidate.VPNDriver) (*v1candidate.RestoreVPNDriver, error) {
	if s == nil {
		return nil, auth.ErrRestoreSession
	}
	return v1candidate.NewRestoreVPNDriver(s.Reader, base, s.now)
}
