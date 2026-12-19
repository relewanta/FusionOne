package service

import (
	"context"
	"regexp"
	"remnawave-fusion/internal/domain/actor"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/repository"
)

func setupSupportTestEnv(t *testing.T) (*SupportService, *repository.Repository, sqlmock.Sqlmock) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)

	cfg := &config.Config{
		SupportGroupID: -100123456789,
	}

	repo := repository.New(db)
	supportSvc := NewSupportService(cfg, repo, nil)

	return supportSvc, repo, mock
}

func TestCloseTicket(t *testing.T) {
	supportSvc, _, mock := setupSupportTestEnv(t)
	ticketID := "ticket_abc123"
	userID := uuid.New()

	t.Run("Успешное закрытие открытого тикета", func(t *testing.T) {
		expectSupportActor(mock)
		mock.ExpectQuery(regexp.QuoteMeta("SELECT id, user_id, COALESCE(support_thread_id, 0), status, COALESCE(assigned_admin_id, 0), created_at, updated_at FROM tickets WHERE id = $1")).
			WithArgs(ticketID).
			WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "support_thread_id", "status", "assigned_admin_id", "created_at", "updated_at"}).
				AddRow(ticketID, userID, 555, "open", 0, time.Now(), time.Now()))

		mock.ExpectExec(regexp.QuoteMeta("UPDATE tickets SET status = $1, updated_at = $2 WHERE id = $3")).
			WithArgs("closed", sqlmock.AnyArg(), ticketID).
			WillReturnResult(sqlmock.NewResult(1, 1))

		err := supportSvc.CloseTicket(supportActorContext(), ticketID)
		assert.NoError(t, err)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("Повторное закрытие уже закрытого тикета (No-op)", func(t *testing.T) {
		expectSupportActor(mock)
		mock.ExpectQuery(regexp.QuoteMeta("SELECT id, user_id, COALESCE(support_thread_id, 0), status, COALESCE(assigned_admin_id, 0), created_at, updated_at FROM tickets WHERE id = $1")).
			WithArgs(ticketID).
			WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "support_thread_id", "status", "assigned_admin_id", "created_at", "updated_at"}).
				AddRow(ticketID, userID, 555, "closed", 0, time.Now(), time.Now()))

		err := supportSvc.CloseTicket(supportActorContext(), ticketID)
		assert.NoError(t, err)
		assert.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestReplyToTicket_Validation(t *testing.T) {
	supportSvc, _, mock := setupSupportTestEnv(t)
	ticketID := "ticket_abc123"
	userID := uuid.New()

	t.Run("Ошибка если текст ответа и файл пустые", func(t *testing.T) {
		expectSupportActor(mock)
		expectSupportActor(mock)
		mock.ExpectBegin()
		mock.ExpectExec("INSERT INTO support_ingress_usage").WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()

		mock.ExpectQuery(regexp.QuoteMeta("SELECT id, user_id, COALESCE(support_thread_id, 0), status, COALESCE(assigned_admin_id, 0), created_at, updated_at FROM tickets WHERE id = $1")).
			WithArgs(ticketID).
			WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "support_thread_id", "status", "assigned_admin_id", "created_at", "updated_at"}).
				AddRow(ticketID, userID, 555, "open", 0, time.Now(), time.Now()))

		err := supportSvc.ReplyToTicket(supportActorContext(), ReplyRequest{
			TicketID: ticketID,
			Text:     "",
		})
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "заполните текст")
		assert.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestSupportMessageValidation(t *testing.T) {
	require.True(t, isAllowedMimeType("text/plain; charset=utf-8"))
	require.Equal(t, "text/plain", DetectSupportContentType([]byte("Диагностика соединения")))
	require.NoError(t, ValidateSupportMessage("Текст <без HTML> & скобки", nil, ""))
	require.Error(t, ValidateSupportMessage("  ", nil, ""))
	require.NoError(t, ValidateSupportMessage(strings.Repeat("Я", 4096), nil, ""))
	require.Error(t, ValidateSupportMessage(strings.Repeat("Я", 4097), nil, ""))
	require.Error(t, ValidateSupportMessage("Вложение", []byte("<script>alert(1)</script>"), "text/html"))
}

func supportActorContext() context.Context {
	return actor.WithContext(context.Background(), actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: "7", Role: "admin"})
}
func expectSupportActor(mock sqlmock.Sqlmock) {
	mock.ExpectQuery("SELECT id, login, password_hash, role, name, telegram_id, created_at FROM admin_users WHERE id").WithArgs(7).WillReturnRows(sqlmock.NewRows([]string{"id", "login", "password_hash", "role", "name", "telegram_id", "created_at"}).AddRow(7, "fixture", "unused", "admin", "Fixture", 77, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)))
}
