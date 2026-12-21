package main

import (
	"context"
	"database/sql"
	"errors"
	"net/netip"
	"strings"
	"time"
)

const panelAuthDDL = `CREATE TABLE go_panel_auth (
    panel_id INTEGER PRIMARY KEY REFERENCES panels(id) ON DELETE CASCADE,
    mode TEXT NOT NULL CHECK(mode IN ('session','bearer')),
    token_enc TEXT NOT NULL DEFAULT '',
    private_cidr TEXT NOT NULL DEFAULT '',
    CHECK((mode='session' AND token_enc='') OR (mode='bearer' AND length(token_enc)>0)));`

func migratePanelAuth(ctx context.Context, shop *sql.DB) error {
	if err := migrateProvisioning(ctx, shop); err != nil {
		return err
	}
	return financeTransaction(ctx, shop, func(c *sql.Conn) error {
		version, err := identifySchema(ctx, c, "shop.sqlite3")
		if err != nil {
			return err
		}
		if version.version >= 4 {
			return nil
		}
		if _, err := c.ExecContext(ctx, panelAuthDDL+" PRAGMA user_version=4"); err != nil {
			return err
		}
		if _, err := identifySchema(ctx, c, "shop.sqlite3"); err != nil {
			return err
		}
		return integrity(ctx, c, "main")
	})
}

type panelRecord struct {
	panelSummary
	URL, Username, Mode, Private, PasswordEnc, TokenEnc string
}

const panelSelect = `SELECT p.id,coalesce(p.name,''),coalesce(p.share_host,''),coalesce(p.enabled,0),
coalesce(p.base_url,''),coalesce(p.username,''),coalesce(a.mode,'session'),coalesce(a.private_cidr,''),
coalesce(p.password_enc,''),coalesce(a.token_enc,'') FROM panels p LEFT JOIN go_panel_auth a ON a.panel_id=p.id`

func readPanel(ctx context.Context, db schemaReader, id int64) (panelRecord, error) {
	var p panelRecord
	err := db.QueryRowContext(ctx, panelSelect+` WHERE p.id=?`, id).Scan(&p.ID, &p.Name, &p.VPNHost, &p.Enabled, &p.URL, &p.Username, &p.Mode, &p.Private, &p.PasswordEnc, &p.TokenEnc)
	return p, err
}

func (p panelRecord) revision() string {
	return hashText(strings.Join([]string{p.Name, p.VPNHost, p.URL, p.Username, p.Mode, p.Private, p.PasswordEnc, p.TokenEnc}, "\x00"))
}

func permittedPrivate(raw string, allow []netip.Prefix) (netip.Prefix, error) {
	if raw == "" {
		return netip.Prefix{}, nil
	}
	p, err := netip.ParsePrefix(raw)
	if err != nil || p != p.Masked() || !p.Addr().IsPrivate() {
		return netip.Prefix{}, errInvalid
	}
	for _, rule := range allow {
		if rule.Bits() <= p.Bits() && rule.Contains(p.Addr()) {
			return p, nil
		}
	}
	return netip.Prefix{}, errInvalid
}

type panelEdit struct {
	Name, VPNHost, URL, Username, Mode, Private, Secret string
}

type panelStore struct {
	db      *sql.DB
	key     string
	private []netip.Prefix
	connect func(panelAccess) (*xuiClient, error)
}

func (s panelStore) access(p panelRecord) (panelAccess, error) {
	private, err := permittedPrivate(p.Private, s.private)
	if err != nil {
		return panelAccess{}, err
	}
	a := panelAccess{URL: p.URL, Mode: p.Mode, Username: p.Username, Private: private}
	sealed := p.PasswordEnc
	if p.Mode == "bearer" {
		sealed = p.TokenEnc
		a.Username = ""
	}
	value, err := openFernet(s.key, sealed, 8192)
	if err != nil {
		return panelAccess{}, errPanelAuth
	}
	if p.Mode == "bearer" {
		a.Token = string(value)
	} else {
		a.Password = string(value)
	}
	return a, nil
}

func cleanPanelText(value string, max int) bool {
	return len(value) > 0 && len(value) <= max && strings.TrimSpace(value) == value && !strings.ContainsAny(value, "\x00\r\n")
}

