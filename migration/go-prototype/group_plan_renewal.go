package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

func customerKeyGroupID(ctx context.Context, db schemaReader, user int64, kind string, keyID int64) (int64, error) {
	if user < 1 || keyID < 1 || (kind != "order" && kind != "free") {
		return 0, errInvalid
	}
	query := `SELECT coalesce(o.server_group_id,a.group_id,0) FROM orders o
		LEFT JOIN panel_group_assignments a ON a.panel_id=o.panel_id
		WHERE o.id=? AND o.user_id=? AND o.status='completed' AND o.deleted_at IS NULL AND o.client_info IS NOT NULL AND o.panel_id IS NOT NULL AND o.inbound_id IS NOT NULL`
	if kind == "free" {
		query = `SELECT coalesce(g.group_id,a.group_id,0) FROM free_keys f
			LEFT JOIN free_key_allocation_groups g ON g.free_key_id=f.id LEFT JOIN panel_group_assignments a ON a.panel_id=f.panel_id
			WHERE f.id=? AND f.user_id=? AND f.deleted_at IS NULL AND f.client_info IS NOT NULL AND f.panel_id IS NOT NULL AND f.inbound_id IS NOT NULL`
	}
	var group int64
	if err := db.QueryRowContext(ctx, query, keyID, user).Scan(&group); err != nil {
		return 0, err
	}
	if group < 1 {
		return 0, errConflict
	}
	return group, nil
}

