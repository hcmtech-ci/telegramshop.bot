package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

type healthPolicy struct {
	Enabled                                               bool
	Interval, Failures, Cooldown, DetailHours, HourlyDays int
	Warning, Critical                                     [3]int
	Hysteresis                                            int
	Recipients                                            string
	Revision, GlobalRevision                              int64
}

func defaultHealth() healthPolicy {
	return healthPolicy{Interval: 60, Failures: 3, Cooldown: 15, DetailHours: 24, HourlyDays: 7, Warning: [3]int{80, 80, 80}, Critical: [3]int{95, 95, 90}, Hysteresis: 5, Recipients: "owner"}
}
func (p healthPolicy) valid() bool {
	if p.Interval < 15 || p.Interval > 3600 || p.Failures < 2 || p.Failures > 10 || p.Cooldown < 1 || p.Cooldown > 1440 || p.DetailHours < 1 || p.DetailHours > 48 || p.HourlyDays < 1 || p.HourlyDays > 30 || p.Hysteresis < 1 || p.Hysteresis > 20 || (p.Recipients != "owner" && p.Recipients != "panels" && p.Recipients != "off") {
		return false
	}
	for i, n := range p.Warning {
		if n <= p.Hysteresis || n >= p.Critical[i] || p.Critical[i] > 100 {
			return false
		}
	}
	return true
}
func healthSettings(ctx context.Context, d schemaReader, id int64) (healthPolicy, error) {
	p := defaultHealth()
	var raw string
	if id > 0 {
		g, e := healthSettings(ctx, d, 0)
		if e != nil {
			return p, e
		}
		p = g
		p.GlobalRevision = g.Revision
		p.Revision = 0
		p.Enabled = false
	}
	err := d.QueryRowContext(ctx, "SELECT settings FROM health_policy WHERE scope=?", id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return p, nil
	}
	rev := p.GlobalRevision
	if err != nil || json.Unmarshal([]byte(raw), &p) != nil || !p.valid() {
		return p, errInvalid
	}
	p.GlobalRevision = rev
	return p, nil
}
func invalidateHealth(ctx context.Context, db *sql.DB) error {
	var v int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v); err != nil || v < 23 {
		return err
	}
	_, err := db.ExecContext(ctx, "UPDATE health_latest SET valid=0")
	return err
}

type healthSample struct {
	At, Next      int64
	HostWatermark int64
	State, API    string
	LatencyMS     *int64
	Host          *monitorReading
	Metrics       map[string]float64
	Streak        map[string]int
	Current       map[string]string
	Errors        []string
	Retries       int
}

