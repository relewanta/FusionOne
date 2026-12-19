package repository

import (
	"context"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
	"strings"
	"testing"
)

func TestOwnerVersionAuditProjection(t *testing.T) {
	digest := strings.Repeat("a", 64)
	for _, v := range []string{"1", "9223372036854775807"} {
		got, err := ownerAuditVersion("v1:" + v + ":" + digest)
		require.NoError(t, err)
		require.Equal(t, "v1:"+v, got)
		require.NotContains(t, got, digest)
	}
	got, err := ownerAuditVersion("")
	require.NoError(t, err)
	require.Empty(t, got)
	for _, s := range []string{digest, "v1:0:" + digest, "v1:-1:" + digest, "v1:01:" + digest, "v1:+1:" + digest, "v1:9223372036854775808:" + digest, "v2:1:" + digest, "v1:1:secret", "v1:1:" + strings.Repeat("A", 64), "v1:1:" + digest + ":more"} {
		_, err := ownerAuditVersion(s)
		require.Error(t, err)
	}
}
func TestOwnerVersionFailsClosed(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	r := New(db)
	ctx := context.Background()
	digest := strings.Repeat("a", 64)
	require.Error(t, r.LockOwnerSettings(ctx))
	for _, resource := range []string{"unknown", "settings"} {
		_, err = r.OwnerRecordRevision(ctx, resource, "invalid", digest)
		require.Error(t, err)
	}
	_, err = r.OwnerRecordRevision(ctx, "tariff", "synthetic", "bad")
	require.Error(t, err)
	mock.ExpectQuery("SELECT owner_revision FROM tariffs").WithArgs("synthetic").WillReturnRows(sqlmock.NewRows([]string{"revision"}).AddRow(0))
	_, err = r.OwnerRecordRevision(ctx, "tariff", "synthetic", digest)
	require.Error(t, err)
	mock.ExpectQuery("SELECT revision FROM owner_config_revisions").WillReturnRows(sqlmock.NewRows([]string{"revision"}))
	_, err = r.OwnerRecordRevision(ctx, "settings", "singleton", digest)
	require.Error(t, err)
	require.NoError(t, mock.ExpectationsWereMet())
}
