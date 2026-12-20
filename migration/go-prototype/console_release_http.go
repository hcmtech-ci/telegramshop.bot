package main

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

type releaseStatus struct {
	Current     string `json:"current"`
	Latest      string `json:"latest,omitempty"`
	Notes       string `json:"notes,omitempty"`
	State       string `json:"state"`
	Checked     int64  `json:"checked,omitempty"`
	NotifyOwner bool   `json:"notify_owner"`
}

// The repository and public key are operator configuration, never request parameters.
var releaseRepoPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9_.-]{1,100}$`)
var releaseDigestPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)
var releaseCache struct {
	sync.Mutex
	status    releaseStatus
	attempted time.Time
}

func releaseHTTPClient() *http.Client {
	return &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) > 4 || r.URL.Scheme != "https" || !releaseHost(r.URL.Hostname()) {
			return errors.New("untrusted release redirect")
		}
		return nil
	}}
}
func releaseHost(host string) bool {
	switch host {
	case "api.github.com", "github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com":
		return true
	}
	return false
}
func releaseFetch(ctx context.Context, client *http.Client, address string, limit int64) ([]byte, error) {
	u, e := url.Parse(address)
	if e != nil || u.Scheme != "https" || !releaseHost(u.Hostname()) || u.User != nil || u.Port() != "" {
		return nil, errInvalid
	}
	req, e := http.NewRequestWithContext(ctx, "GET", address, nil)
	if e != nil {
		return nil, e
	}
	req.Header.Set("User-Agent", "HCM-Manager/"+buildVersion())
	res, e := client.Do(req)
	if e != nil {
		return nil, e
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, errors.New("release service unavailable")
	}
	b, e := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if e != nil || int64(len(b)) > limit {
		return nil, errInvalid
	}
	return b, nil
}
func verifyReleaseManifest(raw, signature, key []byte, pin string) (string, error) {
	sum := sha256.Sum256(key)
	if !releaseDigestPattern.MatchString(pin) || hex.EncodeToString(sum[:]) != pin {
		return "", errInvalid
	}
	block, rest := pem.Decode(key)
	if block == nil || len(strings.TrimSpace(string(rest))) != 0 {
		return "", errInvalid
	}
	parsed, e := x509.ParsePKIXPublicKey(block.Bytes)
	if e != nil {
		return "", errInvalid
	}
	pub, ok := parsed.(ed25519.PublicKey)
	if !ok || !ed25519.Verify(pub, raw, signature) {
		return "", errInvalid
	}
	var m struct {
		Version string            `json:"version"`
		Arch    string            `json:"arch"`
		Files   map[string]string `json:"files"`
	}
	if json.Unmarshal(raw, &m) != nil || m.Arch != runtime.GOARCH || !releaseDigestPattern.MatchString(m.Files["hcm"]) {
		return "", errInvalid
	}
	if _, e = parseHCMVersion(m.Version); e != nil {
		return "", e
	}
	return m.Version, nil
}
func checkPublicRelease(ctx context.Context, force bool) releaseStatus {
	releaseCache.Lock()
	defer releaseCache.Unlock()
	if !force && time.Since(releaseCache.attempted) < 15*time.Minute {
		return releaseCache.status
	}
	if force && time.Since(releaseCache.attempted) < 10*time.Second {
		return releaseCache.status
	}
	now := time.Now()
	status := releaseStatus{Current: buildVersion(), State: "unavailable"}
	repo := os.Getenv("HCM_PUBLIC_RELEASE_REPO")
	keyPath := os.Getenv("HCM_RELEASE_PUBLIC_KEY")
	pin := strings.ToLower(os.Getenv("HCM_RELEASE_KEY_SHA256"))
	defer func() { releaseCache.status = status; releaseCache.attempted = now }()
	if !releaseRepoPattern.MatchString(repo) || keyPath == "" || !releaseDigestPattern.MatchString(pin) {
		return status
	}
	key, e := os.ReadFile(keyPath)
	if e != nil || len(key) > 4096 {
		return status
	}
	client := releaseHTTPClient()
	raw, e := releaseFetch(ctx, client, "https://api.github.com/repos/"+repo+"/releases/latest", 2<<20)
	if e != nil {
		return status
	}
	var release struct {
		Tag        string `json:"tag_name"`
		Body       string `json:"body"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
		Assets     []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if json.Unmarshal(raw, &release) != nil || release.Draft || release.Prerelease {
		return status
	}
	assets := map[string]string{}
	for _, a := range release.Assets {
		assets[a.Name] = a.URL
	}
	prefix := "manifest-linux-" + runtime.GOARCH
	manifest, e := releaseFetch(ctx, client, assets[prefix+".json"], 1<<20)
	if e != nil {
		return status
	}
	sig, e := releaseFetch(ctx, client, assets[prefix+".sig"], 1024)
	if e != nil {
		return status
	}
	version, e := verifyReleaseManifest(manifest, sig, key, pin)
	if e != nil || version != release.Tag {
		return status
	}
	cmp, e := compareHCMVersions(status.Current, version)
	if e != nil {
		return status
	}
	status.Latest = version
	status.Checked = now.Unix()
	status.State = "current"
	if cmp < 0 {
		status.State = "available"
	}
	if cmp > 0 {
		status.State = "older"
	}
	status.Notes = release.Body
	if len(status.Notes) > 12000 {
		status.Notes = status.Notes[:12000]
	}
	return status
}

