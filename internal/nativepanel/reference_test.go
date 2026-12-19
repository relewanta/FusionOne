package nativepanel

import (
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/entitlement"
	"strings"
	"testing"
)

func TestNativePanelReferencePinsNumericIdentity(t *testing.T) {
	b := Binding{ID: 42, Username: "owned_fixture", Mode: "ordinary"}
	ref, err := BindingReference(b)
	require.NoError(t, err)
	parsed, err := ParseBindingReference(ref, b.Mode)
	require.NoError(t, err)
	require.Equal(t, b, parsed)
	for _, bad := range []string{"https://other.test/sub/key", "remnawave:042:owned_fixture", "remnawave:0:owned_fixture", "remnawave:42:other/path", "remnawave:42:owned_fixture:extra"} {
		_, err = ParseBindingReference(bad, b.Mode)
		require.ErrorIs(t, err, ErrBinding)
	}
}

func TestNativeProvisionedNumericReferenceMatchesExistingProvisioner(t *testing.T) {
	id := uuid.NewString()
	i := entitlement.FeedIdentity{ID: id, Epoch: 1, Mode: "ordinary", RemoteRef: "42"}
	b, err := ProvisionedBinding(i)
	require.NoError(t, err)
	require.Equal(t, Binding{ID: 42, Username: "rf_" + strings.ReplaceAll(id, "-", ""), Mode: "ordinary"}, b)
	for _, change := range []string{"id", "epoch", "mode", "reference"} {
		x := i
		switch change {
		case "id":
			x.ID = "not-a-canonical-identity"
		case "epoch":
			x.Epoch = 0
		case "mode":
			x.Mode = "other"
		case "reference":
			x.RemoteRef = "042"
		}
		_, err = ProvisionedBinding(x)
		require.ErrorIs(t, err, ErrBinding)
	}
}
