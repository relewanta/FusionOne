package web

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/recovery"
	"time"
)

func (h *Handler) SetR1Devices(a *v1candidate.PeriodAllocator, s *v1candidate.DeviceAdmissionStore) error {
	if !s.OwnsAllocator(a) {
		return errors.New("coherent_r1_device_registry_required")
	}
	h.r1Devices = s
	h.r1Periods = a
	return nil
}

type registryDevice struct {
	ID            string    `json:"id"`
	Slot          int       `json:"slot"`
	Revision      int64     `json:"revision"`
	State         string    `json:"state"`
	Via           []string  `json:"registered_via"`
	RetentionRank int64     `json:"retention_rank"`
	RegisteredAt  time.Time `json:"registered_at"`
}
type registryProjection struct {
	Mode  string `json:"mode"`
	State string `json:"state"`
}
type registryView struct {
	SchemaVersion   int                  `json:"schema_version"`
	OwnerRef        string               `json:"owner_ref"`
	Limit           int64                `json:"limit"`
	IncludedDevices int64                `json:"included_devices"`
	Used            int                  `json:"used"`
	Devices         []registryDevice     `json:"devices"`
	NextLimit       *int64               `json:"next_limit,omitempty"`
	NextAt          *time.Time           `json:"next_at,omitempty"`
	Expiry          *time.Time           `json:"expiry,omitempty"`
	Projections     []registryProjection `json:"projections"`
	AddonAvailable  bool                 `json:"addon_available"`
}

func (h *Handler) HandleR1DeviceRegistry(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, private")
	owner, err := h.resolveUserID(r.Context(), middleware.GetUserClaims(r.Context()))
	if err != nil {
		httputil.RespondError(w, 401, "Unauthorized")
		return
	}
	if h.r1Devices == nil {
		decreaseError(w, errors.New("registry_not_bound"))
		return
	}
	ctx := actor.WithContext(r.Context(), actor.Principal{Kind: actor.User, Channel: actor.HTTP, ID: owner.String()})
	data, err := h.r1Devices.List(ctx, owner.String())
	if err != nil {
		decreaseError(w, err)
		return
	}
	out := registryView{SchemaVersion: 1, OwnerRef: owner.String(), Limit: data.Terms.Devices, Expiry: data.Terms.Expiry, Devices: []registryDevice{}, Projections: []registryProjection{}}
	for _, d := range data.Devices {
		out.Devices = append(out.Devices, registryDevice{ID: d.ID, Slot: d.Slot, Revision: d.Revision, State: d.State, Via: d.RegisteredVia, RetentionRank: d.RetentionRank, RegisteredAt: d.RegisteredAt})
		if d.State == "registered" {
			out.Used++
		}
	}
	for _, p := range data.Projections {
		out.Projections = append(out.Projections, registryProjection{p.Mode, p.State})
	}
	if data.Terms.NextTransition != nil {
		out.NextAt = data.Terms.NextTransition
		limit := data.NextLimit
		out.NextLimit = &limit
	}
	p := data.Terms.Current
	if p != nil {
		out.IncludedDevices = p.Period.BaseDevices
	}
	out.AddonAvailable = p != nil && p.Period.Source.Kind == "paid" && p.State == "active" && p.AnchorVersion == p.AppliedAnchorVersion && data.Terms.AccountState == "enabled"
	httputil.RespondJSON(w, 200, out)
}
func (h *Handler) HandleR1DeviceUnbind(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, private")
	owner, err := h.resolveUserID(r.Context(), middleware.GetUserClaims(r.Context()))
	if err != nil {
		httputil.RespondError(w, 401, "Unauthorized")
		return
	}
	if h.r1Devices == nil {
		decreaseError(w, errors.New("registry_not_bound"))
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2048))
	if err != nil || recovery.ValidateJSONStructure(raw) != nil {
		decreaseError(w, orderdraft.ErrInvalid)
		return
	}
	var c struct {
		ID       string `json:"command_id"`
		Revision int64  `json:"expected_revision"`
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&c) != nil {
		decreaseError(w, orderdraft.ErrInvalid)
		return
	}
	ctx := actor.WithContext(r.Context(), actor.Principal{Kind: actor.User, Channel: actor.HTTP, ID: owner.String()})
	v, err := h.r1Devices.Unbind(ctx, v1candidate.DeviceUnbindCommand{ID: c.ID, OwnerID: owner.String(), DeviceID: r.PathValue("id"), ExpectedRevision: c.Revision})
	if err != nil {
		decreaseError(w, err)
		return
	}
	httputil.RespondJSON(w, 200, map[string]any{"id": v.ID, "revision": v.Revision, "state": "pending_apply"})
}
