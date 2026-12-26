package installer

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"sigs.k8s.io/yaml"

	"github.com/degoke/geass/pkg/release"
)

// A move takes a management server to a new machine (docs/moving-the-management-server.md). `move export` stops the old
// server and packs its state in one archive. `move import` unpacks it on a machine with no K3s and starts it there under
// the old node name, so that the volumes, which are bound to that name, are still its own. To the cluster it is a reboot
// with a new address.

const (
	moveCommand = "move"
	// MoveExport and MoveImport are the words after `move`.
	MoveExport = "export"
	MoveImport = "import"

	k3sKillAllScript = "/usr/local/bin/k3s-killall.sh"
	k3sStorageDir    = "/var/lib/rancher/k3s/storage"
	controlPlaneCRD  = "geasscontrolplanes.geass.geass.dev"
)

// moveRoot is the root of the machine's files. A variable, so that tests can point it at a directory of their own.
var moveRoot = "/"

const moveManifestFile = "etc/rancher/geass-move.json"

// movePaths are the server's state, relative to moveRoot. The manifest is first, so that it is read without unpacking the
// rest. Images are left out: the installer has Geass's own, and K3s pulls the others.
var movePaths = []string{
	moveManifestFile,
	"etc/rancher/k3s/config.yaml",
	"etc/rancher/k3s/config.yaml.d",
	"etc/rancher/k3s/registries.yaml",
	// The node's password, which the cluster checks when a node of that name registers.
	"etc/rancher/node",
	"var/lib/rancher/k3s/server",
	"var/lib/rancher/k3s/storage",
	"var/lib/geass/customers",
}

// MoveOptions are what `move export` and `move import` were given.
type MoveOptions struct {
	Archive string
	// Address is the new machine's public IP address.
	Address string
}

// parseMove reads what follows the word move: export or import, and the archive.
func (o *Options) parseMove(rest []string) error {
	if len(rest) < 2 || rest[0] != MoveExport && rest[0] != MoveImport || rest[1] == "" || strings.HasPrefix(rest[1], "-") {
		return fmt.Errorf("move needs export or import, and the path of the archive\n\n%s", usage)
	}
	o.Mode, o.Move.Archive = ModeMoveExport, rest[1]
	if rest[0] == MoveImport {
		o.Mode = ModeMoveImport
	}
	return nil
}

// checkMove refuses a move together with another command, and --address without a move. It runs last: another command has
// replaced the mode by then.
func (o *Options) checkMove() error {
	moving := o.Mode == ModeMoveExport || o.Mode == ModeMoveImport
	switch {
	case o.Move.Archive == "" && (o.Move.Address == "" || o.Rebuild.Asked):
		return nil
	case o.Move.Archive == "":
		return errors.New("--address is for move import and rebuild")
	case !moving || o.JoinServer != "" || o.EtcdSnapshots.Action != "" || o.Upgrade.K3sVersion != "" || o.Management.Enable:
		return errors.New("move only moves a management server as it is, and cannot be combined with other commands")
	}
	return o.Move.validate(o.Mode)
}

func (o MoveOptions) validate(mode Mode) error {
	if o.Archive == "" {
		return errors.New("move needs the path of the archive: geass move export <file>, or geass move import <file> --address <ip>")
	}
	if mode == ModeMoveExport {
		if o.Address != "" {
			return errors.New("--address is for move import")
		}
		return nil
	}
	if ip := net.ParseIP(o.Address); ip == nil || ip.To4() == nil {
		return errors.New("move import needs --address: this machine's public IPv4 address, which the domain points at")
	}
	return nil
}

// moveManifest says what is in an archive.
type moveManifest struct {
	Release    string    `json:"release"`
	K3sVersion string    `json:"k3sVersion"`
	Node       string    `json:"node"`
	Arch       string    `json:"arch"`
	Address    string    `json:"address"`
	Host       string    `json:"host"`
	CreatedAt  time.Time `json:"createdAt"`
	// StateKiB is the size of the state without the customers' disk, and CustomersKiB the size of what is on that disk.
	StateKiB     int `json:"stateKiB,omitempty"`
	CustomersKiB int `json:"customersKiB,omitempty"`
	// CustomerLimits is the limit in KiB of each folder on the customers' disk.
	CustomerLimits map[string]int64 `json:"customerLimits,omitempty"`
	// Started is set on the new machine when K3s is about to start there. From then on customers' servers can connect, so an
	// import that is run again goes on with the state it finds and does not unpack the archive a second time.
	Started bool `json:"started,omitempty"`

	// The rest is of a rebuild (rebuild.go). Rebuild says that the state on this machine is from the bucket.
	Rebuild bool `json:"rebuild,omitempty"`
	// Snapshot is the copy that was restored, and CreatedAt is when it was written.
	Snapshot string `json:"snapshot,omitempty"`
	// Held are the control planes that have no copy of their datastore, and wait. Lost are the copies in the bucket whose
	// control plane is not in the snapshot.
	Held []string `json:"held,omitempty"`
	Lost []string `json:"lost,omitempty"`
}

