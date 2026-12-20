package main

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"mime"
	"net/http"
	"regexp"
	"strconv"
	"sync"
	"time"
)

type monitorBytes struct {
	Used  *float64 `json:"used"`
	Total *float64 `json:"total"`
}

// Decimal strings preserve the full kernel counter precision in browsers.
type monitorCounters struct {
	RX    string `json:"rx_bytes"`
	TX    string `json:"tx_bytes"`
	Scope string `json:"scope"`
}

func validMonitorCounters(c *monitorCounters) bool {
	if c == nil || (c.Scope != "interface" && c.Scope != "all-non-loopback") {
		return false
	}
	for _, value := range []string{c.RX, c.TX} {
		n, err := strconv.ParseUint(value, 10, 64)
		if err != nil || strconv.FormatUint(n, 10) != value {
			return false
		}
	}
	return true
}

type monitorReading struct {
	Cores     *int          `json:"cpu_cores"`
	SampledAt int64         `json:"sampled_at"`
	CPU       *float64      `json:"cpu_percent"`
	Memory    *monitorBytes `json:"memory"`
	Disk      *monitorBytes `json:"disk"`
	Network   struct {
		RX *float64 `json:"rx_bytes_per_sec"`
		TX *float64 `json:"tx_bytes_per_sec"`
	} `json:"network"`
	Counters *monitorCounters `json:"network_totals,omitempty"`
	Uptime   *float64         `json:"uptime_seconds"`
	Services struct {
		Panel *string `json:"panel"`
		Xray  *string `json:"xray"`
	} `json:"services"`
}

func (r *monitorReading) fresh(now time.Time) bool {
	return r != nil && r.SampledAt >= now.Unix()-25 && r.SampledAt <= now.Unix()+5
}
func monitorNumber(v *float64, max float64) *float64 {
	if v == nil || math.IsNaN(*v) || *v < 0 || *v > max {
		return nil
	}
	return v
}
func monitorTotals(pair *monitorBytes) *monitorBytes {
	if pair == nil || monitorNumber(pair.Used, math.MaxInt64) == nil || monitorNumber(pair.Total, math.MaxInt64) == nil || *pair.Total == 0 || *pair.Used > *pair.Total {
		return nil
	}
	return pair
}
func monitorStatus(status *string) *string {
	if status == nil || (*status != "up" && *status != "down") {
		return nil
	}
	return status
}
func decodeMonitor(data []byte, now time.Time) *monitorReading {
	var r monitorReading
	if json.Unmarshal(data, &r) != nil || !r.fresh(now) {
		return nil
	}
	if r.Cores != nil && (*r.Cores < 1 || *r.Cores > 65536) {
		r.Cores = nil
	}
	r.CPU = monitorNumber(r.CPU, 100)
	r.Memory = monitorTotals(r.Memory)
	r.Disk = monitorTotals(r.Disk)
	r.Network.RX = monitorNumber(r.Network.RX, math.MaxInt64)
	r.Network.TX = monitorNumber(r.Network.TX, math.MaxInt64)
	if !validMonitorCounters(r.Counters) {
		r.Counters = nil
	}
	r.Uptime = monitorNumber(r.Uptime, 1<<53-1)
	r.Services.Panel = monitorStatus(r.Services.Panel)
	r.Services.Xray = monitorStatus(r.Services.Xray)
	return &r
}

var monitorToken = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

func fetchMonitor(ctx context.Context, client *http.Client, endpoint, token string, now func() time.Time) *monitorReading {
	url, err := panelBase(endpoint)
	if err != nil || url.Path != "/metrics" || url.String() != endpoint || !monitorToken.MatchString(token) {
		return nil
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil
	}
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := client.Do(request)
	if err != nil {
		return nil
	}
	defer response.Body.Close()
	media, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil || media != "application/json" || response.StatusCode != 200 {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 4097))
	if err != nil || len(data) > 4096 {
		return nil
	}
	return decodeMonitor(data, now())
}

type cachedMonitor struct {
	revision string
	fetched  time.Time
	reading  *monitorReading
	lastGood time.Time
}
type monitorReads struct {
	mu    sync.Mutex
	cache map[int64]cachedMonitor
	slots chan struct{}
	locks [64]sync.Mutex
}

func (m *monitorReads) read(ctx context.Context, store panelStore, id int64, clock func() time.Time) *monitorReading {
	lock := &m.locks[uint64(id)%uint64(len(m.locks))]
	lock.Lock()
	defer lock.Unlock()
	if ctx.Err() != nil {
		return nil
	}
	var endpoint, encrypted, private string
	err := store.db.QueryRowContext(ctx, `SELECT m.endpoint,m.token_enc,coalesce(a.private_cidr,'') FROM panel_monitoring m JOIN panels p ON p.id=m.panel_id LEFT JOIN go_panel_auth a ON a.panel_id=p.id WHERE p.enabled=1 AND p.id=?`, id).Scan(&endpoint, &encrypted, &private)
	if err != nil {
		return nil
	}
	revision := hashText(endpoint + "\x00" + encrypted + "\x00" + private)
	m.mu.Lock()
	cached := m.cache[id]
	m.mu.Unlock()
	if cached.revision == revision && clock().Sub(cached.fetched) < 5*time.Second {
		if cached.reading.fresh(clock()) {
			return cached.reading
		}
		return nil
	}
	select {
	case m.slots <- struct{}{}:
		defer func() { <-m.slots }()
	case <-ctx.Done():
		return nil
	}
	prefix, err := permittedPrivate(private, store.private)
	if err != nil {
		return nil
	}
	token, err := openFernet(store.key, encrypted, 8192)
	if err != nil {
		return nil
	}
	client := &http.Client{Transport: panelTransport(prefix), Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	reading := fetchMonitor(ctx, client, endpoint, string(token), clock)
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.cache) >= 64 {
		for id := range m.cache {
			delete(m.cache, id)
			break
		}
	}
	lastGood := time.Time{}
	if cached.revision == revision {
		lastGood = cached.lastGood
		if reading == nil && cached.reading != nil && cached.reading.fresh(clock()) {
			reading = cached.reading
		}
	}
	if reading != nil {
		lastGood = clock()
	}
	m.cache[id] = cachedMonitor{revision: revision, fetched: clock(), reading: reading, lastGood: lastGood}
	return reading
}

func (m *monitorReads) lastSuccess(id int64) *int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.cache[id]
	if !ok || entry.lastGood.IsZero() {
		return nil
	}
	stamp := entry.lastGood.Unix()
	return &stamp
}
