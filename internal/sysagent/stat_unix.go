//go:build unix

package sysagent

import "syscall"

// statT aliases the platform stat struct so process.go can read file owners.
type statT = syscall.Stat_t

// uidOf returns the owning UID of a stat result.
func uidOf(st *statT) uint32 { return st.Uid }
