package v1candidate

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"remnawave-fusion/internal/domain/orderdraft"
)

type RegisteredSlot struct {
	ID           string `json:"id"`
	Slot         int    `json:"slot"`
	Revision     int64  `json:"revision"`
	SourcePeriod string `json:"source_period"`
}
type DeviceDecreasePlan struct {
	CommandID    string    `json:"command_id"`
	SourcePeriod string    `json:"period_id"`
	TargetPeriod string    `json:"target_period_id,omitempty"`
	SourceAnchor int64     `json:"anchor_version"`
	TargetLimit  int64     `json:"target_limit"`
	AppliesAt    time.Time `json:"effective_at"`
	KeepDevices  []string  `json:"keep_device_ids"`
	RegistryHash string    `json:"registry_hash"`
	Revision     int64     `json:"revision"`
}
type DeviceDecreaseView struct {
	CurrentLimit     int64               `json:"current_limit"`
	PeriodID         string              `json:"period_id"`
	PeriodRevision   int64               `json:"period_revision"`
	AnchorVersion    int64               `json:"anchor_version"`
	EffectiveAt      time.Time           `json:"effective_at"`
	FixedTargetLimit int64               `json:"fixed_target_limit"`
	RegistryHash     string              `json:"registry_hash"`
	Devices          []RegisteredSlot    `json:"devices"`
	Plan             *DeviceDecreasePlan `json:"plan,omitempty"`
	CanSchedule      bool                `json:"can_schedule"`
}
type DeviceDecreaseCommand struct {
	CommandID        string   `json:"command_id"`
	ExpectedRevision int64    `json:"expected_revision"`
	PeriodID         string   `json:"period_id"`
	PeriodRevision   int64    `json:"period_revision"`
	AnchorVersion    int64    `json:"anchor_version"`
	TargetLimit      int64    `json:"target_limit"`
	KeepDevices      []string `json:"keep_device_ids"`
	RegistryHash     string   `json:"registry_hash"`
}

