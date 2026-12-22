package run

import "errors"

// ErrBusy says that another run holds the lock of Lock.
var ErrBusy = errors.New("another fwcheck run is running")
