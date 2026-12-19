package service

import (
	"context"
	"database/sql"
	"fmt"

	remapi "github.com/Jolymmiles/remnawave-api-go/v3/api"
	"github.com/google/uuid"
)

type RemnawaveBypassPanel struct{ Client *remapi.ClientExt }

type inboundPanelReadFailure string

func (e inboundPanelReadFailure) Error() string            { return "inbound membership read failed" }
func (e inboundPanelReadFailure) InboundReadClass() string { return string(e) }

func bypassUser(u remapi.UserItemInfo) *BypassPanelUser {
	squads := make([]uuid.UUID, 0, len(u.ActiveInternalSquads))
	for _, squad := range u.ActiveInternalSquads {
		squads = append(squads, squad.UUID)
	}
	return &BypassPanelUser{ID: u.ID, ShortUUID: u.ShortUuid, UsedBytes: int64(u.UserTraffic.UsedTrafficBytes), LifetimeBytes: int64(u.UserTraffic.LifetimeUsedTrafficBytes), Status: string(u.Status), TrafficLimitStrategy: string(u.TrafficLimitStrategy), LimitBytes: int64(u.TrafficLimitBytes), ExpireAt: u.ExpireAt, Devices: u.HwidDeviceLimit.Value, SquadIDs: squads}
}
func (p *RemnawaveBypassPanel) User(ctx context.Context, name string) (*BypassPanelUser, error) {
	res, err := p.Client.Users().GetUserByUsername(ctx, name)
	if err != nil {
		return nil, fmt.Errorf("панель недоступна при чтении обходного аккаунта")
	}
	switch v := res.(type) {
	case *remapi.UserResponse:
		return bypassUser(v.Response), nil
	case *remapi.NotFoundError:
		return nil, sql.ErrNoRows
	default:
		return nil, fmt.Errorf("панель отклонила чтение обходного аккаунта")
	}
}
func (p *RemnawaveBypassPanel) Create(ctx context.Context, s BypassPanelState) (*BypassPanelUser, error) {
	status := remapi.CreateUserBodyStatusDISABLED
	if s.Active {
		status = remapi.CreateUserBodyStatusACTIVE
	}
	res, err := p.Client.Users().CreateUser(ctx, &remapi.CreateUserBody{Username: s.Username, ShortUuid: remapi.NewOptString(s.ShortUUID), Status: remapi.NewOptCreateUserBodyStatus(status), ExpireAt: s.ExpireAt, HwidDeviceLimit: remapi.NewOptInt(s.Devices), TrafficLimitBytes: remapi.NewOptInt(int(s.LimitBytes)), TrafficLimitStrategy: remapi.NewOptCreateUserBodyTrafficLimitStrategy(remapi.CreateUserBodyTrafficLimitStrategyNORESET), ActiveInternalSquads: s.SquadIDs})
	if err == nil {
		if v, ok := res.(*remapi.UserResponse); ok {
			return bypassUser(v.Response), nil
		}
	}
	// A timeout/duplicate can mean creation succeeded. Deterministic username and
	// persisted short UUID let the next read recover without a second account.
	return p.User(ctx, s.Username)
}
func (p *RemnawaveBypassPanel) Update(ctx context.Context, id int, s BypassPanelState) error {
	status := remapi.UpdateUserBodyStatusDISABLED
	if s.Active {
		status = remapi.UpdateUserBodyStatusACTIVE
	}
	res, err := p.Client.Users().UpdateUser(ctx, &remapi.UpdateUserBody{ID: remapi.NewOptInt(id), Status: remapi.NewOptUpdateUserBodyStatus(status), ExpireAt: remapi.NewOptDateTime(s.ExpireAt), HwidDeviceLimit: remapi.OptNilInt{Value: s.Devices, Set: true}, TrafficLimitBytes: remapi.NewOptInt(int(s.LimitBytes)), TrafficLimitStrategy: remapi.NewOptUpdateUserBodyTrafficLimitStrategy(remapi.UpdateUserBodyTrafficLimitStrategyNORESET), ActiveInternalSquads: s.SquadIDs})
	if err != nil {
		return fmt.Errorf("панель недоступна при изменении обходного лимита")
	}
	if _, ok := res.(*remapi.UserResponse); !ok {
		return fmt.Errorf("панель отклонила изменение обходного лимита")
	}
	return nil
}
func (p *RemnawaveBypassPanel) SquadInbounds(ctx context.Context, id uuid.UUID) ([]uuid.UUID, error) {
	res, err := p.Client.InternalSquad().GetInternalSquadByUuid(ctx, id.String())
	if err != nil {
		return nil, inboundPanelReadFailure("panel_request_failed")
	}
	v, ok := res.(*remapi.InternalSquadResponseResponse)
	if !ok {
		return nil, inboundPanelReadFailure("panel_response_unexpected")
	}
	out := []uuid.UUID{}
	for _, inbound := range v.Response.Inbounds {
		out = append(out, inbound.UUID)
	}
	return out, nil
}
