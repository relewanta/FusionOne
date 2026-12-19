package auth

import (
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestRestoreFileCapabilitiesEpochExpiryAndLoginSeparation(t *testing.T) {
	now := time.Date(2026, 10, 26, 12, 0, 0, 0, time.UTC)
	p := RestoreSessionPolicy{Epoch: uuid.NewString(), CompletedAt: now.Add(-time.Minute), ClockSkewKnown: true}
	secret := "synthetic-restore-file-secret-32bytes"
	ticket, err := p.IssueFileDownload(secret, "one", now)
	require.NoError(t, err)
	require.NoError(t, p.ValidateFileDownload(secret, "one", ticket, now))
	require.Error(t, p.ValidateFileDownload(secret, "two", ticket, now))
	require.Error(t, p.ValidateFileDownload(secret, "one", ticket, now.Add(FileDownloadTTL)))
	require.Error(t, p.ValidateFileDownload(secret, "one", ticket, now.Add(-time.Second)))
	_, err = p.ValidateUser(ticket, secret, now)
	require.Error(t, err)
	require.Error(t, ValidateFileDownload(secret, "one", ticket, now))
	legacy, err := GenerateFileDownload(secret, "one", now)
	require.NoError(t, err)
	require.Error(t, p.ValidateFileDownload(secret, "one", legacy, now))
	next := p
	next.Epoch = uuid.NewString()
	require.Error(t, next.ValidateFileDownload(secret, "one", ticket, now))
	next = p
	next.Hold = true
	require.Error(t, next.ValidateFileDownload(secret, "one", ticket, now))
}
