package installer

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

// useSQLiteServer makes this machine a K3s server that keeps its state in SQLite, with its files in a directory of the
// test's own. The fake host creates the etcd directory when K3s is restarted with the drop-in in place, as K3s does.
func useSQLiteServer(t *testing.T) (*fakeHost, string) {
	t.Helper()
	dir := t.TempDir()
	oldDropIns, oldEtcd, oldDB, oldToken := k3sConfigDropInDir, k3sEtcdDataDirPath, k3sSQLiteDBPath, k3sServerTokenFile
	k3sConfigDropInDir = filepath.Join(dir, "config.yaml.d")
	k3sEtcdDataDirPath = filepath.Join(dir, "db", "etcd")
	k3sSQLiteDBPath = filepath.Join(dir, "db", "state.db")
	k3sServerTokenFile = filepath.Join(dir, "token")
	t.Cleanup(func() {
		k3sConfigDropInDir, k3sEtcdDataDirPath, k3sSQLiteDBPath, k3sServerTokenFile = oldDropIns, oldEtcd, oldDB, oldToken
	})
	require.NoError(t, os.MkdirAll(filepath.Dir(k3sSQLiteDBPath), 0o700))
	require.NoError(t, os.WriteFile(k3sSQLiteDBPath, []byte("db"), 0o600))
	require.NoError(t, os.WriteFile(k3sSQLiteDBPath+"-wal", []byte("wal"), 0o600))
	require.NoError(t, os.WriteFile(k3sServerTokenFile, []byte("K10abc::server:s3cr3t\n"), 0o600))
	host := &fakeHost{answer: func(c fakeCall) ([]byte, error) {
		if c.String() == "systemctl restart k3s" {
			if _, err := os.Stat(etcdDatastoreDropInPath()); err == nil {
				require.NoError(t, os.MkdirAll(k3sEtcdDataDirPath, 0o700))
			}
		}
		return nil, nil
	}}
	useHost(t, host)
	return host, dir
}

func TestANewServerIsInstalledOnSQLite(t *testing.T) {
	env, _ := k3sInstallEnv([]string{"INSTALL_K3S_EXEC=server --cluster-init"}, "v1.36.5+k3s1")
	require.Contains(t, env, "INSTALL_K3S_EXEC=server")
	require.False(t, slices.Contains(env, "INSTALL_K3S_EXEC=server --cluster-init"), "a variable left in the shell does not decide it")
}

func TestANewClusterWithSnapshotsStartsOnEtcd(t *testing.T) {
	useSQLiteServer(t)
	require.NoError(t, (&WriteEtcdSnapshotsDropIn{Choice: &EtcdSnapshotsChoice{Enabled: true}, FirstServer: true}).Run())
	raw, err := os.ReadFile(etcdDatastoreDropInPath())
	require.NoError(t, err)
	require.Contains(t, string(raw), "cluster-init: true")
}

func TestAJoiningServerWithSnapshotsIsNotToldToStartACluster(t *testing.T) {
	useSQLiteServer(t)
	require.NoError(t, (&WriteEtcdSnapshotsDropIn{Choice: &EtcdSnapshotsChoice{Enabled: true}}).Run())
	require.NoFileExists(t, etcdDatastoreDropInPath())
	require.FileExists(t, etcdSnapshotsDropInPath())
}

func TestEtcdEnableMovesASQLiteServerToEtcd(t *testing.T) {
	host, _ := useSQLiteServer(t)
	require.NoError(t, (&SwitchToEtcd{}).Run())
	require.True(t, host.ran("systemctl restart k3s"))
	require.FileExists(t, etcdDatastoreDropInPath())
	require.DirExists(t, k3sEtcdDataDirPath)

	before := len(host.calls)
	require.NoError(t, (&SwitchToEtcd{}).Run())
	require.Len(t, host.calls, before, "a server on etcd is left running")
}

func TestEtcdEnableFailsWhenK3sDidNotMove(t *testing.T) {
	host, _ := useSQLiteServer(t)
	host.answer = nil
	require.ErrorContains(t, (&SwitchToEtcd{}).Run(), "did not move to etcd")
}

func TestTurningOnSnapshotsMovesASQLiteServerToEtcd(t *testing.T) {
	host, _ := useSQLiteServer(t)
	require.NoError(t, (&EtcdSnapshotsHostCheck{}).Run(), "status and disable work on SQLite too")
	require.NoError(t, (&EnableEtcdSnapshots{}).Run())
	require.True(t, host.ran("systemctl restart k3s"))
	require.FileExists(t, etcdSnapshotsDropInPath())
	require.FileExists(t, etcdDatastoreDropInPath())
	require.DirExists(t, k3sEtcdDataDirPath)
}

func TestAnUpgradeOnSQLiteCopiesTheDatabaseWithK3sStopped(t *testing.T) {
	host, _ := useSQLiteServer(t)
	dir := t.TempDir()
	plan := NewUpgradePlan(UpgradeOptions{})
	require.NoError(t, (&EtcdSnapshot{Plan: plan, Dir: dir, Label: "geass-pre-upgrade"}).Run())

	stop, start := host.index("systemctl stop k3s"), host.index("systemctl start k3s")
	require.GreaterOrEqual(t, stop, 0, "%v", host.commands())
	require.Greater(t, start, stop)
	require.False(t, host.ran("etcd-snapshot save"))
	require.NotEmpty(t, plan.SnapshotName)

	copies, err := filepath.Glob(filepath.Join(dir, plan.SnapshotName+"-*.db*"))
	require.NoError(t, err)
	require.Len(t, copies, 2, "the database and its write-ahead log")
}

func TestEtcdEnableIsACommandOfItsOwn(t *testing.T) {
	opts, err := ParseOptions([]string{"etcd", "enable"}, func(string) string { return "" })
	require.NoError(t, err)
	require.Equal(t, ModeEtcd, opts.Mode)

	_, err = ParseOptions([]string{"etcd"}, func(string) string { return "" })
	require.Error(t, err)
	_, err = ParseOptions([]string{"etcd", "enable", "--upgrade"}, func(string) string { return "" })
	require.Error(t, err)

	_, err = ChooseMode(ModeEtcd, Existing{})
	require.ErrorContains(t, err, "no K3s")
	_, err = ChooseMode(ModeEtcd, Existing{K3sPresent: true, Agent: true})
	require.ErrorContains(t, err, "worker")
	mode, err := ChooseMode(ModeEtcd, Existing{K3sPresent: true})
	require.NoError(t, err)
	require.Equal(t, ModeEtcd, mode)
}

func TestAK3sOnAnExternalDatastoreIsNotMovedToEtcd(t *testing.T) {
	host, _ := useSQLiteServer(t)
	require.NoError(t, os.Remove(k3sSQLiteDBPath))
	require.ErrorContains(t, (&SwitchToEtcd{}).Run(), "external datastore")
	require.ErrorContains(t, (&EnableEtcdSnapshots{}).Run(), "external datastore")
	require.NoFileExists(t, etcdDatastoreDropInPath())
	require.NoFileExists(t, etcdSnapshotsDropInPath())
	require.False(t, host.ran("systemctl restart k3s"))
}
