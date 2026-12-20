package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"
)

// The version and digest are signed together to prevent relabeling artifacts.
func signatureMessage(version, hash string) ([]byte, error) {
	if !versionPattern.MatchString(version) || len(hash) != 64 {
		return nil, errors.New("invalid release identity")
	}
	for _, c := range hash {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return nil, errors.New("invalid release digest")
		}
	}
	return []byte("hcm-release-v1\n" + version + "\n" + hash + "\n"), nil
}

func readEncodedKey(path string, size int) ([]byte, error) {
	if err := regular(path); err != nil {
		return nil, err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(key) != size {
		return nil, errors.New("invalid encoded key or signature")
	}
	return key, nil
}

func writeExclusive(path string, data []byte, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = f.Write([]byte(base64.StdEncoding.EncodeToString(data) + "\n"))
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func generateSigningKeys(privatePath, publicPath string) error {
	if privatePath == "" || publicPath == "" || privatePath == publicPath {
		return errors.New("distinct key paths required")
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	if err = writeExclusive(privatePath, priv, 0600); err != nil {
		return err
	}
	// Retain the new private key for operator inspection if public creation fails.
	if err = writeExclusive(publicPath, pub, 0644); err != nil {
		return fmt.Errorf("private key created; public key creation failed: %w", err)
	}
	return nil
}

func signRelease(version, artifact, privatePath, signaturePath string) error {
	key, err := readEncodedKey(privatePath, ed25519.PrivateKeySize)
	if err != nil {
		return err
	}
	hash, err := digest(artifact)
	if err != nil {
		return err
	}
	msg, err := signatureMessage(version, hash)
	if err != nil {
		return err
	}
	return writeExclusive(signaturePath, ed25519.Sign(ed25519.PrivateKey(key), msg), 0644)
}

func verifyRelease(version, artifact, publicPath, signaturePath string) error {
	hash, err := digest(artifact)
	if err != nil {
		return err
	}
	return verifyReleaseHash(version, hash, publicPath, signaturePath)
}

func verifyReleaseHash(version, hash, publicPath, signaturePath string) error {
	key, err := readEncodedKey(publicPath, ed25519.PublicKeySize)
	if err != nil {
		return err
	}
	sig, err := readEncodedKey(signaturePath, ed25519.SignatureSize)
	if err != nil {
		return err
	}
	msg, err := signatureMessage(version, hash)
	if err != nil {
		return err
	}
	if !ed25519.Verify(ed25519.PublicKey(key), msg, sig) {
		return errors.New("release signature verification failed")
	}
	return nil
}
