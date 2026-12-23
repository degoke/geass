package installer

import (
	"encoding/json"
	"errors"
	"maps"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/degoke/geass/pkg/cloud"
	"github.com/degoke/geass/pkg/platform"
)

var testToken = "K10" + strings.Repeat("0a", 32) + "::server:word"

type fakeBucket []cloud.S3Object

func (f fakeBucket) ListObjects(_, prefix string) ([]cloud.S3Object, error) {
	var out []cloud.S3Object
	for _, object := range f {
		if strings.HasPrefix(object.Key, prefix+"/") {
			out = append(out, object)
		}
	}
	return out, nil
}

func objectAt(key string, minute int) cloud.S3Object {
	return cloud.S3Object{Key: key, LastModified: time.Date(2026, 12, 23, 12, minute, 0, 0, time.UTC)}
}

func testBucket(objects ...cloud.S3Object) *rebuildBucket {
	b := newRebuildBucket(&EtcdSnapshotsDestination{Bucket: "b", Region: "eu-north-1", AccessKey: "key", SecretKey: "hidden"})
	b.s3 = fakeBucket(objects)
	return b
}

func TestTheRebuildCommand(t *testing.T) {
	token := filepath.Join(t.TempDir(), "token")
	require.NoError(t, os.WriteFile(token, []byte(testToken+"\n"), 0o600))
	full := map[string]string{"GEASS_ETCD_SNAPSHOTS_BUCKET": "geass-backups", "GEASS_ETCD_SNAPSHOTS_REGION": "eu-north-1",
		"GEASS_ETCD_SNAPSHOTS_ACCESS_KEY": "k", "GEASS_ETCD_SNAPSHOTS_SECRET_KEY": "s", serverTokenFileEnv: token}
	env := func(without string) func(string) string {
		return func(name string) string {
			if without != "" && strings.HasPrefix(name, without) {
				return ""
			}
			return full[name]
		}
	}

	opts, err := ParseOptions([]string{"rebuild", "--address", "203.0.113.11", "--snapshot", "s-1"}, env(""))
	require.NoError(t, err)
	require.Equal(t, ModeRebuild, opts.Mode)
	require.Equal(t, RebuildOptions{Asked: true, Token: testToken, Snapshot: "s-1"}, opts.Rebuild)

	for _, args := range [][]string{
		{"rebuild"}, {"rebuild", "--address", "console.example.com"}, {"rebuild", "--address", "203.0.113.11", "--reinstall"},
		{"rebuild", "--address", "203.0.113.11", "--management"}, {"rebuild", "--address", "203.0.113.11", "etcd-snapshots", "status"},
		{"rebuild", "move", "import", "/a", "--address", "203.0.113.11"}, {"--snapshot", "s-1"},
	} {
		_, err := ParseOptions(args, env(""))
		require.Error(t, err, strings.Join(args, " "))
	}
	require.NoError(t, os.WriteFile(token, []byte("word"), 0o600))
	_, err = ParseOptions([]string{"rebuild", "--address", "203.0.113.11"}, env(""))
	require.ErrorContains(t, err, "has no server token")
	for _, without := range []string{"GEASS_ETCD_SNAPSHOTS_", serverTokenFileEnv} {
		_, err := ParseOptions([]string{"rebuild", "--address", "203.0.113.11"}, env(without))
		require.Error(t, err, without)
	}
}

func TestARebuildNeedsAMachineWithNoK3s(t *testing.T) {
	_, err := ChooseMode(ModeRebuild, Existing{K3sPresent: true, GeassPresent: true})
	require.ErrorContains(t, err, "not lost")
	for _, here := range []Existing{{}, {K3sPresent: true, RebuildBegun: true}} {
		mode, err := ChooseMode(ModeRebuild, here)
		require.NoError(t, err)
		require.Equal(t, ModeRebuild, mode)
	}
}

func TestTheNewestCopyIsRestored(t *testing.T) {
	bucket := testBucket(objectAt("geass/etcd-snapshot-a", 1), objectAt("geass/geass-first-copy-b", 5), objectAt("geass/.metadata/etcd-snapshot-c", 9),
		objectAt("geass-control-planes/geass-customers/c-1-uid/x", 9))
	newest, err := bucket.snapshot("")
	require.NoError(t, err)
	require.Equal(t, "geass-first-copy-b", newest.Key)
	named, err := bucket.snapshot("etcd-snapshot-a")
	require.NoError(t, err)
	require.Equal(t, "etcd-snapshot-a", named.Key)
	_, err = bucket.snapshot("gone")
	require.ErrorContains(t, err, "gone")
}

