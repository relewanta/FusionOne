package nativepanel

import (
	"context"
	"crypto/sha256"
	"encoding/hex"

	remapi "github.com/Jolymmiles/remnawave-api-go/v3/api"
)

func permittedHWIDs(active []string) (map[string]bool, error) {
	if len(active) > 10 {
		return nil, ErrBinding
	}
	allowed := make(map[string]bool, len(active))
	for _, hash := range active {
		raw, err := hex.DecodeString(hash)
		if err != nil || len(raw) != 32 || hex.EncodeToString(raw) != hash || allowed[hash] {
			return nil, ErrBinding
		}
		allowed[hash] = true
	}
	return allowed, nil
}

func (h HardwareSnapshot) permittedBy(allowed map[string]bool) bool {
	for _, hwid := range h.hwids {
		sum := sha256.Sum256([]byte(hwid))
		if !allowed[hex.EncodeToString(sum[:])] {
			return false
		}
	}
	return true
}

// Remove only HWIDs outside this owned identity's authoritative Fusion registry.
// No bulk delete/reset, no new enrollment and no raw hardware identifiers leave
// this adapter. A failed POST is unknown and is never retried by this transport.
func (b *Backend) PruneHardware(ctx context.Context, binding Binding, active []string) error {
	if b == nil || b.reader == nil || !validBinding(binding) {
		return ErrBinding
	}
	allowed, err := permittedHWIDs(active)
	if err != nil {
		return err
	}
	snapshot, err := b.reader.ReadHardware(ctx, binding)
	if err != nil {
		return err
	}
	if len(snapshot.hwids) > 10 {
		return ErrBinding
	}
	removed := false
	for _, hwid := range snapshot.hwids {
		sum := sha256.Sum256([]byte(hwid))
		if allowed[hex.EncodeToString(sum[:])] {
			continue
		}
		response, err := b.reader.client.HwidUserDevices().DeleteUserHwidDevice(ctx, &remapi.DeleteUserHwidDeviceBody{UserId: binding.ID, Hwid: hwid})
		if err != nil {
			return ErrWriteUnknown
		}
		if _, ok := response.(*remapi.HwidDevicesResponse); !ok {
			return ErrWriteUnknown
		}
		removed = true
	}
	if removed {
		remaining, err := b.reader.ReadHardware(ctx, binding)
		if err != nil {
			return err
		}
		if !remaining.permittedBy(allowed) {
			return ErrWriteUnknown
		}
	}
	return nil
}
