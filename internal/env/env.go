// Package env mirrors kvmd/env.py path prefixes.
//
// The prefixes are empty in production, like kvmd/env.py. The golden capture
// harness points them to a fake filesystem tree through environment variables,
// mirroring kvmd/testenv/env.py. Reading the variables at call time keeps the
// package usable from tests that set them with t.Setenv.
package env

import "os"

const (
	etcPrefixEnv    = "PIKVMGO_ETC_PREFIX"
	sysfsPrefixEnv  = "PIKVMGO_SYSFS_PREFIX"
	procfsPrefixEnv = "PIKVMGO_PROCFS_PREFIX"
)

// EtcPrefix returns the /etc prefix.
func EtcPrefix() string { return os.Getenv(etcPrefixEnv) }

// SysfsPrefix returns the /sys prefix.
func SysfsPrefix() string { return os.Getenv(sysfsPrefixEnv) }

// ProcfsPrefix returns the /proc prefix.
func ProcfsPrefix() string { return os.Getenv(procfsPrefixEnv) }

// EtcPath prefixes a path with EtcPrefix.
func EtcPath(path string) string { return EtcPrefix() + path }

// SysfsPath prefixes a path with SysfsPrefix.
func SysfsPath(path string) string { return SysfsPrefix() + path }

// ProcfsPath prefixes a path with ProcfsPrefix.
func ProcfsPath(path string) string { return ProcfsPrefix() + path }
