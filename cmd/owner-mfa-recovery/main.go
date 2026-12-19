// owner-mfa-recovery is an explicit, server-local recovery command. It is
// packaged in the backend image but is never started by the application.
package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/lib/pq"
	"remnawave-fusion/internal/db/v1candidate"
)

func run() error {
	apply := flag.Bool("apply", false, "perform the explicitly confirmed local Owner MFA reset")
	ownerLogin := flag.String("login", "", "exact Owner login; defaults to ADMIN_LOGIN")
	flag.Parse()
	if os.Geteuid() != 0 {
		return errors.New("run this recovery command as the local server operator (container root)")
	}
	login := strings.TrimSpace(*ownerLogin)
	if login == "" {
		login = strings.TrimSpace(os.Getenv("ADMIN_LOGIN"))
	}
	serviceLogin := strings.TrimSpace(os.Getenv("ADMIN_SERVICE_LOGIN"))
	dsn := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	adminDomain, err := url.Parse(strings.TrimSpace(os.Getenv("ADMIN_DOMAIN")))
	if login == "" || login == serviceLogin || dsn == "" || err != nil || adminDomain.Scheme != "https" || adminDomain.Host == "" || adminDomain.User != nil || (adminDomain.Path != "" && adminDomain.Path != "/") || adminDomain.RawQuery != "" || adminDomain.Fragment != "" {
		return errors.New("Owner, runtime database, and HTTPS admin domain are required")
	}
	skew, err := time.ParseDuration(os.Getenv("R1_VERIFIED_CLOCK_SKEW"))
	if err != nil || skew < 0 {
		return errors.New("verified clock configuration unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return errors.New("runtime database unavailable")
	}
	defer db.Close()
	if err = db.PingContext(ctx); err != nil {
		return errors.New("runtime database unavailable")
	}
	if err = v1candidate.Verify(ctx, db, v1candidate.Fingerprint()); err != nil {
		return errors.New("canonical R1 schema verification failed")
	}
	reader, err := v1candidate.NewRestoreSessionReader(db, &skew)
	if err != nil {
		return errors.New("recovery policy unavailable")
	}
	policy, err := reader.ReadSessionPolicy(ctx)
	if err != nil || policy.Available(time.Now().UTC()) != nil {
		return errors.New("recovery policy is held or unavailable; MFA was not changed")
	}
	if !*apply {
		fmt.Println("preflight PASS: canonical schema and active recovery policy; no data changed")
		return nil
	}
	if !isTerminal(os.Stdin) {
		return errors.New("--apply requires an interactive local terminal")
	}
	fmt.Fprint(os.Stderr, "This resets the Owner MFA binding, revokes sessions, and issues a 10-minute single-use recovery link. Type RESET OWNER MFA to continue: ")
	confirmation, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil || strings.TrimSpace(confirmation) != "RESET OWNER MFA" {
		return errors.New("confirmation did not match; no data changed")
	}
	rawToken := make([]byte, 32)
	if _, err = rand.Read(rawToken); err != nil {
		return errors.New("secure recovery token generation failed")
	}
	token := base64.RawURLEncoding.EncodeToString(rawToken)
	sum := sha256.Sum256([]byte(token))
	tokenHash := hex.EncodeToString(sum[:])
	err = reader.WithCurrentEpoch(ctx, policy.Epoch, time.Now().UTC(), func(bound context.Context) error {
		return v1candidate.IssueOwnerMFARecovery(bound, db, login, tokenHash, policy.Epoch)
	})
	if err != nil {
		return fmt.Errorf("Owner MFA recovery failed (%s); no success was recorded", safeFailureCode(err))
	}
	adminDomain.Path = "/admin/mfa-recovery"
	adminDomain.RawQuery = ""
	adminDomain.Fragment = "token=" + token
	fmt.Println("Owner MFA reset; all previous sessions revoked. This single-use link expires in 10 minutes:")
	fmt.Println(adminDomain.String())
	fmt.Println("The link never creates an admin session; the Owner password and a confirmed new authenticator are required.")
	return nil
}

func safeFailureCode(err error) string {
	var pg *pq.Error
	if errors.As(err, &pg) {
		return "sqlstate_" + string(pg.Code)
	}
	switch err.Error() {
	case "owner_mfa_recovery_target_invalid", "owner_mfa_recovery_target_unavailable", "owner_mfa_recovery_requires_owner", "owner_mfa_recovery_enabled_factor_required":
		return err.Error()
	default:
		return "transaction_error"
	}
}

func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		os.Exit(1)
	}
}
