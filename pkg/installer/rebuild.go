package installer

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/api/resource"
	"sigs.k8s.io/yaml"

	geassv1alpha1 "github.com/degoke/geass/api/v1alpha1"
	"github.com/degoke/geass/pkg/cloud"
	"github.com/degoke/geass/pkg/platform"
	"github.com/degoke/geass/pkg/release"
)

// A rebuild makes a management server again when its machine is lost, from the bucket, the bucket's key, and the server
// token (docs/rebuilding-the-management-server.md). The etcd snapshot has every object, and no volume has its files. K3s
// starts two times. The first time it runs no pods, so that the state can be made right for this machine before anything
// uses it. From the second start on, a rebuild is a move that was imported.

const (
	serverTokenFileEnv = "GEASS_SERVER_TOKEN_FILE"

	restoreDropInFile = "90-geass-restore.yaml"
	noAgentDropInFile = "99-geass-no-agent.yaml"

	cnpgClusterCRD          = "clusters.postgresql.cnpg.io"
	cnpgScheduledBackupCRD  = "scheduledbackups.postgresql.cnpg.io"
	databaseCRD             = "geassdatabases.geass.geass.dev"
	backupArchiveCRD        = "geassbackuparchives.geass.geass.dev"
	wrongServerTokenMessage = "encrypted with different token"
)

// serverToken is the form of the token file of a K3s server: the hash of its CA, and a password.
var serverToken = regexp.MustCompile(`^K10[0-9a-f]{64}::server:\S+$`)

// RebuildOptions are what `rebuild` was given.
type RebuildOptions struct {
	// Asked says that the command was used.
	Asked bool
	// Token is the lost server's token, from the file in GEASS_SERVER_TOKEN_FILE.
	Token string
	// Snapshot is the name of the copy to restore; the newest one when empty.
	Snapshot string
}

// checkRebuild reads the token, and refuses a rebuild that misses something or comes with another command.
func (o *Options) checkRebuild(getenv func(string) string) error {
	if !o.Rebuild.Asked {
		if o.Rebuild.Snapshot != "" {
			return errors.New("--snapshot is for rebuild")
		}
		return nil
	}
	if o.Mode != ModeRebuild || o.Move.Archive != "" || o.JoinServer != "" || o.EtcdSnapshots.Action != "" || o.Management.Enable {
		return errors.New("rebuild only builds a lost management server again, and cannot be combined with other commands")
	}
	if ip := net.ParseIP(o.Move.Address); ip == nil || ip.To4() == nil {
		return errors.New("rebuild needs --address: this machine's public IPv4 address, which the domain points at")
	}
	if o.EtcdSnapshots.Destination == nil {
		return errors.New("rebuild needs the bucket of the lost server: set GEASS_ETCD_SNAPSHOTS_BUCKET, _REGION, _ACCESS_KEY and _SECRET_KEY")
	}
	file := strings.TrimSpace(getenv(serverTokenFileEnv))
	if file == "" {
		return errors.New("rebuild needs the lost server's token: put it in a file that only root can read, and name the file in " + serverTokenFileEnv)
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return fmt.Errorf("read %s: %w", serverTokenFileEnv, err)
	}
	if o.Rebuild.Token = strings.TrimSpace(string(raw)); !serverToken.MatchString(o.Rebuild.Token) {
		return fmt.Errorf("%s has no server token. A server token starts with K10 and has ::server: in it. "+
			"It is all of /var/lib/rancher/k3s/server/token on the lost server", file)
	}
	return nil
}

// rebuildBegun says that a rebuild put its state on this machine, and did not finish.
func rebuildBegun() bool {
	here, ok := readMoveManifest()
	return ok && here.Rebuild
}

// RebuildSteps build a management server again on a machine that has no K3s.
func RebuildSteps(opts Options) []Step {
	version := opts.K3sVersion
	if version == "" {
		version = release.DefaultK3s
	}
	manifest := &moveManifest{Rebuild: true, K3sVersion: version, Arch: runtime.GOARCH}
	bucket := newRebuildBucket(opts.EtcdSnapshots.Destination)
	return []Step{
		&SystemChecks{K3sVersion: version, AllowUntestedK3s: opts.Upgrade.AllowUntestedK3s},
		&RebuildCheck{Snapshot: opts.Rebuild.Snapshot, Bucket: bucket, Manifest: manifest},
		&FirewallSetup{},
		&NodePrerequisites{},
		&ManagementSysctl{},
		&CustomerDisk{},
		&RebuildRestore{Token: opts.Rebuild.Token, Bucket: bucket, Manifest: manifest},
		&RebuildState{Address: opts.Move.Address, Bucket: bucket, Manifest: manifest},
		&MoveStartK3s{Manifest: manifest},
		&MoveAddress{Address: opts.Move.Address},
		&ImageImport{},
		&MoveAuthImage{},
		&MoveReady{Manifest: manifest},
		&RebuildSignUp{},
		&TakeFirstEtcdSnapshot{},
		&RebuildSummary{Manifest: manifest},
		&MoveDone{Manifest: manifest},
	}
}

