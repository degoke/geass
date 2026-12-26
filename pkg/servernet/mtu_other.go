//go:build !linux

package servernet

import "errors"

// LimitMTU works on Linux only, as K3s does.
func (k *Kernel) LimitMTU(int) error { return errors.ErrUnsupported }
