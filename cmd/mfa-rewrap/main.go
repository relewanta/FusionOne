// Explicit offline maintenance only. Never started by the server or test lab.
package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	_ "github.com/lib/pq"
	"os"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/repository"
	"strconv"
	"time"
)

func run() error {
	id := flag.Int("admin-id", 0, "explicit administrator ID")
	apply := flag.Bool("apply", false, "commit the checked CAS; default validates only")
	legacy := flag.Bool("legacy", false, "explicit migration from unversioned legacy encryption")
	canonical := flag.Bool("canonical", false, "explicit canonical R1 schema; verify fingerprint and use its atomic audit")
	flag.Parse()
	if *id <= 0 {
		return fmt.Errorf("explicit positive --admin-id required")
	}
	keys, e := config.LoadMFAKeyring()
	if e != nil {
		return fmt.Errorf("MFA key configuration invalid")
	}
	dsn := os.Getenv("MFA_ROTATION_DATABASE_URL")
	if dsn == "" {
		return fmt.Errorf("dedicated MFA_ROTATION_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db, e := sql.Open("postgres", dsn)
	if e != nil {
		return fmt.Errorf("maintenance database unavailable")
	}
	defer db.Close()
	if *canonical {
		if e = v1candidate.Verify(ctx, db, v1candidate.Fingerprint()); e != nil {
			return fmt.Errorf("canonical schema verification failed")
		}
	}
	repo := repository.New(db)
	record, e := repo.AdminMFA(ctx, *id)
	if e != nil || record == nil {
		return fmt.Errorf("MFA record unavailable")
	}
	var replacement string
	if *legacy {
		replacement, e = keys.RewrapLegacyMFA(strconv.Itoa(*id), record.EncryptedSecret, os.Getenv("MFA_LEGACY_JWT_KEY"))
	} else {
		replacement, e = keys.Rewrap(strconv.Itoa(*id), record.EncryptedSecret)
	}
	if e != nil {
		return fmt.Errorf("MFA recovery material unavailable or record invalid")
	}
	if !*apply {
		fmt.Println("validated; no database changes")
		return nil
	}
	var ok bool
	if *canonical {
		ok, e = v1candidate.RewrapCanonicalMFA(ctx, db, *id, record.EncryptedSecret, replacement)
	} else {
		ok, e = repo.RewrapAdminMFA(ctx, *id, record.EncryptedSecret, replacement)
	}
	if e != nil || !ok {
		return fmt.Errorf("MFA compare-and-swap failed; no retry without reread")
	}
	fmt.Println("MFA key version updated; OTP counter preserved")
	return nil
}
func main() {
	if e := run(); e != nil {
		fmt.Fprintln(os.Stderr, e.Error())
		os.Exit(1)
	}
}
