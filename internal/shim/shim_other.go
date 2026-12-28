//go:build !darwin || !cgo

package shim

import (
	"errors"
	"io"
)

// CurrentExtension returns nil because extensions require macOS and cgo.
func CurrentExtension() *Extension { return nil }

// SRGBProfile returns nil.
func SRGBProfile() []byte { return nil }

// Run is only supported on macOS with cgo.
func Run(Provider) int { panic("shim: not supported on this platform") }

// AppID returns an empty string because apps require macOS and cgo.
func AppID() string { return "" }

// ShowApp is only supported on macOS with cgo.
func ShowApp(App, []string) { panic("shim: not supported on this platform") }

// TempDir returns an empty string because the sandbox requires macOS.
func TempDir() string { return "" }

// FileType is only supported on macOS with cgo.
func FileType(string) (string, error) { return "", errors.ErrUnsupported }

// LookupType returns nil because it requires macOS and cgo.
func LookupType(string) *TypeInfo { return nil }

// Trim does nothing.
func Trim() {}

// LogWriter returns a writer that discards everything.
func LogWriter() io.Writer { return io.Discard }
