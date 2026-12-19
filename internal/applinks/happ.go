package applinks

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"sync"
)

// Happ crypt4 public key, published by @kastov/cryptohapp (MIT), also used
// by remnawave/subscription-page. This is a public protocol key, not a secret.
const happPublicKey = `-----BEGIN PUBLIC KEY-----
MIICIjANBgkqhkiG9w0BAQEFAAOCAg8AMIICCgKCAgEA3UZ0M3L4K+WjM3vkbQnz
ozHg/cRbEXvQ6i4A8RVN4OM3rK9kU01FdjyoIgywve8OEKsFnVwERZAQZ1Trv60B
hmaM76QQEE+EUlIOL9EpwKWGtTL5lYC1sT9XJMNP3/CI0gP5wwQI88cY/xedpOEB
W72EmOOShHUm/b/3m+HPmqwc4ugKj5zWV5SyiT829aFA5DxSjmIIFBAms7DafmSq
LFTYIQL5cShDY2u+/sqyAw9yZIOoqW2TFIgIHhLPWek/ocDU7zyOrlu1E0SmcQQb
LFqHq02fsnH6IcqTv3N5Adb/CkZDDQ6HvQVBmqbKZKf7ZdXkqsc/Zw27xhG7OfXC
tUmWsiL7zA+KoTd3avyOh93Q9ju4UQsHthL3Gs4vECYOCS9dsXXSHEY/1ngU/hjO
WFF8QEE/rYV6nA4PTyUvo5RsctSQL/9DJX7XNh3zngvif8LsCN2MPvx6X+zLouBX
zgBkQ9DFfZAGLWf9TR7KVjZC/3NsuUCDoAOcpmN8pENBbeB0puiKMMWSvll36+2M
YR1Xs0MgT8Y9TwhE2+TnnTJOhzmHi/BxiUlY/w2E0s4ax9GHAmX0wyF4zeV7kDkc
vHuEdc0d7vDmdw0oqCqWj0Xwq86HfORu6tm1A8uRATjb4SzjTKclKuoElVAVa5Jo
oh/uZMozC65SmDw+N5p6Su8CAwEAAQ==
-----END PUBLIC KEY-----`

var loadHappKey = sync.OnceValues(func() (*rsa.PublicKey, error) {
	block, _ := pem.Decode([]byte(happPublicKey))
	if block == nil {
		return nil, errors.New("invalid Happ public key")
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	key, ok := parsed.(*rsa.PublicKey)
	if !ok {
		return nil, errors.New("invalid Happ key type")
	}
	return key, nil
})

func encryptHapp(target string) (string, error) {
	key, err := loadHappKey()
	if err != nil {
		return "", err
	}
	return encryptHappWithKey(target, key)
}

func encryptHappWithKey(target string, key *rsa.PublicKey) (string, error) {
	// PKCS#1 v1.5 is required by the Happ crypt4 wire protocol.
	ciphertext, err := rsa.EncryptPKCS1v15(rand.Reader, key, []byte(target))
	if err != nil {
		return "", errors.New("cannot encrypt Happ link: URL exceeds crypt4 limit")
	}
	return "happ://crypt4/" + base64.StdEncoding.EncodeToString(ciphertext), nil
}