func mountConsoleRelease(mux *http.ServeMux, actor func(http.ResponseWriter, *http.Request, string, bool, bool) (securityActor, string, bool), db *sql.DB, clock func() time.Time) {
	mountUpdateJobs(mux, actor, db, clock)
	mux.HandleFunc("GET /api/console/build", func(w http.ResponseWriter, r *http.Request) {
		if _, _, ok := actor(w, r, "", false, false); !ok {
			return
		}
		var schema int
		var sqlite string
		_ = db.QueryRowContext(r.Context(), "PRAGMA user_version").Scan(&schema)
		_ = db.QueryRowContext(r.Context(), "SELECT sqlite_version()").Scan(&sqlite)
		installation := "native / unknown service manager"
		if _, e := os.Stat("/.dockerenv"); e == nil {
			installation = "container"
		} else if os.Getenv("INVOCATION_ID") != "" {
			installation = "systemd"
		}
		systemJSON(w, map[string]any{"version": buildVersion(), "go": runtime.Version(), "os": runtime.GOOS, "arch": runtime.GOARCH, "sqlite": sqlite, "schema": schema, "installation": installation, "admin_web": "embedded", "mini_app": "embedded"})
	})
	mux.HandleFunc("GET /api/console/releases", func(w http.ResponseWriter, r *http.Request) {
		a, _, ok := actor(w, r, "", false, false)
		if !ok {
			return
		}
		if a.Role != "owner" {
			systemFailure(w, 403)
			return
		}
		if !releasePrefs(r.Context(), db).AutomaticCheck {
			systemJSON(w, releaseStatus{Current: buildVersion(), State: "not_checked"})
			return
		}
		status := checkPublicRelease(r.Context(), false)
		status.NotifyOwner = releasePrefs(r.Context(), db).NotifyOwner
		systemJSON(w, status)
	})
	mux.HandleFunc("POST /api/console/releases/check", func(w http.ResponseWriter, r *http.Request) {
		a, _, ok := actor(w, r, "", true, false)
		if !ok {
			return
		}
		if a.Role != "owner" {
			systemFailure(w, 403)
			return
		}
		status := checkPublicRelease(r.Context(), true)
		if e := financeTransaction(r.Context(), db, func(c *sql.Conn) error {
			return systemAudit(r.Context(), c, a.ID, "release_checked", fmt.Sprint(status.State), clock())
		}); e != nil {
			systemFailure(w, 503)
			return
		}
		systemJSON(w, status)
	})
}
