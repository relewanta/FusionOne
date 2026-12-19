package order

import (
	"encoding/json"
	"os"
	"testing"
)

func TestWireFixtures(t *testing.T) {
	raw, e := os.ReadFile("../../../testdata/p007-order-contracts.json")
	if e != nil {
		t.Fatal(e)
	}
	var f struct {
		Scope string
		Cases []struct {
			ID      string
			Type    string
			Context struct {
				Owner        string
				MaximumKnown bool  `json:"maximum_known"`
				MaximumMinor int64 `json:"maximum_minor"`
			}
			Raw, Want string
		}
	}
	if e = json.Unmarshal(raw, &f); e != nil || f.Scope != "synthetic_only" || len(f.Cases) == 0 {
		t.Fatal("invalid fixture scope", e)
	}
	seen := map[string]bool{}
	for _, c := range f.Cases {
		if seen[c.ID] || c.ID == "" {
			t.Fatal("duplicate/missing case")
		}
		seen[c.ID] = true
		t.Run(c.ID, func(t *testing.T) {
			ctx := Context{c.Context.Owner, c.Context.MaximumKnown, c.Context.MaximumMinor}
			var err error
			switch c.Type {
			case "quote":
				_, err = DecodeQuote([]byte(c.Raw), ctx)
			case "request":
				_, err = DecodeRequest([]byte(c.Raw), ctx)
			case "error":
				_, err = DecodeError([]byte(c.Raw))
			default:
				t.Fatal("unknown case type")
			}
			got := "ok"
			if err != nil {
				got = err.Error()
			}
			if got != c.Want {
				t.Fatalf("got %s want %s", got, c.Want)
			}
		})
	}
}
