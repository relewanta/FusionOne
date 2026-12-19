package admin

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"net/http"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"strings"
)

func (h *Handler) HandleBypassConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		c, err := h.repo.Bypass.Config(r.Context())
		if err != nil {
			httputil.RespondError(w, 500, "Не удалось загрузить настройки обхода")
			return
		}
		packs, err := h.repo.Bypass.Packages(r.Context(), false)
		if err != nil {
			httputil.RespondError(w, 500, "Не удалось загрузить пакеты")
			return
		}
		records := bypassPackageRecords(packs)
		for i := range records {
			records[i].Revision, err = h.repo.OwnerRecordRevision(r.Context(), "gb_package", records[i].ID.String(), records[i].Revision)
			if err != nil {
				httputil.RespondError(w, 503, "Не удалось загрузить revision")
				return
			}
		}
		revision, err := h.repo.OwnerBypassRevision(r.Context(), c)
		if err != nil {
			httputil.RespondError(w, 503, "Не удалось загрузить revision обхода")
			return
		}
		type configRecord struct {
			repository.BypassConfig
			Revision string `json:"revision"`
		}
		httputil.RespondJSON(w, 200, map[string]interface{}{"config": configRecord{c, revision}, "packages": records})
		return
	}
	var req struct {
		repository.BypassConfig
		ExpectedRevision string `json:"expected_revision"`
	}
	if err := httputil.DecodeJSON(r, w, &req, 8192); err != nil {
		httputil.RespondError(w, 400, "Неверный формат настроек")
		return
	}
	if !requireOwnerRevision(w, req.ExpectedRevision) {
		return
	}
	if h.services == nil || h.services.Bypass == nil {
		httputil.RespondError(w, 503, "VPN панель не подключена")
		return
	}
	if err := h.services.Bypass.SaveOwnerConfig(r.Context(), req.BypassConfig, req.ExpectedRevision); err != nil {
		if ownerMutationDenied(w, err) {
			return
		}
		if errors.Is(err, repository.ErrOwnerOperationConflict) {
			httputil.RespondError(w, 409, "Конфигурация обхода изменилась; обновите её")
			return
		}
		var validation *service.BypassConfigValidationError
		if errors.As(err, &validation) {
			httputil.RespondError(w, 400, validation.Error())
		} else if errors.Is(err, service.ErrBypassUnavailable) {
			httputil.RespondError(w, 503, "Обходные подключения недоступны")
		} else {
			httputil.RespondError(w, 500, "Не удалось сохранить настройки обхода. Изменения отменены.")
		}
		return
	}
	saved, err := h.repo.Bypass.Config(r.Context())
	if err != nil {
		httputil.RespondError(w, 503, "Настройки сохранены; перечитайте состояние")
		return
	}
	revision, err := h.repo.OwnerBypassRevision(r.Context(), saved)
	if err != nil {
		httputil.RespondError(w, 503, "Перечитайте revision обхода")
		return
	}
	httputil.RespondJSON(w, 200, map[string]any{"success": true, "config": struct {
		repository.BypassConfig
		Revision string `json:"revision"`
	}{saved, revision}})
}

type adminBypassPackage struct {
	repository.BypassPackage
	Revision string `json:"revision"`
}

