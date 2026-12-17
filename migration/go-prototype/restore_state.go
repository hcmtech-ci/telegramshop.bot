package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
)

const restoreMarker = ".shop-restore-in-progress"

func syncDirectory(path string) error {
	if runtime.GOOS != "linux" {
		return nil
	}
	directory, err := os.Open(path)
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}

func checkRestoreState(dir string) error {
	_, err := os.Lstat(filepath.Join(dir, restoreMarker))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return errors.New("could not inspect offline restore state")
	}
	return errors.New("offline restore requires recovery before startup; keep all writers stopped and verify both databases and the pre-restore backup")
}

func beginRestoreActivation(dir string) error {
	return markRestoreOperation(dir, "")
}

func markRestoreOperation(dir, id string) error {
	f, err := os.CreateTemp(dir, ".restore-marker-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(id)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Link(f.Name(), filepath.Join(dir, restoreMarker)); err != nil {
		return err
	}
	return syncDirectory(dir)
}

func finishRestoreActivation(dir string) error {
	if err := os.Remove(filepath.Join(dir, restoreMarker)); err != nil {
		return err
	}
	return syncDirectory(dir)
}
