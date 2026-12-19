package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	domainBilling "remnawave-fusion/internal/domain/billing"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

type Tariff struct {
	ID               uuid.UUID `json:"id"`
	Name             string    `json:"name"`
	Description      string    `json:"description"`
	Price            float64   `json:"price"`
	DurationDays     int       `json:"duration_days"`
	IncludedDevices  int       `json:"included_devices"`
	ExtraDevicePrice float64   `json:"extra_device_price"`
	IsActive         bool      `json:"is_active"`
	SortOrder        int       `json:"sort_order"`
	SquadUUIDs       []string  `json:"squad_uuids"`
}

const MaxTariffDevices = domainBilling.MaxDevices
const MaxTariffDurationDays = 3650

var ErrTariffInUse = errors.New("тариф связан с клиентами, счетами или пробным доступом; скройте его или сначала измените настройку пробного доступа")

// Validate applies to hidden plans as well: they must remain safe to publish.
func (t *Tariff) Validate() error {
	t.Name = strings.TrimSpace(t.Name)
	t.Description = strings.TrimSpace(t.Description)
	if t.Name == "" || utf8.RuneCountInString(t.Name) > 100 {
		return fmt.Errorf("название должно содержать от 1 до 100 символов")
	}
	if utf8.RuneCountInString(t.Description) > 2000 {
		return fmt.Errorf("описание не должно превышать 2000 символов")
	}
	if t.DurationDays < 1 || t.DurationDays > MaxTariffDurationDays {
		return fmt.Errorf("срок должен быть от 1 до 3650 дней")
	}
	if t.IncludedDevices < 1 || t.IncludedDevices > MaxTariffDevices {
		return fmt.Errorf("в тариф можно включить от 1 до 10 устройств")
	}
	for _, price := range []float64{t.Price, t.ExtraDevicePrice} {
		if math.IsNaN(price) || math.IsInf(price, 0) || price < 0 || price > 1000000000 || math.Abs(price*100-math.Round(price*100)) > 0.00001 {
			return fmt.Errorf("цены должны быть от 0 до 1 000 000 000 рублей, не более двух знаков после запятой")
		}
	}
	if t.IsActive && t.Price <= 0 {
		return fmt.Errorf("для продажи укажите положительную цену")
	}
	if t.SortOrder < 0 || t.SortOrder > 1000000 {
		return fmt.Errorf("порядок должен быть от 0 до 1 000 000")
	}
	if len(t.SquadUUIDs) > 100 {
		return fmt.Errorf("можно выбрать не более 100 групп серверов")
	}
	seen := map[uuid.UUID]bool{}
	for i, raw := range t.SquadUUIDs {
		id, err := uuid.Parse(raw)
		if err != nil || id == uuid.Nil {
			return fmt.Errorf("неверный идентификатор группы серверов")
		}
		if seen[id] {
			return fmt.Errorf("группы серверов не должны повторяться")
		}
		seen[id] = true
		t.SquadUUIDs[i] = id.String()
	}
	if t.IsActive && len(t.SquadUUIDs) == 0 {
		return fmt.Errorf("для продажи выберите хотя бы одну группу прямых серверов")
	}
	return nil
}

type TariffRepository interface {
	GetByID(ctx context.Context, id uuid.UUID) (*Tariff, error)
	GetByIDForUpdate(ctx context.Context, id uuid.UUID) (*Tariff, error)
	ListActive(ctx context.Context) ([]Tariff, error)
	ListAll(ctx context.Context) ([]Tariff, error)
	Create(ctx context.Context, t *Tariff) error
	Update(ctx context.Context, t *Tariff) error
	Delete(ctx context.Context, id uuid.UUID) error
}

type tariffRepo struct {
	db DBTX
}

func (r *tariffRepo) getSquads(ctx context.Context, tariffID uuid.UUID) ([]string, error) {
	rows, err := r.db.QueryContext(ctx, "SELECT squad_id FROM tariff_squads WHERE tariff_id = $1", tariffID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var squads []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		squads = append(squads, s)
	}
	if squads == nil {
		squads = []string{}
	}
	return squads, rows.Err()
}

