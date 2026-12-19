package traffic

import "time"

// Internal delivery claim; contains no channel credentials or money command.
type ExhaustionNotice struct {
	OwnerID, IdentityID, RestoreEpoch, Lease      string
	IdentityEpoch, Generation, Credited, Attempts int64
	OriginalDueAt, LeaseUntil                     time.Time
}

func (ExhaustionNotice) String() string     { return "[private exhaustion claim]" }
func (v ExhaustionNotice) GoString() string { return v.String() }
