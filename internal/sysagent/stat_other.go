//go:build !unix

package sysagent

// statT is a stub on platforms without a Unix stat struct.
type statT struct{}

// uidOf returns 0 when ownership cannot be determined.
func uidOf(*statT) uint32 { return 0 }