// useRebuildFiles makes this machine's files, K3s's drop-ins included, directories of the test's own.
func useRebuildFiles(t *testing.T) {
	t.Helper()
	useMoveRoot(t)
	old := k3sConfigDropInDir
	k3sConfigDropInDir = movePath("etc/rancher/k3s/config.yaml.d")
	t.Cleanup(func() { k3sConfigDropInDir = old })
}

func TestTheKeysAreGivenToK3sInAFileThatDoesNotStay(t *testing.T) {
	useRebuildFiles(t)
	restore := filepath.Join(k3sConfigDropInDir, restoreDropInFile)
	var given string
	var failure error
	host := &fakeHost{answer: func(c fakeCall) ([]byte, error) {
		if strings.Contains(c.String(), "--cluster-reset") {
			raw, _ := os.ReadFile(restore)
			given = string(raw)
			return nil, failure
		}
		return nil, nil
	}}
	useHost(t, host)
	step := &RebuildRestore{Token: testToken, Bucket: testBucket(), Manifest: &moveManifest{Rebuild: true, K3sVersion: "v1.36.5+k3s1", Snapshot: "s-1"}}
	require.NoError(t, step.Run())
	require.Contains(t, given, "token: "+testToken)
	require.Contains(t, given, "etcd-s3-secret-key: hidden")
	require.NoFileExists(t, restore)
	require.False(t, host.ran("hidden") || host.ran("server:word"), "the process list and the log show arguments")
	require.True(t, host.ran("--cluster-reset-restore-path=s-1"))
	require.Less(t, host.index("--cluster-reset"), host.index("systemctl start k3s"))
	noAgent, err := os.ReadFile(filepath.Join(k3sConfigDropInDir, noAgentDropInFile))
	require.NoError(t, err)
	require.Contains(t, string(noAgent), "disable-agent: true")
	require.True(t, rebuildBegun())
	require.False(t, moveStarted())

	failure = errors.New("bootstrap data already found and encrypted with different token")
	require.ErrorContains(t, step.Run(), "not the token of the lost server")
	require.NoFileExists(t, restore)

	failure = errors.New("k3s failed: exit status 1: {\"level\":\"info\",\"msg\":\"etcd\"}\ntime=\"x\" level=fatal msg=\"no such bucket\"\n")
	require.EqualError(t, step.Run(), `restore s-1: time="x" level=fatal msg="no such bucket"`)
}

const (
	rebuildPlanes = `{"items":[
		{"metadata":{"name":"c-1","namespace":"geass-customers","uid":"u1"},"spec":{"apiHost":"c-1-api.example.com"}},
		{"metadata":{"name":"c-2","namespace":"geass-customers","uid":"u2"},"spec":{"apiHost":"c-2-api.example.com"}}]}`
	rebuildVolumes = `{"items":[
		{"spec":{"capacity":{"storage":"2Gi"},"local":{"path":"/var/lib/geass/customers/pvc-1"},"claimRef":{"namespace":"geass-customers","name":"data-c-1-0"}}},
		{"spec":{"capacity":{"storage":"2Gi"},"local":{"path":"/var/lib/geass/customers/pvc-2"},"claimRef":{"namespace":"geass-customers","name":"data-c-2-0"}}},
		{"spec":{"capacity":{"storage":"5Gi"},"hostPath":{"path":"/var/lib/rancher/k3s/storage/pvc-3"},"claimRef":{"namespace":"geass-control-planes","name":"metrics"}}}]}`
	rebuildArchives = `{"items":[
		{"metadata":{"name":"old"},"spec":{"database":"geass-auth-db","databaseUID":"db","deleteAfter":"2026-12-01T00:00:00Z"},"status":{"restorePoints":[{"id":"1","time":"2026-11-01T00:00:00Z"}]}},
		{"metadata":{"name":"live"},"spec":{"database":"geass-auth-db","databaseUID":"db"},"status":{"restorePoints":[{"id":"2","time":"2026-12-22T00:00:00Z"}]}}]}`
)