func (s panelStore) propose(previous panelRecord, input panelEdit, now time.Time) (panelRecord, error) {
	if !cleanPanelText(input.Name, 120) || !cleanPanelText(input.VPNHost, 255) || strings.ContainsAny(input.VPNHost, "/\\?#@ \t") || len(input.URL) > 2048 {
		return panelRecord{}, errInvalid
	}
	base, err := panelBase(input.URL)
	if err != nil {
		return panelRecord{}, errInvalid
	}
	if _, err := permittedPrivate(input.Private, s.private); err != nil {
		return panelRecord{}, errInvalid
	}
	if input.Mode != "bearer" && input.Mode != "session" {
		return panelRecord{}, errInvalid
	}
	if input.Mode == "session" && !cleanPanelText(input.Username, 256) {
		return panelRecord{}, errInvalid
	}
	if input.Mode == "bearer" && input.Username != "" {
		return panelRecord{}, errInvalid
	}
	p := panelRecord{panelSummary: panelSummary{ID: previous.ID, Name: input.Name, VPNHost: input.VPNHost, Enabled: previous.Enabled}, URL: base.String(), Username: input.Username, Mode: input.Mode, Private: input.Private}
	if input.Secret == "" {
		if previous.ID == 0 || previous.Mode != input.Mode || previous.Username != input.Username || previous.URL != p.URL || previous.Private != p.Private {
			return panelRecord{}, errInvalid
		}
		p.PasswordEnc, p.TokenEnc = previous.PasswordEnc, previous.TokenEnc
		return p, nil
	}
	if len(input.Secret) > 4096 || strings.ContainsAny(input.Secret, "\x00\r\n") {
		return panelRecord{}, errInvalid
	}
	secret, err := sealFernet(s.key, []byte(input.Secret), now)
	if err != nil {
		return panelRecord{}, errPanelAuth
	}
	if p.Mode == "bearer" {
		p.TokenEnc = secret
	} else {
		p.PasswordEnc = secret
	}
	return p, nil
}

func (s panelStore) test(ctx context.Context, p panelRecord) (int, error) {
	access, err := s.access(p)
	if err != nil {
		return 0, err
	}
	client, err := s.connect(access)
	if err != nil {
		return 0, err
	}
	defer client.http.CloseIdleConnections()
	rows, err := client.inbounds(ctx)
	if err != nil {
		return 0, err
	}
	return len(rows), nil
}

func savePanel(ctx context.Context, c *sql.Conn, p panelRecord, previous panelRecord, now time.Time) (int64, error) {
	if previous.ID == 0 {
		row, err := c.ExecContext(ctx, `INSERT INTO panels(name,base_url,username,password_enc,share_host,created) VALUES(?,?,?,?,?,?)`, p.Name, p.URL, p.Username, p.PasswordEnc, p.VPNHost, now.UTC().Format(time.RFC3339Nano))
		if err != nil {
			return 0, err
		}
		p.ID, err = row.LastInsertId()
		if err != nil {
			return 0, err
		}
	} else {
		live, err := readPanel(ctx, c, p.ID)
		if err != nil {
			return 0, err
		}
		if live.revision() != previous.revision() {
			return 0, errConflict
		}
		if _, err := c.ExecContext(ctx, `UPDATE panels SET name=?,base_url=?,username=?,password_enc=?,share_host=? WHERE id=?`, p.Name, p.URL, p.Username, p.PasswordEnc, p.VPNHost, p.ID); err != nil {
			return 0, err
		}
	}
	_, err := c.ExecContext(ctx, `INSERT INTO go_panel_auth(panel_id,mode,token_enc,private_cidr) VALUES(?,?,?,?) ON CONFLICT(panel_id) DO UPDATE SET mode=excluded.mode,token_enc=excluded.token_enc,private_cidr=excluded.private_cidr`, p.ID, p.Mode, p.TokenEnc, p.Private)
	return p.ID, err
}

func changePanel(ctx context.Context, c *sql.Conn, id int64, action string) error {
	if _, err := readPanel(ctx, c, id); err != nil {
		return err
	}
	switch action {
	case "enable", "disable":
		_, err := c.ExecContext(ctx, `UPDATE panels SET enabled=? WHERE id=?`, action == "enable", id)
		return err
	case "remove":
		var dependent int
		err := c.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM orders WHERE panel_id=? UNION ALL SELECT 1 FROM free_keys WHERE panel_id=? UNION ALL SELECT 1 FROM key_renewals WHERE panel_id=? UNION ALL SELECT 1 FROM go_provisioning_operations WHERE panel_id=? UNION ALL SELECT 1 FROM panel_monitoring WHERE panel_id=?)`, id, id, id, id, id).Scan(&dependent)
		if err != nil {
			return err
		}
		if dependent != 0 {
			return errConflict
		}
		_, err = c.ExecContext(ctx, `DELETE FROM panels WHERE id=?`, id)
		return err
	default:
		return errors.New("unknown panel action")
	}
}
