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

func bypassPackageFixture() repository.BypassPackage {
	return repository.BypassPackage{ID: uuid.MustParse("50000000-0000-4000-8000-000000000010"), Name: "10 ГБ", TrafficBytes: 10_000_000_000, Price: 10, IsActive: true}
}

func expectPackageLock(mock sqlmock.Sqlmock, p *repository.BypassPackage) {
	q := mock.ExpectQuery("SELECT id,name,traffic_bytes,price,is_active FROM bypass_packages WHERE id=\\$1 FOR UPDATE").WithArgs(bypassPackageFixture().ID)
	if p == nil {
		q.WillReturnError(sql.ErrNoRows)
		return
	}
	q.WillReturnRows(sqlmock.NewRows([]string{"id", "name", "traffic_bytes", "price", "is_active"}).AddRow(p.ID, p.Name, p.TrafficBytes, p.Price, p.IsActive))
	expectOwnerCounter(mock, "gb_package", 1)
}

func sendPackage(t *testing.T, h *Handler, p repository.BypassPackage, revision string) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(struct {
		repository.BypassPackage
		ExpectedRevision string `json:"expected_revision"`
	}{p, revision})
	require.NoError(t, err)
	r := httptest.NewRequest("PUT", "/api/admin/bypass/packages/"+p.ID.String(), bytes.NewReader(body))
	r.SetPathValue("id", p.ID.String())
	r = r.WithContext(actor.WithContext(r.Context(), actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: "7", Role: "admin"}))
	rec := httptest.NewRecorder()
	h.HandleBypassPackage(rec, r)
	return rec
}

func TestAdminBypassPackageValidation(t *testing.T) {
	for _, mutate := range []func(*repository.BypassPackage){
		func(p *repository.BypassPackage) { p.Price = 1.001 },
		func(p *repository.BypassPackage) { p.Price = 0 },
		func(p *repository.BypassPackage) { p.TrafficBytes = 0 },
		func(p *repository.BypassPackage) { p.Name = "  " },
	} {
		h, _, mock := setupOwnerCatalogTestEnv(t)
		p := bypassPackageFixture()
		mutate(&p)
		require.Equal(t, 400, sendPackage(t, h, p, "new").Code)
		require.NoError(t, mock.ExpectationsWereMet())
	}
}

func TestAdminBypassPackageConflictAndSave(t *testing.T) {
	for _, mode := range []string{"stale", "missing", "failed", "commit"} {
		t.Run(mode, func(t *testing.T) {
			h, _, mock := setupOwnerCatalogTestEnv(t)
			current := bypassPackageFixture()
			updated := current
			updated.Price = 15.5
			revision := fixtureOwnerRevision(bypassPackageRecord(current).Revision)
			mock.ExpectBegin()
			if mode == "missing" {
				expectPackageLock(mock, nil)
			} else {
				expectPackageLock(mock, &current)
			}
			status := 409
			switch mode {
			case "stale":
				revision = "stale"
			case "missing":
				status = 404
			case "failed", "commit":
				exec := mock.ExpectExec("INSERT INTO bypass_packages").WithArgs(updated.ID, updated.Name, updated.TrafficBytes, updated.Price, updated.IsActive)
				if mode == "failed" {
					exec.WillReturnError(errors.New("private db failure"))
					status = 500
				} else {
					exec.WillReturnResult(sqlmock.NewResult(0, 1))
					status = 200
				}
			}
			if status == 200 {
				expectOwnerCounter(mock, "gb_package", 2)
				mock.ExpectExec("WITH authorized AS").WillReturnResult(sqlmock.NewResult(1, 1))
				mock.ExpectCommit()
			} else {
				mock.ExpectRollback()
			}
			rec := sendPackage(t, h, updated, revision)
			require.Equal(t, status, rec.Code)
			require.NotContains(t, rec.Body.String(), "private db")
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestAdminBypassPackageCreationReplay(t *testing.T) {
	for _, mode := range []string{"create", "same replay", "changed replay", "concurrent create"} {
		t.Run(mode, func(t *testing.T) {
			h, _, mock := setupOwnerCatalogTestEnv(t)
			p := bypassPackageFixture()
			mock.ExpectBegin()
			if mode == "create" || mode == "concurrent create" {
				expectPackageLock(mock, nil)
				rows := sqlmock.NewRows([]string{"id"})
				if mode == "create" {
					rows.AddRow(p.ID)
				}
				mock.ExpectQuery("INSERT INTO bypass_packages.*ON CONFLICT.*DO NOTHING RETURNING id").WithArgs(p.ID, p.Name, p.TrafficBytes, p.Price, p.IsActive).WillReturnRows(rows)
				if mode == "concurrent create" {
					expectPackageLock(mock, &p)
				}
			} else {
				expectPackageLock(mock, &p)
			}
			status := 200
			if mode == "changed replay" {
				p.Price = 20
				status = 409
				mock.ExpectRollback()
			} else {
				if mode == "create" {
					expectOwnerCounter(mock, "gb_package", 1)
					mock.ExpectExec("WITH authorized AS").WillReturnResult(sqlmock.NewResult(1, 1))
				}
				mock.ExpectCommit()
			}
			rec := sendPackage(t, h, p, "new")
			require.Equal(t, status, rec.Code)
			if status == 200 {
				require.Contains(t, rec.Body.String(), "revision")
			}
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}
