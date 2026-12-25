package servernet

import "golang.org/x/sys/unix"

// LimitMTU lowers the MTU of the interface to most.
func (k *Kernel) LimitMTU(most int) error {
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(fd) }()
	request, err := unix.NewIfreq(device)
	if err != nil {
		return err
	}
	if err := unix.IoctlIfreq(fd, unix.SIOCGIFMTU, request); err != nil {
		return err
	}
	if request.Uint32() <= uint32(most) {
		return nil
	}
	request.SetUint32(uint32(most))
	return unix.IoctlIfreq(fd, unix.SIOCSIFMTU, request)
}