func bypassPackageRecord(p repository.BypassPackage) adminBypassPackage {
	raw, _ := json.Marshal(p)
	hash := sha256.Sum256(raw)
	return adminBypassPackage{BypassPackage: p, Revision: hex.EncodeToString(hash[:])}
}
func bypassPackageRecords(p []repository.BypassPackage) []adminBypassPackage {
	out := make([]adminBypassPackage, 0, len(p))
	for _, item := range p {
		out = append(out, bypassPackageRecord(item))
	}
	return out
}
func (h *Handler) HandleBypassPackage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		w.Header().Set("Allow", "PUT")
		httputil.RespondError(w, 405, "Метод не поддерживается")
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil || id == uuid.Nil {
		httputil.RespondError(w, 400, "Неверный ID пакета")
		return
	}
	var req struct {
		repository.BypassPackage
		ExpectedRevision string `json:"expected_revision"`
	}
	if err := httputil.DecodeJSON(r, w, &req, 4096); err != nil {
		httputil.RespondError(w, 400, "Неверный формат пакета")
		return
	}
	if !requireOwnerRevision(w, req.ExpectedRevision) {
		return
	}
	req.ID = id
	req.Name = strings.TrimSpace(req.Name)
	if err := req.Validate(); err != nil {
		httputil.RespondError(w, 400, err.Error())
		return
	}
	record := bypassPackageRecord(req.BypassPackage)
	err = h.repo.WithTx(r.Context(), func(repo *repository.Repository) error {
		current, err := repo.Bypass.PackageForUpdate(r.Context(), id)
		if errors.Is(err, sql.ErrNoRows) {
			if req.ExpectedRevision != "new" {
				return sql.ErrNoRows
			}
			if req.ExpectedRevision == "new" {
				if err := repo.Bypass.CreatePackage(r.Context(), req.BypassPackage); !errors.Is(err, sql.ErrNoRows) {
					if err != nil {
						return err
					}
					record = bypassPackageRecord(req.BypassPackage)
					record.Revision, err = repo.OwnerRecordRevision(r.Context(), "gb_package", id.String(), record.Revision)
					if err != nil {
						return err
					}
					return repo.WriteOwnerAudit(r.Context(), repository.OwnerAudit{Resource: "gb_package", SubjectID: id.String(), Action: "create", AfterRevision: record.Revision, ChangedFields: ownerChangedFields(nil, req.BypassPackage, "name", "traffic_bytes", "price", "is_active")})
				}
				saved, err := repo.Bypass.PackageForUpdate(r.Context(), id)
				if err != nil {
					return err
				}
				record = bypassPackageRecord(*saved)
				record.Revision, err = repo.OwnerRecordRevision(r.Context(), "gb_package", id.String(), record.Revision)
				if err != nil {
					return err
				}
				if bypassPackageRecord(*saved).Revision != bypassPackageRecord(req.BypassPackage).Revision {
					return errTariffConflict
				}
				return nil
			}
			return sql.ErrNoRows
		}
		if err != nil {
			return err
		}
		record = bypassPackageRecord(*current)
		record.Revision, err = repo.OwnerRecordRevision(r.Context(), "gb_package", id.String(), record.Revision)
		if err != nil {
			return err
		}
		revision := record.Revision
		if req.ExpectedRevision == "new" {
			if bypassPackageRecord(*current).Revision == bypassPackageRecord(req.BypassPackage).Revision {
				return nil
			}
			return errTariffConflict
		}
		if req.ExpectedRevision != revision {
			return errTariffConflict
		}
		if err := repo.Bypass.SavePackage(r.Context(), req.BypassPackage); err != nil {
			return err
		}
		record = bypassPackageRecord(req.BypassPackage)
		record.Revision, err = repo.OwnerRecordRevision(r.Context(), "gb_package", id.String(), record.Revision)
		if err != nil {
			return err
		}
		return repo.WriteOwnerAudit(r.Context(), repository.OwnerAudit{Resource: "gb_package", SubjectID: id.String(), Action: "update", BeforeRevision: revision, AfterRevision: record.Revision, ChangedFields: ownerChangedFields(*current, req.BypassPackage, "name", "traffic_bytes", "price", "is_active")})
	})
	if ownerMutationDenied(w, err) {
		return
	}
	if errors.Is(err, errTariffConflict) {
		httputil.RespondError(w, 409, "Пакет изменён в другой вкладке. Обновите список пакетов перед сохранением.")
		return
	}
	if errors.Is(err, sql.ErrNoRows) {
		httputil.RespondError(w, 404, "Пакет не найден. Обновите список.")
		return
	}
	if err != nil {
		httputil.RespondError(w, 500, "Не удалось сохранить пакет")
		return
	}
	httputil.RespondJSON(w, 200, record)
}
