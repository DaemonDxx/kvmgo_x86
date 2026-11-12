// Package env mirrors kvmd/env.py path prefixes.
package env

const (
	EtcPrefix    = ""
	SysfsPrefix  = ""
	ProcfsPrefix = ""
)

// EtcPath prefixes a path with EtcPrefix.
func EtcPath(path string) string { return EtcPrefix + path }

// SysfsPath prefixes a path with SysfsPrefix.
func SysfsPath(path string) string { return SysfsPrefix + path }

// ProcfsPath prefixes a path with ProcfsPrefix.
func ProcfsPath(path string) string { return ProcfsPrefix + path }
