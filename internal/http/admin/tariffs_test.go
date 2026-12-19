package admin

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/repository"
)

func tariffFixture() repository.Tariff {
	return repository.Tariff{ID: uuid.MustParse("10000000-0000-4000-8000-000000000001"), Name: "На месяц", Description: "Подписка", Price: 199.5, DurationDays: 30, IncludedDevices: 3, ExtraDevicePrice: 50, SortOrder: 10, SquadUUIDs: []string{"20000000-0000-4000-8000-000000000001"}}
}
func expectTariffLock(mock sqlmock.Sqlmock, t repository.Tariff) {
	mock.ExpectQuery("SELECT id, name, description, price, duration_days, included_devices, extra_device_price, is_active, sort_order FROM tariffs WHERE id = \\$1 FOR UPDATE").WithArgs(t.ID).WillReturnRows(sqlmock.NewRows([]string{"id", "name", "description", "price", "duration_days", "included_devices", "extra_device_price", "is_active", "sort_order"}).AddRow(t.ID, t.Name, t.Description, t.Price, t.DurationDays, t.IncludedDevices, t.ExtraDevicePrice, t.IsActive, t.SortOrder))
	rows := sqlmock.NewRows([]string{"squad_id"})
	for _, id := range t.SquadUUIDs {
		rows.AddRow(id)
	}
	mock.ExpectQuery("SELECT squad_id FROM tariff_squads").WithArgs(t.ID).WillReturnRows(rows)
	expectOwnerCounter(mock, "tariff", 1)
}
func sendTariff(t *testing.T, h *Handler, method string, data any, revision string) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(data)
	require.NoError(t, err)
	r := httptest.NewRequest(method, "/api/admin/tariffs", bytes.NewReader(raw))
	r.SetPathValue("id", tariffFixture().ID.String())
	r = r.WithContext(actor.WithContext(r.Context(), actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: "7", Role: "admin"}))
	r.Header.Set("If-Match", revision)
	rec := httptest.NewRecorder()
	if method == "POST" {
		h.HandleWebAdminTariffs(rec, r)
	} else {
		h.HandleWebAdminTariffItem(rec, r)
	}
	return rec
}
func TestAdminTariffValidation(t *testing.T) {
	cases := []struct {
		name   string
		change func(*repository.Tariff)
	}{
		{"empty name", func(t *repository.Tariff) { t.Name = "  " }}, {"negative price", func(t *repository.Tariff) { t.Price = -1 }}, {"precision", func(t *repository.Tariff) { t.Price = 199.999 }}, {"zero days", func(t *repository.Tariff) { t.DurationDays = 0 }}, {"too many devices", func(t *repository.Tariff) { t.IncludedDevices = 11 }}, {"negative extra", func(t *repository.Tariff) { t.ExtraDevicePrice = -1 }}, {"negative order", func(t *repository.Tariff) { t.SortOrder = -1 }}, {"bad squad", func(t *repository.Tariff) { t.SquadUUIDs = []string{"bad"} }}, {"duplicate squad", func(t *repository.Tariff) { t.SquadUUIDs = append(t.SquadUUIDs, t.SquadUUIDs[0]) }}, {"active zero price", func(t *repository.Tariff) { t.IsActive = true; t.Price = 0 }}, {"active missing servers", func(t *repository.Tariff) { t.IsActive = true; t.SquadUUIDs = nil }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h, _, mock := setupOwnerCatalogTestEnv(t)
			plan := tariffFixture()
			c.change(&plan)
			rec := sendTariff(t, h, "POST", plan, "")
			require.Equal(t, 400, rec.Code)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}
func TestAdminTariffCreateAtomicAndReplay(t *testing.T) {
	for _, failure := range []bool{false, true} {
		t.Run(map[bool]string{true: "group failure rolls back", false: "commit"}[failure], func(t *testing.T) {
			h, _, mock := setupOwnerCatalogTestEnv(t)
			plan := tariffFixture()
			mock.ExpectBegin()
			mock.ExpectQuery("INSERT INTO tariffs").WithArgs(plan.ID, plan.Name, plan.Description, plan.Price, plan.DurationDays, plan.IncludedDevices, plan.ExtraDevicePrice, plan.IsActive, plan.SortOrder).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(plan.ID))
			exec := mock.ExpectExec("INSERT INTO tariff_squads").WithArgs(plan.ID, plan.SquadUUIDs[0])
			if failure {
				exec.WillReturnError(errors.New("private database failure"))
				mock.ExpectRollback()
			} else {
				exec.WillReturnResult(sqlmock.NewResult(0, 1))
				expectOwnerCounter(mock, "tariff", 2)
				mock.ExpectExec("WITH authorized AS").WillReturnResult(sqlmock.NewResult(1, 1))
				mock.ExpectCommit()
			}
			rec := sendTariff(t, h, "POST", plan, "")
			if failure {
				require.Equal(t, 500, rec.Code)
				require.NotContains(t, rec.Body.String(), "private database")
			} else {
				require.Equal(t, 200, rec.Code)
				require.Contains(t, rec.Body.String(), "revision")
			}
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
	t.Run("retry same creation", func(t *testing.T) {
		h, _, mock := setupOwnerCatalogTestEnv(t)
		plan := tariffFixture()
		mock.ExpectBegin()
		mock.ExpectQuery("INSERT INTO tariffs").WillReturnRows(sqlmock.NewRows([]string{"id"}))
		expectTariffLock(mock, plan)
		mock.ExpectCommit()
		rec := sendTariff(t, h, "POST", plan, "")
		require.Equal(t, 200, rec.Code)
		require.Contains(t, rec.Body.String(), plan.ID.String())
		require.NoError(t, mock.ExpectationsWereMet())
	})
}
func TestAdminTariffUpdateConflictAndRollback(t *testing.T) {
	t.Run("price and servers commit together", func(t *testing.T) {
		h, _, mock := setupOwnerCatalogTestEnv(t)
		current := tariffFixture()
		updated := current
		updated.Price = 260
		updated.SquadUUIDs = []string{"20000000-0000-4000-8000-000000000002"}
		mock.ExpectBegin()
		expectTariffLock(mock, current)
		mock.ExpectExec("UPDATE tariffs SET").WithArgs(updated.Name, updated.Description, updated.Price, updated.DurationDays, updated.IncludedDevices, updated.ExtraDevicePrice, updated.IsActive, updated.SortOrder, updated.ID).WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec("DELETE FROM tariff_squads").WithArgs(updated.ID).WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec("INSERT INTO tariff_squads").WithArgs(updated.ID, updated.SquadUUIDs[0]).WillReturnResult(sqlmock.NewResult(0, 1))
		expectOwnerCounter(mock, "tariff", 2)
		mock.ExpectExec("WITH authorized AS").WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectCommit()
		rec := sendTariff(t, h, "PUT", adminTariffInput{Tariff: updated, ExpectedRevision: fixtureOwnerRevision(tariffRecord(current).Revision)}, "")
		require.Equal(t, 200, rec.Code)
		var saved adminTariffRecord
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &saved))
		require.Equal(t, updated.Price, saved.Price)
		require.Equal(t, updated.SquadUUIDs, saved.SquadUUIDs)
		require.NotEqual(t, fixtureOwnerRevision(tariffRecord(current).Revision), saved.Revision)
		require.NoError(t, mock.ExpectationsWereMet())
	})
	t.Run("stale editor", func(t *testing.T) {
		h, _, mock := setupOwnerCatalogTestEnv(t)
		plan := tariffFixture()
		mock.ExpectBegin()
		expectTariffLock(mock, plan)
		mock.ExpectRollback()
		rec := sendTariff(t, h, "PUT", adminTariffInput{Tariff: plan, ExpectedRevision: "stale"}, "")
		require.Equal(t, 409, rec.Code)
		require.NoError(t, mock.ExpectationsWereMet())
	})
	t.Run("failed group replacement", func(t *testing.T) {
		h, _, mock := setupOwnerCatalogTestEnv(t)
		plan := tariffFixture()
		mock.ExpectBegin()
		expectTariffLock(mock, plan)
		mock.ExpectExec("UPDATE tariffs SET").WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec("DELETE FROM tariff_squads").WithArgs(plan.ID).WillReturnError(errors.New("failed"))
		mock.ExpectRollback()
		rec := sendTariff(t, h, "PUT", adminTariffInput{Tariff: plan, ExpectedRevision: fixtureOwnerRevision(tariffRecord(plan).Revision)}, "")
		require.Equal(t, 500, rec.Code)
		require.NoError(t, mock.ExpectationsWereMet())
	})
	t.Run("missing tariff", func(t *testing.T) {
		h, _, mock := setupOwnerCatalogTestEnv(t)
		mock.ExpectBegin()
		mock.ExpectQuery("SELECT.*FOR UPDATE").WillReturnError(sql.ErrNoRows)
		mock.ExpectRollback()
		rec := sendTariff(t, h, "PUT", adminTariffInput{Tariff: tariffFixture(), ExpectedRevision: "missing-row"}, "")
		require.Equal(t, 404, rec.Code)
		require.NoError(t, mock.ExpectationsWereMet())
	})
}
func TestAdminTariffDeleteProtectsClientsAndPayments(t *testing.T) {
	t.Run("unused hidden draft can be deleted", func(t *testing.T) {
		h, _, mock := setupOwnerCatalogTestEnv(t)
		plan := tariffFixture()
		mock.ExpectBegin()
		expectTariffLock(mock, plan)
		mock.ExpectQuery("SELECT EXISTS").WithArgs(plan.ID, plan.ID.String(), plan.ID.String()+"|%").WillReturnRows(sqlmock.NewRows([]string{"used"}).AddRow(false))
		mock.ExpectExec("DELETE FROM tariffs").WithArgs(plan.ID).WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec("WITH authorized AS").WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectCommit()
		rec := sendTariff(t, h, "DELETE", nil, fixtureOwnerRevision(tariffRecord(plan).Revision))
		require.Equal(t, 200, rec.Code)
		require.NoError(t, mock.ExpectationsWereMet())
	})
	for _, active := range []bool{true, false} {
		t.Run(map[bool]string{true: "active", false: "used"}[active], func(t *testing.T) {
			h, _, mock := setupOwnerCatalogTestEnv(t)
			plan := tariffFixture()
			plan.IsActive = active
			mock.ExpectBegin()
			expectTariffLock(mock, plan)
			if !active {
				mock.ExpectQuery("SELECT EXISTS").WithArgs(plan.ID, plan.ID.String(), plan.ID.String()+"|%").WillReturnRows(sqlmock.NewRows([]string{"used"}).AddRow(true))
			}
			mock.ExpectRollback()
			rec := sendTariff(t, h, "DELETE", nil, fixtureOwnerRevision(tariffRecord(plan).Revision))
			require.Equal(t, 409, rec.Code)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}
