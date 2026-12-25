package installer

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// useMoveRoot makes this machine's files a directory of the test's own.
func useMoveRoot(t *testing.T) string {
	t.Helper()
	old := moveRoot
	moveRoot = t.TempDir()
	t.Cleanup(func() { moveRoot = old })
	require.NoError(t, os.MkdirAll(movePath("etc/rancher/k3s"), 0o755))
	return moveRoot
}

const (
	movableNode  = `{"items":[{"metadata":{"name":"old-node","labels":{"node-role.kubernetes.io/control-plane":""}},"status":{"nodeInfo":{"kubeletVersion":"v1.36.5+k3s1"},"conditions":[{"type":"Ready","status":"True"}]}}]}`
	movablePlane = `{"items":[{"metadata":{"name":"c-1","namespace":"geass-customers","generation":2},"spec":{"apiHost":"c-1-api.example.com"},"status":{"observedGeneration":2,"conditions":[{"type":"Ready","status":"True"}]}}]}`
	movableVol   = `{"items":[{"metadata":{"name":"pvc-1"},"spec":{"hostPath":{"path":"/var/lib/rancher/k3s/storage/pvc-1"},"claimRef":{"namespace":"geass-customers","name":"data-c-1-0"}}}]}`
)

// managementServer answers like a management server that can move, except for the answers given: the words of a command,
// and what it prints.
func managementServer(answers map[string]string) *fakeHost {
	base := []struct{ words, out string }{
		{"get geassclusters", `{"items":[{"metadata":{"name":"default"},"status":{"release":"v1.2.3","phase":"Ready"}}]}`},
		{"get nodes", movableNode},
		{"get geasscontrolplanes", movablePlane},
		{"get persistentvolumes", movableVol},
		{`.data "host"`, "console.example.com"},
		{`.data "address"`, "203.0.113.10"},
		{"du -skc", "100\t/x\n2048\ttotal\n"},
		{"df --output=avail", "Avail\n 999999\n"},
	}
	return &fakeHost{answer: func(c fakeCall) ([]byte, error) {
		for words, out := range answers {
			if strings.Contains(c.String(), words) {
				return []byte(out), nil
			}
		}
		for _, a := range base {
			if strings.Contains(c.String(), a.words) {
				return []byte(a.out), nil
			}
		}
		return []byte(`{"items":[]}`), nil
	}}
}

func TestTheMoveCommands(t *testing.T) {
	opts, err := ParseOptions([]string{"move", "export", "/root/a.tar.gz"}, noEnv)
	require.NoError(t, err)
	require.Equal(t, ModeMoveExport, opts.Mode)
	require.Equal(t, "/root/a.tar.gz", opts.Move.Archive)

	opts, err = ParseOptions([]string{"move", "import", "/root/a.tar.gz", "--address", "203.0.113.11"}, noEnv)
	require.NoError(t, err)
	require.Equal(t, ModeMoveImport, opts.Mode)
	require.Equal(t, "203.0.113.11", opts.Move.Address)

	for _, args := range [][]string{
		{"move"}, {"move", "export"}, {"move", "export", ""}, {"move", "copy", "/a"},
		{"move", "export", "/a", "--reinstall"}, {"move", "export", "/a", "dashboard-link"}, {"move", "export", "/a", "etcd", "enable"},
		{"move", "import", "--address", "203.0.113.11"},
		{"move", "import", "/a"}, {"move", "import", "/a", "--address", "console.example.com"},
		{"move", "export", "/a", "--address", "203.0.113.11"}, {"move", "export", "/a", "--upgrade"},
		{"move", "import", "/a", "--address", "203.0.113.11", "--management"}, {"--address", "203.0.113.11"},
	} {
		_, err := ParseOptions(args, noEnv)
		require.Error(t, err, strings.Join(args, " "))
	}
}

func TestAMoveNeedsAServerThereAndNoneHere(t *testing.T) {
	mode, err := ChooseMode(ModeMoveExport, Existing{K3sPresent: true, GeassPresent: true})
	require.NoError(t, err)
	require.Equal(t, ModeMoveExport, mode)
	for _, here := range []Existing{
		{}, {K3sPresent: true}, {K3sPresent: true, Agent: true}, {K3sPresent: true, JoinedServer: true},
		{K3sPresent: true, Unreachable: errors.New("connection refused")},
	} {
		_, err := ChooseMode(ModeMoveExport, here)
		require.Error(t, err)
	}
	mode, err = ChooseMode(ModeMoveImport, Existing{})
	require.NoError(t, err)
	require.Equal(t, ModeMoveImport, mode)
	_, err = ChooseMode(ModeMoveImport, Existing{K3sPresent: true, GeassPresent: true})
	require.Error(t, err, "a cluster is never replaced")
	mode, err = ChooseMode(ModeMoveImport, Existing{K3sPresent: true, GeassPresent: true, MoveStarted: true})
	require.NoError(t, err, "an import that did not finish goes on")
	require.Equal(t, ModeMoveImport, mode)
}

