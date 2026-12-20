package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSignedReleaseVerification(t *testing.T) {
	dir := t.TempDir()
	private := filepath.Join(dir, "private")
	public := filepath.Join(dir, "public")
	artifact := filepath.Join(dir, "artifact")
	signature := filepath.Join(dir, "signature")
	if err := os.WriteFile(artifact, []byte("synthetic release"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := generateSigningKeys(private, public); err != nil {
		t.Fatal(err)
	}
	if err := generateSigningKeys(private, public); err == nil {
		t.Fatal("overwrote signing keys")
	}
	if err := signRelease("v1", artifact, private, signature); err != nil {
		t.Fatal(err)
	}
	if err := verifyRelease("v1", artifact, public, signature); err != nil {
		t.Fatal(err)
	}
	if err := verifyRelease("v2", artifact, public, signature); err == nil {
		t.Fatal("accepted wrong version")
	}
	if err := os.WriteFile(artifact, []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := verifyRelease("v1", artifact, public, signature); err == nil {
		t.Fatal("accepted tampered artifact")
	}
}
