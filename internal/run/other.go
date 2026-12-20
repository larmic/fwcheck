//go:build !linux

package run

import "errors"

// NewSystem is only available on Linux: fwcheck run enters one network namespace per VLAN.
func NewSystem(string) (System, error) {
	return nil, errors.New("fwcheck run needs Linux: it enters one network namespace per VLAN")
}
