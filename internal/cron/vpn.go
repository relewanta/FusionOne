package cron

import (
	"context"
	remapi "github.com/Jolymmiles/remnawave-api-go/v3/api"
	"log/slog"
	"time"
)

func (s *Scheduler) vpnLoop() {
	if s.r1VPN != nil {
		s.runR1VPNTick()
	} // PG startup catch-up, no Redis lease.

	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.stopChan:
			return
		case <-ticker.C:
			if s.r1VPN != nil {
				s.runR1VPNTick()
				continue
			}
			if s.repo == nil || s.services == nil || s.services.VPN == nil {
				continue
			}

			ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
			n, err := s.repo.ClaimVPNReconcile(ctx)
			if err == nil && n != nil {
				err = s.services.VPN.SyncSubscription(ctx, n.UserID)
				if err == nil {
					err = s.repo.FinishVPNReconcile(ctx, n)
				}
			}
			if err != nil {
				slog.Warn("VPN reconciliation pending", "error", err)
			}
			cancel()
			ctx, cancel = context.WithTimeout(context.Background(), 10*time.Second)
			name, err := s.repo.ClaimVPNCleanup(ctx)
			client := s.services.VPN.Client()
			if err == nil && name != "" && client != nil {
				res, e := client.Users().GetUserByUsername(ctx, name)
				if e == nil {
					switch u := res.(type) {
					case *remapi.NotFoundError:
						err = s.repo.FinishVPNCleanup(ctx, name)
					case *remapi.UserResponse:
						updated, e := client.Users().UpdateUser(ctx, &remapi.UpdateUserBody{ID: remapi.NewOptInt(u.Response.ID), Status: remapi.NewOptUpdateUserBodyStatus(remapi.UpdateUserBodyStatusDISABLED)})
						if _, ok := updated.(*remapi.UserResponse); e == nil && ok {
							err = s.repo.FinishVPNCleanup(ctx, name)
						}
					}
				}
			}
			cancel()
		}
	}
}
