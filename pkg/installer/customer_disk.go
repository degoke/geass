package installer

import (
	_ "embed"
	"fmt"
)

// Customers' datastores are on a filesystem of their own, in an image file with half of the machine's free space. Each
// volume has an XFS project quota (config/control-plane-host/storage.yaml), so a customer can fill neither the machine's
// disk nor another customer's part.

//go:embed scripts/customer-disk.sh
var customerDiskScript string

// CustomerDisk makes and mounts the disk of customers' datastores. A disk that is there is kept.
type CustomerDisk struct{ Skip bool }

func (s *CustomerDisk) Name() string { return "make the disk for customers' datastores" }

// Skipped says the install is not of a management server.
func (s *CustomerDisk) Skipped() bool { return s.Skip }

func (s *CustomerDisk) Run() error { return setUpCustomerDisk(s.Name()) }

func setUpCustomerDisk(step string) error {
	if _, err := sh.run(step, commandOptions{echoStdout: true, echoStderr: true}, "sh", "-c", customerDiskScript); err != nil {
		return fmt.Errorf("make the disk for customers' datastores: %w", err)
	}
	return nil
}