func TestTheExportCheckRefusesWhatCannotMove(t *testing.T) {
	run := func(t *testing.T, answers map[string]string) (*moveManifest, error) {
		useMoveRoot(t)
		require.NoError(t, os.MkdirAll(movePath("var/lib/rancher/k3s/server"), 0o700))
		host := managementServer(answers)
		useHost(t, host)
		m := &moveManifest{}
		err := (&MoveExportCheck{Archive: filepath.Join(t.TempDir(), "a.tar.gz"), Manifest: m}).Run()
		require.False(t, host.ran("systemctl"), "the check stops nothing")
		return m, err
	}

	m, err := run(t, nil)
	require.NoError(t, err)
	require.Equal(t, "v1.2.3", m.Release)
	require.Equal(t, "v1.36.5+k3s1", m.K3sVersion)
	require.Equal(t, "old-node", m.Node)
	require.Equal(t, "203.0.113.10", m.Address)

	for what, tc := range map[string]struct {
		answers map[string]string
		message string
	}{
		"a console named after the IP":     {map[string]string{`.data "host"`: "console.203-0-113-10.sslip.io"}, "sslip.io"},
		"no console":                       {map[string]string{`.data "host"`: ""}, "not a management server"},
		"a customer who joined at the IP":  {map[string]string{"get geasscontrolplanes": strings.Replace(movablePlane, "c-1-api.example.com", "", 1)}, "geass-customers/c-1"},
		"a volume outside the archive":     {map[string]string{"get persistentvolumes": strings.Replace(movableVol, "/var/lib/rancher/k3s/storage", "/mnt", 1)}, "data-c-1-0"},
		"a volume of a storage driver":     {map[string]string{"get persistentvolumes": strings.Replace(movableVol, "hostPath", "csi", 1)}, "data-c-1-0"},
		"a cluster with a second node":     {map[string]string{"get nodes": `{"items":[{"metadata":{"name":"a"}},{"metadata":{"name":"b"}}]}`}, "2 nodes"},
		"a disk with no room for the file": {map[string]string{"df --output=avail": "Avail\n 100\n"}, "free"},
	} {
		t.Run(what, func(t *testing.T) {
			_, err := run(t, tc.answers)
			require.ErrorContains(t, err, tc.message)
		})
	}
}

// addCustomerFolder makes a volume on the customers' disk, and returns the line that xfs_quota reports for it.
func addCustomerFolder(t *testing.T, name string, limitKiB int) string {
	t.Helper()
	path := filepath.Join(customerDiskPath(), name)
	require.NoError(t, os.MkdirAll(path, 0o700))
	id, err := inode(path)
	require.NoError(t, err)
	return fmt.Sprintf("#%d 1024 0 %d 00 [--------]\n", id, limitKiB)
}

func TestTheExportTakesTheCustomersDiskAndItsLimits(t *testing.T) {
	useMoveRoot(t)
	report := addCustomerFolder(t, "pvc-1_geass-customers_data-c-1-0", 2097152) + addCustomerFolder(t, "pvc-2_geass-customers_data-c-2-0", 4194304)
	volumes := func(folder string) string {
		return `{"items":[{"metadata":{"name":"pvc-1"},"spec":{"local":{"path":"/var/lib/geass/customers/` + folder + `"},"claimRef":{"namespace":"geass-customers","name":"data-c-1-0"}}}]}`
	}
	host := managementServer(map[string]string{"get persistentvolumes": volumes("pvc-1_geass-customers_data-c-1-0"), "report -p": report})
	useHost(t, host)
	m := &moveManifest{}
	archive := filepath.Join(t.TempDir(), "a.tar.gz")
	require.NoError(t, (&MoveExportCheck{Archive: archive, Manifest: m}).Run())
	require.NoError(t, (&MoveExportState{Archive: archive, Manifest: m}).Run())
	want := map[string]int64{"pvc-1_geass-customers_data-c-1-0": 2097152, "pvc-2_geass-customers_data-c-2-0": 4194304}
	require.Equal(t, want, m.CustomerLimits, "with the limit that was raised by hand")
	written, ok := readMoveManifest()
	require.True(t, ok)
	require.Equal(t, want, written.CustomerLimits)
	require.True(t, host.ran("tar --create", "var/lib/geass/customers"))

	useHost(t, managementServer(map[string]string{"get persistentvolumes": volumes("gone")}))
	require.ErrorContains(t, (&MoveExportCheck{Archive: archive + ".2", Manifest: m}).Run(), "disk is mounted")
}

