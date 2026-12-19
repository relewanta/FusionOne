// Package billing contains deterministic billing rules without infrastructure.
package billing

import "math"

const MaxDevices = 10

type Plan struct {
	Price            float64 `json:"price"`
	IncludedDevices  int     `json:"included_devices"`
	ExtraDevicePrice float64 `json:"extra_device_price"`
}

type Quote struct {
	Amount  float64
	Devices int
}

// SubscriptionQuote expects a validated plan and discount. Device validation
// belongs at the use-case boundary; the quote applies the included-device floor.
func SubscriptionQuote(plan Plan, devices, discount int) Quote {
	devices = max(devices, plan.IncludedDevices)
	// Plan prices are validated to two decimal places at the boundary. Perform
	// arithmetic in kopecks to avoid a half-kopeck rounding down due to floats.
	cents := int64(math.Round(plan.Price*100)) + int64(devices-plan.IncludedDevices)*int64(math.Round(plan.ExtraDevicePrice*100))
	if discount > 0 {
		cents = (cents*int64(100-discount) + 50) / 100
	}
	return Quote{Amount: float64(cents) / 100, Devices: devices}
}