// writeMoveManifest puts the manifest on this machine.
func writeMoveManifest(m *moveManifest) error {
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(movePath(moveManifestFile), raw, 0o600); err != nil {
		return fmt.Errorf("write the archive's manifest: %w", err)
	}
	return nil
}

func movePath(rel string) string { return filepath.Join(moveRoot, rel) }

// MoveExportSteps stop this management server and pack its state.
func MoveExportSteps(opts Options) []Step {
	manifest := &moveManifest{}
	return []Step{
		&MoveExportCheck{Archive: opts.Move.Archive, Manifest: manifest},
		BestEffort{&MoveSnapshot{}},
		&MoveExportState{Archive: opts.Move.Archive, Manifest: manifest},
	}
}

// MoveImportSteps start a management server from an archive on a machine that has no K3s.
func MoveImportSteps(opts Options) []Step {
	manifest := &moveManifest{}
	return []Step{
		&SystemChecks{},
		&MoveImportCheck{Options: opts.Move, Manifest: manifest},
		&FirewallSetup{},
		&NodePrerequisites{},
		&ManagementSysctl{},
		&CustomerDisk{},
		&MoveUnpack{Archive: opts.Move.Archive, Manifest: manifest},
		&MoveStartK3s{Manifest: manifest},
		&MoveAddress{Address: opts.Move.Address},
		&ImageImport{},
		&MoveAuthImage{},
		&MoveReady{},
		&MoveDone{Manifest: manifest},
	}
}

// ---- export -------------------------------------------------------------------------------------------------------------

// MoveExportCheck refuses a server that would not work on another machine. It changes nothing.
type MoveExportCheck struct {
	Archive  string
	Manifest *moveManifest
}

func (s *MoveExportCheck) Name() string { return "check that this server can move" }

func (s *MoveExportCheck) Run() error {
	if _, err := os.Stat(s.Archive); err == nil {
		return fmt.Errorf("%s exists already: give the name of a new file", s.Archive)
	}
	state, err := InspectCluster(s.Name())
	if err != nil {
		return err
	}
	nodes, err := readNodes(s.Name())
	if err != nil {
		return err
	}
	if len(nodes) != 1 {
		return fmt.Errorf("this cluster has %d nodes, and only a management server with one node can move", len(nodes))
	}
	host := secretValue(s.Name(), controlPlaneHostNamespace, consoleSecret, "host")
	address := secretValue(s.Name(), controlPlaneHostNamespace, consoleSecret, "address")
	if host == "" || address == "" {
		return errors.New("this server has no console, so it is not a management server that can move")
	}
	if strings.HasSuffix(host, ".sslip.io") {
		return fmt.Errorf("the console is at %s, which has this server's IP address in its name, and customers' servers joined at that name. "+
			"Only a management server with a domain of its own (--domain) can move", host)
	}
	if err := checkMovableControlPlanes(s.Name()); err != nil {
		return err
	}
	if err := checkMovableVolumes(s.Name()); err != nil {
		return err
	}
	if err := checkMovableNetwork(); err != nil {
		return err
	}
	stateKiB, customersKiB, err := checkMoveSpace(s.Name(), filepath.Dir(s.Archive))
	if err != nil {
		return err
	}
	if _, err := readCustomerLimits(s.Name()); err != nil {
		return err
	}
	*s.Manifest = moveManifest{
		Release: state.RecordedRelease(), K3sVersion: state.K3sVersion, Node: nodes[0].Name, Arch: runtime.GOARCH,
		Address: address, Host: host, CreatedAt: time.Now().UTC(), StateKiB: stateKiB, CustomersKiB: customersKiB,
	}
	if s.Manifest.Release == "" || s.Manifest.K3sVersion == "" {
		return errors.New("the cluster does not say which release of Geass and of K3s it runs, and the new machine needs both")
	}
	return nil
}