func TestADatastoreWithoutALimitIsNotMoved(t *testing.T) {
	useMoveRoot(t)
	report := addCustomerFolder(t, "pvc-1", 0)
	host := &fakeHost{answer: func(c fakeCall) ([]byte, error) {
		if strings.Contains(c.String(), "report -p") {
			return []byte(report), nil
		}
		return nil, nil
	}}
	useHost(t, host)
	err := (&MoveExportState{Archive: filepath.Join(t.TempDir(), "a.tar.gz"), Manifest: &moveManifest{}}).Run()
	require.ErrorContains(t, err, "pvc-1 has no limit")
	require.True(t, host.ran("systemctl enable --now k3s"), "a customer that came between the check and the stop does not keep the server off")
	require.False(t, host.ran("tar"))
}

func TestTheImportSetsTheLimitsOfTheNewFolders(t *testing.T) {
	const folder = "pvc-1_geass-customers_data-c-1-0"
	run := func(t *testing.T, reported int, free string) (*fakeHost, error) {
		useMoveRoot(t)
		var report string
		host := &fakeHost{answer: func(c fakeCall) ([]byte, error) {
			switch {
			case strings.Contains(c.String(), "tar --extract"):
				report = addCustomerFolder(t, folder, reported)
			case strings.Contains(c.String(), "report -p"):
				return []byte(report), nil
			case c.Name == "df":
				return []byte("Avail\n " + free + "\n"), nil
			}
			return nil, nil
		}}
		useHost(t, host)
		require.NoError(t, os.WriteFile(movePath("etc/rancher/k3s/config.yaml"), nil, 0o600))
		return host, (&MoveUnpack{Archive: "a.tar.gz", Manifest: &moveManifest{Node: "old-node", StateKiB: 500, CustomersKiB: 1000,
			CustomerLimits: map[string]int64{folder: 4194304}}}).Run()
	}

	host, err := run(t, 4194304, "9999")
	require.NoError(t, err)
	id, err := inode(filepath.Join(customerDiskPath(), folder))
	require.NoError(t, err)
	require.True(t, host.ran(fmt.Sprintf("project -s -p %s %d", filepath.Join(customerDiskPath(), folder), id), fmt.Sprintf("limit -p bhard=4194304k %d", id)))

	_, err = run(t, 0, "9999")
	require.ErrorContains(t, err, "is 0 KiB and not 4194304 KiB", "xfs_quota does not fail when it sets nothing")

	host, err = run(t, 4194304, "600")
	require.ErrorContains(t, err, "larger disk")
	require.False(t, host.ran("tar"))
}

func TestAnImportDoesNotMixTheDatastoresOfTwoClusters(t *testing.T) {
	useMoveRoot(t)
	addCustomerFolder(t, "pvc-of-another-cluster", 1)
	host := &fakeHost{}
	useHost(t, host)
	require.ErrorContains(t, (&MoveUnpack{Archive: "a.tar.gz", Manifest: &moveManifest{}}).Run(), "another cluster")
	require.False(t, host.ran("tar"))
}

func TestTheCustomersDiskIsThereBeforeTheStateIsUnpacked(t *testing.T) {
	disk, unpack := -1, -1
	for i, step := range MoveImportSteps(Options{}) {
		switch step.(type) {
		case *CustomerDisk:
			disk = i
		case *MoveUnpack:
			unpack = i
		}
	}
	require.True(t, disk >= 0 && disk < unpack)
}

