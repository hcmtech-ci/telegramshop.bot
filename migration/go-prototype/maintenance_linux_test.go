//go:build linux

package main

import (
	"context"
	"path/filepath"
	"testing"
)

func TestMaintenanceExclusion(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "admin.sqlite3")
	shared, err := holdRuntime(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	other, err := holdRuntime(context.Background(), dir)
	if err == nil {
		other()
		shared()
		t.Fatal("maintenance acquired while the server held the lock")
	}
	shared()
	exclusive, err := holdRuntime(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer exclusive()
	other, err = holdRuntime(context.Background(), dir)
	if err == nil {
		other()
		t.Fatal("server acquired during maintenance")
	}
	t.Setenv("SSH_TTY", "")
	if err := recoverOwnerFromSSH(path); err == nil {
		t.Fatal("emergency recovery accepted without an SSH terminal")
	}
}