// controlPlane is what a move needs to know about one customer's control plane.
type controlPlane struct {
	Metadata struct {
		Name       string `json:"name"`
		Namespace  string `json:"namespace"`
		UID        string `json:"uid"`
		Generation int64  `json:"generation"`
	} `json:"metadata"`
	Spec struct {
		APIHost   string          `json:"apiHost"`
		Datastore json.RawMessage `json:"datastore"`
		Paused    bool            `json:"paused"`
	} `json:"spec"`
	Status struct {
		ObservedGeneration int64 `json:"observedGeneration"`
		Conditions         []struct {
			Type, Status, Message string
		} `json:"conditions"`
	} `json:"status"`
}

func readControlPlanes(step string) ([]controlPlane, error) {
	items, ok, err := kubeGetList(step, controlPlaneCRD, "-A")
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("this cluster has no GeassControlPlane kind, so it is not a management server")
	}
	out := make([]controlPlane, 0, len(items))
	for _, raw := range items {
		var cp controlPlane
		if err := json.Unmarshal(raw, &cp); err != nil {
			return nil, fmt.Errorf("read a GeassControlPlane: %w", err)
		}
		out = append(out, cp)
	}
	return out, nil
}

// checkMovableControlPlanes refuses control planes that customers' servers joined by IP address.
func checkMovableControlPlanes(step string) error {
	planes, err := readControlPlanes(step)
	if err != nil {
		return err
	}
	var byAddress []string
	for _, cp := range planes {
		if cp.Spec.APIHost == "" {
			byAddress = append(byAddress, cp.Metadata.Namespace+"/"+cp.Metadata.Name)
		}
	}
	if len(byAddress) > 0 {
		return fmt.Errorf("the servers of these control planes joined at this server's IP address and not at a name (no spec.apiHost), "+
			"so they would lose it: %s", strings.Join(byAddress, ", "))
	}
	return nil
}

