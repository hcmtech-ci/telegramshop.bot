package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"time"
)

type updateJob struct {
	Action  string `json:"action"`
	Version string `json:"version"`
	Actor   int64  `json:"actor"`
	At      int64  `json:"at"`
}
type updateProgress struct {
	State    string `json:"state"`
	Version  string `json:"version,omitempty"`
	Previous string `json:"previous,omitempty"`
	Message  string `json:"message,omitempty"`
	At       int64  `json:"at,omitempty"`
}
type releasePreferences struct {
	AutomaticCheck bool   `json:"automatic_check"`
	NotifyOwner    bool   `json:"notify_owner"`
	Channel        string `json:"channel"`
	Schedule       string `json:"schedule"`
}

func releasePrefs(ctx context.Context, db *sql.DB) releasePreferences {
	p := releasePreferences{true, true, "stable", "manual"}
	var raw string
	if db.QueryRowContext(ctx, "SELECT target FROM console_system_audit WHERE action='release_preferences' ORDER BY id DESC LIMIT 1").Scan(&raw) == nil {
		var saved releasePreferences
		if json.Unmarshal([]byte(raw), &saved) == nil && saved.Channel == "stable" && saved.Schedule == "manual" {
			p = saved
		}
	}
	return p
}

func updatePaths() (string, string, bool) {
	q, s := os.Getenv("HCM_UPDATE_QUEUE_DIR"), os.Getenv("HCM_UPDATE_STATUS_FILE")
	if runtime.GOOS != "linux" || !filepath.IsAbs(q) || !filepath.IsAbs(s) {
		return "", "", false
	}
	st, e := os.Stat(q)
	if e != nil || !st.IsDir() {
		return "", "", false
	}
	st, e = os.Stat(s)
	if e != nil || !st.Mode().IsRegular() {
		return "", "", false
	}
	return filepath.Join(q, "request.json"), s, true
}
func readUpdateProgress(path string) updateProgress {
	f, e := os.Open(path)
	if e != nil {
		return updateProgress{State: "unavailable"}
	}
	defer f.Close()
	var p updateProgress
	if json.NewDecoder(io.LimitReader(f, 4096)).Decode(&p) != nil {
		return updateProgress{State: "unavailable"}
	}
	return p
}