// requestGroupPlanRenewalRecord is shared by Telegram and the Mini App. It
// snapshots the selected offer while holding the same transaction that checks
// key ownership, key group, pending renewal interlocks, and the displayed price.
func requestGroupPlanRenewalRecord(ctx context.Context, shop *sql.DB, user int64, kind string, keyID, groupPlanID, quotedMMK int64, now time.Time, automation ...automationClaim) (int64, bool, error) {
	if (kind != "order" && kind != "free") || user < 1 || keyID < 1 || groupPlanID < 1 || quotedMMK < 1 {
		return 0, false, errInvalid
	}
	if len(automation) > 1 || (len(automation) == 1 && (automation[0].Kind != "renewal" || automation[0].Customer != user || automation[0].KeyID != keyID || automation[0].GroupPlanID != groupPlanID || automation[0].Price != quotedMMK)) {
		return 0, false, errInvalid
	}
	var renewalID int64
	created := false
	err := financeTransaction(ctx, shop, func(c *sql.Conn) error {
		var panel, inbound, group int64
		var raw, keyName string
		query := `SELECT o.panel_id,o.inbound_id,o.client_info,o.plan,coalesce(o.server_group_id,a.group_id,0)
			FROM orders o LEFT JOIN panel_group_assignments a ON a.panel_id=o.panel_id
			WHERE o.id=? AND o.user_id=? AND o.status='completed' AND o.deleted_at IS NULL AND o.client_info IS NOT NULL AND o.panel_id IS NOT NULL AND o.inbound_id IS NOT NULL`
		if kind == "free" {
			query = `SELECT f.panel_id,f.inbound_id,f.client_info,f.plan,coalesce(g.group_id,a.group_id,0)
				FROM free_keys f LEFT JOIN free_key_allocation_groups g ON g.free_key_id=f.id LEFT JOIN panel_group_assignments a ON a.panel_id=f.panel_id
				WHERE f.id=? AND f.user_id=? AND f.deleted_at IS NULL AND f.client_info IS NOT NULL AND f.panel_id IS NOT NULL AND f.inbound_id IS NOT NULL`
		}
		if err := c.QueryRowContext(ctx, query, keyID, user).Scan(&panel, &inbound, &raw, &keyName, &group); err != nil {
			return err
		}
		if group < 1 {
			return errConflict
		}
		var info map[string]any
		if json.Unmarshal([]byte(raw), &info) != nil {
			return errInvalid
		}
		email, _ := info["email"].(string)
		if email == "" {
			return errInvalid
		}
		var name, quota string
		var days, price, offerGroup, planRevision int64
		var source sql.NullInt64
		if err := c.QueryRowContext(ctx, `SELECT group_id,name,quota_gb,validity_days,price_mmk,source_plan_id,(SELECT max(revision) FROM group_plan_price_revisions WHERE group_plan_id=group_plans.id) FROM group_plans WHERE id=? AND active=1`, groupPlanID).
			Scan(&offerGroup, &name, &quota, &days, &price, &source, &planRevision); err != nil || offerGroup != group {
			return errConflict
		}
		if price != quotedMMK {
			return errConflict
		}
		var automationID any
		if len(automation) == 1 {
			m := automation[0]
			var state, mandateKind string
			var approvedPrice, approvedRevision, approvedGroup, approvedPlan int64
			var globalEnabled, renewalEnabled, claimCount int
			if err := c.QueryRowContext(ctx, `SELECT state,kind,approved_price_mmk,plan_revision,group_id,group_plan_id FROM go_automation_mandates WHERE id=? AND customer_id=? AND revision=?`, m.MandateID, user, m.MandateRevision).Scan(&state, &mandateKind, &approvedPrice, &approvedRevision, &approvedGroup, &approvedPlan); err != nil {
				return err
			}
			if state != "active" || mandateKind != "renewal" || approvedPrice != price || approvedRevision != planRevision || approvedGroup != group || approvedPlan != groupPlanID {
				return errConflict
			}
			if err := c.QueryRowContext(ctx, `SELECT enabled,renewal_enabled FROM go_automation_policy WHERE id=1`).Scan(&globalEnabled, &renewalEnabled); err != nil || globalEnabled != 1 || renewalEnabled != 1 {
				return errConflict
			}
			if err := c.QueryRowContext(ctx, `SELECT count(*) FROM go_automation_executions WHERE id=? AND mandate_id=? AND state='claimed'`, m.ID, m.MandateID).Scan(&claimCount); err != nil || claimCount != 1 {
				return errConflict
			}
			automationID = m.ID
		}
		modes, e := readUnlimitedTerms(ctx, c, "group_plans", groupPlanID)
		if e != nil {
			return e
		}
		_, _, err := termValues(quota, days, modes)
		if err != nil {
			return errInvalid
		}
		bytes, err := quotaFromGB(quota)
		if err != nil {
			return errInvalid
		}
		keyKind := map[string]string{"order": "o", "free": "f"}[kind]
		var existingID, existingOffer, existingPrice, existingBytes, existingDays int64
		var existingAutomation string
		err = c.QueryRowContext(ctx, `SELECT id,coalesce(group_plan_id,0),price_mmk,purchased_bytes,duration_days,coalesce(automation_execution_id,'') FROM key_renewals
			WHERE status IN ('pending','reserved','recovery') AND ((key_kind=? AND key_id=?) OR (panel_id=? AND client_email=? COLLATE NOCASE))`, keyKind, keyID, panel, email).
			Scan(&existingID, &existingOffer, &existingPrice, &existingBytes, &existingDays, &existingAutomation)
		if err == nil {
			if existingOffer != groupPlanID || existingPrice != price || existingBytes != bytes || existingDays != days || (len(automation) == 1 && existingAutomation != automation[0].ID) || (len(automation) == 0 && existingAutomation != "") {
				return errConflict
			}
			renewalID = existingID
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err := guardKeyRenewal(ctx, c, kind, keyID, now); err != nil {
			return err
		}
		stamp := now.UTC().Format(time.RFC3339Nano)
		var sourceID any
		if source.Valid {
			sourceID = source.Int64
		}
		result, err := c.ExecContext(ctx, `INSERT INTO key_renewals(key_kind,key_id,user_id,panel_id,inbound_id,client_email,plan_id,plan_name,purchased_bytes,duration_days,price_mmk,status,created_at,server_group_id,group_plan_id,automation_execution_id)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,'pending',?,?,?,?)`, keyKind, keyID, user, panel, inbound, email, sourceID, name, bytes, days, price, stamp, group, groupPlanID, automationID)
		if err != nil {
			return err
		}
		renewalID, err = result.LastInsertId()
		if err != nil {
			return err
		}
		if len(automation) == 1 {
			if _, err := c.ExecContext(ctx, `UPDATE go_automation_executions SET renewal_id=? WHERE id=? AND mandate_id=? AND state='claimed'`, renewalID, automation[0].ID, automation[0].MandateID); err != nil {
				return err
			}
		}
		if err = setUnlimitedTerms(ctx, c, "key_renewals", renewalID, modes); err != nil {
			return err
		}
		created = true
		_, err = c.ExecContext(ctx, "INSERT INTO key_renewal_events(renewal_id,action,created_at) VALUES(?,'requested',?)", renewalID, stamp)
		_ = inbound
		_ = keyName
		return err
	})
	return renewalID, created, err
}
