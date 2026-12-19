package integration

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	_ "github.com/lib/pq"
	"os"
	"sync"
	"testing"
	"time"
)

const fixtureDSN = "postgres://p006:p006-local-only@postgres:5432/fusion_p006?sslmode=disable&connect_timeout=3"

// Scratch adapter only: no existing tables/migrations or production store are used.
type pgJournal struct{ db *sql.DB }

func (j pgJournal) Begin(a Attempt) error {
	if !ValidAttempt(a) {
		return ErrInvalid
	}
	raw, _ := json.Marshal(a.Desired)
	tx, err := j.db.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.Exec(`INSERT INTO p006_journal(identity,attempt,epoch,generation,desired,phase) VALUES($1,$2,$3,$4,$5::jsonb,'inflight')
 ON CONFLICT(identity) DO UPDATE SET attempt=EXCLUDED.attempt,epoch=EXCLUDED.epoch,generation=EXCLUDED.generation,desired=EXCLUDED.desired,phase='inflight'
 WHERE p006_journal.phase='terminal' AND (EXCLUDED.epoch>p006_journal.epoch OR (EXCLUDED.epoch=p006_journal.epoch AND EXCLUDED.generation>p006_journal.generation))`, a.Identity, a.ID, a.Epoch, a.Generation, string(raw))
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		var phase string
		if err = tx.QueryRow("SELECT phase FROM p006_journal WHERE identity=$1", a.Identity).Scan(&phase); err != nil {
			return err
		}
		if phase == "terminal" {
			return ErrStale
		}
		return ErrUnresolved
	}
	result, err = tx.Exec(`INSERT INTO p006_attempt_history(identity,attempt) VALUES($1,$2) ON CONFLICT DO NOTHING`, a.Identity, a.ID)
	if err != nil {
		return err
	}
	count, err = result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return ErrStale
	}
	return tx.Commit()
}
func (j pgJournal) Snapshot(id string) (WriteRecord, error) {
	var r WriteRecord
	var raw []byte
	err := j.db.QueryRow(`SELECT identity,attempt,epoch,generation,desired,phase FROM p006_journal WHERE identity=$1`, id).Scan(&r.Attempt.Identity, &r.Attempt.ID, &r.Attempt.Epoch, &r.Attempt.Generation, &raw, &r.Phase)
	if err == nil {
		err = json.Unmarshal(raw, &r.Attempt.Desired)
	}
	return r, err
}
func (j pgJournal) Unknown(a Attempt) error {
	raw, _ := json.Marshal(a.Desired)
	result, err := j.db.Exec(`UPDATE p006_journal SET phase='unknown' WHERE identity=$1 AND attempt=$2 AND epoch=$3 AND generation=$4 AND desired=$5::jsonb AND phase IN ('inflight','unknown')`, a.Identity, a.ID, a.Epoch, a.Generation, string(raw))
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 1 {
		return nil
	}
	old, err := j.Snapshot(a.Identity)
	if err == nil && old.Attempt == a && old.Phase == "terminal" {
		return nil
	}
	return ErrStale
}
func (j pgJournal) Complete(c Completion) error {
	if err := ValidateCompletion(c); err != nil {
		return err
	}
	a := c.Attempt
	raw, _ := json.Marshal(a.Desired)
	result, err := j.db.Exec(`UPDATE p006_journal SET phase='terminal' WHERE identity=$1 AND attempt=$2 AND epoch=$3 AND generation=$4 AND desired=$5::jsonb`, a.Identity, a.ID, a.Epoch, a.Generation, string(raw))
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 1 {
		return nil
	}
	return ErrStale
}
func TestPostgresRemoteJournal(t *testing.T) {
	if os.Getenv("INTEGRATION_DATABASE_URL") == "" {
		t.Skip("only controlled disposable P006 lab may run this test")
	}
	if os.Getenv("INTEGRATION_DATABASE_URL") != fixtureDSN || os.Getenv("P006_LAB_SCOPE") != "disposable-scratch" {
		t.Fatal("refusing nonfixture DSN/scope")
	}
	db, err := sql.Open("postgres", fixtureDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(4)
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS p006_journal(identity text PRIMARY KEY,attempt text NOT NULL,epoch bigint NOT NULL CHECK(epoch>0),generation bigint NOT NULL CHECK(generation>0),desired jsonb NOT NULL,phase text NOT NULL CHECK(phase IN ('inflight','unknown','terminal')));
 CREATE TABLE IF NOT EXISTS p006_attempt_history(identity text NOT NULL,attempt text NOT NULL,PRIMARY KEY(identity,attempt));`)
	if err != nil {
		t.Fatal(err)
	}
	j := pgJournal{db: db}
	runID := fmt.Sprintf("%d", time.Now().UTC().UnixNano())
	for _, c := range loadFixtures(t).Writes {
		t.Run(c.ID, func(t *testing.T) {
			for _, s := range c.Steps {
				a := s.Attempt
				if a.Identity != "" {
					a.Identity = runID + ":" + c.ID + ":" + a.Identity
				}
				completion := s.Completion
				if completion.Attempt.Identity != "" {
					completion.Attempt.Identity = runID + ":" + c.ID + ":" + completion.Attempt.Identity
				}
				var err error
				switch s.Op {
				case "begin":
					err = j.Begin(a)
				case "unknown":
					err = j.Unknown(a)
				case "complete":
					err = j.Complete(completion)
				default:
					t.Fatal("invalid operation")
				}
				if got := errorCode(err); got != s.Want {
					t.Fatalf("%s got=%s want=%s", s.Op, got, s.Want)
				}
			}
		})
	}
	t.Run("competing_processes_one_open_attempt", func(t *testing.T) {
		start := make(chan struct{})
		out := make(chan error, 2)
		var wg sync.WaitGroup
		for i := 0; i < 2; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start
				out <- (pgJournal{db: db}).Begin(Attempt{Identity: runID + ":concurrent", ID: fmt.Sprint("attempt-", i), Epoch: 1, Generation: 1, Desired: Desired{Active: true, Cap: 3}})
			}(i)
		}
		close(start)
		wg.Wait()
		close(out)
		ok, blocked := 0, 0
		for err := range out {
			if err == nil {
				ok++
			} else if err == ErrUnresolved {
				blocked++
			} else {
				t.Fatal(err)
			}
		}
		if ok != 1 || blocked != 1 {
			t.Fatalf("ok=%d blocked=%d", ok, blocked)
		}
		// A new store object (simulated process restart) still sees persisted unknown.
		first, err := j.Snapshot("concurrent")
		if err != nil {
			t.Fatal(err)
		}
		if err = j.Unknown(first.Attempt); err != nil {
			t.Fatal(err)
		}
		restarted := pgJournal{db: db}
		next := first.Attempt
		next.ID = "after-restart"
		next.Epoch = 2
		next.Generation = 1
		if restarted.Begin(next) != ErrUnresolved {
			t.Fatal("restart/epoch bypassed persisted unknown")
		}
		var count int
		if err = db.QueryRow(`SELECT count(*) FROM p006_attempt_history WHERE identity='concurrent'`).Scan(&count); err != nil || count != 1 {
			t.Fatalf("history count=%d err=%v", count, err)
		}
	})
}