func TestTheExportStopsTheServerBeforeItReadsIt(t *testing.T) {
	useMoveRoot(t)
	host := &fakeHost{}
	useHost(t, host)
	archive := filepath.Join(t.TempDir(), "a.tar.gz")
	require.NoError(t, (&MoveExportState{Archive: archive, Manifest: &moveManifest{Release: "v1.2.3"}}).Run())

	disabled, stopped, killed, packed := host.index("systemctl disable k3s"), host.index("systemctl stop k3s"), host.index(k3sKillAllScript), host.index("tar --create")
	require.True(t, disabled >= 0 && disabled < stopped && stopped < killed && killed < packed, "%v", host.commands())
	k3s, litestream := host.index("k3s server"), host.index("litestream replicate")
	require.True(t, stopped < k3s && k3s < litestream && litestream < killed, "Litestream's last upload has K3s's last write: %v", host.commands())
	require.False(t, host.ran("systemctl enable"), "it stays off")
	require.True(t, host.ran("tar", moveManifestFile))
	info, err := os.Stat(archive)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "it has every key")
}

func TestADatastoreThatDoesNotStopDoesNotStopTheExport(t *testing.T) {
	useMoveRoot(t)
	host := &fakeHost{answer: func(c fakeCall) ([]byte, error) {
		if c.Name == "timeout" {
			return nil, errors.New("exit status 124")
		}
		return nil, nil
	}}
	useHost(t, host)
	archive := filepath.Join(t.TempDir(), "a.tar.gz")
	require.NoError(t, (&MoveExportState{Archive: archive, Manifest: &moveManifest{}}).Run())
	require.True(t, host.ran("litestream replicate"))
	require.FileExists(t, archive)
}

func TestTheProcessPatternsMatchOnlyTheDatastores(t *testing.T) {
	k3s, litestream := regexp.MustCompile(customerK3sProcess), regexp.MustCompile(customerLitestreamProcess)
	require.True(t, k3s.MatchString("/bin/k3s server"))
	require.True(t, k3s.MatchString("k3s server --disable-agent"))
	require.False(t, k3s.MatchString("/bin/k3s agent"))
	require.True(t, litestream.MatchString("/usr/local/bin/litestream replicate -config /etc/litestream/litestream.yml"))
	for _, own := range []string{"timeout 90 sh -c pkill -TERM -f '" + customerK3sProcess + "'", "sh -c pkill -TERM -f '" + customerLitestreamProcess + "'"} {
		require.False(t, k3s.MatchString(own) || litestream.MatchString(own), "the command does not find itself")
	}
}

func TestAnExportThatFailsStartsTheServerAgain(t *testing.T) {
	useMoveRoot(t)
	host := &fakeHost{answer: func(c fakeCall) ([]byte, error) {
		if c.Name == "tar" {
			return nil, errors.New("file changed as we read it")
		}
		return nil, nil
	}}
	useHost(t, host)
	archive := filepath.Join(t.TempDir(), "a.tar.gz")
	err := (&MoveExportState{Archive: archive, Manifest: &moveManifest{}}).Run()
	require.ErrorContains(t, err, "started again")
	require.True(t, host.ran("systemctl enable --now k3s"))
	require.NoFileExists(t, archive)
	require.NoFileExists(t, archive+".partial")
	require.NoFileExists(t, movePath(moveManifestFile))
}

func TestTheImportCheckRefusesAnArchiveThatCannotRunHere(t *testing.T) {
	useRelease(t, "v1.2.3")
	good := moveManifest{Release: "v1.2.3", K3sVersion: "v1.36.5+k3s1", Node: "old-node", Arch: runtime.GOARCH, Address: "203.0.113.10", Host: "console.example.com"}
	silent := func(string, string, time.Duration) (net.Conn, error) { return nil, errors.New("connection refused") }
	run := func(t *testing.T, m moveManifest, dial func(string, string, time.Duration) (net.Conn, error)) error {
		raw, err := json.Marshal(m)
		require.NoError(t, err)
		useHost(t, &fakeHost{answer: func(fakeCall) ([]byte, error) { return raw, nil }})
		return (&MoveImportCheck{Options: MoveOptions{Archive: "a.tar.gz", Address: "203.0.113.11"}, Manifest: &moveManifest{}, Dial: dial}).Run()
	}

	useMoveRoot(t)
	require.NoError(t, run(t, good, silent))

	other := good
	other.Release = "v1.2.2"
	require.ErrorContains(t, run(t, other, silent), "v1.2.2")
	other = good
	other.Arch = "riscv64"
	require.ErrorContains(t, run(t, other, silent), "riscv64")
	require.ErrorContains(t, run(t, moveManifest{}, silent), "not an archive")

	var dialed string
	answers := func(_, address string, _ time.Duration) (net.Conn, error) {
		dialed = address
		here, there := net.Pipe()
		_ = there.Close()
		return here, nil
	}
	require.ErrorContains(t, run(t, good, answers), "still answers")
	require.Equal(t, "203.0.113.10:443", dialed)

	require.NoError(t, os.MkdirAll(movePath("var/lib/rancher/k3s/server"), 0o700))
	require.ErrorContains(t, run(t, good, silent), "files of another cluster")
}

