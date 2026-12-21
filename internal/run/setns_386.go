//go:build linux

package run

// sysSetns is the number of the setns system call (missing from the syscall package on 386).
const sysSetns = 346
