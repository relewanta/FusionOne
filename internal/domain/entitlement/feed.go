package entitlement

import "time"

type FeedIdentity struct {
	ID, Mode      string
	Epoch         int64
	NativeEnabled bool   `json:"native_enabled"`
	RemoteRef     string `json:"-"`
}

func (FeedIdentity) String() string     { return "[private feed identity]" }
func (v FeedIdentity) GoString() string { return v.String() }

type FeedSnapshot struct {
	OwnerID, Revision string
	ExpiresAt         time.Time
	HasTelegram       bool
	Identities        []FeedIdentity
}