func TestK3sStartsUnderTheOldNodesNameAsTheOnlyEtcdMember(t *testing.T) {
	useMoveRoot(t)
	host := &fakeHost{answer: func(c fakeCall) ([]byte, error) {
		if strings.Contains(c.String(), "get nodes") {
			return []byte(movableNode), nil
		}
		return nil, nil
	}}
	useHost(t, host)
	config := movePath("etc/rancher/k3s/config.yaml")
	require.NoError(t, os.WriteFile(config, []byte("secrets-encryption: true\n"), 0o600))
	flag := movePath("var/lib/rancher/k3s/server/db/reset-flag")
	require.NoError(t, os.MkdirAll(filepath.Dir(flag), 0o700))
	require.NoError(t, os.WriteFile(flag, nil, 0o600))
	m := &moveManifest{Node: "old-node", K3sVersion: "v1.36.5+k3s1"}

	require.NoError(t, (&MoveUnpack{Archive: "a.tar.gz", Manifest: m}).Run())
	raw, err := os.ReadFile(config)
	require.NoError(t, err)
	require.Contains(t, string(raw), "node-name: old-node")
	require.Contains(t, string(raw), "secrets-encryption: true")

	require.NoError(t, (&MoveStartK3s{Manifest: m, detect: newMachine}).Run())
	install, reset, start := host.index("sh -s -"), host.index("k3s server --cluster-reset"), host.index("systemctl start k3s")
	require.True(t, install >= 0 && install < reset && reset < start, "%v", host.commands())
	require.Contains(t, host.calls[install].FullEnv, "INSTALL_K3S_SKIP_START=true")
	require.Contains(t, host.calls[install].FullEnv, "INSTALL_K3S_VERSION=v1.36.5+k3s1")
	require.NoFileExists(t, flag, "K3s refuses a second reset while it is there")
}

func TestAnImportThatStoppedAfterK3sStartedGoesOnWithItsState(t *testing.T) {
	useRelease(t, "v1.2.3")
	useMoveRoot(t)
	packed := moveManifest{Release: "v1.2.3", K3sVersion: "v1.36.5+k3s1", Node: "old-node", Arch: runtime.GOARCH, Address: "203.0.113.10", CreatedAt: time.Unix(1000, 0).UTC()}
	contents, err := json.Marshal(packed)
	require.NoError(t, err)
	containerd := 0
	host := &fakeHost{answer: func(c fakeCall) ([]byte, error) {
		switch {
		case strings.Contains(c.String(), "--to-stdout"):
			return contents, nil
		case strings.Contains(c.String(), "get nodes"):
			return []byte(movableNode), nil
		case strings.Contains(c.String(), "ctr version"):
			if containerd++; containerd < 3 {
				return nil, errors.New("connection refused")
			}
		}
		return nil, nil
	}}
	useHost(t, host)
	require.NoError(t, os.MkdirAll(movePath("var/lib/rancher/k3s/server"), 0o700))
	check := func() (*moveManifest, error) {
		m := &moveManifest{}
		return m, (&MoveImportCheck{Options: MoveOptions{Archive: "a.tar.gz"}, Manifest: m,
			Dial: func(string, string, time.Duration) (net.Conn, error) { return nil, errors.New("connection refused") }}).Run()
	}

	first := packed
	require.NoError(t, (&MoveStartK3s{Manifest: &first, detect: newMachine}).Run())
	require.Equal(t, 3, containerd, "it waits for this machine's containerd")

	require.True(t, moveStarted())
	resumed, err := check()
	require.NoError(t, err)
	host.calls = nil
	require.NoError(t, (&MoveUnpack{Archive: "a.tar.gz", Manifest: resumed}).Run())
	require.NoError(t, (&MoveStartK3s{Manifest: resumed, detect: newMachine}).Run())
	require.False(t, host.ran("tar --extract"), "customers can have changed the state since")
	require.False(t, host.ran("--cluster-reset"))
	require.True(t, host.ran("systemctl start k3s"))

	other := first
	other.CreatedAt = time.Unix(2000, 0).UTC()
	require.NoError(t, writeMoveManifest(&other))
	_, err = check()
	require.ErrorContains(t, err, "files of another cluster", "another archive's state")
}

