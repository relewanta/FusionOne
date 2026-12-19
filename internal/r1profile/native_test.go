package r1profile

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/db/v1candidate"
)

func TestStockNativeConfigurationIsExplicit(t *testing.T) {
	var absent *StockNativeConfig
	require.NoError(t, absent.validate())
	valid := StockNativeConfig{PanelURL: "https://dash.kalitka.stream", Token: strings.Repeat("x", 32), AcceptedRisk: v1candidate.StockObservationKind}
	require.NoError(t, valid.validate())
	for _, change := range []string{"http", "userinfo", "query", "fragment", "path", "token", "waiver", "nil_squad", "duplicate_squad"} {
		c := valid
		switch change {
		case "http":
			c.PanelURL = "http://panel.test"
		case "userinfo":
			c.PanelURL = "https://secret@panel.test"
		case "query":
			c.PanelURL += "?secret=x"
		case "fragment":
			c.PanelURL += "#fragment"
		case "path":
			c.PanelURL += "/api"
		case "token":
			c.Token = ""
		case "nil_squad":
			c.BypassSquads = []uuid.UUID{uuid.Nil}
		case "duplicate_squad":
			id := uuid.New()
			c.BypassSquads = []uuid.UUID{id, id}
		case "waiver":
			c.AcceptedRisk = "true"
		}
		require.ErrorIs(t, c.validate(), ErrStartup, change)
	}
}

func TestStockNativeSQLHeldStartupKeepsAdminAndSourcesClosed(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	_, err := f.f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=true WHERE singleton`)
	require.NoError(t, err)
	c := f.cfg
	c.Native = &StockNativeConfig{BypassSquads: []uuid.UUID{uuid.New()}, PanelURL: "https://never-contact.test.invalid", Token: strings.Repeat("x", 32), AcceptedRisk: v1candidate.StockObservationKind}
	started, err := NewStartup(t.Context(), c)
	require.NoError(t, err)
	defer started.close()
	require.Equal(t, 503, readinessRequest(started).Code)
	require.Error(t, started.scheduler.RunR1Once(t.Context()), "held sources/native workers remain blocked")
	var hold bool
	require.NoError(t, f.f.DB.QueryRow(`SELECT recovery_hold FROM security_recovery_state WHERE singleton`).Scan(&hold))
	require.True(t, hold)
}

func TestStockNativeSQLLoadsOwnerBypassMapping(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	want := uuid.New()
	_, err := f.f.DB.Exec(`UPDATE bypass_admin_config SET enabled=false,squad_uuids=jsonb_build_array($1::text) WHERE singleton`, want.String())
	require.NoError(t, err)
	mapping, err := readStockBypassSquads(t.Context(), f.f.DB)
	require.NoError(t, err)
	require.Equal(t, []uuid.UUID{want}, mapping, "a sales switch must not discard the routing policy for already allocated services")
}
