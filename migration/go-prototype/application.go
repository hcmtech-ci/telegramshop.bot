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
	miniAppURL                             string
	reminderInterval                       time.Duration
	lowQuotaPercent                        int
	trusted                                map[netip.Addr]bool
	finance                                *sql.DB
	financeEnabled                         bool
	telegramEnabled                        bool
	botToken                               string
	provision                              provisionRemote
	renewal                                renewalRemote
	panelPrivate                           []netip.Prefix
	panelConnect                           func(panelAccess) (*xuiClient, error)
	panelStore                             panelStore
	panelCache                             *panelReadCache
	monitors                               *monitorReads
	targetValidator                        targetValidator
	capacity                               *capacityService
	syncer                                 *panelSyncService
}

func readAppConfig(get func(string) string) (appConfig, error) {
	c := appConfig{addr: get("GO_ADMIN_BIND"), origin: get("ADMIN_WEB_ORIGIN"), adminPath: get("ADMIN_DB_PATH"), shopPath: get("DB_PATH"), key: get("FERNET_KEY"), trusted: map[netip.Addr]bool{}}
	c.financeEnabled = get("GO_ENABLE_FINANCE") == "1"
	c.telegramEnabled = get("GO_ENABLE_TELEGRAM_BOT") == "1"
	if c.telegramEnabled && !c.financeEnabled {
		return c, errors.New("GO_ENABLE_TELEGRAM_BOT requires GO_ENABLE_FINANCE=1")
	}
	if c.financeEnabled {
		interval := 15
		if raw := strings.TrimSpace(get("GO_REMINDER_INTERVAL_MINUTES")); raw != "" {
			parsed, err := strconv.Atoi(raw)
			if err != nil || parsed < 1 || parsed > 1440 {
				return c, errors.New("GO_REMINDER_INTERVAL_MINUTES must be between 1 and 1440")
			}
			interval = parsed
		}
		quotaPercent := 10
		if raw := strings.TrimSpace(get("GO_LOW_QUOTA_PERCENT")); raw != "" {
			parsed, err := strconv.Atoi(raw)
			if err != nil || parsed < 1 || parsed > 50 {
				return c, errors.New("GO_LOW_QUOTA_PERCENT must be between 1 and 50")
			}
			quotaPercent = parsed
		}
		c.reminderInterval = time.Duration(interval) * time.Minute
		c.lowQuotaPercent = quotaPercent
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
	containerBind := get("GO_CONTAINER_BIND") == "1" && host == "0.0.0.0"
	if err != nil || ipErr != nil || (!ip.IsLoopback() && !containerBind) || portErr != nil || port < 1 || port > 65535 {
		return c, errors.New("GO_ADMIN_BIND must be a loopback IP and port")
	}
	u, err := url.Parse(c.origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || c.origin != "https://"+u.Host {
		return c, errors.New("ADMIN_WEB_ORIGIN must be an exact HTTPS origin")
	}
	miniOrigin := strings.TrimSpace(get("MINI_APP_ORIGIN"))
	if miniOrigin != "" {
		mini, parseErr := url.Parse(miniOrigin)
		if parseErr != nil || mini.Scheme != "https" || mini.Hostname() == "" || miniOrigin != "https://"+mini.Host || mini.Path != "" || mini.RawQuery != "" || mini.Fragment != "" || strings.EqualFold(mini.Hostname(), u.Hostname()) {
			return c, errors.New("MINI_APP_ORIGIN must be a separate exact HTTPS origin")
		}
		c.miniAppURL = miniOrigin + "/mini"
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
	mountConsoleUI(mux, store, clock)
	mountMiniUI(mux)
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		if err := store.db.PingContext(r.Context()); err != nil {
			http.Error(w, "database unavailable", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.Handle("/", securityAPI(store, config.origin, config.trusted, clock, notify...))
	if config.finance != nil {
		mountDashboard(mux, store, config.finance, clock)
		mountConsoleShop(mux, store, config.finance, clock)
		var supportAPI *telegramAPI
		if config.telegramEnabled {
			supportAPI = newTelegramAPI(config.botToken)
		}
		mountConsoleSystem(mux, store, config.finance, config.origin, clock, config.botToken, consoleBotOptions{api: supportAPI, interval: int(config.reminderInterval / time.Minute), quota: config.lowQuotaPercent, enabled: config.telegramEnabled})
		mountConsolePaymentAccounts(mux, store, config.finance, clock, config.origin)
		mountConsoleProof(mux, store, config.finance, clock, newTelegramAPI(config.botToken))
		finance := financeStore{shop: config.finance, security: store, capacity: config.capacity}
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
		if finance.capacity == nil {
			finance.capacity = &capacityService{shop: config.finance, panels: panels, cache: cache, now: clock}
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
		mountPanels(mux, store, panels, cache, monitors, finance.capacity, clock, config.origin)
		mountServerGroups(mux, store, config.finance, clock, config.origin)
		mountGroupPlans(mux, store, config.finance, clock, config.origin)
		mountAutomationAdmin(mux, store, config.finance, clock, config.origin)
		if config.syncer == nil {
			config.syncer = &panelSyncService{shop: config.finance, panels: panels, cache: cache, capacity: finance.capacity, now: clock}
		}
		mountCapacity(mux, store, config.finance, finance.capacity, clock, config.origin, config.syncer)
		if config.botToken != "" {
			validator := config.targetValidator
			if validator == nil {
				validator, _ = provision.(targetValidator)
			}
			mountCustomerFinance(mux, finance, config.botToken, clock, panels, cache, validator, config.miniAppURL)
			mountMiniCustomer(mux, finance, config.botToken, configuredMiniOrigin(config.miniAppURL), clock, panels, cache, provision)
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
		if err := migrateGroupPlans(ctx, shop); err != nil {
			return err
		}
		if err := migrateUnlimitedTerms(ctx, shop); err != nil {
			return err
		}
		settings, err := loadBotSettings(ctx, shop, config.key, config.botToken, int(config.reminderInterval/time.Minute), config.lowQuotaPercent)
		if err != nil {
			return errors.New("could not load protected bot settings")
		}
		config.botToken = settings.token
		config.reminderInterval = time.Duration(settings.interval) * time.Minute
		config.lowQuotaPercent = settings.quota
		if config.telegramEnabled && config.botToken == "" {
			return errors.New("bot credential is required when Telegram is enabled")
		}
		if config.telegramEnabled {
			if err := migrateTelegram(ctx, shop); err != nil {
				return err
			}
			if err := recoverInterruptedRedeems(ctx, shop, time.Now()); err != nil {
				return err
			}
			bot := newGoTelegramBot(shop, securityStore{db: db, key: config.key}, config.panelStore, config.panelCache, config.botToken)
			if err := bot.recoverBroadcasts(ctx, time.Now()); err != nil {
				return err
			}
		}
		if err := migratePanelSync(ctx, shop); err != nil {
			return err
		}
		if err := invalidateHealth(ctx, shop); err != nil {
			return err
		}
		if err := recoverInterruptedPanelSync(ctx, shop, time.Now().UTC()); err != nil {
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
		config.capacity = &capacityService{shop: shop, panels: config.panelStore, cache: config.panelCache, now: time.Now}
		config.syncer = &panelSyncService{shop: shop, panels: config.panelStore, cache: config.panelCache, capacity: config.capacity, now: time.Now}
		config.monitors = &monitorReads{cache: map[int64]cachedMonitor{}, slots: make(chan struct{}, 2)}
	}
	if config.financeEnabled {
		worker := monitoringWorker{shop: config.finance, admin: db, panels: config.panelStore, panelCache: config.panelCache,
			monitors: config.monitors, botToken: config.botToken, now: time.Now, started: time.Now()}
		security := securityStore{db, config.key}
		background := func(ctx context.Context) {
			go worker.run(ctx)
			go worker.runRecoveryEvidence(ctx)
			go worker.pollCapacityAlerts(ctx, config.capacity)
			if config.syncer != nil {
				go config.syncer.run(ctx)
			}
			if config.telegramEnabled {
				bot := newGoTelegramBot(config.finance, security, config.panelStore, config.panelCache, config.botToken)
				bot.capacity = config.capacity
				bot.miniAppURL = config.miniAppURL
				bot.reminderInterval = config.reminderInterval
				bot.lowQuotaPercent = config.lowQuotaPercent
				go bot.runFinancialOutbox(ctx)
				go bot.runBroadcastWorker(ctx)
				go bot.runReminderWorker(ctx)
				automation := automationWorker{shop: config.finance, finance: financeStore{shop: config.finance, security: security, capacity: config.capacity},
					provision: xuiProvision{config.panelStore, config.panelCache}, renewal: xuiRenewal{config.panelStore, config.panelCache}, botToken: config.botToken, now: time.Now}
				go automation.run(ctx)
				bot.run(ctx)
			}
		}
		return serveWithBackground(config.addr, applicationRouter(security, config, time.Now), background)
	}
	return serve(config.addr, applicationRouter(securityStore{db, config.key}, config, time.Now))
}
