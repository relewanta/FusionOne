package actor

import (
	"encoding/json"
	"fmt"
	"github.com/stretchr/testify/require"
	"strings"
	"testing"
	"time"
)

func TestStaffSessionProofIsPrivateAndImmutable(t *testing.T) {
	p := Principal{Kind: Staff, Channel: HTTP, ID: "7", Role: "admin"}
	issued := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	digest := strings.Repeat("a", 64)
	bound := p.WithStaffSession(digest, issued, issued.Add(time.Hour))
	hash, at, expiry, present := bound.StaffSessionProof()
	require.True(t, present)
	require.Equal(t, digest, hash)
	require.Equal(t, issued, at)
	require.Equal(t, issued.Add(time.Hour), expiry)
	_, _, _, present = p.StaffSessionProof()
	require.False(t, present, "binding does not mutate an existing principal")
	raw, err := json.Marshal(bound)
	require.NoError(t, err)
	require.NotContains(t, string(raw), digest)
	require.NotContains(t, string(raw), "2026")
	require.NotContains(t, fmt.Sprintf("%+v", bound), digest)
	require.NoError(t, bound.Authorize(Owner, ""))
	require.Error(t, Principal{ID: "7", Role: "admin", Channel: HTTP}.WithStaffSession(digest, issued, issued.Add(time.Hour)).Authorize(Owner, ""))
}
