package service

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/repository"
)

// Any attempt to call VPN through this nil embedded interface fails the test.
type publicReadOfflineVPN struct{ IVPNService }

func TestPublicReadSQLProfileDoesNotRequirePanel(t *testing.T) {
	db := bypassTestDB(t)
	repo := repository.New(db)
	ctx := context.Background()
	owner := uuid.New()
	tariff := uuid.New()
	_, err := db.Exec(`INSERT INTO tariffs(id,name,price,duration_days,included_devices,extra_device_price,is_active) VALUES($1,'Hidden owned',100,30,3,10,false)`, tariff)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO users(id,tariff_id,devices_count,is_active,active_discount) VALUES($1,$2,3,false,0)`, owner, tariff)
	require.NoError(t, err)
	s := NewUserService(&config.Config{}, repo, publicReadOfflineVPN{})
	profile, err := s.GetProfileView(ctx, owner)
	require.NoError(t, err)
	require.Equal(t, owner.String(), profile.User.ID)
	require.True(t, profile.HasBought)
	require.Equal(t, tariff.String(), profile.User.TariffID)
}
