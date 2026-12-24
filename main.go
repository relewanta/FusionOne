package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"remnawave-fusion/internal/backupmedia"
	"remnawave-fusion/internal/payment"
	"remnawave-fusion/internal/r1profile"
	"syscall"
	"time"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "backup-storage" {
		var err error
		if len(os.Args) == 3 && os.Args[2] == "prepare-restore" {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			err = r1profile.RestoreCanonical(ctx, os.Getenv("DATABASE_URL"))
			cancel()
			if err == nil {
				fmt.Fprintln(os.Stdout, "FUSION_BACKUP_RESTORE_EPOCH_V1")
			}
		} else {
			err = backupmedia.Run(os.Args[2:])
		}
		if err != nil {
			// Backup and provider errors may contain connection URLs or credentials.
			// Keep the CLI diagnostic stable and secret-free; operators get detail
			// from the private backup status record, never raw error strings here.
			fmt.Fprintln(os.Stderr, "storage_backup_unavailable")
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		port := os.Getenv("PORT")
		if port == "" {
			port = "8080"
		}
		client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{Proxy: nil}}
		response, err := client.Get("http://127.0.0.1:" + port + "/livez")
		if err != nil {
			os.Exit(1)
		}
		response.Body.Close()
		if response.StatusCode != 200 {
			os.Exit(1)
		}
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if len(os.Args) > 1 {
		var err error
		switch os.Args[1] {
		case "r1-platega-simulator":
			redirectOrigin := os.Getenv("R1_SIMULATOR_REDIRECT_ORIGIN")
			if redirectOrigin == "" {
				err = payment.RunLocalPlategaSimulator(ctx, os.Getenv("R1_SIMULATOR_ADDR"), os.Getenv("R1_SIMULATOR_SECRET"))
			} else {
				err = payment.RunLocalPlategaSimulatorAt(ctx, os.Getenv("R1_SIMULATOR_ADDR"), os.Getenv("R1_SIMULATOR_SECRET"), redirectOrigin)
			}
		case "r1-init":
			err = r1profile.InitializeCanonical(ctx, os.Getenv("POSTGRES_ADMIN_DATABASE_URL"), os.Getenv("MIGRATION_DATABASE_URL"), os.Getenv("DATABASE_URL"), os.Getenv("ADMIN_LOGIN"), os.Getenv("ADMIN_PASSWORD"))
		case "r1-restore-roles":
			err = r1profile.PrepareCanonicalRestoreRoles(ctx, os.Getenv("POSTGRES_ADMIN_DATABASE_URL"), os.Getenv("MIGRATION_DATABASE_URL"), os.Getenv("DATABASE_URL"))
		case "r1-restore-check-mfa":
			err = r1profile.CheckRestoreMFA(ctx, os.Getenv("MIGRATION_DATABASE_URL"))
		case "r1-install":
			err = r1profile.InstallCanonical(ctx, os.Getenv("MIGRATION_DATABASE_URL"))
		case "r1-production-schema-upgrade":
			err = r1profile.UpgradeCanonicalGuideMedia(ctx, os.Getenv("MIGRATION_DATABASE_URL"), os.Getenv("DATABASE_URL"))
		case "r1-schema-check":
			err = r1profile.CheckCanonicalSchema(ctx, os.Getenv("DATABASE_URL"))
		case "r1-fresh-schema-upgrade":
			err = r1profile.UpgradeCanonicalFresh(ctx, os.Getenv("MIGRATION_DATABASE_URL"))
		case "r1-subscription-schema-upgrade":
			err = r1profile.UpgradeCanonicalSubscription(ctx, os.Getenv("MIGRATION_DATABASE_URL"))
		case "r1-payment-timing-upgrade":
			err = r1profile.UpgradeCanonicalPaymentTiming(ctx, os.Getenv("MIGRATION_DATABASE_URL"))
		case "r1-activation-source-upgrade":
			err = r1profile.UpgradeCanonicalActivationSource(ctx, os.Getenv("MIGRATION_DATABASE_URL"))
		case "r1-finance-settings-upgrade":
			err = r1profile.UpgradeCanonicalFinanceSettings(ctx, os.Getenv("MIGRATION_DATABASE_URL"))
		case "r1-callback-statuses-upgrade":
			err = r1profile.UpgradeCanonicalCallbackStatuses(ctx, os.Getenv("MIGRATION_DATABASE_URL"))
		case "r1-refund-timing-upgrade":
			err = r1profile.UpgradeCanonicalRefundTiming(ctx, os.Getenv("MIGRATION_DATABASE_URL"))
		case "r1-frontend-admin-upgrade":
			err = r1profile.UpgradeCanonicalFrontendAdmin(ctx, os.Getenv("MIGRATION_DATABASE_URL"), os.Getenv("DATABASE_URL"))
		case "r1-support-notification-upgrade":
			err = r1profile.UpgradeCanonicalSupportDelivery(ctx, os.Getenv("MIGRATION_DATABASE_URL"), os.Getenv("DATABASE_URL"))
		case "r1-operation-leases-upgrade":
			err = r1profile.UpgradeCanonicalOperationLeases(ctx, os.Getenv("MIGRATION_DATABASE_URL"), os.Getenv("DATABASE_URL"))
		case "r1-owner-mfa-recovery-upgrade":
			err = r1profile.UpgradeCanonicalOwnerMFARecovery(ctx, os.Getenv("MIGRATION_DATABASE_URL"), os.Getenv("DATABASE_URL"))
		case "r1-tariff-device-independence-upgrade":
			err = r1profile.UpgradeCanonicalTariffDeviceIndependence(ctx, os.Getenv("MIGRATION_DATABASE_URL"), os.Getenv("DATABASE_URL"))
		case "r1-owner-mfa-recovery-acl-upgrade":
			err = r1profile.UpgradeCanonicalOwnerMFARecoveryACL(ctx, os.Getenv("MIGRATION_DATABASE_URL"), os.Getenv("DATABASE_URL"))
		case "r1-business-settings-upgrade":
			err = r1profile.UpgradeCanonicalBusinessSettings(ctx, os.Getenv("MIGRATION_DATABASE_URL"))
		case "r1-active-payment-attempt-fence-upgrade":
			err = r1profile.UpgradeCanonicalActivePaymentAttemptFence(ctx, os.Getenv("MIGRATION_DATABASE_URL"), os.Getenv("DATABASE_URL"))
		case "r1-owner-init":
			err = r1profile.BootstrapCanonicalOwner(ctx, os.Getenv("MIGRATION_DATABASE_URL"), os.Getenv("ADMIN_LOGIN"), os.Getenv("ADMIN_PASSWORD"))
		case "r1-restore":
			err = r1profile.RestoreCanonical(ctx, os.Getenv("MIGRATION_DATABASE_URL"))
		case "r1-snapshot-complete":
			err = r1profile.CompleteCanonicalSnapshot(ctx, os.Getenv("MIGRATION_DATABASE_URL"), os.Getenv("R1_SNAPSHOT_EPOCH"), os.Getenv("R1_SNAPSHOT_REVISION"), os.Getenv("R1_SNAPSHOT_SHA256"), os.Getenv("R1_SNAPSHOT_LOSS_ACK"))
		case "r1-maintenance-hold-release":
			err = r1profile.ReleaseCanonicalMaintenanceHold(ctx, os.Getenv("MIGRATION_DATABASE_URL"), os.Getenv("R1_MAINTENANCE_EPOCH"), os.Getenv("R1_MAINTENANCE_REVISION"), os.Getenv("R1_MAINTENANCE_RESTORE_AUDIT"), os.Getenv("R1_MAINTENANCE_EVIDENCE"), os.Getenv("R1_MAINTENANCE_ACK"))
		default:
			err = r1profile.ErrStartup
		}
		if err != nil {
			if os.Args[1] == "r1-init" {
				fmt.Fprintln(os.Stderr, err)
			} else {
				fmt.Fprintln(os.Stderr, r1profile.ErrStartup)
			}
			os.Exit(1)
		}
		return
	}
	cfg, err := r1profile.LoadStartupConfig()
	if err != nil {
		fmt.Fprintln(os.Stderr, "canonical_config_unavailable")
		os.Exit(1)
	}
	closeLogs, err := r1profile.ConfigureCanonicalLogs(&cfg)
	if err != nil {
		fmt.Fprintln(os.Stderr, "canonical_logging_unavailable")
		os.Exit(1)
	}
	defer closeLogs()
	startup, cancel := context.WithTimeout(ctx, 30*time.Second)
	runtime, err := r1profile.NewStartup(startup, cfg)
	cancel()
	if err != nil {
		fmt.Fprintln(os.Stderr, "canonical_initialization_unavailable", err)
		os.Exit(1)
	}
	fmt.Fprintln(os.Stdout, "R1 canonical startup; see /readyz for readiness")
	if runtime.Run(ctx, cfg.ShutdownTimeout) != nil {
		fmt.Fprintln(os.Stderr, "canonical_runtime_unavailable")
		os.Exit(1)
	}
}
