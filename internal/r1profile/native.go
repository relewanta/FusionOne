package r1profile

import (
	"context"
	"database/sql"
	"net/http"
	"net/url"
	"strings"
	"time"

	remapi "github.com/Jolymmiles/remnawave-api-go/v3/api"
	"github.com/google/uuid"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/entitlement"
	"remnawave-fusion/internal/nativepanel"
	"remnawave-fusion/internal/service"
)

// StockNativeConfig is opt-in. Default/held setup does not dispatch native work.
// AcceptedRisk is the explicit T092 waiver basis, not a capability or gate PASS.
type StockNativeConfig struct {
	PanelURL, Token, AcceptedRisk, FeedBaseURL string
	BypassSquads                               []uuid.UUID
	panelTransport                             http.RoundTripper
}

func readStockBypassSquads(ctx context.Context, db *sql.DB) ([]uuid.UUID, error) {
	var raw []byte
	if err := db.QueryRowContext(ctx, `SELECT squad_uuids FROM bypass_admin_config WHERE singleton`).Scan(&raw); err != nil {
		return nil, err
	}
	var squads []uuid.UUID
	if decodeRuntimeJSON(string(raw), &squads) != nil {
		return nil, ErrStartup
	}
	return squads, nil
}

func stockInboundGuard(a *v1candidate.PeriodAllocator, c *StockNativeConfig) (*v1candidate.InboundGuard, error) {
	if c == nil || len(c.BypassSquads) == 0 {
		return nil, ErrStartup
	}
	client, err := remapi.NewClient(c.PanelURL, remapi.StaticToken{Token: c.Token}, remapi.WithClient(&http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}))
	if err != nil {
		return nil, ErrStartup
	}
	return v1candidate.NewInboundGuard(a, &service.RemnawaveBypassPanel{Client: remapi.NewClientExt(client)}, c.BypassSquads, 5*time.Minute)
}

func (*StockNativeConfig) String() string     { return "[private stock native configuration]" }
func (c *StockNativeConfig) GoString() string { return c.String() }

func (c *StockNativeConfig) validate() error {
	if c == nil {
		return nil
	}
	if len(c.BypassSquads) > 100 {
		return ErrStartup
	}
	seen := map[uuid.UUID]bool{}
	for _, id := range c.BypassSquads {
		if id == uuid.Nil || seen[id] {
			return ErrStartup
		}
		seen[id] = true
	}
	u, err := url.Parse(c.PanelURL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") || len(c.Token) < 16 || strings.TrimSpace(c.Token) != c.Token || c.AcceptedRisk != v1candidate.StockObservationKind {
		return ErrStartup
	}
	return nil
}

func stockNativeDriver(db *sql.DB, c *StockNativeConfig, auth *CanonicalAuthConfig, now func() time.Time) (v1candidate.VPNDriver, *v1candidate.RestoreSessionReader, error) {
	if c == nil {
		return nil, nil, nil
	}
	if c.validate() != nil || auth == nil {
		return nil, nil, ErrStartup
	}
	transport := http.RoundTripper(nativepanel.MillisecondTransport{})
	if c.panelTransport != nil {
		transport = c.panelTransport
	}
	client, err := remapi.NewClient(c.PanelURL, remapi.StaticToken{Token: c.Token}, remapi.WithClient(&http.Client{Transport: transport, Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}))
	if err != nil {
		return nil, nil, ErrStartup
	}
	backend, err := nativepanel.NewMillisecondBackend(remapi.NewClientExt(client))
	if err != nil {
		return nil, nil, ErrStartup
	}
	base, err := nativepanel.NewStockDriver(backend, func(_ context.Context, s v1candidate.VPNWriteScope) (nativepanel.Binding, error) {
		// The existing durable dispatch guard checks this entire reference against
		// the current identity, owner, mode and epoch before reaching transport.
		return nativepanel.ProvisionedBinding(entitlement.FeedIdentity{ID: s.IdentityID, Mode: s.Desired.Mode, Epoch: s.IdentityEpoch, RemoteRef: s.Desired.RemoteRef})
	}, now, c.AcceptedRisk)
	if err != nil {
		return nil, nil, ErrStartup
	}
	base, err = base.WithHWIDRegistry(func(ctx context.Context, s v1candidate.VPNWriteScope) ([]string, error) {
		return v1candidate.ActiveNativeHWIDHashes(ctx, db, s, now())
	})
	if err != nil {
		return nil, nil, ErrStartup
	}
	reader, err := v1candidate.NewRestoreSessionReader(db, auth.VerifiedSkew)
	if err != nil {
		return nil, nil, ErrStartup
	}
	driver, err := v1candidate.NewRestoreVPNDriver(reader, base, now)
	if err != nil {
		return nil, nil, ErrStartup
	}
	return driver, reader, nil
}

