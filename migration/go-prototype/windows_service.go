//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/sys/windows/svc"
)

var serviceShutdown chan struct{}

type hcmWindowsService struct{}

func (hcmWindowsService) Execute(_ []string, requests <-chan svc.ChangeRequest, changes chan<- svc.Status) (bool, uint32) {
	changes <- svc.Status{State: svc.StartPending}
	serviceShutdown = make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- runApplication() }()
	changes <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	var stop sync.Once
	for {
		select {
		case err := <-done:
			if err != nil {
				return true, 1
			}
			return false, 0
		case req := <-requests:
			switch req.Cmd {
			case svc.Interrogate:
				changes <- req.CurrentStatus
			case svc.Stop, svc.Shutdown:
				changes <- svc.Status{State: svc.StopPending}
				stop.Do(func() { close(serviceShutdown) })
			}
		}
	}
}

func runWindowsService() error {
	// The installer protects this directory with an administrator-only ACL.
	path := filepath.Join(os.Getenv("ProgramData"), "HCMManager", "service.env")
	raw, e := os.ReadFile(path)
	if e != nil {
		return e
	}
	if len(raw) > 65536 {
		return errInvalid
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok || key == "" || strings.ContainsAny(key, " \t\r") {
			return errInvalid
		}
		if e = os.Setenv(key, value); e != nil {
			return e
		}
	}
	return svc.Run("HCMManager", hcmWindowsService{})
}
