package installer

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAnUpdateMakesTheCustomersDiskBeforeTheHostUsesIt(t *testing.T) {
	useHostManifests(t)
	useManifests(t, testManifests, "image")
	host := func(diskErr error) *fakeHost {
		return &fakeHost{answer: func(c fakeCall) ([]byte, error) {
			if strings.Contains(c.String(), "get deployment geass-control-planes") {
				return []byte("deployment.apps/geass-control-planes\n"), nil
			}
			if strings.Contains(c.String(), "customers.xfs") {
				return nil, diskErr
			}
			return nil, nil
		}}
	}
	f := host(nil)
	useHost(t, f)
	require.NoError(t, (&UpgradeControlPlaneHost{Plan: &UpgradePlan{Target: "v0.4.0"}}).Run())
	disk, apply := f.index("customers.xfs"), f.index("apply", "--server-side")
	require.GreaterOrEqual(t, disk, 0)
	require.Greater(t, apply, disk)

	f = host(errors.New("no space"))
	useHost(t, f)
	require.ErrorContains(t, (&UpgradeControlPlaneHost{Plan: &UpgradePlan{Target: "v0.4.0"}}).Run(), "no space")
	require.False(t, f.ran("apply"), "the host is not updated without its disk")
}

func TestTheStorageClassUsesTheDiskThatTheInstallerMounts(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "config", "control-plane-host", "storage.yaml"))
	require.NoError(t, err)
	require.Contains(t, customerDiskScript, "dir=/var/lib/geass/customers\n")
	require.Contains(t, string(raw), `"paths": ["/var/lib/geass/customers"]`)
	require.Contains(t, string(raw), "disk=/var/lib/geass/customers\n")
	manager, err := os.ReadFile(filepath.Join("..", "..", "config", "control-plane-host", "manager.yaml"))
	require.NoError(t, err)
	require.Contains(t, string(manager), "--control-plane-storage-class=geass-customers")
	require.Contains(t, string(raw), "name: geass-customers\n")
}
