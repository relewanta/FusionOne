package config

import (
	"strings"
	"testing"
)

func TestBootstrapByteBoundaries(t *testing.T) {
	for _, v := range []string{"", strings.Repeat("a", 11), strings.Repeat("a", 73), strings.Repeat("я", 37)} {
		if ValidateBootstrapPassword(v) == nil {
			t.Fatal("unsafe bootstrap accepted")
		}
	}
	for _, v := range []string{strings.Repeat("a", 12), strings.Repeat("a", 72), strings.Repeat("я", 6)} {
		if ValidateBootstrapPassword(v) != nil {
			t.Fatal("valid byte boundary rejected")
		}
	}
}
func TestMFAConfigurationExplicitAndSanitized(t *testing.T) {
	key := "a2tra2tra2tra2tra2tra2tra2tra2tra2tra2tra2s="
	for _, raw := range []string{"", `null`, `{"v1":"bad"}`, `{"v1":"` + key + `","v1":"` + key + `"}`, `{"v1":"` + key + `"} {}`} {
		if _, e := ParseMFAKeyring("v1", raw); e == nil || strings.Contains(e.Error(), key) {
			t.Fatal("invalid config accepted/leaked")
		}
	}
	if _, e := ParseMFAKeyring("v1", `{"v1":"`+key+`"}`); e != nil {
		t.Fatal(e)
	}
}

func TestTelegramPolicyRequiresExplicitProfile(t *testing.T) {
	for _, v := range [][3]string{{"fixture-bot", "", ""}, {"fixture-bot", "300", ""}, {"fixture-bot", "0", "86400"}, {"fixture-bot", "82800", "86400"}, {"fixture-bot", "300", "299"}, {"fixture-bot", "300", "604801"}} {
		if _, _, e := TelegramSessionPolicy(v[0], v[1], v[2]); e == nil {
			t.Fatal("invalid/implicit session profile accepted")
		}
	}
	if a, b, e := TelegramSessionPolicy("fixture-bot", "300", "86400"); e != nil || a != 300 || b != 86400 {
		t.Fatal(e)
	}
	if a, b, e := TelegramSessionPolicy("", "", ""); e != nil || a != 0 || b != 0 {
		t.Fatal("disabled MiniApp configuration rejected")
	}
}

func TestActivityRetentionHasNoDefault(t *testing.T) {
	if d, e := ActivityRetentionPolicy(""); e != nil || d != 0 {
		t.Fatal("missing profile must disable collection")
	}
	for _, raw := range []string{"0", "-1", "unknown", "106752"} {
		if _, e := ActivityRetentionPolicy(raw); e == nil {
			t.Fatal("invalid retention accepted")
		}
	}
	if d, e := ActivityRetentionPolicy("1"); e != nil || d != 1 {
		t.Fatal(e)
	}
}
