package admin

import (
	"context"
	"errors"
	"github.com/google/uuid"
	"net/http"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/catalog"
	"remnawave-fusion/internal/httputil"
	"sync"
	"time"
)

// OwnerSourcePort is implemented by the transaction-bound canonical store.
// The authenticated current-session authority remains in that store.
type OwnerSourcePort interface {
	Grant(context.Context, v1candidate.OwnerSourceCommand, catalog.ServerPolicy) (v1candidate.PeriodTerms, error)
	Preview(context.Context, v1candidate.OwnerSourceCommand) (v1candidate.SourcePreview, error)
	Apply(context.Context, v1candidate.SourcePreview) (time.Time, error)
	CheckDevices(context.Context, v1candidate.OwnerSourceCommand, int64) (v1candidate.EntitlementTerms, error)
}
type heldOwnerPreview struct {
	preview v1candidate.SourcePreview
	command v1candidate.OwnerSourceCommand
	actor   string
	expires time.Time
}

// Preview handles are bounded, process-local and opaque. Restart/expiry safely
// requires a new preview. Only the canonical store can construct/apply its value;
// browser values cannot recreate it. Successful apply retains the handle for retry.
type OwnerSourcesHTTP struct {
	port     OwnerSourcePort
	policy   func(context.Context, string) (catalog.ServerPolicy, error)
	now      func() time.Time
	ttl      time.Duration
	maximum  int
	mu       sync.Mutex
	previews map[string]heldOwnerPreview
}

func NewOwnerSourcesHTTP(port OwnerSourcePort, policy func(context.Context, string) (catalog.ServerPolicy, error), now func() time.Time, ttl time.Duration, maximum int) (*OwnerSourcesHTTP, error) {
	if port == nil || policy == nil || now == nil || ttl <= 0 || ttl > 5*time.Minute || maximum <= 0 || maximum > 1024 {
		return nil, errors.New("owner_source_adapter_configuration_required")
	}
	return &OwnerSourcesHTTP{port: port, policy: policy, now: now, ttl: ttl, maximum: maximum, previews: make(map[string]heldOwnerPreview)}, nil
}
func (h *Handler) WithR1OwnerSources(port *OwnerSourcesHTTP) (*Handler, error) {
	if h == nil || port == nil {
		return nil, errors.New("owner_source_adapter_required")
	}
	copy := *h
	copy.r1Sources = port
	return &copy, nil
}

type ownerSourceRequest struct {
	CommandID       string `json:"command_id"`
	UserID          string `json:"user_id"`
	PeriodID        string `json:"period_id"`
	Reason          string `json:"reason"`
	AccountRevision int64  `json:"account_revision"`
	Days            int64  `json:"days"`
	Devices         int64  `json:"devices"`
	PreviewID       string `json:"preview_id"`
	PreviewOnly     bool   `json:"preview_only"`
}

