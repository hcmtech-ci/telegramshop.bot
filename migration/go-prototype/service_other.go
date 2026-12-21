//go:build !windows

package main

import "errors"

var serviceShutdown chan struct{}

func runWindowsService() error {
	return errors.New("Windows service mode is unavailable on this platform")
}
