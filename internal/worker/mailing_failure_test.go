package worker

import (
	"context"
	"errors"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/repository"
	"testing"
)

func TestMailingDatabaseFailureCannotMarkCampaignCompleted(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	repo := repository.New(db)
	mock.ExpectQuery("SELECT text_content").WithArgs(7).WillReturnRows(sqlmock.NewRows([]string{"text_content", "media_type", "media_file_id", "reply_markup", "status", "last_processed_serial", "success_count", "failed_count"}).AddRow("Hello", "text", "", "", "pending", 0, 0, 0))
	mock.ExpectExec("UPDATE mailings SET status").WithArgs("processing", 7).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery("SELECT id, serial_id, telegram_id, email FROM users").WithArgs(0, 500).WillReturnError(errors.New("database interrupted"))
	err = HandleMailingTask(repo, nil)(context.Background(), asynq.NewTask(TaskMailingProcess, []byte(`{"mailing_id":7}`)))
	require.ErrorContains(t, err, "database interrupted")
	require.NoError(t, mock.ExpectationsWereMet())
}
