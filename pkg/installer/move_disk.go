package installer

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// The disk of customers' datastores (customer_disk.go) in a move. The archive has the files. The limits are XFS project
// quotas, whose ID is the inode number of the volume's folder, so they are read before the move and set again after it.

const customerDiskDir = "/var/lib/geass/customers"

func customerDiskPath() string { return movePath(strings.TrimPrefix(customerDiskDir, "/")) }

// customerFolders are the names of the volumes on the disk.
func customerFolders() ([]string, error) {
	entries, err := os.ReadDir(customerDiskPath())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the disk of customers' datastores: %w", err)
	}
	var names []string
	for _, entry := range entries {
		if entry.IsDir() {
			names = append(names, entry.Name())
		}
	}
	return names, nil
}

func inode(path string) (uint64, error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, fmt.Errorf("could not read the inode number of %s", path)
	}
	return stat.Ino, nil
}

// quotaReport is the limit of each project on the disk, in KiB. No limit is 0.
func quotaReport(step string) (map[uint64]int64, error) {
	out, err := sh.run(step, commandOptions{}, "xfs_quota", "-x", "-c", "report -p -N -b", customerDiskPath())
	if err != nil {
		return nil, fmt.Errorf("read the limits of customers' datastores: %w", err)
	}
	limits := map[uint64]int64{}
	for line := range strings.Lines(string(out)) {
		// #<project> <used> <soft> <hard> ...
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		id, idErr := strconv.ParseUint(strings.TrimPrefix(fields[0], "#"), 10, 64)
		hard, hardErr := strconv.ParseInt(fields[3], 10, 64)
		if idErr == nil && hardErr == nil {
			limits[id] = hard
		}
	}
	return limits, nil
}

// readCustomerLimits is the limit of each volume's folder in KiB, with the limits that an operator raised by hand.
func readCustomerLimits(step string) (map[string]int64, error) {
	folders, err := customerFolders()
	if err != nil || len(folders) == 0 {
		return nil, err
	}
	report, err := quotaReport(step)
	if err != nil {
		return nil, err
	}
	limits := map[string]int64{}
	for _, folder := range folders {
		id, err := inode(filepath.Join(customerDiskPath(), folder))
		if err != nil {
			return nil, err
		}
		if report[id] == 0 {
			return nil, fmt.Errorf("the datastore in %s/%s has no limit. Set one first: see docs/hosted-architecture.md, \"Limits on each control plane\"",
				customerDiskDir, folder)
		}
		limits[folder] = report[id]
	}
	return limits, nil
}

// setCustomerLimits gives each volume's folder its limit again, under its inode number on this disk.
func setCustomerLimits(step string, limits map[string]int64) error {
	ids := map[string]uint64{}
	for _, folder := range slices.Sorted(maps.Keys(limits)) {
		path := filepath.Join(customerDiskPath(), folder)
		id, err := inode(path)
		if err != nil {
			return fmt.Errorf("the archive does not have the datastore of %s: %w", folder, err)
		}
		if _, err := sh.run(step, commandOptions{}, "xfs_quota", "-x", "-c", fmt.Sprintf("project -s -p %s %d", path, id),
			"-c", fmt.Sprintf("limit -p bhard=%dk %d", limits[folder], id), customerDiskPath()); err != nil {
			return fmt.Errorf("limit the datastore in %s: %w", folder, err)
		}
		ids[folder] = id
	}
	if len(ids) == 0 {
		return nil
	}
	report, err := quotaReport(step)
	if err != nil {
		return err
	}
	// xfs_quota succeeds also when it could not do what it was told.
	for folder, id := range ids {
		if report[id] != limits[folder] {
			return fmt.Errorf("the limit of the datastore in %s is %d KiB and not %d KiB", folder, report[id], limits[folder])
		}
	}
	fmt.Printf("  %d datastores have their limits\n", len(ids))
	return nil
}

// checkCustomerDiskEmpty refuses a disk with volumes on it. Files of an earlier state beside the new ones would damage a
// datastore.
func checkCustomerDiskEmpty() error {
	folders, err := customerFolders()
	if err != nil {
		return err
	}
	if len(folders) > 0 {
		return fmt.Errorf("%s has customers' datastores of another cluster: use a new machine, or delete that disk first as docs/moving-the-management-server.md says",
			customerDiskDir)
	}
	return nil
}
