package service

import (
	"encoding/base64"
	"github.com/stretchr/testify/require"
	"strings"
	"testing"
)

func TestMergeSubscriptionLinks(t *testing.T) {
	direct := "vless://aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa@direct.example.test:443?security=reality#Direct"
	bypass := "vless://bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb@proxy.example.test:443?security=reality#Bypass"
	for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		merged, err := MergeSubscriptionLinks([]byte(direct+"\r\n"), []byte(encoding.EncodeToString([]byte(bypass+"\n"))), []byte(direct))
		require.NoError(t, err)
		decoded, err := base64.StdEncoding.DecodeString(string(merged))
		require.NoError(t, err)
		require.Equal(t, direct+"\n"+bypass+"\n", string(decoded))
	}
	for _, invalid := range []string{"", `{"outbounds":[]}`, "proxies:\n  - name: server", "https://malicious.example.test", strings.Repeat("a", 65537)} {
		_, err := MergeSubscriptionLinks([]byte(invalid))
		require.Error(t, err)
	}
}