func decreaseHash(v any) string {
	raw, _ := json.Marshal(v)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
func readDecrease(row catalogScanner) (DeviceDecreasePlan, string, error) {
	var p DeviceDecreasePlan
	var raw []byte
	var hash string
	err := row.Scan(&p.CommandID, &hash, &p.SourcePeriod, &p.TargetPeriod, &p.SourceAnchor, &p.TargetLimit, &p.AppliesAt, &raw, &p.RegistryHash, &p.Revision)
	if err != nil {
		return p, "", err
	}
	err = json.Unmarshal(raw, &p.KeepDevices)
	p.AppliesAt = p.AppliesAt.UTC()
	return p, hash, err
}

const decreaseSelect = `SELECT command_id,command_hash,source_period,COALESCE(target_period::text,''),source_anchor,target_limit,applies_at,retained_devices,registry_hash,revision FROM device_change_plans WHERE user_id=$1`

func (a *PeriodAllocator) decreaseView(ctx context.Context, tx *sql.Tx, owner, state string, now time.Time) (DeviceDecreaseView, error) {
	terms, err := a.refresh(ctx, tx, owner, state, now)
	if err != nil {
		return DeviceDecreaseView{}, err
	}
	if state != "enabled" || terms.Current == nil || terms.Current.Period.Source.Kind != "paid" || terms.Current.State != "active" {
		return DeviceDecreaseView{}, orderdraft.ErrUnavailable
	}
	current := terms.Current
	v := DeviceDecreaseView{CurrentLimit: terms.Devices, PeriodID: current.ID, PeriodRevision: current.PeriodRevision, AnchorVersion: current.AnchorVersion, EffectiveAt: current.Period.End, Devices: []RegisteredSlot{}}
	if terms.Next != nil {
		v.FixedTargetLimit = terms.Next.Period.Devices
		v.EffectiveAt = terms.Next.Period.Start
	}
	v.CanSchedule = v.CurrentLimit > 3 && (v.FixedTargetLimit == 0 || v.FixedTargetLimit < v.CurrentLimit)
	rows, err := tx.QueryContext(ctx, `SELECT id,slot_no,revision,source_period FROM registered_devices WHERE user_id=$1 AND state='registered' ORDER BY slot_no,id`, owner)
	if err != nil {
		return v, err
	}
	for rows.Next() {
		var d RegisteredSlot
		if err = rows.Scan(&d.ID, &d.Slot, &d.Revision, &d.SourcePeriod); err != nil {
			rows.Close()
			return v, err
		}
		v.Devices = append(v.Devices, d)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return v, err
	}
	v.RegistryHash = decreaseHash(v.Devices)
	plan, _, err := readDecrease(tx.QueryRowContext(ctx, decreaseSelect, owner))
	if err == nil {
		v.Plan = &plan
	} else if !errors.Is(err, sql.ErrNoRows) {
		return v, err
	}
	return v, nil
}
func (a *PeriodAllocator) DeviceDecreaseView(ctx context.Context, owner string) (DeviceDecreaseView, error) {
	tx, state, _, now, err := a.begin(ctx, owner)
	if err != nil {
		return DeviceDecreaseView{}, err
	}
	defer tx.Rollback()
	v, err := a.decreaseView(ctx, tx, owner, state, now)
	if err != nil {
		return v, err
	}
	return v, tx.Commit()
}

// ScheduleDeviceDecrease changes only an audited selection for the next source
// boundary/purchase. Current paid rights, device registrations and native state
// are untouched. T039/T094 must fence the registry hash before applying a choice.
func (a *PeriodAllocator) ScheduleDeviceDecrease(ctx context.Context, owner string, c DeviceDecreaseCommand) (DeviceDecreasePlan, error) {
	if !validCatalogID(c.CommandID) || !validCatalogID(c.PeriodID) || c.ExpectedRevision < 0 || c.PeriodRevision <= 0 || c.AnchorVersion <= 0 || c.TargetLimit < 3 {
		return DeviceDecreasePlan{}, orderdraft.ErrInvalid
	}
	c.KeepDevices = append([]string(nil), c.KeepDevices...)
	sort.Strings(c.KeepDevices)
	for i, id := range c.KeepDevices {
		if !validCatalogID(id) || (i > 0 && id == c.KeepDevices[i-1]) {
			return DeviceDecreasePlan{}, orderdraft.ErrInvalid
		}
	}
	_, serving := ctx.Value(purchaseEpochKey{}).(string)
	tx, state, _, now, err := a.beginWithFence(ctx, owner, serving)
	if err != nil {
		return DeviceDecreasePlan{}, err
	}
	defer tx.Rollback()
	if serving {
		if _, err := (&DraftStore{requireConsent: true}).consentVersion(ctx, tx, owner); err != nil {
			return DeviceDecreasePlan{}, err
		}
	}
	commandHash := decreaseHash(c)
	old, oldHash, err := readDecrease(tx.QueryRowContext(ctx, decreaseSelect, owner))
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return DeviceDecreasePlan{}, err
	}
	if err == nil && old.CommandID == c.CommandID {
		if oldHash != commandHash {
			return DeviceDecreasePlan{}, orderdraft.ErrSelectionChanged
		}
		return old, tx.Commit()
	}
	if (err == nil && old.Revision != c.ExpectedRevision) || (errors.Is(err, sql.ErrNoRows) && c.ExpectedRevision != 0) {
		return DeviceDecreasePlan{}, orderdraft.ErrSelectionChanged
	}
	var seen bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM admin_audit WHERE id=$1)`, c.CommandID).Scan(&seen); err != nil {
		return DeviceDecreasePlan{}, err
	}
	if seen {
		return DeviceDecreasePlan{}, orderdraft.ErrSelectionChanged
	}
	v, err := a.decreaseView(ctx, tx, owner, state, now)
	if err != nil {
		return DeviceDecreasePlan{}, err
	}
	if !v.CanSchedule || c.PeriodID != v.PeriodID || c.PeriodRevision != v.PeriodRevision || c.AnchorVersion != v.AnchorVersion || c.RegistryHash != v.RegistryHash || c.TargetLimit >= v.CurrentLimit || (v.FixedTargetLimit != 0 && v.FixedTargetLimit != c.TargetLimit) {
		return DeviceDecreasePlan{}, orderdraft.ErrSelectionChanged
	}
	required := len(v.Devices)
	if int64(required) > c.TargetLimit {
		required = int(c.TargetLimit)
	}
	if len(c.KeepDevices) != required {
		return DeviceDecreasePlan{}, orderdraft.ErrInvalid
	}
	owned := map[string]bool{}
	for _, d := range v.Devices {
		owned[d.ID] = true
	}
	for _, id := range c.KeepDevices {
		if !owned[id] {
			return DeviceDecreasePlan{}, orderdraft.ErrUnavailable
		}
	}
	p := DeviceDecreasePlan{CommandID: c.CommandID, SourcePeriod: v.PeriodID, SourceAnchor: v.AnchorVersion, TargetLimit: c.TargetLimit, AppliesAt: v.EffectiveAt, KeepDevices: c.KeepDevices, RegistryHash: v.RegistryHash, Revision: c.ExpectedRevision + 1}
	terms, err := loadPeriods(ctx, tx, owner)
	if err != nil {
		return p, err
	}
	for _, next := range terms {
		if next.Period.Start.Equal(v.EffectiveAt) && next.ID != v.PeriodID && next.State != "cancelled" {
			p.TargetPeriod = next.ID
			break
		}
	}
	raw, _ := json.Marshal(p.KeepDevices)
	_, err = tx.ExecContext(ctx, `INSERT INTO device_change_plans(user_id,command_id,command_hash,source_period,target_period,source_anchor,target_limit,applies_at,retained_devices,registry_hash,revision,updated_at) VALUES($1,$2,$3,$4,NULLIF($5,'')::uuid,$6,$7,$8,$9,$10,$11,$12) ON CONFLICT(user_id) DO UPDATE SET command_id=EXCLUDED.command_id,command_hash=EXCLUDED.command_hash,source_period=EXCLUDED.source_period,target_period=EXCLUDED.target_period,source_anchor=EXCLUDED.source_anchor,target_limit=EXCLUDED.target_limit,applies_at=EXCLUDED.applies_at,retained_devices=EXCLUDED.retained_devices,registry_hash=EXCLUDED.registry_hash,revision=EXCLUDED.revision,updated_at=EXCLUDED.updated_at`, owner, p.CommandID, commandHash, p.SourcePeriod, p.TargetPeriod, p.SourceAnchor, p.TargetLimit, p.AppliesAt, string(raw), p.RegistryHash, p.Revision, now)
	if err != nil {
		return p, err
	}
	audit, _ := json.Marshal(map[string]any{"user_id": owner, "period_id": p.SourcePeriod, "target_period_id": p.TargetPeriod, "target_limit": p.TargetLimit, "effective_at": p.AppliesAt, "keep_device_ids": p.KeepDevices, "registry_hash": p.RegistryHash, "revision": p.Revision})
	if _, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,$2,'explicit_next_boundary_selection','device_decrease',$3,$4)`, p.CommandID, owner, string(audit), now); err != nil {
		return p, err
	}
	return p, tx.Commit()
}