func mountUpdateJobs(mux *http.ServeMux, actor func(http.ResponseWriter, *http.Request, string, bool, bool) (securityActor, string, bool), db *sql.DB, clock func() time.Time) {
	mux.HandleFunc("GET /api/console/releases/settings", func(w http.ResponseWriter, r *http.Request) {
		a, _, ok := actor(w, r, "", false, false)
		if !ok {
			return
		}
		if a.Role != "owner" {
			systemFailure(w, 403)
			return
		}
		systemJSON(w, releasePrefs(r.Context(), db))
	})
	mux.HandleFunc("POST /api/console/releases/settings", func(w http.ResponseWriter, r *http.Request) {
		a, _, ok := actor(w, r, "", true, true)
		if !ok {
			return
		}
		if a.Role != "owner" {
			systemFailure(w, 403)
			return
		}
		var p releasePreferences
		if json.Unmarshal([]byte(r.PostForm.Get("settings")), &p) != nil || p.Channel != "stable" || p.Schedule != "manual" {
			systemFailure(w, 400)
			return
		}
		raw, _ := json.Marshal(p)
		if financeTransaction(r.Context(), db, func(c *sql.Conn) error {
			return systemAudit(r.Context(), c, a.ID, "release_preferences", string(raw), clock())
		}) != nil {
			systemFailure(w, 503)
			return
		}
		w.WriteHeader(204)
	})
	mux.HandleFunc("GET /api/console/releases/history", func(w http.ResponseWriter, r *http.Request) {
		a, _, ok := actor(w, r, "", false, false)
		if !ok {
			return
		}
		if a.Role != "owner" {
			systemFailure(w, 403)
			return
		}
		rows, e := db.QueryContext(r.Context(), "SELECT action,target,at FROM console_system_audit WHERE action LIKE 'release_%' ORDER BY id DESC LIMIT 100")
		if e != nil {
			systemFailure(w, 503)
			return
		}
		defer rows.Close()
		history := []map[string]any{}
		for rows.Next() {
			var action, target string
			var at int64
			if rows.Scan(&action, &target, &at) != nil {
				systemFailure(w, 503)
				return
			}
			if action != "release_preferences" {
				history = append(history, map[string]any{"action": action, "target": target, "at": at})
			}
		}
		if rows.Err() != nil {
			systemFailure(w, 503)
			return
		}
		if _, status, ready := updatePaths(); ready {
			f, e := os.Open(filepath.Join(filepath.Dir(status), "history.jsonl"))
			if e == nil {
				if st, err := f.Stat(); err == nil && st.Size() > 65536 {
					_, _ = f.Seek(-65536, io.SeekEnd)
				}
				raw, _ := io.ReadAll(io.LimitReader(f, 65536))
				f.Close()
				for _, line := range bytes.Split(raw, []byte("\n")) {
					var p updateProgress
					if json.Unmarshal(line, &p) == nil && p.At > 0 && p.State != "" {
						history = append(history, map[string]any{"action": "release_" + p.State, "target": p.Version, "at": p.At})
					}
				}
			}
		}
		sort.SliceStable(history, func(i, j int) bool { return history[i]["at"].(int64) > history[j]["at"].(int64) })
		if len(history) > 100 {
			history = history[:100]
		}
		systemJSON(w, history)
	})
	mux.HandleFunc("GET /api/console/releases/worker", func(w http.ResponseWriter, r *http.Request) {
		a, _, ok := actor(w, r, "", false, false)
		if !ok {
			return
		}
		if a.Role != "owner" {
			systemFailure(w, 403)
			return
		}
		_, p, ready := updatePaths()
		if !ready {
			systemJSON(w, map[string]any{"ready": false})
			return
		}
		systemJSON(w, map[string]any{"ready": true, "progress": readUpdateProgress(p)})
	})
	mux.HandleFunc("POST /api/console/releases/job", func(w http.ResponseWriter, r *http.Request) {
		a, _, ok := actor(w, r, "", true, true)
		if !ok {
			return
		}
		if a.Role != "owner" {
			systemFailure(w, 403)
			return
		}
		queue, status, ready := updatePaths()
		if !ready {
			systemFailure(w, 503)
			return
		}
		action, version := r.PostForm.Get("action"), r.PostForm.Get("version")
		if _, e := parseHCMVersion(version); e != nil {
			systemFailure(w, 400)
			return
		}
		if action == "update" {
			s := checkPublicRelease(r.Context(), false)
			if s.State != "available" || s.Latest != version {
				systemFailure(w, 409)
				return
			}
		} else if action == "rollback" {
			p := readUpdateProgress(status)
			if p.Previous != version || p.State != "completed" {
				systemFailure(w, 409)
				return
			}
		} else {
			systemFailure(w, 400)
			return
		}
		job := updateJob{action, version, a.ID, clock().Unix()}
		f, e := os.CreateTemp(filepath.Dir(queue), ".request-")
		if e != nil {
			systemFailure(w, 503)
			return
		}
		defer os.Remove(f.Name())
		e = json.NewEncoder(f).Encode(job)
		if e == nil {
			e = f.Sync()
		}
		ce := f.Close()
		if e == nil {
			e = ce
		}
		if e != nil {
			systemFailure(w, 503)
			return
		}
		// Link publishes a complete request without replacing an active one.
		if e = os.Link(f.Name(), queue); e != nil {
			systemFailure(w, 409)
			return
		}
		if e = financeTransaction(r.Context(), db, func(c *sql.Conn) error {
			return systemAudit(r.Context(), c, a.ID, "release_"+action+"_requested", version, clock())
		}); e != nil {
			// The worker may already have observed the request. Never retry automatically.
			systemFailure(w, 503)
			return
		}
		w.WriteHeader(202)
	})
}

// Offline operator command. The service must be stopped before taking the pair.
func releaseBackupCLI(args []string) error {
	if runtime.GOOS != "linux" || os.Geteuid() != 0 || len(args) != 3 || !filepath.IsAbs(args[0]) || !filepath.IsAbs(args[1]) || !filepath.IsAbs(args[2]) {
		return errors.New("release-backup requires root, data directory, output and configuration paths")
	}
	key := os.Getenv("BACKUP_ENCRYPTION_KEY")
	if _, e := fernetKey(key); e != nil {
		return errors.New("backup recovery key unavailable")
	}
	ctx := context.Background()
	pair, e := registeredPair(ctx, args[0], true)
	if e != nil {
		return e
	}
	schemas := map[string]string{}
	for name, v := range pair {
		schemas[name] = v.fingerprint
	}
	config, err := os.Open(args[2])
	if err != nil {
		return err
	}
	raw, err := io.ReadAll(io.LimitReader(config, 65537))
	config.Close()
	if err != nil || len(raw) > 65536 {
		return errInvalid
	}
	sealed, err := sealFernet(key, raw, time.Now())
	if err != nil {
		return err
	}
	if _, err = openFernet(key, sealed, 100000); err != nil {
		return err
	}
	f, err := os.OpenFile(args[1]+".config.enc", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = io.WriteString(f, sealed)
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
	return writePreRestore(ctx, args[0], args[1], key, schemas)
}
