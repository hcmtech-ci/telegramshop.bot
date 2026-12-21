// hcm-release manages versioned application files only. It never changes
// databases, configuration, services, firewall rules or remote systems.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

var versionPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

const marker = "hcm-release-root-v1\n"

// Persist directory entries on Linux after atomic release activation.
func syncDirectory(path string) error {
	if runtime.GOOS != "linux" {
		return nil
	}
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func regular(path string) error {
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return errors.New("expected a regular file")
	}
	return nil
}

func rootDirectory(root string, initialize bool) error {
	if !filepath.IsAbs(root) || filepath.Clean(root) != root || filepath.Dir(root) == root {
		return errors.New("root must be a clean absolute non-root directory")
	}
	st, err := os.Lstat(root)
	if os.IsNotExist(err) && initialize {
		if err = os.MkdirAll(root, 0755); err != nil {
			return err
		}
		if err = os.Chmod(root, 0755); err != nil {
			return err
		}
		st, err = os.Lstat(root)
	}
	if err != nil {
		return err
	}
	if !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return errors.New("root must be a directory")
	}
	m := filepath.Join(root, ".hcm-release-root")
	if _, err = os.Lstat(m); os.IsNotExist(err) && initialize {
		entries, e := os.ReadDir(root)
		if e != nil {
			return e
		}
		if len(entries) != 0 {
			return errors.New("refusing to initialize a nonempty directory")
		}
		if err = os.WriteFile(m, []byte(marker), 0644); err != nil {
			return err
		}
		if err = os.Chmod(m, 0644); err != nil {
			return err
		}
	}
	if err = regular(m); err != nil {
		return errors.New("release root marker missing or invalid")
	}
	b, err := os.ReadFile(m)
	if err != nil || string(b) != marker {
		return errors.New("invalid release root marker")
	}
	releases := filepath.Join(root, "releases")
	if initialize {
		if err = os.Mkdir(releases, 0755); err != nil && !os.IsExist(err) {
			return err
		} else if err == nil {
			if err = os.Chmod(releases, 0755); err != nil {
				return err
			}
		}
	}
	st, err = os.Lstat(releases)
	if err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return errors.New("invalid releases directory")
	}
	return nil
}

func digest(path string) (string, error) {
	if err := regular(path); err != nil {
		return "", err
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func install(root, version, artifact, expected string) error {
	if !versionPattern.MatchString(version) {
		return errors.New("invalid version")
	}
	expected = strings.ToLower(expected)
	raw, err := hex.DecodeString(expected)
	if err != nil || len(raw) != sha256.Size {
		return errors.New("expected SHA-256 required")
	}
	actual, err := digest(artifact)
	if err != nil || actual != expected {
		return errors.New("artifact checksum mismatch")
	}
	if err = rootDirectory(root, true); err != nil {
		return err
	}
	dest := filepath.Join(root, "releases", version)
	if _, err = os.Lstat(dest); !os.IsNotExist(err) {
		return errors.New("version already exists")
	}
	stage, err := os.MkdirTemp(filepath.Join(root, "releases"), ".stage-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	in, err := os.Open(artifact)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(filepath.Join(stage, "hcm"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0755)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	closeErr := out.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Chmod(filepath.Join(stage, "hcm"), 0755); err != nil {
		return err
	}
	actual, err = digest(filepath.Join(stage, "hcm"))
	if err != nil || actual != expected {
		return errors.New("copied artifact checksum mismatch")
	}
	manifest, err := os.OpenFile(filepath.Join(stage, "sha256"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	_, err = manifest.WriteString(expected + "\n")
	if err == nil {
		err = manifest.Sync()
	}
	closeErr = manifest.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Chmod(filepath.Join(stage, "sha256"), 0644); err != nil {
		return err
	}
	if err = os.Chmod(stage, 0755); err != nil {
		return err
	}
	if err = syncDirectory(stage); err != nil {
		return err
	}
	if err = os.Rename(stage, dest); err != nil {
		return err
	}
	return syncDirectory(filepath.Join(root, "releases"))
}

func verified(root, version string) error {
	if !versionPattern.MatchString(version) {
		return errors.New("invalid version")
	}
	dir := filepath.Join(root, "releases", version)
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return errors.New("version directory missing or invalid")
	}
	manifest := filepath.Join(dir, "sha256")
	if err = regular(manifest); err != nil {
		return err
	}
	b, err := os.ReadFile(manifest)
	if err != nil {
		return err
	}
	hash, err := digest(filepath.Join(dir, "hcm"))
	if err != nil || hash != strings.TrimSpace(string(b)) {
		return errors.New("installed checksum mismatch")
	}
	return nil
}

func activate(root, version string) error {
	if err := rootDirectory(root, false); err != nil {
		return err
	}
	if err := verified(root, version); err != nil {
		return err
	}
	active := filepath.Join(root, "active")
	if _, err := os.Lstat(active); err == nil {
		if err = regular(active); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	f, err := os.CreateTemp(root, ".active-")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if err = f.Chmod(0644); err != nil {
		f.Close()
		return err
	}
	if _, err = f.WriteString(version + "\n"); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(name, active); err != nil {
		return err
	}
	return syncDirectory(root)
}

func activeVersion(root string) (string, error) {
	if err := rootDirectory(root, false); err != nil {
		return "", err
	}
	path := filepath.Join(root, "active")
	if err := regular(path); os.IsNotExist(err) {
		return "", nil
	} else if err != nil {
		return "", err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	version := strings.TrimSpace(string(b))
	if err = verified(root, version); err != nil {
		return "", err
	}
	return version, nil
}

func deactivate(root string) error {
	if _, err := activeVersion(root); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(root, "active")); err != nil && !os.IsNotExist(err) {
		return err
	}
	return syncDirectory(root)
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: hcm-release install|activate|status|deactivate|keygen|sign|verify [flags]")
		os.Exit(2)
	}
	command := os.Args[1]
	flags := flag.NewFlagSet(command, flag.ExitOnError)
	root := flags.String("root", "", "dedicated release directory")
	version := flags.String("version", "", "version identifier")
	artifact := flags.String("artifact", "", "local release binary")
	hash := flags.String("sha256", "", "independently verified SHA-256")
	privateKey := flags.String("private-key", "", "offline signing key file")
	publicKey := flags.String("public-key", "", "trusted verification key file")
	signature := flags.String("signature", "", "detached signature file")
	_ = flags.Parse(os.Args[2:])
	var err error
	switch command {
	case "keygen":
		err = generateSigningKeys(*privateKey, *publicKey)
	case "sign":
		err = signRelease(*version, *artifact, *privateKey, *signature)
	case "verify":
		err = verifyRelease(*version, *artifact, *publicKey, *signature)
	case "install":
		var actual string
		actual, err = digest(*artifact)
		if err == nil && actual != strings.ToLower(*hash) {
			err = errors.New("artifact checksum mismatch")
		}
		if err == nil {
			err = verifyReleaseHash(*version, actual, *publicKey, *signature)
		}
		if err == nil {
			err = install(*root, *version, *artifact, *hash)
		}
	case "activate":
		err = activate(*root, *version)
	case "deactivate":
		err = deactivate(*root)
	case "status":
		var v string
		v, err = activeVersion(*root)
		if err == nil {
			if v == "" {
				v = "inactive"
			}
			fmt.Println(v)
		}
	default:
		err = errors.New("unknown command")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
