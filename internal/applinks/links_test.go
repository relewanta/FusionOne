package applinks

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/applinks/incylink"
)

func TestPlainAndEncryptedImports(t *testing.T) {
	target := "https://vpn.example.test/api/sub/" + strings.Repeat("a", 64) + "?format=json&v=1"
	for _, app := range []string{"happ", "incy", "v2raytun"} {
		t.Run(app, func(t *testing.T) {
			plain, err := Build(app, "", target, false, "Калитка VPN")
			require.NoError(t, err)
			require.Equal(t, target, plain.CopyURL)
			require.Contains(t, plain.ImportURL, target)
			require.False(t, plain.Encrypted)
			link, err := Build(app, "", target, true, "Калитка VPN")
			if app == "v2raytun" {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.True(t, link.Encrypted)
			require.Equal(t, link.ImportURL, link.CopyURL)
			require.NotContains(t, link.ImportURL, target)
			second, err := Build(app, "", target, true, "Калитка VPN")
			require.NoError(t, err)
			require.NotEqual(t, link.ImportURL, second.ImportURL, "fresh randomness per import")
			if app == "incy" {
				decoded, err := incylink.DecryptLink(link.ImportURL)
				require.NoError(t, err)
				require.Equal(t, target, decoded.URL)
				require.Equal(t, "Калитка VPN", decoded.Name)
			} else {
				require.True(t, strings.HasPrefix(link.ImportURL, "happ://crypt4/"))
				wire, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(link.ImportURL, "happ://crypt4/"))
				require.NoError(t, err)
				key, err := loadHappKey()
				require.NoError(t, err)
				require.Len(t, wire, key.Size())
			}
		})
	}
}

func TestHappPayloadUsesPKCS1AndUTF8WithoutExtraEncoding(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	target := "https://vpn.example.test/sub/тест?x=1&y=2"
	link, err := encryptHappWithKey(target, &key.PublicKey)
	require.NoError(t, err)
	wire, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(link, "happ://crypt4/"))
	require.NoError(t, err)
	plain, err := rsa.DecryptPKCS1v15(rand.Reader, key, wire)
	require.NoError(t, err)
	require.Equal(t, target, string(plain))
}

func TestIncyOfficialCrossPlatformVector(t *testing.T) {
	iv, err := hex.DecodeString("000102030405060708090a0b")
	require.NoError(t, err)
	link, err := incylink.EncryptLinkDeterministic("https://sub.example.com/test-vector", "", iv)
	require.NoError(t, err)
	require.Equal(t, "incy://crypt1/AAECAwQFBgcICQoLNyIQL3rDwRZqnyoD8pGKSLXP6o8NdSXQVSSALNbbUyIr__tWGFUexdIfKvvmDnuDGbmBvuppfNef6aKNZUwOm4c-Sg", link)
}

func TestInvalidImportsNeverFallBackToPlaintext(t *testing.T) {
	for _, tc := range []struct {
		id, scheme, target string
		encrypted          bool
	}{
		{"happ", "", "https://vpn.example/" + strings.Repeat("a", 600), true},
		{"incy", "", "javascript:alert(1)", true},
		{"happ", "", "https://name:password@vpn.example/sub", true},
		{"other", "javascript:alert(1)", "https://vpn.example/sub", false},
		{"happ", "happ://crypt4/", "https://vpn.example/sub", false},
		{"other", "", "https://vpn.example/sub", false},
	} {
		link, err := Build(tc.id, tc.scheme, tc.target, tc.encrypted, "")
		require.Error(t, err)
		require.Empty(t, link.ImportURL)
		require.Empty(t, link.CopyURL)
	}
}
