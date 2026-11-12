// Package msd is the Go reimplementation of kvmd/plugins/msd.
//
// It defines the common MSD plugin interface, the shared errors and the
// reader/writer abstractions used by the mass-storage backends. The only
// backend implemented in this build is "disabled"; the "otg" backend
// contributes its configuration options so config dumps keep working, but it
// cannot be started yet.
package msd

import (
	"context"
	"regexp"
)

// SetParams describes a POST /msd/set_params request. Nil fields were not
// provided by the client.
type SetParams struct {
	Name         *string
	Guess        *bool
	CDROM        *bool
	RW           *bool
	RemoteURL    *string
	RemoteParams map[string]any
}

// BaseMsdReader reads an image from the MSD storage.
type BaseMsdReader interface {
	GetState() map[string]any
	GetTotalSize() int
	GetChunkSize() int
	// ReadChunk returns the next chunk or io.EOF at the end of the image.
	ReadChunk() ([]byte, error)
	Close() error
}

// BaseMsdWriter writes an image to the MSD storage.
type BaseMsdWriter interface {
	GetState() map[string]any
	GetChunkSize() int
	WriteChunk(chunk []byte) (int, error)
	// Finish flushes the data and reports whether the declared size was
	// reached.
	Finish() (bool, error)
	Close() error
}

// BaseMsd is the common interface of MSD plugins. It mirrors BaseMsd from
// kvmd/plugins/msd/__init__.py.
type BaseMsd interface {
	Start(ctx context.Context) error
	GetState() map[string]any
	TriggerState()
	PollState(ctx context.Context) <-chan map[string]any
	Cleanup() error

	Reset() error
	SetParams(params SetParams) error
	SetConnected(connected bool) error
	ReadImage(name string) (BaseMsdReader, error)
	WriteImage(name string, size int, activate, removeIncomplete bool) (BaseMsdWriter, error)
	Remove(name string) error
	IsRemoteURL(url string) bool
}

var remoteURLRe = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9._+-]+[a-zA-Z0-9]://[a-zA-Z0-9\[]`)

// IsRemoteURL reports whether the image name is a remote URL. It mirrors
// BaseMsd.is_remote_url().
func IsRemoteURL(url string) bool { return remoteURLRe.MatchString(url) }

// MsdDisabledError is returned when an operation is requested from the
// disabled backend. It maps to HTTP 400.
type MsdDisabledError struct{}

func (e *MsdDisabledError) Error() string { return "MSD is disabled" }

// ErrorName matches the Python exception class name.
func (e *MsdDisabledError) ErrorName() string { return "MsdDisabledError" }

// StatusCode maps the error to the Python HTTP status.
func (e *MsdDisabledError) StatusCode() int { return 400 }

// MsdIsBusyError is returned when another operation is already running on the
// MSD. It maps to HTTP 409.
type MsdIsBusyError struct{}

func (e *MsdIsBusyError) Error() string {
	return "Performing another MSD operation, please try again later"
}

// ErrorName matches the Python exception class name.
func (e *MsdIsBusyError) ErrorName() string { return "MsdIsBusyError" }

// StatusCode maps the error to the Python HTTP status.
func (e *MsdIsBusyError) StatusCode() int { return 409 }
