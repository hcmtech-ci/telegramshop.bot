package main

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type appConfig struct {
	addr, origin, adminPath, shopPath, key string
	trusted                                map[netip.Addr]bool
	finance                                *sql.DB
	financeEnabled                         bool
	botToken                               string
	provision                              provisionRemote
	renewal                                renewalRemote
	panelPrivate                           []netip.Prefix
	panelConnect                           func(panelAccess) (*xuiClient, error)
	panelStore                             panelStore
	panelCache                             *panelReadCache
	monitors                               *monitorReads
	targetValidator                        targetValidator
}

func readAppConfig(get func(string) string) (appConfig, error) {
	c := appConfig{addr: get("GO_ADMIN_BIND"), origin: get("ADMIN_WEB_ORIGIN"), adminPath: get("ADMIN_DB_PATH"), shopPath: get("DB_PATH"), key: get("FERNET_KEY"), trusted: map[netip.Addr]bool{}}
	c.financeEnabled = get("GO_ENABLE_FINANCE") == "1"
	if c.financeEnabled {
		c.botToken = get("BOT_TOKEN")
		if raw := get("GO_PANEL_PRIVATE_CIDRS"); raw != "" {
			for _, entry := range strings.Split(raw, ",") {
				p, err := netip.ParsePrefix(strings.TrimSpace(entry))
				if err != nil || p != p.Masked() || !p.Addr().IsPrivate() {
					return c, errors.New("GO_PANEL_PRIVATE_CIDRS must contain private network prefixes")
				}
				c.panelPrivate = append(c.panelPrivate, p)
			}
		}
	}
	if c.addr == "" {
		c.addr = "127.0.0.1:8099"
	}
	host, rawPort, err := net.SplitHostPort(c.addr)
	ip, ipErr := netip.ParseAddr(host)
	port, portErr := strconv.Atoi(rawPort)
	if err != nil || ipErr != nil || !ip.IsLoopback() || portErr != nil || port < 1 || port > 65535 {
		return c, errors.New("GO_ADMIN_BIND must be a loopback IP and port")
	}
	u, err := url.Parse(c.origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || c.origin != "https://"+u.Host {
		return c, errors.New("ADMIN_WEB_ORIGIN must be an exact HTTPS origin")
	}
	if !filepath.IsAbs(c.adminPath) || !filepath.IsAbs(c.shopPath) || filepath.Dir(filepath.Clean(c.adminPath)) != filepath.Dir(filepath.Clean(c.shopPath)) {
		return c, errors.New("ADMIN_DB_PATH and DB_PATH must be absolute paths in the same data directory")
	}
	if _, err := fernetKey(c.key); err != nil {
		return c, errors.New("FERNET_KEY is invalid")
	}
	if raw := get("GO_TRUSTED_PROXIES"); raw != "" {
		for _, value := range strings.Split(raw, ",") {
			address, err := netip.ParseAddr(strings.TrimSpace(value))
			if err != nil || address.Zone() != "" {
				return c, errors.New("GO_TRUSTED_PROXIES must contain explicit IP addresses")
			}
			c.trusted[address.Unmap()] = true
		}
	}
	return c, nil
}

func applicationRouter(store securityStore, config appConfig, clock func() time.Time, notify ...func(context.Context, int64) error) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		if err := store.db.PingContext(r.Context()); err != nil {
			http.Error(w, "database unavailable", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.Handle("/", securityAPI(store, config.origin, config.trusted, clock, notify...))
	if config.finance != nil {
		finance := financeStore{config.finance, store}
		connect := config.panelConnect
		if connect == nil {
			connect = newXUIClient
		}
		panels := config.panelStore
		if panels.db == nil {
			panels = panelStore{db: config.finance, key: store.key, private: config.panelPrivate, connect: connect}
		}
		cache := config.panelCache
		if cache == nil {
			cache = &panelReadCache{clients: map[int64]cachedPanelClient{}}
		}
		monitors := config.monitors
		if monitors == nil {
			monitors = &monitorReads{cache: map[int64]cachedMonitor{}, slots: make(chan struct{}, 4)}
		}
		provision := config.provision
		if provision == nil {
			provision = xuiProvision{panels, cache}
		}
		renewal := config.renewal
		if renewal == nil {
			renewal = xuiRenewal{panels, cache}
		}
		mountFinance(mux, finance, config.origin, clock, provision, renewal)
		mountPanels(mux, store, panels, cache, monitors, clock, config.origin)
		if config.botToken != "" {
			validator := config.targetValidator
			if validator == nil {
				validator, _ = provision.(targetValidator)
			}
			mountCustomerFinance(mux, finance, config.botToken, clock, panels, cache, validator)
		}
	}
	return mux
}

func runApplication() error {
	config, err := readAppConfig(os.Getenv)
	if err != nil {
		return err
	}
	release, err := holdRuntime(context.Background(), filepath.Dir(config.shopPath))
	if err != nil {
		return err
	}
	defer release()
	if err := checkRestoreState(filepath.Dir(config.adminPath)); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", sqliteURI(config.adminPath, "rw")+"&_txlock=immediate&_pragma=foreign_keys(1)&_pragma=busy_timeout(3000)")
	if err != nil {
		return errors.New("could not open Admin database")
	}
	defer db.Close()
	db.SetMaxOpenConns(2)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		return errors.New("could not connect to existing Admin database")
	}
	if err := migratePythonBaseline(ctx, db, pythonAdminSchema); err != nil {
		return err
	}
	if config.financeEnabled {
		if filepath.Base(config.shopPath) != "shop.sqlite3" || filepath.Base(config.adminPath) != "admin.sqlite3" {
			return errors.New("finance requires the canonical restore database filenames")
		}
		shop, err := sql.Open("sqlite", sqliteURI(config.shopPath, "rw")+"&_pragma=busy_timeout(3000)")
		if err != nil {
			return err
		}
		defer shop.Close()
		if err := migratePanelMonitoring(ctx, shop); err != nil {
			return err
		}
		if err := recoverInterruptedProvisioning(ctx, shop, time.Now()); err != nil {
			return err
		}
		if err := recoverInterruptedRenewals(ctx, shop); err != nil {
			return err
		}
		config.finance = shop
		connect := config.panelConnect
		if connect == nil {
			connect = newXUIClient
		}
		config.panelStore = panelStore{db: shop, key: config.key, private: config.panelPrivate, connect: connect}
		config.panelCache = &panelReadCache{clients: map[int64]cachedPanelClient{}}
		config.monitors = &monitorReads{cache: map[int64]cachedMonitor{}, slots: make(chan struct{}, 2)}
	}
	if config.financeEnabled {
		worker := monitoringWorker{shop: config.finance, admin: db, panels: config.panelStore, panelCache: config.panelCache,
			monitors: config.monitors, botToken: config.botToken, now: time.Now}
		return serveWithBackground(config.addr, applicationRouter(securityStore{db, config.key}, config, time.Now), worker.run)
	}
	return serve(config.addr, applicationRouter(securityStore{db, config.key}, config, time.Now))
}