// ---- the bucket ---------------------------------------------------------------------------------------------------------

type objectLister interface {
	ListObjects(bucket, prefix string) ([]cloud.S3Object, error)
}

// rebuildBucket is where the lost server kept its copies.
type rebuildBucket struct {
	EtcdSnapshotsDestination
	folder string
	s3     objectLister
}

func newRebuildBucket(d *EtcdSnapshotsDestination) *rebuildBucket {
	spec := &geassv1alpha1.GeassClusterEtcdSnapshotsSpec{Bucket: d.Bucket, Region: d.Region, Endpoint: d.Endpoint, Folder: d.Folder, Insecure: d.Insecure}
	client := &cloud.AWSClient{HTTP: &http.Client{Timeout: time.Minute}, AccessKey: d.AccessKey, SecretKey: d.SecretKey, Region: d.Region}
	if !platform.EtcdSnapshotsIsAWS(spec) {
		client.Endpoint = "https://" + d.Endpoint
		if d.Insecure {
			client.Endpoint = "http://" + d.Endpoint
		}
	}
	return &rebuildBucket{EtcdSnapshotsDestination: *d, folder: platform.EtcdSnapshotsFolder(spec), s3: client}
}

// snapshot is the named copy of the cluster's state, or the newest one when the name is empty.
func (b *rebuildBucket) snapshot(name string) (cloud.S3Object, error) {
	objects, err := b.s3.ListObjects(b.Bucket, b.folder)
	if err != nil {
		return cloud.S3Object{}, fmt.Errorf("read the bucket %s: %w", b.Bucket, err)
	}
	var found cloud.S3Object
	for _, object := range objects {
		object.Key = strings.TrimPrefix(object.Key, b.folder+"/")
		// K3s keeps notes about its snapshots in a folder beside them.
		if object.Key == "" || strings.Contains(object.Key, "/") || name != "" && object.Key != name {
			continue
		}
		if found.Key == "" || object.LastModified.After(found.LastModified) {
			found = object
		}
	}
	if found.Key == "" {
		return found, fmt.Errorf("the bucket %s has no copy %s in the folder %s", b.Bucket, orWord(name, "of a cluster"), b.folder)
	}
	return found, nil
}

// datastores are the control planes that have a copy of their datastore, each as <namespace>/<name>-<UID>.
func (b *rebuildBucket) datastores() (map[string]bool, error) {
	prefix := b.folder + "-control-planes"
	objects, err := b.s3.ListObjects(b.Bucket, prefix)
	if err != nil {
		return nil, fmt.Errorf("read the copies of customers' datastores: %w", err)
	}
	found := map[string]bool{}
	for _, object := range objects {
		if parts := strings.SplitN(strings.TrimPrefix(object.Key, prefix+"/"), "/", 3); len(parts) == 3 {
			found[parts[0]+"/"+parts[1]] = true
		}
	}
	return found, nil
}

// ---- before K3s ---------------------------------------------------------------------------------------------------------

// RebuildCheck finds the copy to restore. It removes the state of a rebuild that stopped before anything could use it.
type RebuildCheck struct {
	Snapshot string
	Bucket   *rebuildBucket
	Manifest *moveManifest
}

func (s *RebuildCheck) Name() string { return "find the copy of the lost server" }

