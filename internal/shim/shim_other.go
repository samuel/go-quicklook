//go:build !darwin || !cgo

package shim

import "io"

// CurrentExtension returns nil because extensions require macOS and cgo.
func CurrentExtension() *Extension { return nil }

// Run is only supported on macOS with cgo.
func Run(Provider) int { panic("shim: not supported on this platform") }

// ShowApp returns false because apps require macOS and cgo.
func ShowApp() bool { return false }

// LogWriter returns a writer that discards everything.
func LogWriter() io.Writer { return io.Discard }
