package main

import (
	"context"
	"database/sql"
)

// Explicit application modes are translated to the panel's zero wire values
// only at the provisioning boundary.
type unlimitedTerms struct {
	UnlimitedData     bool `json:"unlimited_data,omitempty"`
	UnlimitedValidity bool `json:"unlimited_validity,omitempty"`
}

func termValues(quota string, days int64, modes unlimitedTerms) (int64, int64, error) {
	var bytes int64
	var err error
	if !modes.UnlimitedData {
		bytes, err = quotaFromGB(quota)
		if err != nil {
			return 0, 0, err
		}
	}
	if !modes.UnlimitedValidity && (days < 1 || days > 3652059) {
		return 0, 0, errInvalid
	}
	if modes.UnlimitedValidity {
		days = 0
	}
	return bytes, days, nil
}

func readUnlimitedTerms(ctx context.Context, db schemaReader, table string, id int64) (unlimitedTerms, error) {
	var m unlimitedTerms
	switch table {
	case "shop_plans", "group_plans", "orders", "free_keys", "key_renewals", "go_automation_mandates", "group_plan_price_revisions":
	default:
		return m, errInvalid
	}
	var version int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return m, err
	}
	if version < 29 {
		return m, nil
	}
	err := db.QueryRowContext(ctx, "SELECT unlimited_data,unlimited_validity FROM "+table+" WHERE id=?", id).Scan(&m.UnlimitedData, &m.UnlimitedValidity)
	return m, err
}

func setUnlimitedTerms(ctx context.Context, c *sql.Conn, table string, id int64, m unlimitedTerms) error {
	switch table {
	case "shop_plans", "group_plans", "orders", "free_keys", "key_renewals", "go_automation_mandates", "group_plan_price_revisions":
	default:
		return errInvalid
	}
	var version int
	if err := c.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version < 29 {
		if m != (unlimitedTerms{}) {
			return errConflict
		}
		return nil
	}
	_, err := c.ExecContext(ctx, "UPDATE "+table+" SET unlimited_data=?,unlimited_validity=? WHERE id=?", m.UnlimitedData, m.UnlimitedValidity, id)
	return err
}

// Add preserves unlimited terms. Replace/reset may explicitly change them.
func calculateRenewalTerms(current renewalSnapshot, bytes, days, now int64, data, validity string, modes unlimitedTerms) (renewalLimits, error) {
	if (data != "keep" && data != "add" && data != "replace") || (validity != "keep" && validity != "add" && validity != "replace") {
		return renewalLimits{}, errInvalid
	}
	d, t := data, validity
	unlimitedData := data != "keep" && modes.UnlimitedData
	unlimitedTime := validity != "keep" && modes.UnlimitedValidity
	if unlimitedData || data == "add" && current.Quota == 0 {
		d = "keep"
	}
	if unlimitedTime || validity == "add" && current.Expiry == 0 {
		t = "keep"
	}
	result, err := calculateRenewal(current, bytes, days, now, d, t)
	if err != nil {
		return result, err
	}
	if unlimitedData {
		result.Quota = 0
	}
	if unlimitedTime {
		result.Expiry = 0
	}
	return result, nil
}
