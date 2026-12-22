package installer

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// A new cluster keeps its state in SQLite, which K3s uses unless told otherwise and which needs far less memory than
// etcd. Two things need etcd: snapshots sent to S3, and a second control plane server. K3s moves SQLite's data into etcd
// when it starts with cluster-init, so the drop-in below is written when one of them is asked for, and never removed.

const (
	etcdDatastoreDropInFile = "40-geass-etcd.yaml"

	// EtcdCommand is the word of `etcd enable`.
	EtcdCommand = "etcd"
	// EtcdEnable is the one thing `etcd` does.
	EtcdEnable = "enable"

	etcdDatastoreDropIn = "# Written by the Geass installer. K3s keeps the cluster's state in its embedded etcd.\ncluster-init: true\n"
)

// Where K3s keeps a SQLite datastore. A variable, so that tests can point it at a directory of their own.
var k3sSQLiteDBPath = "/var/lib/rancher/k3s/server/db/state.db"

func etcdDatastoreDropInPath() string {
	return filepath.Join(k3sConfigDropInDir, etcdDatastoreDropInFile)
}

// k3sUsesEtcd reports whether K3s on this machine keeps its state in its embedded etcd.
func k3sUsesEtcd() bool {
	_, err := os.Stat(k3sEtcdDataDirPath)
	return err == nil
}

// canMoveToEtcd refuses a K3s that keeps its state in an external datastore, which K3s cannot move into etcd.
func canMoveToEtcd() error {
	if _, err := os.Stat(k3sSQLiteDBPath); err != nil {
		return fmt.Errorf("K3s keeps its state neither in etcd nor in SQLite (%s is not here), so it most likely uses an external "+
			"datastore, which K3s cannot move into etcd", k3sSQLiteDBPath)
	}
	return nil
}

func writeEtcdDatastoreDropIn(step string) error {
	path := etcdDatastoreDropInPath()
	if err := mkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(etcdDatastoreDropIn), 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	Logf(step, "Wrote %s", path)
	return nil
}

// SwitchToEtcd moves the cluster's state from SQLite into etcd, so that a second server can join or snapshots can be
// sent to S3. K3s is restarted, which takes the API server away for a minute. Running containers are not stopped.
type SwitchToEtcd struct{}

func (s *SwitchToEtcd) Name() string { return "move the cluster's state to etcd" }

func (s *SwitchToEtcd) Run() error {
	if k3sUsesEtcd() {
		fmt.Println("  K3s on this server already keeps the cluster's state in etcd")
		return nil
	}
	if err := canMoveToEtcd(); err != nil {
		return err
	}
	if err := writeEtcdDatastoreDropIn(s.Name()); err != nil {
		return err
	}
	if err := restartK3sServer(s.Name()); err != nil {
		return err
	}
	if !k3sUsesEtcd() {
		return fmt.Errorf("K3s restarted but %s is not there, so it did not move to etcd. See `journalctl -u k3s`", k3sEtcdDataDirPath)
	}
	fmt.Println("  the cluster's state is now in etcd. Another server can join once TCP 2379 and 2380 are open between the servers")
	return nil
}

// EtcdSteps is what `etcd enable` does on the first server.
func EtcdSteps() []Step {
	return []Step{&EtcdHostCheck{}, &SwitchToEtcd{}}
}

// EtcdHostCheck refuses a worker, which has no datastore of its own.
type EtcdHostCheck struct{}

func (s *EtcdHostCheck) Name() string { return "check that this is a control plane server" }

func (s *EtcdHostCheck) Run() error {
	if _, err := os.Stat("/etc/systemd/system/k3s-agent.service"); err == nil {
		return errors.New("this machine is a worker, which has no datastore of its own. Run this on the first server")
	}
	return nil
}

// copySQLiteDatastore copies K3s's SQLite files to dir, as name-<time>.db and the files that go with it. K3s is stopped
// while they are copied, so that the copy is whole, and started again. Running containers are not stopped.
func copySQLiteDatastore(step, dir, name string) (string, error) {
	if _, err := os.Stat(k3sSQLiteDBPath); err != nil {
		return "", fmt.Errorf("K3s keeps its state neither in etcd nor in %s, so there is nothing this step knows how to copy", k3sSQLiteDBPath)
	}
	fmt.Println("  stopping K3s to copy its database: the API server is away for a minute, and running workloads are not stopped")
	if _, err := sh.run(step, commandOptions{echoStderr: true}, "systemctl", "stop", "k3s"); err != nil {
		return "", fmt.Errorf("stop K3s: %w", err)
	}
	target := filepath.Join(dir, fmt.Sprintf("%s-%d.db", name, time.Now().Unix()))
	copyErr := copyDatastoreFiles(target)
	if _, err := sh.run(step, commandOptions{echoStderr: true}, "systemctl", "start", "k3s"); err != nil {
		return "", fmt.Errorf("start K3s again: %w. Start it with `systemctl start k3s`", err)
	}
	if copyErr != nil {
		return "", copyErr
	}
	if err := waitForK3sAPI(step); err != nil {
		return "", err
	}
	return target, nil
}

// copyDatastoreFiles copies state.db, and its -wal and -shm files when they are there.
func copyDatastoreFiles(target string) error {
	for _, suffix := range []string{"", "-wal", "-shm"} {
		err := copyFile(k3sSQLiteDBPath+suffix, target+suffix)
		if err != nil && (suffix == "" || !errors.Is(err, os.ErrNotExist)) {
			return fmt.Errorf("copy %s: %w", k3sSQLiteDBPath+suffix, err)
		}
	}
	return nil
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