func latestHealth(ctx context.Context, d schemaReader, panel int64) (healthSample, bool, error) {
	var s healthSample
	var valid bool
	var data string
	err := d.QueryRowContext(ctx, "SELECT data,valid FROM health_latest WHERE panel=?", panel).Scan(&data, &valid)
	if errors.Is(err, sql.ErrNoRows) {
		return s, false, nil
	}
	if err != nil {
		return s, false, err
	}
	err = json.Unmarshal([]byte(data), &s)
	return s, valid, err
}
func (w monitoringWorker) healthJobs(ctx context.Context) ([]panelMonitoringConfig, error) {
	global, err := healthSettings(ctx, w.shop, 0)
	if err != nil || !global.Enabled {
		return nil, err
	}
	rows, err := w.shop.QueryContext(ctx, `SELECT p.id,h.settings FROM panels p JOIN health_policy h ON h.scope=p.id LEFT JOIN health_latest l ON l.panel=p.id WHERE p.enabled=1 AND json_extract(h.settings,'$.Enabled')=1 AND (l.valid IS NOT 1 OR json_extract(l.data,'$.Next')<=?) ORDER BY coalesce(l.sampled,0),p.id LIMIT 32`, w.now().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var jobs []panelMonitoringConfig
	for rows.Next() {
		var id int64
		var data string
		var p healthPolicy
		if err := rows.Scan(&id, &data); err != nil {
			return nil, err
		}
		if json.Unmarshal([]byte(data), &p) != nil || !p.valid() {
			continue
		}
		p.GlobalRevision = global.Revision
		jobs = append(jobs, panelMonitoringConfig{id: id, interval: p.Interval, policy: &p})
	}
	return jobs, rows.Err()
}
func (w monitoringWorker) probe(ctx context.Context, c panelMonitoringConfig) pollResult {
	if c.policy != nil {
		p, e := healthSettings(ctx, w.shop, c.id)
		g, ge := healthSettings(ctx, w.shop, 0)
		if e != nil || ge != nil || !g.Enabled || !p.Enabled || p != *c.policy {
			return pollResult{config: c}
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	s := healthSample{At: w.now().Unix(), API: "unknown"}
	apiCtx, done := context.WithTimeout(ctx, 5*time.Second)
	defer done()
	client, err := w.panelCache.get(apiCtx, w.panels, c.id)
	if errors.Is(err, errPanelAuth) {
		s.API = "credentials"
	}
	if err == nil {
		ctx := apiCtx
		var gen uint64
		if client.access.Mode == "session" {
			gen, err = client.authenticate(ctx, 0)
		}
		if err == nil {
			start := time.Now()
			code, res, e := client.call(ctx, "GET", "/panel/api/server/status", nil)
			if code == 401 && client.access.Mode == "session" {
				if _, e = client.authenticate(ctx, gen); e == nil {
					code, res, e = client.call(ctx, "GET", "/panel/api/server/status", nil)
				}
			}
			if code > 0 {
				ms := time.Since(start).Milliseconds()
				s.LatencyMS = &ms
			}
			switch {
			case code == 429:
				s.API = "rate_limited"
			case code == 401 || code == 403:
				s.API = "credentials"
			case code == 404:
				s.API = "unsupported"
			case errors.Is(e, errPanelTransport) || code >= 500:
				s.API = "unreachable"
			case code == 200 && e == nil && res.Success && strings.HasPrefix(strings.TrimSpace(string(res.Object)), "{"):
				s.API = "reachable"
			default:
				s.API = "invalid_response"
			}
		} else if errors.Is(err, errPanelTransport) {
			s.API = "unreachable"
		} else {
			s.API = "authentication_failed"
		}
	}
	s.Host = w.monitors.read(ctx, w.panels, c.id, w.now)
	return pollResult{config: c, sample: s}
}
func classifyHealth(s *healthSample, prev healthSample, p healthPolicy) {
	s.Metrics = map[string]float64{}
	s.Streak = map[string]int{}
	s.Current = map[string]string{}
	s.State = "healthy"
	if s.LatencyMS != nil {
		s.Metrics["latency_ms"] = float64(*s.LatencyMS)
	}
	observed := map[string]string{}
	if s.API == "reachable" {
		observed["api"] = "healthy"
		s.Metrics["api_up"] = 1
	} else {
		s.Errors = append(s.Errors, s.API)
		s.State = "unknown"
		if s.API == "unreachable" {
			observed["api"] = "offline"
			s.Metrics["api_up"] = 0
		} else {
			observed["capability"] = "warning"
		}
	}
	if s.API == "reachable" {
		observed["capability"] = "healthy"
	}
	h := s.Host
	if h == nil {
		s.Errors = append(s.Errors, "agent_unavailable")
		observed["agent"] = "warning"
		s.State = "unknown"
	} else {
		observed["agent"] = "healthy"
		if h.CPU != nil {
			s.Metrics["cpu"] = *h.CPU
		}
		for k, b := range map[string]*monitorBytes{"ram": h.Memory, "disk": h.Disk} {
			if monitorTotals(b) != nil {
				s.Metrics[k] = 100 * (*b.Used / *b.Total)
				s.Metrics[k+"_available_bytes"] = *b.Total - *b.Used
			}
		}
		for k, n := range map[string]*float64{"rx": h.Network.RX, "tx": h.Network.TX} {
			if n != nil {
				s.Metrics[k] = *n
			}
		}
		for k, v := range map[string]*string{"panel": h.Services.Panel, "xray": h.Services.Xray} {
			if v == nil {
				s.State = "unknown"
				continue
			}
			observed[k] = "healthy"
			s.Metrics[k+"_up"] = 1
			if *v == "down" {
				observed[k] = "critical"
				s.Metrics[k+"_up"] = 0
			}
		}
		for i, k := range []string{"cpu", "ram", "disk"} {
			x, ok := s.Metrics[k]
			if !ok {
				s.State = "unknown"
				continue
			}
			old := prev.Current[k]
			observed[k] = "healthy"
			if x >= float64(p.Warning[i]) || old != "" && x >= float64(p.Warning[i]-p.Hysteresis) {
				observed[k] = "warning"
			}
			if x >= float64(p.Critical[i]) || old == "critical" && x >= float64(p.Critical[i]-p.Hysteresis) {
				observed[k] = "critical"
			}
		}
	}
	for k, v := range prev.Current {
		s.Current[k] = v
	}
	for k, v := range observed {
		key := k + "_" + v
		s.Streak[key] = min(p.Failures, prev.Streak[key]+1)
		if s.Streak[key] >= p.Failures {
			if v == "healthy" {
				delete(s.Current, k)
			} else {
				s.Current[k] = v
			}
		} else if v != "healthy" && s.State == "healthy" {
			s.State = "unknown"
		}
	}
	rank := map[string]int{"warning": 1, "critical": 2, "offline": 3}
	for _, v := range s.Current {
		if rank[v] > rank[s.State] {
			s.State = v
		}
	}
	delay := time.Duration(p.Interval) * time.Second
	if s.API != "reachable" {
		s.Retries = min(prev.Retries+1, 5)
		delay = min(time.Hour, jitterPanelSyncDelay(delay<<s.Retries, delay))
	}
	s.Next = s.At + int64(delay/time.Second)
}

type healthBucket struct {
	Count map[string]int
	Mean  map[string]float64
}

func (w monitoringWorker) recordHealth(ctx context.Context, r pollResult) error {
	id, p, s := r.config.id, *r.config.policy, r.sample
	return financeTransaction(ctx, w.shop, func(c *sql.Conn) error {
		g, err := healthSettings(ctx, c, 0)
		if err != nil || !g.Enabled {
			return errConflict
		}
		current, err := healthSettings(ctx, c, id)
		if err != nil || current != p || !p.Enabled {
			return errConflict
		}
		prev, valid, err := latestHealth(ctx, c, id)
		if err != nil || prev.At >= s.At || w.now().Unix()-s.At > 15 || s.At > w.now().Unix() {
			return errConflict
		}
		if !valid || s.At > prev.Next+int64(p.Interval*2) {
			prev.Streak = nil
		}
		s.HostWatermark = prev.HostWatermark
		if s.Host != nil && (!s.Host.fresh(w.now()) || s.HostWatermark >= s.Host.SampledAt) {
			s.Host = nil
		}
		if s.Host != nil {
			s.HostWatermark = s.Host.SampledAt
		}
		classifyHealth(&s, prev, p)
		data, err := json.Marshal(s)
		if err != nil {
			return err
		}
		if _, err = c.ExecContext(ctx, "INSERT OR REPLACE INTO health_latest VALUES(?,?,1,?)", id, s.At, string(data)); err != nil {
			return err
		}
		if _, err = c.ExecContext(ctx, "INSERT INTO health_samples VALUES(?,?,?)", id, s.At, string(data)); err != nil {
			return err
		}
		hour := s.At / 3600
		var raw string
		b := healthBucket{map[string]int{}, map[string]float64{}}
		err = c.QueryRowContext(ctx, "SELECT data FROM health_hours WHERE panel=? AND hour=?", id, hour).Scan(&raw)
		if err == nil {
			if json.Unmarshal([]byte(raw), &b) != nil || b.Count == nil || b.Mean == nil {
				return errInvalid
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		for k, x := range s.Metrics {
			b.Count[k]++
			b.Mean[k] += (x - b.Mean[k]) / float64(b.Count[k])
		}
		data, err = json.Marshal(b)
		if err != nil {
			return err
		}
		if _, err = c.ExecContext(ctx, "INSERT OR REPLACE INTO health_hours VALUES(?,?,?)", id, hour, string(data)); err != nil {
			return err
		}
		if _, err = c.ExecContext(ctx, "DELETE FROM health_samples WHERE panel=? AND sampled<=?", id, s.At-int64(p.DetailHours)*3600); err != nil {
			return err
		}
		if _, err = c.ExecContext(ctx, "DELETE FROM health_hours WHERE panel=? AND hour<=?", id, hour-int64(p.HourlyDays)*24); err != nil {
			return err
		}
		events := map[string]string{}
		for k, v := range s.Current {
			if prev.Current[k] != v {
				events[k] = v
			}
		}
		for k := range prev.Current {
			if s.Current[k] == "" {
				events[k] = "recovered"
			}
		}
		for k, v := range events {
			event := k + "_" + v
			var last int64
			if err = c.QueryRowContext(ctx, "SELECT coalesce(max(at),0) FROM health_events WHERE panel=? AND event=? AND notified=1", id, event).Scan(&last); err != nil {
				return err
			}
			notify := p.Recipients != "off" && (last == 0 || s.At-last >= int64(p.Cooldown*60))
			result, e := c.ExecContext(ctx, "INSERT INTO health_events(panel,at,event,notified) VALUES(?,?,?,?)", id, s.At, event, notify)
			if e != nil {
				return e
			}
			if notify {
				seq, _ := result.LastInsertId()
				if e = queueHealth(ctx, c, w.admin, p, id, event, fmt.Sprintf("metric-%d-%d", seq, s.At), s.At); e != nil {
					return e
				}
			}
		}
		_, err = c.ExecContext(ctx, "DELETE FROM health_events WHERE panel=? AND at<?", id, s.At-int64(p.HourlyDays)*86400)
		return err
	})
}
