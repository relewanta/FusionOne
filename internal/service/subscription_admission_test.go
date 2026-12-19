package service

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/domain/entitlement"
	"remnawave-fusion/internal/repository"
)

type subscriptionAdmissionUser struct {
	repository.UserRepository
	user *repository.User
}

func (u subscriptionAdmissionUser) GetByID(context.Context, uuid.UUID) (*repository.User, error) {
	return u.user, nil
}

func TestSubscriptionAdmissionRefusalOverridesCompleteCache(t *testing.T) {
	for _, profile := range []string{"canonical", "legacy"} {
		for _, refusedMode := range []string{"ordinary", "bypass"} {
			for _, refusal := range []string{"403", "404", "X-Hwid-Limit", "X-Hwid-Max-Devices-Reached"} {
				t.Run(profile+"/"+refusedMode+"/"+refusal, func(t *testing.T) {
					var phase atomic.Int32
					var calls atomic.Int32
					server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						calls.Add(1)
						if r.Header.Get("X-Hwid") != "test-device-123" {
							w.WriteHeader(400)
							return
						}
						if phase.Load() == 2 || (phase.Load() == 1 && r.URL.Path != "/sub/"+refusedMode) {
							w.WriteHeader(503)
							return
						}
						if phase.Load() == 1 {
							switch refusal {
							case "403":
								w.WriteHeader(403)
								return
							case "404":
								w.WriteHeader(404)
								return
							default:
								// A valid-looking body must not override admission headers.
								w.Header().Set(refusal, "true")
							}
						}
						w.Write([]byte("vless://aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa@" + strings.TrimPrefix(r.URL.Path, "/sub/") + ".example.test:443#test\n"))
					}))
					defer server.Close()
					owner := uuid.New()
					now := time.Now()
					expiry := now.Add(time.Hour)
					token := strings.Repeat("a", 64)
					s := NewUnifiedSubscriptionService(nil, &config.Config{SubBaseURL: server.URL + "/sub"})
					s.client = server.Client()
					prepare := func() {}
					if profile == "canonical" {
						s.r1 = &r1FeedAccess{admit: allowFeedAdmissionFixture, tokens: &feedFixtureTokens{owner: owner}, now: func() time.Time { return now },
							targets: func(_ context.Context, i entitlement.FeedIdentity) (string, error) {
								return server.URL + "/sub/" + i.Mode, nil
							},
							snapshot: func(context.Context, string, string) (entitlement.FeedSnapshot, error) {
								return entitlement.FeedSnapshot{OwnerID: owner.String(), Revision: strings.Repeat("1", 64), ExpiresAt: expiry,
									Identities: []entitlement.FeedIdentity{{Mode: "bypass", NativeEnabled: true}, {Mode: "ordinary", NativeEnabled: true}}}, nil
							}}
					} else {
						db, mock, err := sqlmock.New()
						require.NoError(t, err)
						defer db.Close()
						s.repo = repository.New(db)
						s.repo.User = subscriptionAdmissionUser{user: &repository.User{ID: owner, IsActive: true,
							ExpireAt: sql.NullTime{Time: expiry, Valid: true}, SubscriptionURL: server.URL + "/sub/ordinary"}}
						prepare = func() {
							mock.ExpectQuery("SELECT user_id FROM combined_subscriptions").WithArgs(token).WillReturnRows(sqlmock.NewRows([]string{"user_id"}).AddRow(owner))
							mock.ExpectQuery("SELECT enabled,squad_ids FROM bypass_config").WillReturnRows(sqlmock.NewRows([]string{"enabled", "squad_ids"}).AddRow(true, "[]"))
							mock.ExpectQuery("SELECT user_id,vpn_username,short_uuid").WithArgs(owner).WillReturnRows(sqlmock.NewRows([]string{"user_id", "vpn_username", "short_uuid", "purchased_bytes", "used_bytes", "provisioned", "synced_at", "dirty", "observed_bytes"}).AddRow(owner, "test", "bypass", 10, 0, true, nil, false, 0))
						}
						defer func() { require.NoError(t, mock.ExpectationsWereMet()) }()
					}
					headers := http.Header{"X-Hwid": {"test-device-123"}}
					prepare()
					_, err := s.Response(context.Background(), token, headers)
					require.NoError(t, err)
					phase.Store(1)
					prepare()
					response, err := s.Response(context.Background(), token, headers)
					require.ErrorIs(t, err, ErrSubscriptionUnavailable, "a refusal from either identity overrides complete cached credentials")
					require.Nil(t, response)
					phase.Store(2)
					prepare()
					response, err = s.Response(context.Background(), token, headers)
					require.ErrorIs(t, err, ErrSubscriptionUnavailable, "a later outage cannot resurrect invalidated credentials")
					require.Nil(t, response)
					phase.Store(0)
					prepare()
					_, err = s.Response(context.Background(), token, headers)
					require.NoError(t, err, "a later positive Panel admission restores issuance")
					require.EqualValues(t, 8, calls.Load(), "both identities checked on each request")
				})
			}
		}
	}
}