func newMachine() (string, error) { return "10.0.0.5", nil }

func TestTheNodeGetsItsNewAddressBeforeK3sLooksForTheOldOne(t *testing.T) {
	useMoveRoot(t)
	address, refused := "10.0.0.4", 0
	host := &fakeHost{answer: func(c fakeCall) ([]byte, error) {
		switch {
		case strings.Contains(c.String(), "get nodes"):
			return []byte(movableNode), nil
		case strings.Contains(c.String(), "get node old-node"):
			return []byte(address), nil
		case strings.Contains(c.String(), "patch node old-node"):
			if refused++; refused < 3 {
				return nil, errors.New("connection refused")
			}
			address = "10.0.0.5"
		}
		return nil, nil
	}}
	useHost(t, host)
	m := &moveManifest{Node: "old-node", K3sVersion: "v1.36.5+k3s1", Started: true}
	require.NoError(t, (&MoveStartK3s{Manifest: m, detect: newMachine}).Run())
	require.True(t, host.ran("patch node old-node", "--subresource=status", `{"address":"10.0.0.5","type":"InternalIP"}`))
	require.Less(t, host.index("patch node old-node"), host.index("systemctl restart k3s"))

	host.calls = nil
	require.NoError(t, (&MoveStartK3s{Manifest: m, detect: newMachine}).Run())
	require.False(t, host.ran("systemctl restart k3s"), "the address is right already")
}

func TestAServerWithSettingsOfItsMachineCannotMove(t *testing.T) {
	useMoveRoot(t)
	require.NoError(t, checkMovableNetwork())
	config := movePath("etc/rancher/k3s/config.yaml")
	require.NoError(t, os.WriteFile(config, []byte("secrets-encryption: true\n"), 0o600))
	require.NoError(t, checkMovableNetwork())
	require.NoError(t, os.WriteFile(config, []byte("node-external-ip: 203.0.113.10\n"), 0o600))
	require.ErrorContains(t, checkMovableNetwork(), "node-external-ip")
}

func TestAServerOnSQLiteHasNoEtcdToReset(t *testing.T) {
	useMoveRoot(t)
	host, _ := useSQLiteServer(t)
	host.answer = func(c fakeCall) ([]byte, error) { return []byte(movableNode), nil }
	require.NoError(t, (&MoveStartK3s{Manifest: &moveManifest{K3sVersion: "v1.36.5+k3s1"}, detect: newMachine}).Run())
	require.False(t, host.ran("--cluster-reset"))
}

func TestTheNewAddressGoesEverywhereTheOldOneWas(t *testing.T) {
	host := managementServer(nil)
	useHost(t, host)
	require.NoError(t, (&MoveAddress{Address: "203.0.113.11", detect: func() (string, error) { return "10.0.0.5", nil }}).Run())
	require.True(t, host.ran("patch", "secret console", `"address":"203.0.113.11"`))
	require.True(t, host.ran("patch", "geass-customers", "c-1", `{"spec":{"address":"203.0.113.11"}}`))
	require.True(t, host.ran("patch", geassClusterCRD, `{"spec":{"serverURL":"https://10.0.0.5:6443"}}`))
}

func TestAMoveDoesNotWaitForAPausedControlPlane(t *testing.T) {
	paused := strings.Replace(movablePlane, `"spec":{`, `"spec":{"paused":true,`, 1)
	paused = strings.Replace(paused, `"status":"True"`, `"status":"False"`, 1)
	useHost(t, &fakeHost{answer: func(fakeCall) ([]byte, error) { return []byte(paused), nil }})
	require.NoError(t, (&MoveReady{Timeout: 5 * time.Millisecond}).Run())
}

func TestAReadyConditionFromBeforeTheMoveDoesNotCount(t *testing.T) {
	stale := strings.Replace(movablePlane, `"generation":2`, `"generation":3`, 1)
	looked := 0
	useHost(t, &fakeHost{answer: func(fakeCall) ([]byte, error) {
		if looked++; looked < 3 {
			return []byte(stale), nil
		}
		return []byte(movablePlane), nil
	}})
	require.NoError(t, (&MoveReady{}).Run())
	require.Equal(t, 3, looked)

	useHost(t, &fakeHost{answer: func(fakeCall) ([]byte, error) { return []byte(stale), nil }})
	require.ErrorContains(t, (&MoveReady{Timeout: 5 * time.Millisecond}).Run(), "c-1")
}
