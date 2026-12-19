package testutil

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/catalog"
	"remnawave-fusion/internal/domain/orderdraft"
)

// R1DeviceFixture is a concrete fresh-DB fixture shared by SQL and HTTP tests.
// Its paid/terminal facts are synthetic, never merchant/Node acceptance proof.
type R1DeviceFixture struct {
	DB                               *sql.DB
	Owner, OtherOwner, Period, Order string
	Now                              *time.Time
	Devices                          []string
	PolicyHash                       string
}

func R1PaidDevices(t *testing.T, install func(context.Context, *sql.DB) error, deviceLimit ...int64) R1DeviceFixture {
	return r1PaidDevices(t, install, time.Date(2028, 2, 29, 0, 0, 0, 0, time.UTC), true, "", deviceLimit...)
}

// Real-time, unregistered owned fixture for opt-in external VPN acceptance.
// Paid facts remain synthetic; this helper never invokes a payment provider.
func R1UnregisteredPaidAt(t *testing.T, install func(context.Context, *sql.DB) error, at time.Time, squad string, limit int64) R1DeviceFixture {
	return r1PaidDevices(t, install, at, false, squad, limit)
}

func r1PaidDevices(t *testing.T, install func(context.Context, *sql.DB) error, at time.Time, registered bool, squad string, deviceLimit ...int64) R1DeviceFixture {
	limit := int64(10)
	if len(deviceLimit) > 0 {
		require.Len(t, deviceLimit, 1)
		limit = deviceLimit[0]
		require.GreaterOrEqual(t, limit, int64(3))
		require.LessOrEqual(t, limit, int64(10))
	}
	if os.Getenv("INTEGRATION_DATABASE_URL") == "" {
		t.Skip("INTEGRATION_DATABASE_URL not set; requires owned integration fixture")
	}
	t.Helper()
	dsn := "postgres://p014:p014-local-only@postgres:5432/fusion_p014?sslmode=disable&connect_timeout=3"
	require.Equal(t, dsn, os.Getenv("INTEGRATION_DATABASE_URL"), "owned scratch only")
	admin, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	name := "device_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = admin.Exec(`CREATE DATABASE ` + name)
	require.NoError(t, err)
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	u.Path = "/" + name
	db, err := sql.Open("postgres", u.String())
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, db.Close())
		_, err := admin.Exec(`DROP DATABASE ` + name)
		require.NoError(t, err)
		require.NoError(t, admin.Close())
	})
	require.NoError(t, install(context.Background(), db))
	now := at.UTC().Truncate(time.Second)
	f := R1DeviceFixture{DB: db, Owner: uuid.NewString(), OtherOwner: uuid.NewString(), Period: uuid.NewString(), Order: uuid.NewString(), Now: &now}
	execute := func(q string, args ...any) { t.Helper(); _, err := db.Exec(q, args...); require.NoError(t, err) }
	if squad == "" {
		squad = uuid.NewString()
	}
	policy, err := catalog.NewPolicy(catalog.ServerPolicy{ID: uuid.NewString(), Revision: 1, IncludedDevices: 3, SquadUUIDs: []string{squad}})
	require.NoError(t, err)
	f.PolicyHash = policy.Hash()
	offer, err := catalog.NewOffer(policy, catalog.ServerOffer{ID: uuid.NewString(), PolicyID: policy.Snapshot().ID, Revision: 1, DurationDays: 1, BaseMinor: 101, SeatRateMinor: 103, RateBasisSeconds: 86400, PSPMinimumMinor: 1, IncludedDevices: 3, Currency: "RUB", SaleState: "available", Rounding: "half_up"})
	require.NoError(t, err)
	terms, err := offer.Select()
	require.NoError(t, err)
	quote, err := orderdraft.Ordinary(terms, limit, orderdraft.Limits{DeviceMaximumKnown: true, PSPMaximumKnown: true, DeviceMaximum: 10, PSPMaximumMinor: 100000, DeviceEvidenceRef: "fixture-not-native-proof", PSPEvidenceRef: "fixture-not-merchant-proof"})
	require.NoError(t, err)
	execute(`INSERT INTO users(id,access_state,revision) VALUES($1,'enabled',1),($2,'enabled',1)`, f.Owner, f.OtherOwner)
	execute(`INSERT INTO orders(id,user_id,kind,schema_version,snapshot,snapshot_hash,amount_minor,currency,valid_until,account_revision,channel,status,created_at) VALUES($1,$2,'ordinary_period',1,$3,$4,$5,'RUB',$6,1,'web','fulfilled',$7)`, f.Order, f.Owner, string(quote.Bytes()), quote.Hash(), quote.Snapshot().AmountMinor, now.Add(time.Minute), now.Add(-time.Second))
	attempt, event := uuid.NewString(), uuid.NewString()
	execute(`INSERT INTO payment_attempts(id,order_id,user_id,provider,merchant,state) VALUES($1,$2,$3,'fixture','fixture','terminal')`, attempt, f.Order, f.Owner)
	execute(`INSERT INTO financial_events(id,order_id,user_id,attempt_id,kind,amount_minor,currency,source_ref,evidence,actor,paid_at,received_at,applied_at) VALUES($1,$2,$3,$4,'paid',$5,'RUB',('fixture-paid/'||$1::uuid::text),'{"fixture":true}','fixture_verified',$6,$6,$6)`, event, f.Order, f.Owner, attempt, quote.Snapshot().AmountMinor, now)
	execute(`INSERT INTO access_periods(id,user_id,source_kind,source_ref,source_order,actor,reason,duration_days,policy_snapshot,policy_hash,schema_version,base_devices,paid_devices,starts_at,ends_at,allocated_at,activation_confirmed_at,anchor_version,applied_anchor_version,revision,state) VALUES($1,$2,'paid',$3::uuid::text,$3::uuid,'verified_paid_order','ordinary_purchase',1,$4,$5,1,3,$8,$6,$7,$6,$6,1,1,1,'active')`, f.Period, f.Owner, f.Order, string(quote.Bytes()), quote.Hash(), now, now.Add(24*time.Hour), limit-3)
	for slot := 1; registered && slot <= 4 && int64(slot) <= limit; slot++ {
		id := uuid.NewString()
		f.Devices = append(f.Devices, id)
		execute(`INSERT INTO registered_devices(id,user_id,hwid_hash,slot_no,source_period,retention_rank,revision,state) VALUES($1,$2,$3,$4::integer,$5,$4::integer::bigint,1,'registered')`, id, f.Owner, "fixture-hash/"+id, slot, f.Period)
	}
	return f
}
