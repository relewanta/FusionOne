package r1profile

import (
	"net/http"

	"remnawave-fusion/internal/http/admin"
	"remnawave-fusion/internal/service"
)

func initialAdminPath(method, path string) bool {
	switch method + " " + path {
	case "POST /api/admin/login", "POST /api/admin/logout", "GET /api/admin/me", "GET /api/admin/security", "POST /api/admin/security", "GET /api/web/config":
		return true
	}
	return false
}

func (s *CanonicalIngress) initialAdminFallback(normal http.Handler) http.Handler {
	setup := *s
	setup.initialSetup = true
	setupConfig := *s.c.Config
	setupConfig.AdminServiceToken = ""
	setup.c.Config = &setupConfig
	source := s.reader.InitialAdminSessions()
	setup.sessionSource = source
	handler, err := admin.NewHandler(&setupConfig, s.security, nil, nil, s.c.State, nil).WithR1RestoreSessions(source, s.c.Now)
	if err == nil {
		handler, err = handler.WithR1Restrictions(&service.AdminRestrictions{SnapshotRestore: true, Source: source, Now: s.c.Now, Emergency: s.reader.EmergencySecurity})
	}
	if err == nil {
		var logout *service.SessionRevocations
		logout, err = service.NewSessionRevocations(s.security, source, nil, s.reader.EmergencySecurity, s.c.Config.JWTAdminSecret, s.c.Config.JWTUserSecret, s.c.Now)
		if err == nil {
			logout, err = logout.WithSnapshotRestore()
		}
		if err == nil {
			handler, err = handler.WithR1SessionRevocations(logout)
		}
	}
	if err != nil {
		return normal
	}
	setup.admin = handler
	onlySetup := setup.Handler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if initialAdminPath(r.Method, r.URL.Path) {
			p, err := s.reader.ReadSessionPolicy(r.Context())
			if err == nil && p.Hold && p.CompletedAt.IsZero() {
				onlySetup.ServeHTTP(w, r)
				return
			}
		}
		normal.ServeHTTP(w, r)
	})
}
