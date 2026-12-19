package v1candidate

import (
	"context"

	"github.com/google/uuid"
)

// BeginRestore is a trusted offline/bootstrap step before accepting ingress or
// starting workers. It must never run on ordinary restart. Every invocation
// generates a fresh random epoch and atomically forces persisted recovery hold
// and closed sales using the existing policy lock/audit transaction. There is
// deliberately no public route or automatic hold release. Returning an error
// never authorizes ingress, including an uncertain commit result.
func (s *SalesStore) BeginRestore(ctx context.Context) (string, error) {
	epoch, err := uuid.NewRandom()
	if err != nil {
		return "", err
	}
	if err = s.EnterRecovery(ctx, epoch.String()); err != nil {
		return "", err
	}
	return epoch.String(), nil
}
