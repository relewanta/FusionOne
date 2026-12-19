package v1candidate

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type CredentialHTTPConfig struct {
	Origin      string
	Client      *http.Client
	Token       QuotaReadToken
	Now         func() time.Time
	DisabledTTL time.Duration
	// Initial disabled creates may expire during an outage. No memberships and
	// exact first-identity ownership/quota are still required; no remote update.
	AllowExpiredInitial bool
	// Explicit server approvals: supported unique-name/disabled-create contract
	// and per-call budget. Never inferred from metadata, HTTP200 or a client flag.
	Approve func(context.Context, string) error
}
type credentialHTTP struct {
	cfg    CredentialHTTPConfig
	origin string
	client http.Client
	key    [32]byte
}

func (*credentialHTTP) String() string { return "[private credential transport]" }
func NewRemnawaveCredentialProvisioner(c CredentialHTTPConfig) (CredentialProvisioner, error) {
	u, err := url.Parse(c.Origin)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawPath != "" || (u.Path != "" && u.Path != "/") || c.Client == nil || c.Token == nil || c.Now == nil || c.Approve == nil || c.DisabledTTL <= 0 || c.DisabledTTL > 10*time.Minute {
		return nil, ErrVPNUnavailable
	}
	p := &credentialHTTP{cfg: c, origin: "https://" + u.Host, client: *c.Client}
	p.client.Jar = nil
	p.client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if p.client.Timeout <= 0 || p.client.Timeout > 10*time.Second {
		p.client.Timeout = 10 * time.Second
	}
	if _, err = rand.Read(p.key[:]); err != nil {
		return nil, ErrVPNUnavailable
	}
	return p, nil
}
func (p *credentialHTTP) Ready(ctx context.Context) error {
	return p.cfg.Approve(ctx, "disabled_unique_create_contract")
}
func provisionName(s CredentialProvisionScope) (string, string) {
	raw, _ := json.Marshal(s)
	hash := sha256.Sum256(raw)
	return "rf_" + strings.ReplaceAll(s.IdentityID, "-", ""), "fusion-reissue-v1:" + hex.EncodeToString(hash[:])
}