func (s *RebuildCheck) Run() error {
	here, ok := readMoveManifest()
	begun := ok && here.Rebuild
	if begun && here.Started {
		*s.Manifest = here
		fmt.Printf("  an earlier rebuild started K3s on %s: going on with it\n", here.Snapshot)
		return nil
	}
	if _, err := os.Stat(movePath("var/lib/rancher/k3s/server")); err == nil {
		if !begun {
			return fmt.Errorf("%s has files of another cluster: use a new machine", movePath("var/lib/rancher/k3s/server"))
		}
		if err := s.startAgain(); err != nil {
			return err
		}
	}
	if err := checkCustomerDiskEmpty(); err != nil {
		return err
	}
	snapshot, err := s.Bucket.snapshot(s.Snapshot)
	if err != nil {
		return err
	}
	s.Manifest.Snapshot, s.Manifest.CreatedAt = snapshot.Key, snapshot.LastModified.UTC()
	fmt.Printf("  %s, written at %s, %s ago. The management server's own changes after that time are lost.\n",
		snapshot.Key, s.Manifest.CreatedAt.Format(time.RFC3339), time.Since(snapshot.LastModified).Round(time.Minute))
	return nil
}

// startAgain removes what an earlier rebuild restored. No pod has run on it, so the folders of the volumes are empty.
func (s *RebuildCheck) startAgain() error {
	fmt.Println("  an earlier rebuild stopped before the server ran: starting again")
	if _, err := sh.run(s.Name(), commandOptions{}, "systemctl", "stop", "k3s"); err != nil {
		return err
	}
	folders, err := customerFolders()
	if err != nil {
		return err
	}
	for _, folder := range folders {
		// This fails when a folder is not empty.
		if err := os.Remove(filepath.Join(customerDiskPath(), folder)); err != nil {
			return err
		}
	}
	return os.RemoveAll(movePath("var/lib/rancher/k3s/server"))
}

// RebuildRestore restores the copy, and starts K3s on it without running a pod.
type RebuildRestore struct {
	Token    string
	Bucket   *rebuildBucket
	Manifest *moveManifest
}

func (s *RebuildRestore) Name() string { return "restore the lost server's state" }

