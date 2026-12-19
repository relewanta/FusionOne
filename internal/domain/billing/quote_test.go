package billing

import (
	"encoding/json"
	"os"
	"testing"
)

// The same fixtures are consumed by frontend/tests/unit/pricing.test.js.
func TestSubscriptionQuotesMatchSharedContract(t *testing.T) {
	data, err := os.ReadFile("../../../testdata/subscription-quotes.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name              string
		Plan              Plan
		Devices, Discount int
		Amount            float64
		EffectiveDevices  int `json:"effective_devices"`
	}
	if err = json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("empty quote contract")
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			got := SubscriptionQuote(c.Plan, c.Devices, c.Discount)
			if got.Amount != c.Amount || got.Devices != c.EffectiveDevices {
				t.Fatalf("got %+v, want amount=%v devices=%d", got, c.Amount, c.EffectiveDevices)
			}
		})
	}
}
