//go:build !unix

package run

import "time"

// Lock is a no-op where fwcheck run cannot run anyway: it needs Linux.
func Lock(string, time.Duration, func()) (func(), error) { return func() {}, nil }