func (s *RebuildRestore) Run() error {
	if s.Manifest.Started {
		return nil
	}
	if err := mkdirAll(movePath("etc/rancher"), 0o755); err != nil {
		return err
	}
	if err := writeMoveManifest(s.Manifest); err != nil {
		return err
	}
	if err := installStoppedK3s(s.Name(), s.Manifest.K3sVersion); err != nil {
		return err
	}
	if err := mkdirAll(movePath("etc/rancher/k3s"), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(movePath("etc/rancher/k3s/config.yaml"), []byte(Network{}.ServerConfig()), 0o600); err != nil {
		return fmt.Errorf("write K3s's configuration: %w", err)
	}
	if err := writeEtcdDatastoreDropIn(s.Name()); err != nil {
		return err
	}
	if err := s.reset(); err != nil {
		return err
	}
	if err := writeK3sDropIn(noAgentDropInFile, map[string]any{"disable-agent": true}); err != nil {
		return err
	}
	if _, err := sh.run(s.Name(), commandOptions{echoStderr: true}, "systemctl", "start", "k3s"); err != nil {
		return fmt.Errorf("start K3s: %w. See `journalctl -u k3s`", err)
	}
	return waitForK3sAPI(s.Name())
}

// reset downloads the copy and makes this machine the only member of its etcd. The keys are in a file that is there for
// this one run, because the process list shows a command's arguments.
func (s *RebuildRestore) reset() error {
	b := s.Bucket
	settings := map[string]any{
		"etcd-s3": true, "etcd-s3-bucket": b.Bucket, "etcd-s3-folder": b.folder,
		"etcd-s3-access-key": b.AccessKey, "etcd-s3-secret-key": b.SecretKey, "token": s.Token,
	}
	if b.Region != "" {
		settings["etcd-s3-region"] = b.Region
	}
	if b.Endpoint != "" {
		settings["etcd-s3-endpoint"] = b.Endpoint
	}
	if b.Insecure {
		settings["etcd-s3-insecure"] = true
	}
	if err := writeK3sDropIn(restoreDropInFile, settings); err != nil {
		return err
	}
	defer func() { _ = os.Remove(filepath.Join(k3sConfigDropInDir, restoreDropInFile)) }()
	_, err := sh.run(s.Name(), commandOptions{}, "k3s", "server", "--cluster-reset", "--cluster-reset-restore-path="+s.Manifest.Snapshot)
	switch {
	case err == nil:
		return nil
	case strings.Contains(err.Error(), wrongServerTokenMessage):
		return fmt.Errorf("the token in %s is not the token of the lost server, so its copy cannot be read", serverTokenFileEnv)
	}
	return fmt.Errorf("restore %s: %s", s.Manifest.Snapshot, k3sErrors(err))
}

// k3sErrors keeps K3s's own errors of a failed command. etcd writes hundreds of lines around them, which are in the log.
func k3sErrors(err error) string {
	var found []string
	for line := range strings.Lines(err.Error()) {
		if strings.Contains(line, "level=error") || strings.Contains(line, "level=fatal") {
			found = append(found, strings.TrimSpace(line))
		}
	}
	return cmp.Or(strings.Join(found, "\n"), err.Error())
}

func writeK3sDropIn(name string, settings map[string]any) error {
	raw, err := yaml.Marshal(settings)
	if err != nil {
		return err
	}
	if err := mkdirAll(k3sConfigDropInDir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(k3sConfigDropInDir, name), raw, 0o600); err != nil {
		return fmt.Errorf("write K3s's configuration: %w", err)
	}
	return nil
}

// ---- the state, before a pod runs ---------------------------------------------------------------------------------------

// RebuildState makes the restored state right for this machine while K3s runs no pods: neither the operator nor a
// customer's K3s server sees it before.
type RebuildState struct {
	Address  string
	Bucket   *rebuildBucket
	Manifest *moveManifest
	// Dial is how the old server is tried; net.DialTimeout when nil.
	Dial func(network, address string, timeout time.Duration) (net.Conn, error)
	// detect is this machine's address on its own network; controlPlaneAddress when nil.
	detect func() (string, error)
	now    func() time.Time
}

func (s *RebuildState) Name() string { return "prepare the state for this machine" }

func (s *RebuildState) Run() error {
	if s.Manifest.Started {
		return nil
	}
	if err := s.checkState(); err != nil {
		return err
	}
	planes, err := readControlPlanes(s.Name())
	if err != nil {
		return err
	}
	if err := s.compareCopies(planes); err != nil {
		return err
	}
	if err := s.restoreSignUp(); err != nil {
		return err
	}
	if err := s.makeVolumes(); err != nil {
		return err
	}
	for _, cp := range planes {
		// The conditions are of the lost server.
		if _, err := kubectl(s.Name(), nil, "-n", cp.Metadata.Namespace, "patch", controlPlaneCRD, cp.Metadata.Name,
			"--subresource=status", "--type", "merge", "-p", `{"status":{"conditions":[]}}`); err != nil {
			return err
		}
	}
	// This machine registers under the old name with a password of its own.
	if _, err := kubectl(s.Name(), nil, "-n", "kube-system", "delete", "secret",
		strings.ToLower(s.Manifest.Node)+".node-password.k3s", "--ignore-not-found"); err != nil {
		return err
	}
	if _, err := (&MoveStartK3s{Manifest: s.Manifest, detect: s.detect}).readdressNode(); err != nil {
		return err
	}
	return s.finish()
}

// checkState refuses a state that this machine cannot run, and a server that is not lost.
func (s *RebuildState) checkState() error {
	state, err := InspectCluster(s.Name())
	if err != nil {
		return err
	}
	nodes, err := readNodes(s.Name())
	if err != nil {
		return err
	}
	if len(nodes) != 1 {
		return fmt.Errorf("the lost cluster had %d nodes, and only a management server with one node can be built again", len(nodes))
	}
	m := s.Manifest
	m.Node = nodes[0].Name
	m.Host = secretValue(s.Name(), controlPlaneHostNamespace, consoleSecret, "host")
	m.Address = secretValue(s.Name(), controlPlaneHostNamespace, consoleSecret, "address")
	if m.Host == "" || m.Address == "" {
		return errors.New("the copy has no console, so it is not of a management server, or it is from before the install ended. " +
			"Name a newer copy with --snapshot")
	}
	if strings.HasSuffix(m.Host, ".sslip.io") && m.Address != s.Address {
		return fmt.Errorf("the console was at %s, which has the lost server's IP address in its name. Only a machine with that address can replace it", m.Host)
	}
	if m.Address != s.Address {
		if err := checkMovableControlPlanes(s.Name()); err != nil {
			return err
		}
		dial := s.Dial
		if dial == nil {
			dial = net.DialTimeout
		}
		if conn, err := dial("tcp", net.JoinHostPort(m.Address, "443"), 5*time.Second); err == nil {
			_ = conn.Close()
			return fmt.Errorf("the old server still answers at %s, so it is not lost. Two servers with the same state write over each other's copies "+
				"in the bucket: move it (docs/moving-the-management-server.md), or turn it off for good and run this again", m.Address)
		}
	}
	if m.Release = state.RecordedRelease(); m.Release != release.Version {
		return fmt.Errorf("the lost server ran Geass %s and this installer is %s: run this again with the installer of %s, and update after the rebuild",
			orUnknown(m.Release), release.Version, orUnknown(m.Release))
	}
	if nodes[0].Version != m.K3sVersion {
		return fmt.Errorf("the lost server ran K3s %s and this rebuild uses %s: run this again with --k3s-version %s", nodes[0].Version, m.K3sVersion, nodes[0].Version)
	}
	return nil
}

func (cp controlPlane) copyName() string {
	return cp.Metadata.Namespace + "/" + cp.Metadata.Name + "-" + cp.Metadata.UID
}

// compareCopies finds the control planes that would start empty, and the copies that no control plane in the snapshot has.
func (s *RebuildState) compareCopies(planes []controlPlane) error {
	copies, err := s.Bucket.datastores()
	if err != nil {
		return err
	}
	s.Manifest.Held, s.Manifest.Lost = nil, nil
	for _, cp := range planes {
		if len(cp.Spec.Datastore) == 0 && !copies[cp.copyName()] {
			s.Manifest.Held = append(s.Manifest.Held, cp.Metadata.Namespace+"/"+cp.Metadata.Name)
		}
		delete(copies, cp.copyName())
	}
	for name := range copies {
		s.Manifest.Lost = append(s.Manifest.Lost, name)
	}
	slices.Sort(s.Manifest.Lost)
	return nil
}

// restoreSignUp makes the operator build the sign-up database again from its backups when it starts. The operator reads
// restoreFrom only when there is no Postgres cluster. The new cluster needs an archive of its own, because PostgreSQL
// does not write its log where another cluster did, so the present archive is retired.
func (s *RebuildState) restoreSignUp() error {
	var db struct {
		Metadata struct {
			UID string `json:"uid"`
		} `json:"metadata"`
	}
	out, err := kubectl(s.Name(), nil, "-n", geassNamespace, "get", databaseCRD, authDatabase, "-o", "json")
	if err == nil {
		err = json.Unmarshal(out, &db)
	}
	if err != nil {
		return fmt.Errorf("read the sign-up database: %w", err)
	}
	items, _, err := kubeGetList(s.Name(), backupArchiveCRD, "-n", geassNamespace)
	if err != nil {
		return err
	}
	var name string
	for _, raw := range items {
		var archive geassv1alpha1.GeassBackupArchive
		if err := json.Unmarshal(raw, &archive); err != nil {
			return fmt.Errorf("read a GeassBackupArchive: %w", err)
		}
		if archive.Spec.Database == authDatabase && archive.Spec.DatabaseUID == db.Metadata.UID && archive.Spec.DeleteAfter == nil &&
			len(archive.Status.RestorePoints) > 0 {
			name = archive.Name
		}
	}
	if name == "" {
		return errors.New("the copy has no backup of the sign-up database, so nobody could sign in. Name a newer copy with --snapshot")
	}

	now := time.Now
	if s.now != nil {
		now = s.now
	}
	for _, args := range [][]string{
		{"-n", geassNamespace, "patch", databaseCRD, authDatabase, "--type", "merge", "-p",
			fmt.Sprintf(`{"spec":{"restoreFrom":{"archive":%q,"restorePoint":null,"time":null}}}`, name)},
		{"-n", geassNamespace, "patch", backupArchiveCRD, name, "--type", "merge", "-p",
			fmt.Sprintf(`{"spec":{"deleteAfter":%q}}`, platform.BackupDeleteAfter(now()).UTC().Format(time.RFC3339))},
		// The operator makes the schedule again, which takes a first backup immediately.
		{"-n", authNamespace, "delete", cnpgScheduledBackupCRD, authDatabase, "--ignore-not-found"},
		{"-n", authNamespace, "delete", cnpgClusterCRD, authDatabase, "--ignore-not-found"},
		{"-n", authNamespace, "delete", "pods", "-l", "cnpg.io/cluster=" + authDatabase, "--force", "--grace-period=0"},
		{"-n", authNamespace, "delete", "persistentvolumeclaims", "-l", "cnpg.io/cluster=" + authDatabase, "--timeout=2m"},
	} {
		if _, err := kubectl(s.Name(), nil, args...); err != nil {
			return fmt.Errorf("prepare the sign-up database: %w", err)
		}
	}
	return nil
}

// makeVolumes makes the folder of each volume, empty, and gives those on the customers' disk their limit. K3s makes no
// folder for a volume that exists. A control plane that has no copy gets none, so that it waits and does not start empty:
// the customer's servers would then remove the customer's apps.
func (s *RebuildState) makeVolumes() error {
	items, _, err := kubeGetList(s.Name(), "persistentvolumes")
	if err != nil {
		return err
	}
	limits := map[string]int64{}
	for _, raw := range items {
		var pv struct {
			Spec struct {
				Capacity struct {
					Storage resource.Quantity `json:"storage"`
				} `json:"capacity"`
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
		held := slices.ContainsFunc(s.Manifest.Held, func(plane string) bool {
			namespace, name, _ := strings.Cut(plane, "/")
			return claim == namespace+"/data-"+name+"-0"
		})
		switch {
		case source != nil && strings.HasPrefix(source.Path, k3sStorageDir+"/"):
			if held {
				return fmt.Errorf("the bucket has no copy of the datastore of %s, which would start empty. Name another copy with --snapshot", claim)
			}
			// The mode that the provisioner gives a volume: databases do not run as root.
			path := movePath(strings.TrimPrefix(source.Path, "/"))
			if err := mkdirAll(path, 0o777); err != nil {
				return err
			}
			if err := os.Chmod(path, 0o777); err != nil {
				return err
			}
		case source != nil && strings.HasPrefix(source.Path, customerDiskDir+"/"):
			if held {
				continue
			}
			if err := mkdirAll(movePath(strings.TrimPrefix(source.Path, "/")), 0o700); err != nil {
				return err
			}
			limits[filepath.Base(source.Path)] = pv.Spec.Capacity.Storage.Value() / 1024
		default:
			return fmt.Errorf("the volume of %s was not on the lost server's own disk, and a rebuild cannot make it", claim)
		}
	}
	return setCustomerLimits(s.Name(), limits)
}

// finish stops K3s, and lets its next start run pods. From then on customers' servers can connect, so a rebuild that is run
// again goes on with this state.
func (s *RebuildState) finish() error {
	if _, err := sh.run(s.Name(), commandOptions{}, "systemctl", "stop", "k3s"); err != nil {
		return err
	}
	if err := setNodeName(s.Manifest.Node); err != nil {
		return err
	}
	if err := writeEtcdSnapshotsDropIn(s.Name()); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(k3sConfigDropInDir, noAgentDropInFile)); err != nil {
		return err
	}
	s.Manifest.Started = true
	return writeMoveManifest(s.Manifest)
}

// ---- after K3s runs -----------------------------------------------------------------------------------------------------

// RebuildSignUp waits until the sign-up database is restored and the sign-up service answers.
type RebuildSignUp struct {
	// Timeout is how long to wait; 15 minutes when zero.
	Timeout time.Duration
}

func (s *RebuildSignUp) Name() string { return "restore the sign-up database" }

func (s *RebuildSignUp) Run() error {
	timeout := s.Timeout
	if timeout == 0 {
		timeout = 15 * time.Minute
	}
	for deadline := time.Now().Add(timeout); ; time.Sleep(pollInterval) {
		out, err := kubectl(s.Name(), nil, "-n", authNamespace, "get", cnpgClusterCRD, authDatabase, "--ignore-not-found",
			"-o", "jsonpath={.status.readyInstances}")
		if ready := strings.TrimSpace(string(out)); err == nil && ready != "" && ready != "0" {
			break
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("the sign-up database was not restored within %s. Look at its pods with `k3s kubectl -n %s get pods`, and run this again", timeout, authNamespace)
		}
		fmt.Println("  waiting for the sign-up database...")
	}
	_, err := kubectl(s.Name(), nil, "-n", authNamespace, "rollout", "status", "deployment/"+authApp, "--timeout=5m")
	return err
}

// RebuildSummary says which customers an operator has to look after.
type RebuildSummary struct {
	Manifest *moveManifest
}

func (s *RebuildSummary) Name() string { return "look for customers that are not back" }

func (s *RebuildSummary) Run() error {
	for _, name := range s.Manifest.Held {
		fmt.Printf("  %s has no copy of its datastore, and does not start. See docs/rebuilding-the-management-server.md\n", name)
	}
	for _, name := range s.Manifest.Lost {
		fmt.Printf("  %s was made after the restored copy, and is not back. See docs/rebuilding-the-management-server.md\n", name)
	}
	if len(s.Manifest.Held)+len(s.Manifest.Lost) == 0 {
		fmt.Println("  every control plane in the bucket is back")
	}
	return nil
}