func stockCredentialProvisioner(c *StockNativeConfig, ttl time.Duration, initial bool) (v1candidate.CredentialProvisioner, error) {
	return v1candidate.NewRemnawaveCredentialProvisioner(v1candidate.CredentialHTTPConfig{Origin: c.PanelURL, Client: &http.Client{Timeout: 8 * time.Second}, Token: func(context.Context) (string, error) { return c.Token, nil }, Now: time.Now, DisabledTTL: ttl, AllowExpiredInitial: initial, Approve: func(_ context.Context, method string) error {
		switch method {
		case "disabled_unique_create_contract", http.MethodGet, http.MethodPost:
			return nil
		}
		return v1candidate.ErrVPNUnavailable
	}})
}

func stockInitialProvisioner(q *v1candidate.VPNQueue, r *v1candidate.RestoreSessionReader, c *StockNativeConfig) (*v1candidate.InitialProvisioner, error) {
	p, err := stockCredentialProvisioner(c, time.Minute, true)
	if err != nil {
		return nil, ErrStartup
	}
	w, err := v1candidate.NewInitialProvisioner(q, p, r)
	if err != nil {
		return nil, ErrStartup
	}
	return w, nil
}

func (s *CanonicalIngress) bindStockCredentials(q *v1candidate.VPNQueue, c *StockNativeConfig) error {
	if c == nil || !s.c.SnapshotRestore || !s.nativeFeed || s.quota == nil || len(c.BypassSquads) == 0 {
		return ErrStartup
	}
	p, err := stockCredentialProvisioner(c, 10*time.Minute, false)
	if err != nil {
		return err
	}
	commands, err := v1candidate.NewCredentialRevoke(q, canonicalCredentialAuthority{})
	if err != nil {
		return err
	}
	s.credentials, err = commands.WithProvisioner(p)
	return err
}

func (s *CanonicalIngress) bindStockQuota(ctx context.Context, q *v1candidate.VPNQueue, c *StockNativeConfig) (*v1candidate.QuotaRuntime, error) {
	if len(c.BypassSquads) == 0 {
		return nil, nil
	}
	var err error
	if s.quota == nil {
		s.quota, err = v1candidate.NewQuotaStore(ctx, s.allocator)
		if err != nil {
			return nil, ErrStartup
		}
	}
	source, err := v1candidate.NewStockQuotaSource(c.PanelURL, &http.Client{Timeout: 2 * time.Second}, func(context.Context) (string, error) { return c.Token, nil }, func(_ context.Context, target v1candidate.QuotaReadTarget) (v1candidate.RemnawaveCounterIdentity, error) {
		b, e := nativepanel.ProvisionedBinding(entitlement.FeedIdentity{ID: target.Scope.IdentityID, Epoch: target.Scope.IdentityEpoch, Mode: "bypass", RemoteRef: target.RemoteRef})
		return v1candidate.RemnawaveCounterIdentity{ID: int64(b.ID), Username: b.Username}, e
	}, func() time.Time { return time.Now().UTC().Truncate(time.Microsecond) }, c.AcceptedRisk)
	if err != nil {
		return nil, ErrStartup
	}
	s.quota.SetCounterAuthority(source)
	if s.quota.SetNativeSquads(c.BypassSquads) != nil {
		return nil, ErrStartup
	}
	return v1candidate.NewQuotaRuntime(s.quota, q, source.Read)
}
