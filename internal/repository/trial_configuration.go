package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
)

// TrialConfigurationError contains only operator-facing instructions, never panel credentials.
type TrialConfigurationError struct{ Message string }

func (e *TrialConfigurationError) Error() string { return e.Message }
func (r *Repository) TrialSquads(ctx context.Context, tariffID string) ([]uuid.UUID, error) {
	return r.trialSquads(ctx, tariffID, false)
}

// TrialSquadsForUpdate keeps selection validation consistent with tariff deletion.
// Call inside the settings save transaction.
func (r *Repository) TrialSquadsForUpdate(ctx context.Context, tariffID string) ([]uuid.UUID, error) {
	return r.trialSquads(ctx, tariffID, true)
}

func (r *Repository) trialSquads(ctx context.Context, tariffID string, lock bool) ([]uuid.UUID, error) {
	id, err := uuid.Parse(tariffID)
	if err != nil || id == uuid.Nil {
		return nil, &TrialConfigurationError{"Выберите тариф с серверами в разделе «Настройки → Регистрация → Серверы пробного доступа»."}
	}
	var tariff *Tariff
	if lock {
		tariff, err = r.Tariff.GetByIDForUpdate(ctx, id)
	} else {
		tariff, err = r.Tariff.GetByID(ctx, id)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, &TrialConfigurationError{"Тариф пробного доступа удалён. Выберите другой в разделе «Настройки → Регистрация»."}
	}
	if err != nil {
		return nil, err
	}
	if len(tariff.SquadUUIDs) == 0 {
		return nil, &TrialConfigurationError{"В выбранном тарифе пробного доступа нет групп серверов. Добавьте группы в тариф или выберите другой."}
	}
	result := make([]uuid.UUID, 0, len(tariff.SquadUUIDs))
	for _, raw := range tariff.SquadUUIDs {
		sq, err := uuid.Parse(raw)
		if err != nil || sq == uuid.Nil {
			return nil, &TrialConfigurationError{"В тарифе пробного доступа неверная группа серверов. Исправьте её в разделе «Тарифы»."}
		}
		result = append(result, sq)
	}
	return result, nil
}

func (r *Repository) SetTrialEntitledSquads(ctx context.Context, id uuid.UUID, groups []string) error {
	data, err := json.Marshal(groups)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `UPDATE users SET entitled_squads=$2 WHERE id=$1 AND tariff_id IS NULL AND entitled_squads IS NULL`, id, string(data))
	return err
}
