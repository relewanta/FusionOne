// Package entitlement contains the pure temporal/source reference allocator.
// Production writers are migrated in the separate R1 consumer tasks.
package entitlement

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"remnawave-fusion/internal/domain/billing"
)

type Code = billing.Code
type Terms = billing.Terms
type ServerTariff = billing.ServerTariff
type Selection = billing.Selection
type Calculation = billing.Calculation

const InvalidInput = billing.InvalidInput
const PolicyRequired = billing.PolicyRequired

func TermsFromServer(config ServerTariff) (Terms, error) { return billing.TermsFromServer(config) }
func Amount(terms Terms, base, quantity, seconds int64) (Calculation, error) {
	return billing.Amount(terms, base, quantity, seconds)
}
func DecodeSelection(raw []byte) (Selection, error) { return billing.DecodeSelection(raw) }
func fingerprint(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	h := sha256.Sum256(raw)
	return hex.EncodeToString(h[:])
}