func (r *tariffRepo) GetByID(ctx context.Context, id uuid.UUID) (*Tariff, error) {
	return r.getByID(ctx, id, false)
}
func (r *tariffRepo) GetByIDForUpdate(ctx context.Context, id uuid.UUID) (*Tariff, error) {
	return r.getByID(ctx, id, true)
}
func (r *tariffRepo) getByID(ctx context.Context, id uuid.UUID, lock bool) (*Tariff, error) {
	var t Tariff
	var desc sql.NullString
	q := `SELECT id, name, description, price, duration_days, included_devices, extra_device_price, is_active, sort_order FROM tariffs WHERE id = $1`
	if lock {
		q += " FOR UPDATE"
	}
	if err := r.db.QueryRowContext(ctx, q, id).Scan(&t.ID, &t.Name, &desc, &t.Price, &t.DurationDays, &t.IncludedDevices, &t.ExtraDevicePrice, &t.IsActive, &t.SortOrder); err != nil {
		return nil, err
	}
	t.Description = desc.String
	var err error
	t.SquadUUIDs, err = r.getSquads(ctx, t.ID)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func (r *tariffRepo) ListAll(ctx context.Context) ([]Tariff, error) {
	return r.list(ctx, "SELECT id, name, description, price, duration_days, included_devices, extra_device_price, is_active, sort_order FROM tariffs ORDER BY sort_order ASC, duration_days ASC, id ASC")
}

func (r *tariffRepo) ListActive(ctx context.Context) ([]Tariff, error) {
	return r.list(ctx, "SELECT id, name, description, price, duration_days, included_devices, extra_device_price, is_active, sort_order FROM tariffs WHERE is_active = TRUE ORDER BY sort_order ASC, duration_days ASC, id ASC")
}

func (r *tariffRepo) list(ctx context.Context, query string) ([]Tariff, error) {
	rows, err := r.db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	tariffs := []Tariff{}
	for rows.Next() {
		var t Tariff
		var desc sql.NullString
		if err := rows.Scan(&t.ID, &t.Name, &desc, &t.Price, &t.DurationDays, &t.IncludedDevices, &t.ExtraDevicePrice, &t.IsActive, &t.SortOrder); err != nil {
			return nil, err
		}
		t.Description = desc.String
		tariffs = append(tariffs, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if len(tariffs) == 0 {
		return tariffs, nil
	}
	ids := make([]string, len(tariffs))
	index := make(map[uuid.UUID]int, len(tariffs))
	for i := range tariffs {
		ids[i] = tariffs[i].ID.String()
		index[tariffs[i].ID] = i
		tariffs[i].SquadUUIDs = []string{}
	}
	squads, err := r.db.QueryContext(ctx, `SELECT tariff_id, squad_id FROM tariff_squads WHERE tariff_id = ANY($1) ORDER BY tariff_id, squad_id`, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer squads.Close()
	for squads.Next() {
		var id uuid.UUID
		var squad string
		if err = squads.Scan(&id, &squad); err != nil {
			return nil, err
		}
		if i, ok := index[id]; ok {
			tariffs[i].SquadUUIDs = append(tariffs[i].SquadUUIDs, squad)
		}
	}
	if err = squads.Err(); err != nil {
		return nil, err
	}
	return tariffs, nil
}

func (r *tariffRepo) Create(ctx context.Context, t *Tariff) error {
	if t.ID == uuid.Nil {
		t.ID = uuid.New()
	}
	err := r.db.QueryRowContext(ctx, `
		INSERT INTO tariffs (id, name, description, price, duration_days, included_devices, extra_device_price, is_active, sort_order)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) ON CONFLICT (id) DO NOTHING RETURNING id`,
		t.ID, t.Name, t.Description, t.Price, t.DurationDays, t.IncludedDevices, t.ExtraDevicePrice, t.IsActive, t.SortOrder,
	).Scan(&t.ID)
	if err != nil {
		return err
	}
	for _, sq := range t.SquadUUIDs {
		if _, err := r.db.ExecContext(ctx, "INSERT INTO tariff_squads (tariff_id, squad_id) VALUES ($1, $2)", t.ID, sq); err != nil {
			return err
		}
	}
	return nil
}

func (r *tariffRepo) Update(ctx context.Context, t *Tariff) error {
	result, err := r.db.ExecContext(ctx, `
		UPDATE tariffs SET name = $1, description = $2, price = $3, duration_days = $4, included_devices = $5, extra_device_price = $6, is_active = $7, sort_order = $8
		WHERE id = $9`,
		t.Name, t.Description, t.Price, t.DurationDays, t.IncludedDevices, t.ExtraDevicePrice, t.IsActive, t.SortOrder, t.ID,
	)
	if err != nil {
		return err
	}
	if count, err := result.RowsAffected(); err != nil {
		return err
	} else if count == 0 {
		return sql.ErrNoRows
	}
	if _, err := r.db.ExecContext(ctx, "DELETE FROM tariff_squads WHERE tariff_id = $1", t.ID); err != nil {
		return err
	}
	for _, sq := range t.SquadUUIDs {
		if _, err := r.db.ExecContext(ctx, "INSERT INTO tariff_squads (tariff_id, squad_id) VALUES ($1, $2)", t.ID, sq); err != nil {
			return err
		}
	}
	return nil
}

func (r *tariffRepo) Delete(ctx context.Context, id uuid.UUID) error {
	var used bool
	if err := r.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE tariff_id=$1) OR EXISTS(SELECT 1 FROM payments WHERE target_tariff=$2 OR target_tariff LIKE $3) OR EXISTS(SELECT 1 FROM settings WHERE key='trial_tariff_id' AND value=$2)`, id, id.String(), id.String()+"|%").Scan(&used); err != nil {
		return err
	}
	if used {
		return ErrTariffInUse
	}
	result, err := r.db.ExecContext(ctx, "DELETE FROM tariffs WHERE id = $1", id)
	if err != nil {
		return err
	}
	if count, err := result.RowsAffected(); err != nil {
		return err
	} else if count == 0 {
		return sql.ErrNoRows
	}
	return nil
}