// rebuiltState runs the step on a restored state, with these answers in place of its own.
func rebuiltState(t *testing.T, answers map[string]string, address string, dial error) (*fakeHost, *moveManifest, error) {
	t.Helper()
	useRelease(t, "v1.2.3")
	useRebuildFiles(t)
	require.NoError(t, os.WriteFile(movePath("etc/rancher/k3s/config.yaml"), []byte("secrets-encryption: true\n"), 0o600))
	require.NoError(t, writeK3sDropIn(noAgentDropInFile, map[string]any{"disable-agent": true}))
	all := map[string]string{"get geasscontrolplanes": rebuildPlanes, "get persistentvolumes": rebuildVolumes,
		"get geassbackuparchives": rebuildArchives, "get geassdatabases": `{"metadata":{"uid":"db"}}`, "get node old-node": "10.0.0.4"}
	maps.Copy(all, answers)
	host := managementServer(all)
	base := host.answer
	host.answer = func(c fakeCall) ([]byte, error) {
		if strings.Contains(c.String(), "report -p") {
			id, err := inode(filepath.Join(customerDiskPath(), "pvc-1"))
			require.NoError(t, err)
			return []byte("#" + uitoa(id) + " 0 0 2097152 00 [--------]\n"), nil
		}
		return base(c)
	}
	useHost(t, host)
	m := &moveManifest{Rebuild: true, K3sVersion: "v1.36.5+k3s1", Arch: runtime.GOARCH}
	step := &RebuildState{Address: address, Manifest: m, detect: newMachine, now: func() time.Time { return time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC) },
		Bucket: testBucket(objectAt("geass-control-planes/geass-customers/c-1-u1/0000/x.ltx", 1), objectAt("geass-control-planes/geass-customers/c-9-u9/0000/x.ltx", 1)),
		Dial: func(string, string, time.Duration) (net.Conn, error) {
			if dial != nil {
				return nil, dial
			}
			here, there := net.Pipe()
			_ = there.Close()
			return here, nil
		}}
	return host, m, step.Run()
}

func uitoa(v uint64) string { raw, _ := json.Marshal(v); return string(raw) }

func TestTheStateIsMadeRightBeforeAPodRuns(t *testing.T) {
	host, m, err := rebuiltState(t, nil, "203.0.113.11", errors.New("no route"))
	require.NoError(t, err)

	require.DirExists(t, movePath("var/lib/geass/customers/pvc-1"))
	require.True(t, host.ran("limit -p bhard=2097152k"), "a volume has the limit that it was made with")
	require.NoDirExists(t, movePath("var/lib/geass/customers/pvc-2"), "a control plane with no copy waits, and does not start empty")
	require.Equal(t, []string{"geass-customers/c-2"}, m.Held)
	require.Equal(t, []string{"geass-customers/c-9-u9"}, m.Lost)
	info, err := os.Stat(movePath("var/lib/rancher/k3s/storage/pvc-3"))
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o777), info.Mode().Perm())

	require.True(t, host.ran("patch geassdatabases", `"archive":"live"`))
	require.True(t, host.ran("patch geassbackuparchives", " live ", `"deleteAfter":"`+platform.BackupDeleteAfter(time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)).Format(time.RFC3339)))
	require.Less(t, host.index("patch geassdatabases"), host.index("delete clusters.postgresql"))
	require.True(t, host.ran("delete secret old-node.node-password.k3s"))
	require.True(t, host.ran("patch node old-node", "10.0.0.5"))
	require.True(t, host.ran("geasscontrolplanes", "c-1", `{"status":{"conditions":[]}}`))

	require.Equal(t, len(host.calls)-1, host.index("systemctl stop k3s"), "nothing changes the state after the stop")
	require.True(t, m.Started && moveStarted())
	require.NoFileExists(t, filepath.Join(k3sConfigDropInDir, noAgentDropInFile))
	require.FileExists(t, etcdSnapshotsDropInPath())
	config, err := os.ReadFile(movePath("etc/rancher/k3s/config.yaml"))
	require.NoError(t, err)
	require.Contains(t, string(config), "node-name: old-node")
}

