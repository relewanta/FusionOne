package repository

import (
	"context"
	"github.com/DATA-DOG/go-sqlmock"
	"testing"
)

func TestTransactionIsReleasedOnPanic(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectBegin()
	mock.ExpectRollback()
	func() {
		defer func() {
			if recover() == nil {
				t.Error("expected application panic")
			}
		}()
		_ = New(db).WithTx(context.Background(), func(*Repository) error { panic("application failure") })
	}()
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestPasswordAndSessionRevocationAreAtomic(t *testing.T) {
	db, repo := integrityDB(t)
	var id int
	if err := db.QueryRow(`INSERT INTO admin_users(login,password_hash,role,name) VALUES('atomic-password','old-hash','admin','Test') RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE FUNCTION reject_barrier() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'simulated barrier failure'; END $$; CREATE TRIGGER fail_barrier BEFORE INSERT OR UPDATE ON session_barriers FOR EACH ROW EXECUTE FUNCTION reject_barrier()`); err != nil {
		t.Fatal(err)
	}
	if err := repo.ChangeAdminPasswordAndRevoke(context.Background(), id, "new-hash"); err == nil {
		t.Fatal("revocation failure must fail the password transaction")
	}
	var hash string
	if err := db.QueryRow(`SELECT password_hash FROM admin_users WHERE id=$1`, id).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if hash != "old-hash" {
		t.Fatal("password changed without revoking sessions")
	}
}
