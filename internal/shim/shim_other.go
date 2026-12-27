//go:build !darwin || !cgo

package shim

import "io"

// CurrentExtension returns nil because extensions require macOS and cgo.
func CurrentExtension() *Extension { return nil }

// SRGBProfile returns nil.
func SRGBProfile() []byte { return nil }

// Run is only supported on macOS with cgo.
func Run(Provider) int { panic("shim: not supported on this platform") }

// AppID returns an empty string because apps require macOS and cgo.
func AppID() string { return "" }

// ShowApp is only supported on macOS with cgo.
func ShowApp(func() []AppSetting, func(name, value string) error) {
	panic("shim: not supported on this platform")
}

// Trim does nothing.
func Trim() {}

// LogWriter returns a writer that discards everything.
func LogWriter() io.Writer { return io.Discard }
