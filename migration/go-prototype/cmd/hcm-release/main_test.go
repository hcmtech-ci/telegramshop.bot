package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestReleaseLifecycle(t *testing.T) {
	tmp := t.TempDir()
	root := filepath.Join(tmp, "release")
	artifact := filepath.Join(tmp, "artifact")
	makeArtifact := func(content string) string {
		t.Helper()
		if err := os.WriteFile(artifact, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf("%x", sha256.Sum256([]byte(content)))
	}
	first := makeArtifact("version one")
	if err := install(root, "v1", artifact, first); err != nil {
		t.Fatal(err)
	}
	if err := activate(root, "v1"); err != nil {
		t.Fatal(err)
	}
	second := makeArtifact("version two")
	if err := install(root, "v2", artifact, second); err != nil {
		t.Fatal(err)
	}
	if err := activate(root, "v2"); err != nil {
		t.Fatal(err)
	}
	if v, err := activeVersion(root); err != nil || v != "v2" {
		t.Fatalf("active %q %v", v, err)
	}
	if err := activate(root, "v1"); err != nil {
		t.Fatal(err)
	}
	if err := deactivate(root); err != nil {
		t.Fatal(err)
	}
	if v, err := activeVersion(root); err != nil || v != "" {
		t.Fatalf("active %q %v", v, err)
	}
	if err := verified(root, "v1"); err != nil {
		t.Fatal("deactivation removed retained release", err)
	}
	if err := os.WriteFile(filepath.Join(root, "releases", "v2", "hcm"), []byte("tampered"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := activate(root, "v2"); err == nil {
		t.Fatal("tampered binary accepted")
	}
	if err := install(root, "v1", artifact, second); err == nil {
		t.Fatal("existing version overwritten")
	}
	if err := install(root, "../escape", artifact, second); err == nil {
		t.Fatal("path traversal accepted")
	}
	if err := install(root, "v3", artifact, first); err == nil {
		t.Fatal("incorrect checksum accepted")
	}
}

func TestRefuseUnmanagedDirectory(t *testing.T) {
	tmp := t.TempDir()
	root := filepath.Join(tmp, "existing")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "data"), []byte("preserve"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := rootDirectory(root, true); err == nil {
		t.Fatal("unmanaged directory accepted")
	}
	if err := deactivate(root); err == nil {
		t.Fatal("unmanaged directory deactivated")
	}
	if _, err := os.Stat(filepath.Join(root, "data")); err != nil {
		t.Fatal(err)
	}
}
