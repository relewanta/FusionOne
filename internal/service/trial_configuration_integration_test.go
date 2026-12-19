package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	remapi "github.com/Jolymmiles/remnawave-api-go/v3/api"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/testutil"
)

func TestExplicitTrialServersAndRecovery(t *testing.T) {
	db := testutil.Postgres(t)
	repo := repository.New(db)
	ctx := context.Background()
	cfg := &config.Config{TrialDays: 3, JWTUserSecret: "test-only", SubBaseURL: "https://sub.example.test"}
	first := repository.Tariff{ID: uuid.New(), Name: "First, without servers", DurationDays: 30, IncludedDevices: 3, SortOrder: 0}
	selected := repository.Tariff{ID: uuid.New(), Name: "Hidden trial servers", DurationDays: 365, IncludedDevices: 10, SortOrder: 99, SquadUUIDs: []string{uuid.NewString()}}
	require.NoError(t, repo.Tariff.Create(ctx, &first))
	require.NoError(t, repo.Tariff.Create(ctx, &selected))
	// Even a valid first active tariff must never become an implicit fallback.
	_, err := db.Exec(`UPDATE tariffs SET is_active=TRUE WHERE id=$1`, first.ID)
	require.NoError(t, err)
	id := uuid.New()
	_, err = db.Exec(`INSERT INTO users(id,devices_count)VALUES($1,0)`, id)
	require.NoError(t, err)
	var configuration *repository.TrialConfigurationError
	vpn := NewVPNService(cfg, repo, nil)
	_, err = vpn.getSquadsForUser(ctx, id)
	require.ErrorAs(t, err, &configuration)
	require.NoError(t, repo.Settings.Set(ctx, "trial_tariff_id", first.ID.String()))
	_, err = vpn.getSquadsForUser(ctx, id)
	require.ErrorAs(t, err, &configuration)
	require.NoError(t, repo.Settings.Set(ctx, "trial_tariff_id", uuid.NewString()))
	_, err = vpn.getSquadsForUser(ctx, id)
	require.ErrorAs(t, err, &configuration)
	require.NoError(t, repo.Settings.Set(ctx, "trial_tariff_id", selected.ID.String()))
	groups, err := vpn.getSquadsForUser(ctx, id)
	require.NoError(t, err)
	require.Equal(t, selected.SquadUUIDs[0], groups[0].String())
	_, err = db.Exec(`UPDATE tariffs SET sort_order=1000-sort_order`)
	require.NoError(t, err)
	groups, err = vpn.getSquadsForUser(ctx, id)
	require.NoError(t, err)
	require.Equal(t, selected.SquadUUIDs[0], groups[0].String())

	remote := remapi.UserItemInfo{ActiveInternalSquads: []remapi.ActiveInternalSquad{}, ID: 42, Username: "trial", ShortUuid: "trialshort", Status: remapi.UserItemInfoStatusACTIVE, TrafficLimitStrategy: remapi.UserItemInfoTrafficLimitStrategyNORESET, ExpireAt: time.Now().Add(time.Hour), CreatedAt: time.Now(), UpdatedAt: time.Now(), VlessUuid: uuid.New(), Email: remapi.NilString{Null: true}, TelegramId: remapi.NilInt{Null: true}, Tag: remapi.NilString{Null: true}, Description: remapi.NilString{Null: true}, HwidDeviceLimit: remapi.NilInt{Value: 2}, ExternalSquadUuid: remapi.NilUUID{Null: true}, LastTrafficResetAt: remapi.NilDateTime{Null: true}, SubRevokedAt: remapi.NilDateTime{Null: true}, UserTraffic: remapi.UserTrafficItem{}}
	var mu sync.Mutex
	offline := true
	var sent map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if offline {
			w.WriteHeader(503)
			w.Write([]byte(`{"message":"offline","statusCode":503}`))
			return
		}
		if r.Method != "GET" {
			json.NewDecoder(r.Body).Decode(&sent)
		}
		json.NewEncoder(w).Encode(map[string]interface{}{"response": remote})
	}))
	defer server.Close()
	c, err := remapi.NewClient(server.URL, remapi.StaticToken{Token: "test-only"}, remapi.WithClient(server.Client()))
	require.NoError(t, err)
	vpn = NewVPNService(cfg, repo, remapi.NewClientExt(c))
	benefits := NewBenefitService(cfg, repo, vpn, nil)
	require.NoError(t, repo.Settings.SetMultiple(ctx, map[string]string{"terms_url": "https://example.test/terms", "privacy_url": "https://example.test/privacy", "trial_enabled": "true", "trial_days": "2", "trial_devices": "2"}))
	st, err := repository.LoadSettings(ctx, repo.Settings, cfg)
	require.NoError(t, err)
	require.NoError(t, NewOnboardingService(repo, cfg).Accept(ctx, id, st.LegalVersion(), "miniapp"))
	require.Error(t, benefits.GrantInitialBenefit(ctx, id))
	frozen, err := repo.EntitledSquads(ctx, id)
	require.NoError(t, err)
	require.Nil(t, frozen, "failed activation must not freeze incorrect groups")
	u, err := repo.User.GetByID(ctx, id)
	require.NoError(t, err)
	require.False(t, u.ExpireAt.Valid)
	require.NoError(t, repo.Settings.Set(ctx, "trial_tariff_id", ""))
	err = benefits.GrantInitialBenefit(ctx, id)
	require.ErrorAs(t, err, &configuration)
	require.NoError(t, repo.FailInitialBenefit(ctx, id, configuration.Error(), "configuration"))
	pending, err := repo.InitialTrialState(ctx, id)
	require.NoError(t, err)
	require.Equal(t, "configuration_error", pending.Status)
	require.Contains(t, pending.LastError, "Настройки")
	// Fixing the selection repairs the same queue entry, without new consent.
	replacement := uuid.NewString()
	selected.SquadUUIDs = []string{replacement}
	require.NoError(t, repo.WithTx(ctx, func(tx *repository.Repository) error { return tx.Tariff.Update(ctx, &selected) }))
	require.NoError(t, repo.Settings.Set(ctx, "trial_tariff_id", selected.ID.String()))
	mu.Lock()
	offline = false
	mu.Unlock()
	require.NoError(t, benefits.GrantInitialBenefit(ctx, id))
	require.NoError(t, repo.FinishInitialBenefit(ctx, id))
	frozen, err = repo.EntitledSquads(ctx, id)
	require.NoError(t, err)
	require.Equal(t, []string{replacement}, frozen)
	u, err = repo.User.GetByID(ctx, id)
	require.NoError(t, err)
	require.Equal(t, 2, u.DevicesCount)
	require.WithinDuration(t, time.Now().Add(48*time.Hour), u.ExpireAt.Time, 5*time.Second)
	mu.Lock()
	require.Equal(t, []interface{}{replacement}, sent["activeInternalSquads"])
	mu.Unlock()
	// Configuration changes and disabling new trials cannot move active users.
	require.NoError(t, repo.Settings.SetMultiple(ctx, map[string]string{"trial_tariff_id": "", "trial_enabled": "false"}))
	selected.SquadUUIDs = []string{uuid.NewString()}
	require.NoError(t, repo.WithTx(ctx, func(tx *repository.Repository) error { return tx.Tariff.Update(ctx, &selected) }))
	require.NoError(t, vpn.SyncSubscription(ctx, id))
	mu.Lock()
	require.Equal(t, []interface{}{replacement}, sent["activeInternalSquads"])
	mu.Unlock()
	// A trial snapshot must never overwrite a concurrent paid entitlement.
	paidGroups := []string{uuid.NewString()}
	raw, _ := json.Marshal(paidGroups)
	_, err = db.Exec(`UPDATE users SET tariff_id=$2,entitled_squads=$3 WHERE id=$1`, id, selected.ID, string(raw))
	require.NoError(t, err)
	require.NoError(t, repo.SetTrialEntitledSquads(ctx, id, []string{replacement}))
	groups, err = vpn.getSquadsForUser(ctx, id)
	require.NoError(t, err)
	require.Equal(t, paidGroups[0], groups[0].String())
}