func canonicalOwnerRequest(w http.ResponseWriter, r *http.Request) (ownerSourceRequest, v1candidate.OwnerSourceCommand, bool) {
	var q ownerSourceRequest
	if actor.FromContext(r.Context()).Authorize(actor.Owner, "") != nil {
		httputil.RespondError(w, 403, "owner_required")
		return q, v1candidate.OwnerSourceCommand{}, false
	}
	if err := httputil.DecodeJSON(r, w, &q, 4096); err != nil {
		httputil.RespondError(w, 400, "invalid_source_command")
		return q, v1candidate.OwnerSourceCommand{}, false
	}
	c := v1candidate.OwnerSourceCommand{ID: q.CommandID, OwnerID: q.UserID, PeriodID: q.PeriodID, Reason: q.Reason, Days: q.Days, ExpectedAccountRevision: q.AccountRevision}
	for _, id := range []string{c.ID, c.OwnerID} {
		u, e := uuid.Parse(id)
		if e != nil || u == uuid.Nil || u.String() != id {
			httputil.RespondError(w, 400, "source_command_id_required")
			return q, c, false
		}
	}
	if c.ExpectedAccountRevision <= 0 || c.Reason == "" {
		httputil.RespondError(w, 400, "source_revision_and_reason_required")
		return q, c, false
	}
	return q, c, true
}
func (h *OwnerSourcesHTTP) AddDays(w http.ResponseWriter, r *http.Request) {
	q, c, ok := canonicalOwnerRequest(w, r)
	if !ok {
		return
	}
	if c.Days == 0 || c.Days < -3650 || c.Days > 3650 || q.Devices != 0 {
		httputil.RespondError(w, 400, "invalid_source_days")
		return
	}
	if c.Days > 0 {
		if q.PreviewID != "" || q.PreviewOnly || c.PeriodID != "" {
			httputil.RespondError(w, 400, "invalid_source_grant")
			return
		}
		policy, err := h.policy(r.Context(), c.OwnerID)
		if err != nil {
			httputil.RespondError(w, 503, "source_policy_unavailable")
			return
		}
		right, err := h.port.Grant(r.Context(), c, policy)
		if err != nil {
			httputil.RespondError(w, 409, "source_grant_rejected")
			return
		}
		httputil.RespondJSON(w, 200, map[string]any{"success": true, "command_id": c.ID, "period_id": right.ID, "start": right.Period.Start, "end": right.Period.End, "delivery": "pending"})
		return
	}
	if q.PreviewOnly && q.PreviewID == "" {
		p, err := h.port.Preview(r.Context(), c)
		if err != nil {
			httputil.RespondError(w, 409, "source_preview_rejected")
			return
		}
		id, err := uuid.NewRandom()
		if err != nil {
			httputil.RespondError(w, 503, "source_preview_unavailable")
			return
		}
		h.mu.Lock()
		now := h.now().UTC()
		for key, old := range h.previews {
			if !now.Before(old.expires) {
				delete(h.previews, key)
			}
		}
		if len(h.previews) >= h.maximum {
			h.mu.Unlock()
			httputil.RespondError(w, 429, "source_preview_capacity")
			return
		}
		h.previews[id.String()] = heldOwnerPreview{p, c, actor.FromContext(r.Context()).ID, now.Add(h.ttl)}
		h.mu.Unlock()
		httputil.RespondJSON(w, 200, map[string]any{"preview_id": id.String(), "new_end": p.NewEnd(), "applied": false})
		return
	}
	if q.PreviewOnly || q.PreviewID == "" {
		httputil.RespondError(w, 409, "source_preview_required")
		return
	}
	h.mu.Lock()
	held, found := h.previews[q.PreviewID]
	h.mu.Unlock()
	if !found || held.command != c || held.actor != actor.FromContext(r.Context()).ID || !h.now().UTC().Before(held.expires) {
		httputil.RespondError(w, 409, "source_preview_required")
		return
	}
	end, err := h.port.Apply(r.Context(), held.preview)
	if err != nil {
		httputil.RespondError(w, 409, "source_adjustment_rejected")
		return
	}
	httputil.RespondJSON(w, 200, map[string]any{"success": true, "command_id": c.ID, "end": end, "delivery": "pending"})
}
func (h *OwnerSourcesHTTP) SetDevices(w http.ResponseWriter, r *http.Request) {
	q, c, ok := canonicalOwnerRequest(w, r)
	if !ok {
		return
	}
	if c.Days != 0 || c.PeriodID != "" || q.PreviewID != "" || q.PreviewOnly || q.Devices <= 0 {
		httputil.RespondError(w, 400, "allocation_check_required")
		return
	}
	terms, err := h.port.CheckDevices(r.Context(), c, q.Devices)
	if err != nil {
		httputil.RespondError(w, 409, "paid_device_allocation_required")
		return
	}
	httputil.RespondJSON(w, 200, map[string]any{"success": true, "devices": terms.Devices, "account_revision": terms.AccountRevision, "delivery": "pending"})
}
