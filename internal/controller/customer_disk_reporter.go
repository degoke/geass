package controller

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

// CustomerDiskCommand is the operator's argument that runs only the CustomerDiskReporter.
const CustomerDiskCommand = "customer-disk"

// xfsMagic is the type statfs gives for XFS. Another type means the customers' disk is not mounted.
const xfsMagic = 0x58465342

var errNoCustomerDisk = errors.New("the customers' disk is not mounted")

// CustomerDiskReporter sends how full each customer's datastore volume is to the metrics store. It needs no privileges:
// statfs of a folder with an XFS project quota gives the quota as the size.
type CustomerDiskReporter struct {
	// Dir is where the customers' disk is mounted (config/control-plane-host/storage.yaml).
	Dir string
	// Node is the server the disk is on.
	Node  string
	Store string
	HTTP  *http.Client
	// Usage is statfs. Tests replace it.
	Usage func(path string) (diskUsage, error)
}

type diskUsage struct {
	used, size uint64
	xfs        bool
}

// RunCustomerDiskReporter runs the reporter with the command's arguments until ctx ends.
func RunCustomerDiskReporter(ctx context.Context, args []string) error {
	r := &CustomerDiskReporter{Node: os.Getenv("NODE_NAME")}
	fs := flag.NewFlagSet(CustomerDiskCommand, flag.ContinueOnError)
	fs.StringVar(&r.Dir, "dir", "/customers", "Where the customers' disk is mounted.")
	fs.StringVar(&r.Store, "metrics-store", "", "The management server's VictoriaMetrics.")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if r.Store == "" {
		return errors.New("--metrics-store is not set")
	}
	ticker := time.NewTicker(fleetReportEvery)
	defer ticker.Stop()
	for {
		if err := r.Report(ctx); err != nil {
			logf.FromContext(ctx).Error(err, "Could not send the use of the customers' disk")
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// Report sends one round of the use of the disk and of each customer's volume.
func (r *CustomerDiskReporter) Report(ctx context.Context) error {
	usage := r.Usage
	if usage == nil {
		usage = statfs
	}
	disk, err := usage(r.Dir)
	if err != nil {
		return err
	}
	if !disk.xfs {
		return errNoCustomerDisk
	}
	folders, err := os.ReadDir(r.Dir)
	if err != nil {
		return err
	}
	var body bytes.Buffer
	node := fmt.Sprintf("node=%q", r.Node)
	fmt.Fprintf(&body, "geass_customer_disk_reporter_up{%s} 1\n", node)
	fmt.Fprintf(&body, "geass_customer_disk_used_bytes{%s} %d\n", node, disk.used)
	fmt.Fprintf(&body, "geass_customer_disk_size_bytes{%s} %d\n", node, disk.size)
	for _, folder := range folders {
		tenant, ok := volumeTenant(folder.Name())
		if !ok {
			continue
		}
		volume, err := usage(filepath.Join(r.Dir, folder.Name()))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		// Without a quota, statfs gives the size of the whole disk.
		if volume.size == disk.size {
			continue
		}
		label := fmt.Sprintf("%s=%q", metricsTenantLabel, tenant)
		fmt.Fprintf(&body, "geass_control_plane_disk_used_bytes{%s} %d\n", label, volume.used)
		fmt.Fprintf(&body, "geass_control_plane_disk_limit_bytes{%s} %d\n", label, volume.size)
	}
	return importMetrics(ctx, r.HTTP, r.Store, &body)
}

// volumeTenant is the control plane whose datastore is in a volume's folder: <volume>_<namespace>_data-<name>-0.
func volumeTenant(folder string) (string, bool) {
	parts := strings.Split(folder, "_")
	if len(parts) != 3 {
		return "", false
	}
	name, isData := strings.CutPrefix(parts[2], "data-")
	name, isFirst := strings.CutSuffix(name, "-0")
	if !isData || !isFirst || name == "" {
		return "", false
	}
	return parts[1] + "/" + name, true
}

func statfs(path string) (diskUsage, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return diskUsage{}, &os.PathError{Op: "statfs", Path: path, Err: err}
	}
	block := uint64(st.Bsize)
	return diskUsage{used: (st.Blocks - st.Bfree) * block, size: st.Blocks * block, xfs: st.Type == xfsMagic}, nil
}
