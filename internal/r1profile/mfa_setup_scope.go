package r1profile

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
)

// mfaSetupScopeRequest permits a setup-only token to view its own security
// state and make only the two transitions needed to enroll MFA. It restores
// the bounded request body for the existing AdminSecurity handler.
func mfaSetupScopeRequest(r *http.Request) bool {
	if r == nil {
		return false
	}
	switch r.Method + " " + r.URL.Path {
	case "GET /api/admin/me", "GET /api/admin/security":
		return true
	case "POST /api/admin/security":
		body, err := io.ReadAll(io.LimitReader(r.Body, 4097))
		if err != nil {
			return false
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		if len(body) > 4096 {
			return false
		}
		var request struct {
			Action string `json:"action"`
		}
		if json.Unmarshal(body, &request) != nil {
			return false
		}
		return request.Action == "setup_mfa" || request.Action == "enable_mfa"
	default:
		return false
	}
}