func validProvisionScope(s CredentialProvisionScope) bool {
	return validCatalogID(s.CommandID) && validCatalogID(s.OwnerID) && validCatalogID(s.RestoreEpoch) && validCatalogID(s.IdentityID) && s.Epoch > 0 && (s.Mode == "ordinary" || s.Mode == "bypass")
}
func (p *credentialHTTP) call(ctx context.Context, method, path string, body any) (int, []byte, error) {
	if _, ok := ctx.Deadline(); !ok {
		return 0, nil, ErrVPNUnavailable
	}
	if err := p.cfg.Approve(ctx, method); err != nil {
		return 0, nil, ErrVPNUnavailable
	}
	token, err := p.cfg.Token(ctx)
	if err != nil || token == "" || strings.ContainsAny(token, "\r\n") {
		return 0, nil, ErrVPNUnavailable
	}
	var data []byte
	if body != nil {
		data, err = json.Marshal(body)
		if err != nil {
			return 0, nil, ErrVPNUnavailable
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, p.origin+path, bytes.NewReader(data))
	if err != nil {
		return 0, nil, ErrVPNUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	response, err := p.client.Do(req)
	if err != nil {
		return 0, nil, ErrVPNUnknown
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
	if err != nil || len(raw) > 1<<20 {
		return 0, nil, ErrVPNUnknown
	}
	return response.StatusCode, raw, nil
}
func (p *credentialHTTP) owned(s CredentialProvisionScope, raw []byte) (CredentialProvisioned, error) {
	var envelope struct {
		Response *struct {
			ID          *int64             `json:"id"`
			Username    string             `json:"username"`
			Description string             `json:"description"`
			Status      string             `json:"status"`
			Squads      *[]json.RawMessage `json:"activeInternalSquads"`
			External    json.RawMessage    `json:"externalSquadUuid"`
			Limit       *int64             `json:"trafficLimitBytes"`
			Strategy    string             `json:"trafficLimitStrategy"`
		}
	}
	if json.Unmarshal(raw, &envelope) != nil || envelope.Response == nil {
		return CredentialProvisioned{}, ErrVPNUnknown
	}
	v := envelope.Response
	name, marker := provisionName(s)
	inactive := v.Status == "DISABLED" || (p.cfg.AllowExpiredInitial && s.Epoch == 1 && v.Status == "EXPIRED")
	if v.ID == nil || *v.ID <= 0 || v.Username != name || v.Description != marker || !inactive || v.Squads == nil || len(*v.Squads) != 0 || !bytes.Equal(bytes.TrimSpace(v.External), []byte("null")) || v.Limit == nil || *v.Limit != disabledProvisionLimit(s.Mode) || v.Strategy != "NO_RESET" {
		return CredentialProvisioned{}, ErrVPNStale
	}
	result := CredentialProvisioned{RemoteRef: strconv.FormatInt(*v.ID, 10), Reference: "panel_disabled_owned"}
	result.seal = p.seal(s, result)
	return result, nil
}

func disabledProvisionLimit(mode string) int64 {
	// Ordinary is unlimited, even before its first activation. Creating it with
	// 1 byte leaves a finite quota behind because absolute ordinary updates never
	// reset/change counters. DISABLED + no squads still prevents initial access.
	if mode == "ordinary" {
		return 0
	}
	return 1
}
func (p *credentialHTTP) seal(s CredentialProvisionScope, v CredentialProvisioned) [32]byte {
	raw, _ := json.Marshal(struct {
		Scope                CredentialProvisionScope
		RemoteRef, Reference string
	}{s, v.RemoteRef, v.Reference})
	mac := hmac.New(sha256.New, p.key[:])
	mac.Write(raw)
	var result [32]byte
	copy(result[:], mac.Sum(nil))
	return result
}
func (p *credentialHTTP) VerifyDisabled(s CredentialProvisionScope, v CredentialProvisioned) error {
	expected := p.seal(s, v)
	if !validProvisionScope(s) || v.RemoteRef == "" || !hmac.Equal(v.seal[:], expected[:]) {
		return ErrVPNTerminal
	}
	return nil
}

// Control-plane provisioning only: no PATCH/DELETE/activation/reset, no returned
// credentials logged or persisted. A redirect/error/ambiguous create never
// triggers a second create here. Next retry must resolve the same unique name.
func (p *credentialHTTP) EnsureDisabled(ctx context.Context, s CredentialProvisionScope) (CredentialProvisioned, error) {
	if !validProvisionScope(s) {
		return CredentialProvisioned{}, ErrVPNStale
	}
	if err := p.Ready(ctx); err != nil {
		return CredentialProvisioned{}, err
	}
	name, marker := provisionName(s)
	path := "/api/users/by-username/" + name
	status, raw, err := p.call(ctx, http.MethodGet, path, nil)
	if err != nil {
		return CredentialProvisioned{}, err
	}
	if status == 200 {
		return p.owned(s, raw)
	}
	if status != 404 {
		return CredentialProvisioned{}, ErrVPNUnknown
	}
	body := map[string]any{"username": name, "description": marker, "tag": "FUSION_R1_TEST", "status": "DISABLED", "activeInternalSquads": []string{}, "externalSquadUuid": nil, "expireAt": p.cfg.Now().UTC().Add(p.cfg.DisabledTTL).Format(time.RFC3339Nano), "trafficLimitBytes": disabledProvisionLimit(s.Mode), "trafficLimitStrategy": "NO_RESET", "hwidDeviceLimit": 1}
	status, raw, err = p.call(ctx, http.MethodPost, "/api/users", body)
	if err != nil {
		return CredentialProvisioned{}, err
	}
	if status == 200 || status == 201 {
		return p.owned(s, raw)
	}
	if status == http.StatusConflict || (status == http.StatusBadRequest && duplicatePanelUsername(raw)) {
		status, raw, err = p.call(ctx, http.MethodGet, path, nil)
		if err == nil && status == 200 {
			return p.owned(s, raw)
		}
	}
	return CredentialProvisioned{}, ErrVPNUnknown
}

// Remnawave 3.4.7 returns HTTP 400/A019 for the unique username constraint.
// Other validation errors do not establish that there is a user to resolve.
func duplicatePanelUsername(raw []byte) bool {
	var response struct {
		ErrorCode string `json:"errorCode"`
	}
	return json.Unmarshal(raw, &response) == nil && response.ErrorCode == "A019"
}

// Private seal has no token/credential payload and cannot be manufactured by an
// owner DTO. Reconstructed transport resolves fresh ownership on retry.
