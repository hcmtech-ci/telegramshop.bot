package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"image"
	"image/png"
	"runtime"
	"testing"
)

func TestHCMVersionOrdering(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want int
	}{
		{"v1.0.0_hcm", "v1.0.1_hcm", -1}, {"v1.9.0_hcm", "v1.10.0_hcm", -1},
		{"v2.0.0_hcm", "v1.99.99_hcm", 1}, {"v1.0.0_hcm", "v1.0.0_hcm", 0},
	} {
		got, e := compareHCMVersions(tc.a, tc.b)
		if e != nil || got != tc.want {
			t.Fatalf("%s %s: %d %v", tc.a, tc.b, got, e)
		}
	}
	for _, v := range []string{"1.0.0", "v01.0.0_hcm", "v1.0.0_hcm/../../", "v18446744073709551616.0.0_hcm"} {
		if _, e := parseHCMVersion(v); e == nil {
			t.Fatalf("accepted %q", v)
		}
	}
	if _, e := parseHCMVersion(buildVersion()); e != nil {
		t.Fatal(e)
	}
}

func TestReleaseManifestTrust(t *testing.T) {
	pub, priv, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	der, e := x509.MarshalPKIXPublicKey(pub)
	if e != nil {
		t.Fatal(e)
	}
	key := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	sum := sha256.Sum256(key)
	pin := hex.EncodeToString(sum[:])
	raw := []byte(fmt.Sprintf(`{"version":"v1.0.1_hcm","arch":%q,"files":{"hcm":%q}}`, runtime.GOARCH, fmt.Sprintf("%064d", 1)))
	sig := ed25519.Sign(priv, raw)
	if v, e := verifyReleaseManifest(raw, sig, key, pin); e != nil || v != "v1.0.1_hcm" {
		t.Fatal(v, e)
	}
	for _, tc := range []struct {
		raw, sig []byte
		pin      string
	}{
		{append(append([]byte{}, raw...), ' '), sig, pin}, {raw, sig, fmt.Sprintf("%064d", 0)}, {raw, make([]byte, 64), pin},
	} {
		if _, e := verifyReleaseManifest(tc.raw, tc.sig, key, tc.pin); e == nil {
			t.Fatal("accepted untrusted manifest")
		}
	}
}

func TestAvatarUploadLimits(t *testing.T) {
	var b bytes.Buffer
	if e := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 1200, 800))); e != nil {
		t.Fatal(e)
	}
	out, e := normalizeAvatarBytes(b.Bytes())
	if e != nil {
		t.Fatal(e)
	}
	cfg, e := png.DecodeConfig(bytes.NewReader(out))
	if e != nil || cfg.Width != 512 || cfg.Height != 512 {
		t.Fatal(cfg, e)
	}
	if _, e = normalizeAvatarBytes(make([]byte, maxAvatarBytes+1)); e == nil {
		t.Fatal("oversize accepted")
	}
	if _, e = normalizeAvatarBytes([]byte("<svg/>")); e == nil {
		t.Fatal("non-raster accepted")
	}
}
