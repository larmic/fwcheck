//go:build linux

package run

// sysSetns is the number of the setns system call. The syscall package defines SYS_SETNS for most
// Linux architectures but not for amd64, whose table was frozen before setns existed.
const sysSetns = 308
