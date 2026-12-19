package repository

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
)

// The creation/login binding prevents a reused restored integer ID from
// inheriting another administrator's external recovery restriction.
func AdminSecuritySubject(a *AdminUser) string {
	if a == nil || a.ID <= 0 || a.Login == "" || a.CreatedAt.IsZero() {
		return ""
	}
	raw, _ := json.Marshal([]any{a.Login, a.CreatedAt.UTC()})
	sum := sha256.Sum256(raw)
	return strconv.Itoa(a.ID) + ":" + hex.EncodeToString(sum[:])
}
func (r *Repository) ResolveAdminSecuritySubject(ctx context.Context, subject string) (*AdminUser, error) {
	fields := strings.Split(subject, ":")
	if len(fields) != 2 {
		return nil, ErrAdminAccessProtected
	}
	id, err := strconv.Atoi(fields[0])
	if err != nil || id <= 0 {
		return nil, ErrAdminAccessProtected
	}
	a, err := r.AdminUser.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if AdminSecuritySubject(a) != subject {
		return nil, ErrAdminAccessProtected
	}
	return a, nil
}
