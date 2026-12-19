package service

import (
	"context"
	"database/sql/driver"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
	"remnawave-fusion/internal/repository"
	"testing"
)

type hashOf string

func (value hashOf) Match(input driver.Value) bool {
	hash, ok := input.(string)
	return ok && bcrypt.CompareHashAndPassword([]byte(hash), []byte(value)) == nil
}
func TestAdminCredentialsValidation(t *testing.T) {
	for _, row := range []struct {
		login, password, role, name string
		tg                          int64
	}{{"a", "long-test-password", "admin", "Name", 0}, {"valid", "short", "admin", "Name", 0}, {"valid", "long-test-password", "owner", "Name", 0}, {"valid", "long-test-password", "moderator", " ", 0}, {"valid", "long-test-password", "moderator", "Name", -1}} {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		service := NewAdminService(repository.New(db))
		require.Error(t, service.CreateTeamMember(context.Background(), row.login, row.password, row.role, row.name, row.tg))
		require.NoError(t, mock.ExpectationsWereMet())
		db.Close()
	}
}
func TestAdminCredentialsHashPreservesPasswordWhitespace(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	password := "  twelve chars  "
	mock.ExpectQuery("INSERT INTO admin_users").WithArgs("member", hashOf(password), "moderator", "Member", int64(123), sqlmock.AnyArg()).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(9))
	require.NoError(t, NewAdminService(repository.New(db)).CreateTeamMember(context.Background(), " member ", password, "moderator", "Member", 123))
	require.NoError(t, mock.ExpectationsWereMet())
}
