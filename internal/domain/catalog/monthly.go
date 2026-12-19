package catalog

// Confirmed owner rates; durations use the existing exact UTC day contract.
const (
	MaximumDevices    int64 = 10
	MonthlyDays       int64 = 30
	MonthlySeconds    int64 = 2592000
	MonthlyBaseMinor  int64 = 19900
	MonthlyPlaceMinor int64 = 5000
)

type MonthlyPricing struct {
	Currency        string `json:"currency"`
	PeriodDays      int64  `json:"period_days"`
	PeriodSeconds   int64  `json:"period_seconds"`
	IncludedDevices int    `json:"included_devices"`
	BaseMinor       int64  `json:"base_minor"`
	PlaceMinor      int64  `json:"extra_place_minor"`
}

func ApprovedMonthlyPricing() MonthlyPricing {
	return MonthlyPricing{"RUB", MonthlyDays, MonthlySeconds, IncludedDevices, MonthlyBaseMinor, MonthlyPlaceMinor}
}
func MonthlyAmountMinor(devices int64) (int64, error) {
	if devices < IncludedDevices || devices > MaximumDevices {
		return 0, ErrInvalid
	}
	extra := devices - IncludedDevices
	return MonthlyBaseMinor + extra*MonthlyPlaceMinor, nil
}

// ApplyApprovedMonthlyPricing prepares a draft, not publication authority.
// Caller still supplies verified routing, rounding and PSP constraints; existing
// CatalogPublisher and order quote limits must authorize every real sale.
func ApplyApprovedMonthlyPricing(v ServerOffer) ServerOffer {
	v.DurationDays = MonthlyDays
	v.BaseMinor = MonthlyBaseMinor
	v.SeatRateMinor = MonthlyPlaceMinor
	v.RateBasisSeconds = MonthlySeconds
	v.IncludedDevices = IncludedDevices
	v.Currency = "RUB"
	v.SaleState = "draft"
	return v
}
