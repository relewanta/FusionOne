package service

import (
	"context"
	"errors"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/repository"
	"testing"
)

type automationBenefit struct {
	IBenefitService
	err    error
	called int
}

func (b *automationBenefit) GrantBenefit(ctx context.Context, id uuid.UUID, kind, reason string, days int) error {
	b.called++
	if kind != "automation:1" {
		return errors.New("missing idempotency key")
	}
	return b.err
}
func TestAutomationRetriesBeforeRecordingCompletion(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "retry_on_failure"}[fail], func(t *testing.T) {
			db, m, e := sqlmock.New()
			require.NoError(t, e)
			defer db.Close()
			id := uuid.New()
			benefit := &automationBenefit{}
			if fail {
				benefit.err = errors.New("panel unavailable")
			}
			svc := NewAutomationService(repository.New(db), benefit, nil)
			m.ExpectQuery("SELECT id, name").WillReturnRows(sqlmock.NewRows([]string{"id", "name", "condition", "value", "action", "days", "notification", "active"}).AddRow(1, "Return", "inactivity_days", 30, "add_days", 3, "hello", true))
			m.ExpectQuery("SELECT id FROM users").WithArgs(30, 1, 100).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(id))
			m.ExpectExec("INSERT INTO automation_pending").WithArgs(1, id).WillReturnResult(sqlmock.NewResult(0, 1))
			if !fail {
				m.ExpectExec("INSERT INTO notification_outbox").WithArgs("automation:1:"+id.String(), id, "hello").WillReturnResult(sqlmock.NewResult(0, 1))
				m.ExpectExec("WITH finished AS").WithArgs(1, id, sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(0, 1))
			}
			err := svc.ProcessAutomations(context.Background())
			if fail {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, 1, benefit.called)
			require.NoError(t, m.ExpectationsWereMet())
		})
	}
}
