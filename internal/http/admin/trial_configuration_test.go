package admin

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/repository"
)

func TestAdminExplicitTrialSelectionValidation(t *testing.T) {
	_, repo := adminTestDB(t)
	ctx := context.Background()
	cfg := &config.Config{}
	ownerCtx := nativeOwnerContext(t, repo)
	h := &Handler{repo: repo, cfg: cfg}
	st, err := repository.LoadSettings(ctx, repo.Settings, cfg)
	require.NoError(t, err)
	st.TrialEnabled = true
	st.TrialDays = 3
	st.TrialDevices = 2
	empty := repository.Tariff{ID: uuid.New(), Name: "Empty", DurationDays: 30, IncludedDevices: 3}
	selected := repository.Tariff{ID: uuid.New(), Name: "Trial", DurationDays: 365, IncludedDevices: 10, SquadUUIDs: []string{uuid.NewString()}}
	require.NoError(t, repo.Tariff.Create(ctx, &empty))
	require.NoError(t, repo.Tariff.Create(ctx, &selected))
	save := func(status int, fragment string) {
		t.Helper()
		current, e := repository.LoadSettings(ownerCtx, repo.Settings, cfg)
		require.NoError(t, e)
		revision := nativeOwnerRevision(t, h, ownerCtx, "settings", "singleton", settingsRecord(current).Revision)
		raw, e := json.Marshal(struct {
			repository.AppSettings
			ExpectedRevision string `json:"expected_revision"`
		}{st, revision})
		require.NoError(t, e)
		rec := httptest.NewRecorder()
		h.HandleWebAdminSettingsSave(rec, httptest.NewRequest("POST", "/api/admin/settings_save", strings.NewReader(string(raw))).WithContext(ownerCtx))
		require.Equal(t, status, rec.Code, rec.Body.String())
		require.Contains(t, rec.Body.String(), fragment)
	}
	save(400, "выберите тариф")
	st.TrialTariffID = "not-a-uuid"
	save(400, "неверный тариф")
	st.TrialTariffID = uuid.NewString()
	save(400, "удалён")
	st.TrialTariffID = empty.ID.String()
	save(400, "нет групп")
	st.TrialTariffID = selected.ID.String()
	save(200, selected.ID.String())
	saved, err := repository.LoadSettings(ctx, repo.Settings, cfg)
	require.NoError(t, err)
	require.Equal(t, selected.ID.String(), saved.TrialTariffID)
	require.Equal(t, 3, saved.TrialDays)
	st.TrialBypassGB = 5
	save(400, "включите")
	require.NoError(t, repo.Bypass.SaveConfig(ctx, repository.BypassConfig{Enabled: true, SquadIDs: []uuid.UUID{uuid.New()}}))
	save(200, `"trial_bypass_gb":5`)
	saved, err = repository.LoadSettings(ctx, repo.Settings, cfg)
	require.NoError(t, err)
	require.Equal(t, 5, saved.TrialBypassGB)
	st.TrialBypassGB = -1
	save(400, "от 0 до 1000")
	st.TrialBypassGB = 1001
	save(400, "от 0 до 1000")
	st.TrialBypassGB = 0
	require.ErrorIs(t, repo.WithTx(ctx, func(tx *repository.Repository) error { return tx.Tariff.Delete(ctx, selected.ID) }), repository.ErrTariffInUse)
	st.TrialEnabled = false
	st.TrialTariffID = ""
	save(200, `"trial_enabled":false`)
	require.NoError(t, repo.WithTx(ctx, func(tx *repository.Repository) error { return tx.Tariff.Delete(ctx, selected.ID) }))
}
