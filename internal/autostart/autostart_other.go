//go:build !darwin && !windows

package autostart

import "errors"

func IsEnabled() bool { return false }
func Enable() error   { return errors.New("autostart is only supported on macOS and Windows") }
func Disable() error  { return nil }
