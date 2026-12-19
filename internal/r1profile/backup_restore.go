package r1profile

import (
	"context"
	"errors"
	"strconv"

	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/db/v1candidate"
)

// CheckRestoreMFA verifies the destination's keyring against every enabled
// enrollment without displaying or changing any credential.
func CheckRestoreMFA(ctx context.Context, dsn string) error {
	keys, err := config.LoadMFAKeyring()
	if err != nil {
		return err
	}
	db, err := openPrimary(ctx, dsn)
	if err != nil {
		return ErrStartup
	}
	defer db.Close()
	if err = v1candidate.VerifyCurrent(ctx, db); err != nil {
		return err
	}
	rows, err := db.QueryContext(ctx, `SELECT admin_id,secret FROM admin_mfa WHERE enabled`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int
		var envelope string
		if err = rows.Scan(&id, &envelope); err != nil {
			return err
		}
		if _, err = keys.Decrypt(strconv.Itoa(id), envelope); err != nil {
			return errors.New("restore_mfa_key_mismatch")
		}
	}
	return rows.Err()
}