// checkMovableNetwork refuses a K3s that was told this machine's addresses, or that is on a mesh: the settings would be
// wrong on the new machine.
func checkMovableNetwork() error {
	raw, err := os.ReadFile(movePath("etc/rancher/k3s/config.yaml"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	settings := map[string]any{}
	if err == nil {
		err = yaml.Unmarshal(raw, &settings)
	}
	if err != nil {
		return fmt.Errorf("read K3s's configuration: %w", err)
	}
	for _, key := range []string{"node-ip", "node-external-ip", "advertise-address", "vpn-auth", "vpn-auth-file"} {
		if _, ok := settings[key]; ok {
			return fmt.Errorf("K3s's configuration on this server has %s, which is of this machine only, so this server cannot move", key)
		}
	}
	return nil
}

// checkMovableVolumes refuses volumes that are neither in K3s's own storage directory nor on the customers' disk, which are all
// that the archive has, and a customers' disk that is not mounted.
func checkMovableVolumes(step string) error {
	items, _, err := kubeGetList(step, "persistentvolumes")
	if err != nil {
		return err
	}
	var elsewhere, missing []string
	for _, raw := range items {
		var pv struct {
			Metadata kubeMeta `json:"metadata"`
			Spec     struct {
				Local, HostPath *struct {
					Path string `json:"path"`
				}
				ClaimRef struct{ Namespace, Name string } `json:"claimRef"`
			} `json:"spec"`
		}
		if err := json.Unmarshal(raw, &pv); err != nil {
			return fmt.Errorf("read a PersistentVolume: %w", err)
		}
		source := pv.Spec.Local
		if source == nil {
			source = pv.Spec.HostPath
		}
		claim := pv.Spec.ClaimRef.Namespace + "/" + pv.Spec.ClaimRef.Name
		switch {
		case source != nil && strings.HasPrefix(source.Path, k3sStorageDir+"/"):
		case source != nil && strings.HasPrefix(source.Path, customerDiskDir+"/"):
			if _, err := os.Stat(movePath(strings.TrimPrefix(source.Path, "/"))); err != nil {
				missing = append(missing, claim)
			}
		default:
			elsewhere = append(elsewhere, claim)
		}
	}
	if len(elsewhere) > 0 {
		return fmt.Errorf("these volumes are not in %s or %s, so the archive would not have them: %s", k3sStorageDir, customerDiskDir, strings.Join(elsewhere, ", "))
	}
	if len(missing) > 0 {
		return fmt.Errorf("these volumes have no folder in %s. Make sure that the disk is mounted (systemctl status var-lib-geass-customers.mount): %s",
			customerDiskDir, strings.Join(missing, ", "))
	}
	return nil
}

// existingMovePaths are the movePaths that this machine has.
func existingMovePaths() []string {
	var out []string
	for _, rel := range movePaths {
		if _, err := os.Stat(movePath(rel)); err == nil {
			out = append(out, rel)
		}
	}
	return out
}

// checkMoveSpace makes sure that the archive fits before anything is stopped. It returns the size of the state without the
// customers' disk, and of what is on that disk, in KiB.
func checkMoveSpace(step, dir string) (state, customers int, err error) {
	var statePaths, customerPaths []string
	for _, rel := range existingMovePaths() {
		if path := movePath(rel); path == customerDiskPath() {
			customerPaths = append(customerPaths, path)
		} else {
			statePaths = append(statePaths, path)
		}
	}
	if state, err = sizeKiB(step, statePaths); err != nil {
		return 0, 0, err
	}
	if customers, err = sizeKiB(step, customerPaths); err != nil {
		return 0, 0, err
	}
	free, err := freeKiB(step, dir)
	if err != nil {
		return 0, 0, err
	}
	if free < state+customers {
		return 0, 0, fmt.Errorf("the server's state is %d MB, and %s has %d MB free", (state+customers)/1024, dir, free/1024)
	}
	fmt.Printf("  the server's state is %d MB before compression\n", (state+customers)/1024)
	return state, customers, nil
}

func sizeKiB(step string, paths []string) (int, error) {
	if len(paths) == 0 {
		return 0, nil
	}
	// etcd removes files while du reads them, which makes du fail after it has printed the total.
	out, err := sh.run(step, commandOptions{}, "du", append([]string{"-skc"}, paths...)...)
	size, ok := lastNumber(out, 0)
	if !ok {
		return 0, fmt.Errorf("measure the server's state: %w", err)
	}
	return size, nil
}

func freeKiB(step, dir string) (int, error) {
	out, err := sh.run(step, commandOptions{}, "df", "--output=avail", "-k", dir)
	if err != nil {
		return 0, fmt.Errorf("measure the free space of %s: %w", dir, err)
	}
	free, ok := lastNumber(out, 0)
	if !ok {
		return 0, fmt.Errorf("could not read the free space of %s", dir)
	}
	return free, nil
}

// checkFits makes sure that the state fits on this machine before the first file is unpacked.
func (m *moveManifest) checkFits(step string) error {
	for _, part := range []struct {
		what, dir string
		need      int
	}{
		{"the server's state", movePath("var/lib"), m.StateKiB},
		{"what customers have in their datastores", customerDiskPath(), m.CustomersKiB},
	} {
		if part.need == 0 {
			continue
		}
		free, err := freeKiB(step, part.dir)
		if err != nil {
			return err
		}
		if free < part.need {
			return fmt.Errorf("%s is %d MB, and %s has %d MB free: use a machine with a larger disk", part.what, part.need/1024, part.dir, free/1024)
		}
	}
	return nil
}

// lastNumber is a field of the last line of a command's output.
func lastNumber(out []byte, field int) (int, bool) {
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	fields := strings.Fields(lines[len(lines)-1])
	if len(fields) <= field {
		return 0, false
	}
	n, err := strconv.Atoi(fields[field])
	return n, err == nil
}

// MoveSnapshot takes a last etcd snapshot, which K3s also sends to the bucket when it was told to.
type MoveSnapshot struct{}

func (s *MoveSnapshot) Name() string { return "take a last snapshot" }

func (s *MoveSnapshot) Run() error {
	if !k3sUsesEtcd() {
		return nil
	}
	_, err := sh.run(s.Name(), commandOptions{}, "k3s", "etcd-snapshot", "save", "--name", "geass-before-move")
	return err
}

// MoveExportState stops the server for good and packs its state. The server is turned off before the first byte is read,
// so that the archive is whole, and stays off, so that two servers never write to the same bucket. If the archive cannot
// be written, the server is started again.
type MoveExportState struct {
	Archive  string
	Manifest *moveManifest
}

func (s *MoveExportState) Name() string { return "stop this server and pack its state" }

func (s *MoveExportState) Run() (err error) {
	// The archive has every key of the cluster and of its customers. tar keeps the mode of a file that exists.
	partial := s.Archive + ".partial"
	if err := os.WriteFile(partial, nil, 0o600); err != nil {
		return fmt.Errorf("create the archive: %w", err)
	}
	defer func() {
		if err == nil {
			return
		}
		_ = os.Remove(partial)
		_ = os.Remove(movePath(moveManifestFile))
		if _, startErr := sh.run(s.Name(), commandOptions{echoStderr: true}, "systemctl", "enable", "--now", "k3s"); startErr != nil {
			err = fmt.Errorf("%w. The server could not be started again: %v. Start it with `systemctl enable --now k3s`", err, startErr)
			return
		}
		err = fmt.Errorf("%w. The server was started again, and nothing has moved", err)
	}()

	fmt.Println("  stopping K3s and every container: the console, deploys, and customers' control planes are away from now on")
	for _, action := range []string{"disable", "stop"} {
		if _, err := sh.run(s.Name(), commandOptions{}, "systemctl", action, "k3s"); err != nil {
			return err
		}
	}
	stopCustomerDatastores(s.Name())
	if _, err := sh.run(s.Name(), commandOptions{}, "sh", k3sKillAllScript); err != nil {
		return err
	}
	// Read again now that nothing can make a control plane any more.
	if s.Manifest.CustomerLimits, err = readCustomerLimits(s.Name()); err != nil {
		return err
	}
	if err := writeMoveManifest(s.Manifest); err != nil {
		return err
	}
	args := append([]string{"--create", "--gzip", "--sparse", "--numeric-owner", "--file", partial, "--directory", moveRoot}, existingMovePaths()...)
	if _, err := sh.run(s.Name(), commandOptions{}, "tar", args...); err != nil {
		return fmt.Errorf("pack the server's state: %w", err)
	}
	if err := os.Rename(partial, s.Archive); err != nil {
		return fmt.Errorf("name the archive: %w", err)
	}
	fmt.Printf("  The state is in %s. It has every key of this server and its customers: copy it over SSH, and delete it after the move.\n"+
		"  This server stays off, also after a reboot. To go back before the new server has started: systemctl enable --now k3s\n", s.Archive)
	return nil
}

// The processes of a customer's control plane, as this machine sees them. The machine's own K3s has stopped by then.
const (
	customerK3sProcess        = "^([^ ]*/)?k3s server"
	customerLitestreamProcess = "^([^ ]*/)?litestream replicate"
)

// stopCustomerDatastores ends every customer's K3s and then every Litestream, which uploads the last changes when it is
// told to stop. K3s's own script would kill both at once, and leave the bucket behind. The containers outlive the K3s
// service, and with the service off nothing starts them again. The archive has the datastores themselves, so a process
// that does not stop is only said.
func stopCustomerDatastores(step string) {
	for _, process := range []string{customerK3sProcess, customerLitestreamProcess} {
		script := fmt.Sprintf("pkill -TERM -f '%[1]s'; while pgrep -f '%[1]s' >/dev/null; do sleep 1; done", process)
		if _, err := sh.run(step, commandOptions{}, "timeout", "90", "sh", "-c", script); err != nil {
			fmt.Printf("  warning: a customer's datastore did not stop cleanly (%v). The archive is complete, but the copies in the bucket can be some minutes old\n", err)
		}
	}
}

// ---- import -------------------------------------------------------------------------------------------------------------

// MoveImportCheck reads the archive's manifest and refuses an archive that this machine cannot run, or whose server still
// answers. It changes nothing.
type MoveImportCheck struct {
	Options  MoveOptions
	Manifest *moveManifest
	// Dial is how the old server is tried; net.DialTimeout when nil.
	Dial func(network, address string, timeout time.Duration) (net.Conn, error)
}

func (s *MoveImportCheck) Name() string { return "check the archive" }

func (s *MoveImportCheck) Run() error {
	raw, err := sh.run(s.Name(), commandOptions{}, "tar", "--extract", "--gzip", "--to-stdout", "--occurrence=1", "--file", s.Options.Archive, moveManifestFile)
	if err != nil {
		return fmt.Errorf("read %s: %w", s.Options.Archive, err)
	}
	m := s.Manifest
	if err := json.Unmarshal(raw, m); err != nil || m.Release == "" || m.Node == "" || m.K3sVersion == "" {
		return fmt.Errorf("%s is not an archive that `geass move export` made", s.Options.Archive)
	}
	if m.Release != release.Version {
		return fmt.Errorf("the archive is of Geass %s and this installer is %s: use the installer of %s here, and update after the move",
			m.Release, release.Version, m.Release)
	}
	if m.Arch != runtime.GOARCH {
		return fmt.Errorf("the archive is of an %s machine and this one is %s: a PostgreSQL database does not move between them", m.Arch, runtime.GOARCH)
	}
	m.Started = startedHere(m)
	if _, err := os.Stat(movePath("var/lib/rancher/k3s/server")); err == nil && !m.Started {
		return fmt.Errorf("%s has files of another cluster: use a new machine, or delete them first as docs/moving-the-management-server.md says",
			movePath("var/lib/rancher/k3s/server"))
	}
	dial := s.Dial
	if dial == nil {
		dial = net.DialTimeout
	}
	if conn, err := dial("tcp", net.JoinHostPort(m.Address, "443"), 5*time.Second); err == nil {
		_ = conn.Close()
		return fmt.Errorf("the old server still answers at %s. Two servers with the same state write over each other's copies in the bucket: "+
			"run `geass move export` there, which turns it off", m.Address)
	}
	fmt.Printf("  %s from %s, packed at %s\n", m.Host, m.Address, m.CreatedAt.Format(time.RFC3339))
	return nil
}

// readMoveManifest is the manifest on this machine, and false when there is none.
func readMoveManifest() (moveManifest, bool) {
	var m moveManifest
	raw, err := os.ReadFile(movePath(moveManifestFile))
	return m, err == nil && json.Unmarshal(raw, &m) == nil
}

// moveStarted says that an import got as far as K3s on this machine, and did not finish.
func moveStarted() bool {
	here, ok := readMoveManifest()
	return ok && here.Started
}

// startedHere says that the import was of this archive.
func startedHere(m *moveManifest) bool {
	here, ok := readMoveManifest()
	return ok && here.Started && here.CreatedAt.Equal(m.CreatedAt) && here.Node == m.Node
}

// MoveUnpack puts the state in place, and gives K3s the old node's name.
type MoveUnpack struct {
	Archive  string
	Manifest *moveManifest
}

func (s *MoveUnpack) Name() string { return "unpack the server's state" }

func (s *MoveUnpack) Run() error {
	if s.Manifest.Started {
		fmt.Println("  an earlier import started K3s on this state: going on with it")
		return nil
	}
	// The disk is mounted by now. One that an earlier cluster left still has its datastores.
	if err := checkCustomerDiskEmpty(); err != nil {
		return err
	}
	if err := s.Manifest.checkFits(s.Name()); err != nil {
		return err
	}
	if _, err := sh.run(s.Name(), commandOptions{}, "tar", "--extract", "--gzip", "--preserve-permissions", "--numeric-owner",
		"--file", s.Archive, "--directory", moveRoot); err != nil {
		return fmt.Errorf("unpack %s: %w. Delete the unpacked files before you try again, as docs/moving-the-management-server.md says", s.Archive, err)
	}
	if err := setCustomerLimits(s.Name(), s.Manifest.CustomerLimits); err != nil {
		return err
	}
	return setNodeName(s.Manifest.Node)
}

// setNodeName gives this machine the old node's name, which its volumes are bound to.
func setNodeName(node string) error {
	path := movePath("etc/rancher/k3s/config.yaml")
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read K3s's configuration: %w", err)
	}
	settings := map[string]any{}
	if err := yaml.Unmarshal(raw, &settings); err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	settings["node-name"] = node
	if raw, err = yaml.Marshal(settings); err != nil {
		return err
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// MoveStartK3s installs the old server's K3s and starts it on the state.
type MoveStartK3s struct {
	Manifest *moveManifest
	// Timeout is how long to wait for the API server and for containerd; 5 minutes when zero.
	Timeout time.Duration
	// detect is this machine's address on its own network; controlPlaneAddress when nil.
	detect func() (string, error)
}

func (s *MoveStartK3s) Name() string { return "start k3s on the state" }

func (s *MoveStartK3s) Run() error {
	if !s.Manifest.Started {
		if err := s.prepare(); err != nil {
			return err
		}
		s.Manifest.Started = true
		if err := writeMoveManifest(s.Manifest); err != nil {
			return err
		}
	}
	if err := s.start("start"); err != nil {
		return err
	}
	changed, err := s.readdressNode()
	if err != nil {
		return err
	}
	if changed {
		if err := s.start("restart"); err != nil {
			return err
		}
	}
	if err := waitForControlPlaneVersion(s.Name(), s.Manifest.K3sVersion, 10*time.Minute); err != nil {
		return err
	}
	// The state says that the node is ready, which was true on the old machine. The images need the containerd of this one.
	if err := s.retry(func() error {
		_, err := sh.run(s.Name(), commandOptions{}, "k3s", "ctr", "version")
		return err
	}); err != nil {
		return fmt.Errorf("containerd did not start: %w", err)
	}
	return nil
}

func (s *MoveStartK3s) start(action string) error {
	if _, err := sh.run(s.Name(), commandOptions{echoStderr: true}, "systemctl", action, "k3s"); err != nil {
		return fmt.Errorf("%s K3s: %w. See `journalctl -u k3s`", action, err)
	}
	return nil
}

// retry runs do until it succeeds or the time is over.
func (s *MoveStartK3s) retry(do func() error) error {
	timeout := s.Timeout
	if timeout == 0 {
		timeout = 5 * time.Minute
	}
	for deadline := time.Now().Add(timeout); ; time.Sleep(pollInterval) {
		if err := do(); err == nil || !time.Now().Before(deadline) {
			return err
		}
	}
}

// readdressNode writes this machine's address in the Node object, and says whether it was another one. K3s then has to
// start again. K3s's network policy controller looks for the address of the Node object on this machine when it starts, and
// ends K3s a few seconds later when it is not there. That is before K3s replaces the address, so K3s would start and end for
// ever.
func (s *MoveStartK3s) readdressNode() (changed bool, err error) {
	detect := s.detect
	if detect == nil {
		detect = controlPlaneAddress
	}
	own, err := detect()
	if err != nil {
		return false, fmt.Errorf("find this machine's own address: %w", err)
	}
	patch, err := json.Marshal(map[string]any{"status": map[string]any{"addresses": []map[string]string{
		{"type": "InternalIP", "address": own}, {"type": "Hostname", "address": s.Manifest.Node},
	}}})
	if err != nil {
		return false, err
	}
	// The API server answers for some seconds of each start, so this can need more than one try.
	if err := s.retry(func() error {
		out, err := kubectl(s.Name(), nil, "get", "node", s.Manifest.Node, "-o", `jsonpath={.status.addresses[?(@.type=="InternalIP")].address}`)
		if err != nil || strings.TrimSpace(string(out)) == own {
			return err
		}
		if _, err := kubectl(s.Name(), nil, "patch", "node", s.Manifest.Node, "--subresource=status", "--type", "merge", "-p", string(patch)); err != nil {
			return err
		}
		changed = true
		return nil
	}); err != nil {
		return false, fmt.Errorf("give the node its new address: %w", err)
	}
	return changed, nil
}

// prepare installs K3s and makes this machine the only member of the cluster's etcd.
func (s *MoveStartK3s) prepare() error {
	if err := installStoppedK3s(s.Name(), s.Manifest.K3sVersion); err != nil {
		return err
	}
	if k3sUsesEtcd() {
		// etcd knows its member by the old machine's address. K3s makes this machine the only member, and keeps the data. It
		// refuses a second reset while the flag of an earlier one, which came with the state, is there.
		if err := os.Remove(movePath("var/lib/rancher/k3s/server/db/reset-flag")); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if _, err := sh.run(s.Name(), commandOptions{}, "k3s", "server", "--cluster-reset"); err != nil {
			return fmt.Errorf("make this machine the member of the cluster's etcd: %w", err)
		}
	}
	return nil
}

// installStoppedK3s installs K3s and does not start it.
func installStoppedK3s(step, version string) error {
	script, err := sh.run(step, commandOptions{}, "curl", "-sfL", "https://get.k3s.io")
	if err != nil {
		return fmt.Errorf("download the K3s installer: %w", err)
	}
	env, envLog := k3sInstallEnv(environWithout(os.Environ(), "INSTALL_K3S_SKIP_START"), version)
	if _, err := sh.run(step, commandOptions{
		env: append(env, "INSTALL_K3S_SKIP_START=true"), envLog: append(envLog, "INSTALL_K3S_SKIP_START=true"),
		stdin: bytes.NewReader(script), echoStdout: true, echoStderr: true,
	}, "sh", "-s", "-"); err != nil {
		return fmt.Errorf("run the K3s installer: %w", err)
	}
	return nil
}

// MoveAddress replaces the old machine's address where Geass keeps it.
type MoveAddress struct {
	Address string
	// detect is this machine's address on its own network; controlPlaneAddress when nil.
	detect func() (string, error)
}

func (s *MoveAddress) Name() string { return "give the cluster its new address" }

func (s *MoveAddress) Run() error {
	merge := func(patch map[string]any, args ...string) error {
		raw, err := json.Marshal(patch)
		if err != nil {
			return err
		}
		return kubectlEcho(s.Name(), nil, append(append([]string{"patch"}, args...), "--type", "merge", "-p", string(raw))...)
	}
	// New control planes get their address from here.
	if err := merge(map[string]any{"stringData": map[string]string{"address": s.Address}},
		"-n", controlPlaneHostNamespace, "secret", consoleSecret); err != nil {
		return err
	}
	planes, err := readControlPlanes(s.Name())
	if err != nil {
		return err
	}
	for _, cp := range planes {
		if err := merge(map[string]any{"spec": map[string]any{"address": s.Address}},
			"-n", cp.Metadata.Namespace, controlPlaneCRD, cp.Metadata.Name); err != nil {
			return err
		}
	}
	detect := s.detect
	if detect == nil {
		detect = controlPlaneAddress
	}
	own, err := detect()
	if err != nil {
		return fmt.Errorf("find this machine's own address: %w", err)
	}
	return merge(map[string]any{"spec": map[string]any{"serverURL": serverURLFor(own)}}, "-n", geassNamespace, geassClusterCRD, "default")
}

// MoveAuthImage gives K3s the image of the sign-up service, which is in no registry.
type MoveAuthImage struct{}

func (s *MoveAuthImage) Name() string { return "import the sign-up service's image" }

func (s *MoveAuthImage) Run() error { return importAuthImage(s.Name()) }

// MoveReady waits until every customer's control plane is ready on this machine.
type MoveReady struct {
	// Timeout is how long to wait; 15 minutes when zero.
	Timeout time.Duration
	// Manifest names the control planes that a rebuild holds back. It can be nil.
	Manifest *moveManifest
}

func (s *MoveReady) Name() string { return "wait for the customers' control planes" }

func (s *MoveReady) Run() error {
	timeout := s.Timeout
	if timeout == 0 {
		timeout = 15 * time.Minute
	}
	deadline := time.Now().Add(timeout)
	for {
		planes, err := readControlPlanes(s.Name())
		var waiting []string
		for _, cp := range planes {
			if s.Manifest != nil && slices.Contains(s.Manifest.Held, cp.Metadata.Namespace+"/"+cp.Metadata.Name) {
				continue
			}
			if message := cp.notReady(); message != "" {
				waiting = append(waiting, cp.Metadata.Name+" ("+message+")")
			}
		}
		if err == nil && len(waiting) == 0 {
			fmt.Printf("  %d control planes are ready\n", len(planes))
			return nil
		}
		if !time.Now().Before(deadline) {
			if err != nil {
				return err
			}
			return fmt.Errorf("these control planes were not ready within %s: %s", timeout, strings.Join(waiting, ", "))
		}
		fmt.Printf("  waiting for %d of %d control planes...\n", len(waiting), len(planes))
		time.Sleep(pollInterval)
	}
}

// notReady is why the control plane is not ready with its present spec, or "" when it is. One that is paused is as it
// should be.
func (cp controlPlane) notReady() string {
	if cp.Status.ObservedGeneration < cp.Metadata.Generation {
		return "not looked at yet"
	}
	for _, c := range cp.Status.Conditions {
		if c.Type == "Ready" {
			if c.Status == "True" || cp.Spec.Paused {
				return ""
			}
			return cmp.Or(c.Message, "not ready")
		}
	}
	return "no Ready condition"
}

// MoveDone ends the import.
type MoveDone struct {
	Manifest *moveManifest
}

func (s *MoveDone) Name() string { return "finish the move" }

func (s *MoveDone) Run() error {
	if err := os.Remove(movePath(moveManifestFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	fmt.Printf("  This machine is now the management server of %s. Never start the server at %s again: it would write to the same bucket.\n",
		s.Manifest.Host, s.Manifest.Address)
	return nil
}
