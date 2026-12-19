package r1profile

import (
	"context"
	"net/http"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/recovery"
	"remnawave-fusion/internal/service"
)

type canonicalStaffSubjectKey struct{}

// This journal is private to the existing AdminSecurityService. Its transaction
// revalidates current role/session, password, revision and OTP BEFORE Record.
// The expected stable subject comes from the server's authenticated DB lookup,
// never a caller-supplied body/header. No extra DB connection inside that lock.
func (s *CanonicalIngress) bindStaffSecurity() error {
	var journal *recovery.SecurityJournal
	if s.c.Guard != nil {
		var err error
		journal, err = recovery.NewSecurityJournal(s.c.Guard, func(ctx context.Context, i recovery.SecurityIntent) error {
			p := actor.FromContext(ctx)
			expected, _ := ctx.Value(canonicalStaffSubjectKey{}).(string)
			allowed := map[string]string{"password_change": "staff_security_password", "revoke_all": "staff_security_revoke_all", "auth_revision": ""}
			reason, ok := allowed[i.Kind]
			if i.Kind == "auth_revision" {
				ok = i.Reason == "staff_security_enable_mfa" || i.Reason == "staff_security_disable_mfa"
			} else {
				ok = ok && i.Reason == reason
			}
			if !ok || p.Channel != actor.HTTP || p.Authorize(actor.Support, "") != nil || i.Actor != "staff:"+p.ID || i.SubjectKind != "admin" || expected == "" || i.SubjectID != expected {
				return actor.ErrForbidden
			}
			return nil
		}, s.c.Now)
		if err != nil {
			return ErrStartup
		}
	}
	var err error
	s.admin, err = s.admin.WithR1Restrictions(&service.AdminRestrictions{SnapshotRestore: s.c.SnapshotRestore, Source: s.reader, Now: s.c.Now, Journal: journal, Emergency: s.reader.EmergencySecurity})
	if err != nil {
		return ErrStartup
	}
	return nil
}

func (s *CanonicalIngress) staffSecurity(next http.HandlerFunc) http.HandlerFunc {
	return s.staffRequest(next, false)
}
