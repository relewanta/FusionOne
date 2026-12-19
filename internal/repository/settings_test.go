package repository

import (
	"testing"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/config"
)

func TestMissingTrialSettingDefaultsClosedRegardlessOfConfiguredDays(t *testing.T) {
	for name, cfg := range map[string]*config.Config{
		"no config":           nil,
		"positive trial days": &config.Config{TrialDays: 3},
	} {
		t.Run(name, func(t *testing.T) {
			settings, err := settingsFromValues(map[string]string{}, cfg)
			require.NoError(t, err)
			require.False(t, settings.TrialEnabled)
		})
	}
}

func TestPersistedTrialSettingOverridesFailClosedDefault(t *testing.T) {
	settings, err := settingsFromValues(map[string]string{
		"trial_enabled": "false",
		"trial_days":    "3",
	}, &config.Config{TrialDays: 3})
	require.NoError(t, err)
	require.False(t, settings.TrialEnabled)

	settings, err = settingsFromValues(map[string]string{
		"trial_enabled": "true",
		"trial_days":    "3",
	}, &config.Config{TrialDays: 3})
	require.NoError(t, err)
	require.True(t, settings.TrialEnabled)
}
