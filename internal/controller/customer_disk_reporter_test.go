package controller

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTheCustomerDiskReporterSendsEachVolumesUseAndLimit(t *testing.T) {
	dir := t.TempDir()
	const full, unlimited, gone = "pvc-1_geass-customers_data-c-acme-0", "pvc-2_geass-customers_data-old-0", "pvc-3_geass-customers_data-gone-0"
	for _, name := range []string{full, unlimited, gone, "lost+found"} {
		require.NoError(t, os.Mkdir(filepath.Join(dir, name), 0o700))
	}
	disk := diskUsage{used: 500, size: 1000, xfs: true}
	var sent string
	store := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/api/v1/import/prometheus", r.URL.Path)
		raw, _ := io.ReadAll(r.Body)
		sent = string(raw)
	}))
	defer store.Close()
	meminfo := filepath.Join(t.TempDir(), "meminfo")
	require.NoError(t, os.WriteFile(meminfo, []byte("MemTotal:           2000 kB\nMemFree:             100 kB\nMemAvailable:        500 kB\n"), 0o600))
	const memory = `geass_host_memory_available_bytes{node="mgmt-1"} 512000
geass_host_memory_total_bytes{node="mgmt-1"} 2048000
`
	r := &CustomerDiskReporter{Dir: dir, Node: "mgmt-1", Store: store.URL, Meminfo: meminfo, Usage: func(path string) (diskUsage, error) {
		switch filepath.Base(path) {
		case full:
			return diskUsage{used: 90, size: 100, xfs: true}, nil
		case gone:
			return diskUsage{}, &os.PathError{Op: "statfs", Path: path, Err: os.ErrNotExist}
		}
		return disk, nil
	}}

	require.NoError(t, r.Report(context.Background()))
	require.Equal(t, memory+`geass_customer_disk_reporter_up{node="mgmt-1"} 1
geass_customer_disk_used_bytes{node="mgmt-1"} 500
geass_customer_disk_size_bytes{node="mgmt-1"} 1000
geass_control_plane_disk_used_bytes{geass_tenant="geass-customers/c-acme"} 90
geass_control_plane_disk_limit_bytes{geass_tenant="geass-customers/c-acme"} 100
`, sent)

	sent, disk.xfs = "", false
	require.ErrorIs(t, r.Report(context.Background()), errNoCustomerDisk)
	require.Equal(t, memory, sent, "the machine's own disk is not reported as the customers' disk")
}

func TestAVolumesFolderNamesItsControlPlane(t *testing.T) {
	for folder, want := range map[string]string{
		"pvc-1a2b_geass-customers_data-c-12ab-0": "geass-customers/c-12ab",
		"pvc-1a2b_geass-customers_other-c-0":     "",
		"pvc-1a2b_geass-customers_data-0":        "",
		"lost+found":                             "",
	} {
		got, ok := volumeTenant(folder)
		require.Equal(t, want, got, folder)
		require.Equal(t, want != "", ok, folder)
	}
}
