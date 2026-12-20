// A read-only Phase A probe. No bot, secrets, or database paths are accepted.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	_ "modernc.org/sqlite"
)

func run() error {
	dir, err := os.MkdirTemp("", "shop-go-probe-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	db, err := sql.Open("sqlite", filepath.Join(dir, "fixture.sqlite3"))
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.Exec("PRAGMA journal_mode=WAL; CREATE TABLE users (id INTEGER PRIMARY KEY, balance INTEGER NOT NULL); INSERT INTO users VALUES (1, 2000)"); err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		var count int
		if err := db.QueryRowContext(r.Context(), "SELECT count(*) FROM users").Scan(&count); err != nil {
			http.Error(w, "fixture unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]int{"sample_customers": count})
	})
	return serve("127.0.0.1:8099", mux)
}

func serve(addr string, handler http.Handler) error {
	return serveWithBackground(addr, handler, nil)
}

func serveWithBackground(addr string, handler http.Handler, background func(context.Context)) error {
	server := &http.Server{Addr: addr, Handler: handler, ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 60 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16384}
	root, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithCancel(root)
	defer cancel()
	if serviceShutdown != nil {
		go func() {
			select {
			case <-serviceShutdown:
				cancel()
			case <-ctx.Done():
			}
		}()
	}
	var workerDone chan struct{}
	if background != nil {
		workerDone = make(chan struct{})
		go func() { defer close(workerDone); background(ctx) }()
	}
	done := make(chan error, 1)
	go func() { done <- server.ListenAndServe() }()
	select {
	case err := <-done:
		cancel()
		if workerDone != nil {
			<-workerDone
		}
		return err
	case <-ctx.Done():
		deadline, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := server.Shutdown(deadline); err != nil {
			return err
		}
		if err := <-done; !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		if workerDone != nil {
			select {
			case <-workerDone:
			case <-deadline.Done():
				return errors.New("background workers did not stop cleanly")
			}
		}
		return nil
	}
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "healthcheck" {
		_, port, e := net.SplitHostPort(os.Getenv("GO_ADMIN_BIND"))
		if e != nil {
			os.Exit(1)
		}
		client := http.Client{Timeout: 3 * time.Second}
		res, e := client.Get("http://127.0.0.1:" + port + "/health")
		if e != nil {
			os.Exit(1)
		}
		res.Body.Close()
		if res.StatusCode != 204 {
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--schema-versions" {
		fmt.Printf("%d,%d\n", len(supportedSchemas["admin.sqlite3"])-1, len(supportedSchemas["shop.sqlite3"])-1)
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println(buildVersion())
		return
	}
	entry := run
	if len(os.Args) == 2 && os.Args[1] == "windows-service" {
		entry = runWindowsService
	} else if len(os.Args) == 2 && os.Args[1] == "serve" {
		entry = runApplication
	} else if len(os.Args) == 3 && os.Args[1] == "recover-owner-2fa" {
		entry = func() error { return recoverOwnerFromSSH(os.Args[2]) }
	} else if len(os.Args) > 1 && os.Args[1] == "release-backup" {
		entry = func() error { return releaseBackupCLI(os.Args[2:]) }
	} else if len(os.Args) > 1 && os.Args[1] == "init-databases" {
		entry = func() error { return bootstrapCLI(os.Args[2:]) }
	} else if len(os.Args) > 1 && (os.Args[1] == "restore-start" || os.Args[1] == "restore-status" || os.Args[1] == "restore-recover") {
		entry = func() error { return restoreCLI(os.Args[1], os.Args[2:]) }
	} else if len(os.Args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: shop-go [serve | init-databases --data-dir NEW_DIR --owner USER [--telegram-id ID] | recover-owner-2fa /absolute/admin.sqlite3 | restore-start|restore-status|restore-recover DATA_DIR ARCHIVE PRE_RESTORE_ARCHIVE]")
		os.Exit(2)
	}
	if err := entry(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
