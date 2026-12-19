package admin

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"sort"

	"github.com/google/uuid"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/repository"
)

type adminTariffRecord struct {
	repository.Tariff
	Revision string `json:"revision"`
}
type adminTariffInput struct {
	repository.Tariff
	ExpectedRevision string `json:"expected_revision"`
}

var errTariffConflict = errors.New("тариф изменён в другой вкладке; обновите список перед сохранением")
var errTariffActive = errors.New("сначала скройте тариф из продажи; затем его можно удалить, если нет клиентов и счетов")

func tariffRecord(t repository.Tariff) adminTariffRecord {
	copy := t
	copy.SquadUUIDs = append([]string{}, t.SquadUUIDs...)
	sort.Strings(copy.SquadUUIDs)
	raw, _ := json.Marshal(copy)
	sum := sha256.Sum256(raw)
	return adminTariffRecord{Tariff: t, Revision: hex.EncodeToString(sum[:])}
}
func tariffWriteError(w http.ResponseWriter, err error) {
	if ownerMutationDenied(w, err) {
		return
	}
	switch {
	case errors.Is(err, sql.ErrNoRows):
		httputil.RespondError(w, 404, "тариф не найден; обновите список")
	case errors.Is(err, errTariffConflict), errors.Is(err, errTariffActive), errors.Is(err, repository.ErrTariffInUse):
		httputil.RespondError(w, 409, err.Error())
	default:
		httputil.RespondError(w, 500, "Не удалось сохранить изменения тарифа")
	}
}
func (h *Handler) HandleWebAdminTariffs(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	switch r.Method {
	case http.MethodGet:
		tariffs, err := h.repo.Tariff.ListAll(ctx)
		if err != nil {
			httputil.RespondError(w, 500, "Ошибка загрузки тарифов")
			return
		}
		records := make([]adminTariffRecord, 0, len(tariffs))
		for _, t := range tariffs {
			record := tariffRecord(t)
			record.Revision, err = h.repo.OwnerRecordRevision(ctx, "tariff", t.ID.String(), record.Revision)
			if err != nil {
				tariffWriteError(w, err)
				return
			}
			records = append(records, record)
		}
		httputil.RespondJSON(w, 200, records)
	case http.MethodPost:
		var req adminTariffInput
		if err := httputil.DecodeJSON(r, w, &req, 16384); err != nil {
			httputil.RespondError(w, 400, "Неверный формат данных тарифа")
			return
		}
		if err := req.Tariff.Validate(); err != nil {
			httputil.RespondError(w, 400, err.Error())
			return
		}
		if req.IsActive {
			if err := h.validateMainTariff(ctx, req.Tariff); err != nil {
				httputil.RespondError(w, 400, err.Error())
				return
			}
		}
		if req.ID == uuid.Nil {
			req.ID = uuid.New()
		}
		record := tariffRecord(req.Tariff)
		if err := h.repo.WithTx(ctx, func(repo *repository.Repository) error {
			if err := repo.Tariff.Create(ctx, &req.Tariff); !errors.Is(err, sql.ErrNoRows) {
				if err != nil {
					return err
				}
				var err error
				record = tariffRecord(req.Tariff)
				record.Revision, err = repo.OwnerRecordRevision(ctx, "tariff", req.ID.String(), record.Revision)
				if err != nil {
					return err
				}
				return repo.WriteOwnerAudit(ctx, repository.OwnerAudit{Resource: "tariff", SubjectID: req.ID.String(), Action: "create", AfterRevision: record.Revision, ChangedFields: ownerChangedFields(nil, req.Tariff, "name", "description", "price", "duration_days", "included_devices", "extra_device_price", "is_active", "sort_order", "squad_uuids")})
			}
			current, err := repo.Tariff.GetByIDForUpdate(ctx, req.ID)
			if err != nil {
				return err
			}
			if tariffRecord(*current).Revision != tariffRecord(req.Tariff).Revision {
				return errTariffConflict
			}
			req.Tariff = *current
			record = tariffRecord(*current)
			record.Revision, err = repo.OwnerRecordRevision(ctx, "tariff", req.ID.String(), record.Revision)
			return err
		}); err != nil {
			tariffWriteError(w, err)
			return
		}
		httputil.RespondJSON(w, 200, record)
	default:
		w.Header().Set("Allow", "GET, POST")
		httputil.RespondError(w, 405, "Метод не поддерживается")
	}
}
func (h *Handler) HandleWebAdminTariffItem(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil || id == uuid.Nil {
		httputil.RespondError(w, 400, "Неверный ID тарифа")
		return
	}
	ctx := r.Context()
	switch r.Method {
	case http.MethodPut:
		var req adminTariffInput
		if err := httputil.DecodeJSON(r, w, &req, 16384); err != nil {
			httputil.RespondError(w, 400, "Неверный формат данных тарифа")
			return
		}
		if !requireOwnerRevision(w, req.ExpectedRevision) {
			return
		}
		req.ID = id
		if err := req.Tariff.Validate(); err != nil {
			httputil.RespondError(w, 400, err.Error())
			return
		}
		if req.IsActive {
			if err := h.validateMainTariff(ctx, req.Tariff); err != nil {
				httputil.RespondError(w, 400, err.Error())
				return
			}
		}
		record := tariffRecord(req.Tariff)
		err = h.repo.WithTx(ctx, func(repo *repository.Repository) error {
			current, err := repo.Tariff.GetByIDForUpdate(ctx, id)
			if err != nil {
				return err
			}
			before, err := repo.OwnerRecordRevision(ctx, "tariff", id.String(), tariffRecord(*current).Revision)
			if err != nil {
				return err
			}
			if req.ExpectedRevision != before {
				return errTariffConflict
			}
			if err := repo.Tariff.Update(ctx, &req.Tariff); err != nil {
				return err
			}
			record = tariffRecord(req.Tariff)
			record.Revision, err = repo.OwnerRecordRevision(ctx, "tariff", id.String(), record.Revision)
			if err != nil {
				return err
			}
			return repo.WriteOwnerAudit(ctx, repository.OwnerAudit{Resource: "tariff", SubjectID: id.String(), Action: "update", BeforeRevision: before, AfterRevision: record.Revision, ChangedFields: ownerChangedFields(*current, req.Tariff, "name", "description", "price", "duration_days", "included_devices", "extra_device_price", "is_active", "sort_order", "squad_uuids")})
		})
		if err != nil {
			tariffWriteError(w, err)
			return
		}
		httputil.RespondJSON(w, 200, record)
	case http.MethodDelete:
		revision := deleteOwnerRevision(r)
		if !requireOwnerRevision(w, revision) {
			return
		}
		err = h.repo.WithTx(ctx, func(repo *repository.Repository) error {
			current, err := repo.Tariff.GetByIDForUpdate(ctx, id)
			if err != nil {
				return err
			}
			before, err := repo.OwnerRecordRevision(ctx, "tariff", id.String(), tariffRecord(*current).Revision)
			if err != nil {
				return err
			}
			if revision != before {
				return errTariffConflict
			}
			if current.IsActive {
				return errTariffActive
			}
			if err := repo.Tariff.Delete(ctx, id); err != nil {
				return err
			}
			return repo.WriteOwnerAudit(ctx, repository.OwnerAudit{Resource: "tariff", SubjectID: id.String(), Action: "delete", BeforeRevision: before})
		})
		if err != nil {
			tariffWriteError(w, err)
			return
		}
		httputil.RespondJSON(w, 200, map[string]bool{"success": true})
	default:
		w.Header().Set("Allow", "PUT, DELETE")
		httputil.RespondError(w, 405, "Метод не поддерживается")
	}
}

func (h *Handler) HandleWebAdminSquads(w http.ResponseWriter, r *http.Request) {
	if h.services == nil || h.services.VPN == nil {
		http.Error(w, `{"error":"panel_unavailable"}`, http.StatusServiceUnavailable)
		return
	}
	client := h.services.VPN.Client()
	if client == nil {
		httputil.RespondError(w, http.StatusInternalServerError, "VPN панель не подключена")
		return
	}

	squadsRes, err := client.InternalSquad().GetInternalSquads(r.Context())
	if err != nil {
		httputil.RespondError(w, http.StatusInternalServerError, "Ошибка получения Squads из панели: "+err.Error())
		return
	}

	httputil.RespondJSON(w, http.StatusOK, squadsRes)
}

func (h *Handler) validateMainTariff(ctx context.Context, t repository.Tariff) error {
	if h.services == nil || h.services.Bypass == nil {
		return nil
	}
	ids := []uuid.UUID{}
	for _, raw := range t.SquadUUIDs {
		id, err := uuid.Parse(raw)
		if err != nil {
			return err
		}
		ids = append(ids, id)
	}
	return h.services.Bypass.ValidateDirectSquads(ctx, ids)
}
