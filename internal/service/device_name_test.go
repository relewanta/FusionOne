package service

import (
	"github.com/stretchr/testify/require"
	"testing"
)

func TestDeviceDisplayName(t *testing.T) {
	for _, tc := range []struct{ model, platform, agent, want string }{
		{"iPhone 17 Pro", "iOS", "Happ/4.7.1/iOS/17912108360521999508", "iPhone 17 Pro"},
		{"Samsung Galaxy S25", "Android", "Happ/4.7.1/Android/id", "Samsung Galaxy S25"},
		{"", "Android", "Happ/4.7.1/Android/17912108360521999508", "Устройство Android · Happ"},
		{"unknown", "", "Incy/2.0/Windows/secret", "Компьютер с Windows · Incy"},
		{"", "", "Mozilla/5.0 (iPad; CPU OS 18)", "iPad"},
		{" Android ", "", "v2rayTun/Android/id", "Устройство Android · v2rayTun"},
		{"\n iPhone\t17 Pro ", "", "", "iPhone 17 Pro"},
		{"", "", "unrecognized/secret-id", "Устройство"},
	} {
		t.Run(tc.want, func(t *testing.T) { require.Equal(t, tc.want, deviceDisplayName(tc.model, tc.platform, tc.agent)) })
	}
}