func TestARebuildStopsBeforeItChangesTheState(t *testing.T) {
	away := errors.New("no route")
	noArchive := strings.Replace(rebuildArchives, `"restorePoints":[{"id":"2","time":"2026-12-22T00:00:00Z"}]`, "", 1)
	localPath := strings.ReplaceAll(strings.ReplaceAll(rebuildVolumes, "/var/lib/geass/customers", "/var/lib/rancher/k3s/storage"), `"local"`, `"hostPath"`)
	for what, tc := range map[string]struct {
		answers map[string]string
		address string
		dial    error
		message string
	}{
		"the old server answers":   {nil, "203.0.113.11", nil, "still answers"},
		"another release":          {map[string]string{"get geassclusters": `{"items":[{"metadata":{"name":"default"},"status":{"release":"v1.2.2"}}]}`}, "203.0.113.11", away, "installer of v1.2.2"},
		"another K3s":              {map[string]string{"get nodes": strings.Replace(movableNode, "v1.36.5", "v1.36.4", 1)}, "203.0.113.11", away, "--k3s-version v1.36.4+k3s1"},
		"a copy from the install":  {map[string]string{`.data "host"`: ""}, "203.0.113.11", away, "newer copy"},
		"no sign-up backup":        {map[string]string{"get geassbackuparchives": noArchive}, "203.0.113.11", away, "sign-up database"},
		"an address in the name":   {map[string]string{`.data "host"`: "console.203-0-113-10.sslip.io"}, "203.0.113.11", away, "sslip.io"},
		"no copy, and no own disk": {map[string]string{"get persistentvolumes": localPath}, "203.0.113.11", away, "start empty"},
	} {
		t.Run(what, func(t *testing.T) {
			_, m, err := rebuiltState(t, tc.answers, tc.address, tc.dial)
			require.ErrorContains(t, err, tc.message)
			require.False(t, m.Started)
		})
	}
	_, _, err := rebuiltState(t, nil, "203.0.113.10", nil)
	require.NoError(t, err, "the address moved to this machine, so nothing else can answer there")
}

func TestARebuildThatStoppedEarlyStartsAgain(t *testing.T) {
	useRebuildFiles(t)
	useHost(t, &fakeHost{})
	server := movePath("var/lib/rancher/k3s/server")
	require.NoError(t, os.MkdirAll(server, 0o700))
	check := &RebuildCheck{Bucket: testBucket(objectAt("geass/etcd-snapshot-a", 1)), Manifest: &moveManifest{Rebuild: true}}
	require.ErrorContains(t, check.Run(), "another cluster")
	require.DirExists(t, server)

	begun := moveManifest{Rebuild: true}
	require.NoError(t, writeMoveManifest(&begun))
	require.NoError(t, os.MkdirAll(filepath.Join(customerDiskPath(), "pvc-1"), 0o700))
	require.NoError(t, check.Run())
	require.NoDirExists(t, server)
	require.Equal(t, "etcd-snapshot-a", check.Manifest.Snapshot)

	require.NoError(t, os.MkdirAll(server, 0o700))
	require.NoError(t, os.MkdirAll(filepath.Join(customerDiskPath(), "pvc-1"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(customerDiskPath(), "pvc-1", "state.db"), nil, 0o600))
	require.Error(t, check.Run(), "a folder with files is never removed")

	begun.Started, begun.Snapshot = true, "etcd-snapshot-old"
	require.NoError(t, writeMoveManifest(&begun))
	check.Manifest = &moveManifest{}
	require.NoError(t, check.Run())
	require.DirExists(t, server)
	require.Equal(t, "etcd-snapshot-old", check.Manifest.Snapshot, "it goes on with what customers can have used")
}

func TestAControlPlaneThatIsHeldBackIsNotWaitedFor(t *testing.T) {
	stale := strings.Replace(movablePlane, `"status":"True"`, `"status":"False"`, 1)
	useHost(t, &fakeHost{answer: func(fakeCall) ([]byte, error) { return []byte(stale), nil }})
	require.NoError(t, (&MoveReady{Timeout: 5 * time.Millisecond, Manifest: &moveManifest{Held: []string{"geass-customers/c-1"}}}).Run())
	require.Error(t, (&MoveReady{Timeout: 5 * time.Millisecond, Manifest: &moveManifest{}}).Run())
}
