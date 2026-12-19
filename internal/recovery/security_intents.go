package recovery

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"time"
)

var ErrSecurityPending = errors.New("security_pending_external_protection")
var ErrSecurityResolution = errors.New("security_local_commit_requires_owner_resolution")

// SecurityIntent is restrictive-only, not billing/event sourcing. Stable subject
// mapping and current authorization come from the trusted command adapter.
// Never put passwords, JWTs, MFA keys or transport credentials in this record.
// Role changes revoke affected authority until trusted owner reconciliation;
// replay never grants a role, clears a ban or restores an old password/identity.
type SecurityIntent struct {
	Version      int       `json:"version"`
	OperationID  string    `json:"operation_id"`
	SubjectKind  string    `json:"subject_kind"`
	SubjectID    string    `json:"subject_id"`
	Revision     int64     `json:"revision,string"`
	Kind         string    `json:"kind"`
	SessionHash  string    `json:"session_hash,omitempty"`
	RetiredEpoch int64     `json:"retired_epoch,string,omitempty"`
	Actor        string    `json:"actor"`
	Reason       string    `json:"reason"`
	CreatedAt    time.Time `json:"created_at"`
}

func (SecurityIntent) String() string   { return "[private restrictive security intent]" }
func (SecurityIntent) GoString() string { return "[private restrictive security intent]" }
func boundedSecurityText(s string, n int) bool {
	return s != "" && len(s) <= n && strings.TrimSpace(s) == s && !strings.ContainsAny(s, "\x00\r\n")
}
func (s SecurityIntent) valid() bool {
	if s.Version != 1 || !canonicalUUID(s.OperationID) || !boundedSecurityText(s.SubjectID, 256) || s.Revision <= 0 || !boundedSecurityText(s.Actor, 256) || !boundedSecurityText(s.Reason, 512) || s.CreatedAt.IsZero() {
		return false
	}
	if s.SubjectKind != "user" && s.SubjectKind != "admin" && s.SubjectKind != "remote_identity" {
		return false
	}
	if s.Kind == "logout" {
		return s.SubjectKind != "remote_identity" && validHash(s.SessionHash) && s.RetiredEpoch == 0
	}
	if s.SessionHash != "" {
		return false
	}
	if s.Kind == "vpn_retire" {
		return s.SubjectKind == "remote_identity" && s.RetiredEpoch > 0
	}
	if s.RetiredEpoch != 0 || s.SubjectKind == "remote_identity" {
		return false
	}
	switch s.Kind {
	case "role_remove", "role_downgrade":
		return s.SubjectKind == "admin"
	case "ban":
		return s.SubjectKind == "user"
	case "revoke_all", "auth_revision", "password_change":
		return true
	}
	return false
}
func (s SecurityIntent) binding() Binding {
	// Existing envelope UUID slot is an object identifier, not a billing FK.
	// The distinct stage prevents collision with any order/provider record.
	return Binding{OrderID: s.OperationID, Stage: "security_intent"}
}

type SecurityAuthorize func(context.Context, SecurityIntent) error
type SecurityApply func(context.Context, SecurityIntent) error
type SecurityEmergency func(context.Context, SecurityIntent, string) error

type SecurityJournal struct {
	guard     *Guard
	authorize SecurityAuthorize
	now       func() time.Time
}

func NewSecurityJournal(g *Guard, authorize SecurityAuthorize, now func() time.Time) (*SecurityJournal, error) {
	if g == nil || g.sealer == nil || nilSecurityPort(g.store) || strings.TrimSpace(g.policyRef) == "" || authorize == nil || now == nil {
		return nil, ErrPolicyRequired
	}
	return &SecurityJournal{g, authorize, now}, nil
}
func emergencyRestriction(ctx context.Context, s SecurityIntent, reason string, emergency SecurityEmergency, cause error) error {
	// The emergency adapter must persist local deny AND visible recovery hold /
	// pending protection. Even its failure never becomes operation success.
	local, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return errors.Join(cause, emergency(local, s, reason))
}

// Protect persists a confirmed private/off-node/write-once encrypted intent BEFORE
// invoking the local restriction. The local adapter must deduplicate OperationID
// transactionally; this journal never authorizes a grant or promises exactly-once
// callbacks. An ACK-loss/uncertain commit is restrictive, never a false success.
func (j *SecurityJournal) Protect(ctx context.Context, s SecurityIntent, apply SecurityApply, emergency SecurityEmergency) error {
	if j == nil || j.guard == nil || j.guard.sealer == nil || nilSecurityPort(j.guard.store) || j.authorize == nil || j.now == nil || strings.TrimSpace(j.guard.policyRef) == "" {
		return ErrPolicyRequired
	}
	at := j.now()
	if !s.valid() || at.IsZero() || s.CreatedAt.After(at) || apply == nil || emergency == nil {
		return ErrInvalid
	}
	if err := j.authorize(ctx, s); err != nil {
		return err
	}
	facts, err := j.guard.store.Facts(ctx)
	if err != nil || !facts.Private || !facts.OffNode || !facts.WriteOnce || facts.DataPolicyRef != j.guard.policyRef || strings.TrimSpace(facts.EvidenceRef) == "" {
		return emergencyRestriction(ctx, s, "pending_external_protection", emergency, ErrSecurityPending)
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return ErrInvalid
	}
	// No claim semantics: an identical idempotent intent may be confirmed by HEAD
	// after ACK loss. A different operation payload at the same ID conflicts.
	if _, err = j.guard.put(ctx, s.binding(), raw, false); err != nil {
		return emergencyRestriction(ctx, s, "pending_external_protection", emergency, ErrSecurityPending)
	}
	if err = apply(ctx, s); err != nil {
		return emergencyRestriction(ctx, s, "uncertain_local_commit", emergency, ErrSecurityResolution)
	}
	return nil
}

// A typed nil capability is still unavailable; interface non-nil is insufficient.
func nilSecurityPort(port any) bool {
	if port == nil {
		return true
	}
	value := reflect.ValueOf(port)
	switch value.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Func, reflect.Interface, reflect.Chan, reflect.Slice:
		return value.IsNil()
	}
	return false
}

// Record is used INSIDE an already authenticated local command transaction.
// It confirms only the external intent. The caller MUST handle every returned
// error and every later local commit error after releasing its SQL locks, using
// a durable emergency deny/hold adapter; this method never claims local success.
func (j *SecurityJournal) Record(ctx context.Context, s SecurityIntent) error {
	return j.Protect(ctx, s, func(context.Context, SecurityIntent) error { return nil }, func(context.Context, SecurityIntent, string) error { return nil })
}

// Validate exposes the same restrictive-only schema to concrete local adapters.
func (s SecurityIntent) Validate() error {
	if !s.valid() {
		return ErrInvalid
	}
	return nil
}
