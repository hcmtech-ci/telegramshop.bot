package main

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type transferCapabilityResponse struct {
	Adapter                       string   `json:"adapter"`
	ExecutionEnabled              bool     `json:"execution_enabled"`
	Reason                        string   `json:"reason"`
	ReadIdentity                  bool     `json:"read_identity"`
	ConditionalMutation           bool     `json:"conditional_mutation"`
	AtomicCrossPanelTransfer      bool     `json:"atomic_cross_panel_transfer"`
	AuthoritativeTrafficMigration bool     `json:"authoritative_traffic_migration"`
	RequiredGuarantees            []string `json:"required_guarantees"`
}

type transferReviewRecord struct {
	ID                 string `json:"review_id"`
	KeyKind            string `json:"key_kind"`
	KeyID              int64  `json:"key_id"`
	CustomerID         int64  `json:"customer_id"`
	SourcePanel        int64  `json:"source_panel_id"`
	SourceInbound      int64  `json:"source_inbound_id"`
	SourceGroup        int64  `json:"source_group_id"`
	DestinationPanel   int64  `json:"destination_panel_id"`
	DestinationInbound int64  `json:"destination_inbound_id"`
	DestinationGroup   int64  `json:"destination_group_id"`
	Fingerprint        string `json:"client_fingerprint"`
	PreviewRevision    string `json:"preview_revision"`
	Status             string `json:"status"`
	Revision           int64  `json:"revision"`
	CreatedBy          int64  `json:"created_by"`
	CreatedUsername    string `json:"created_username"`
	CreatedRole        string `json:"created_role"`
	UpdatedBy          int64  `json:"updated_by"`
	UpdatedUsername    string `json:"updated_username"`
	UpdatedRole        string `json:"updated_role"`
	CreatedAt          string `json:"created_at"`
	UpdatedAt          string `json:"updated_at"`
	LastNote           string `json:"last_note,omitempty"`
}

type transferReviewEvent struct {
	ID        int64           `json:"event_id"`
	ActorID   int64           `json:"actor_account_id"`
	Username  string          `json:"actor_username"`
	Role      string          `json:"actor_role"`
	Action    string          `json:"action"`
	From      string          `json:"prior_status"`
	To        string          `json:"new_status"`
	Evidence  json.RawMessage `json:"evidence"`
	CreatedAt string          `json:"created_at"`
}

func mountTransferRoutes(register func(string, http.HandlerFunc), shop *sql.DB, security securityStore, panels panelStore, cache *panelReadCache, capacity *capacityService, clock func() time.Time) {
	register("GET /api/transfers/capabilities", func(w http.ResponseWriter, r *http.Request) {
		customerJSON(w, transferCapabilityResponse{Adapter: "official_3x_ui_client_api", ExecutionEnabled: false,
			Reason: "conditional_remote_mutation_unavailable", ReadIdentity: true,
			ConditionalMutation: false, AtomicCrossPanelTransfer: false, AuthoritativeTrafficMigration: false,
			RequiredGuarantees: []string{"server-side conditional client update bound to UUID, email, subscription ID and revision",
				"authoritative traffic-counter transfer semantics", "verifiable single-active cutover and remote identity reconciliation"}})
	})
	register("GET /api/transfers/preview", func(w http.ResponseWriter, r *http.Request) {
		kind, _ := r.URL.Query()["key_kind"]
		keyID, kErr := strconv.ParseInt(r.URL.Query().Get("key_id"), 10, 64)
		panelID, pErr := optionalPositiveQuery(r, "destination_panel_id")
		inboundID, iErr := optionalPositiveQuery(r, "destination_inbound_id")
		if len(kind) != 1 || kErr != nil || pErr != nil || iErr != nil || (panelID == 0) != (inboundID == 0) {
			transferAPIError(w, 400, "invalid_request")
			return
		}
		preview, code, err := buildTransferPreview(r.Context(), shop, panels, cache, capacity, clock, kind[0], keyID, panelID, inboundID)
		if err != nil {
			transferAPIError(w, code, transferErrorCode(err))
			return
		}
		customerJSON(w, preview)
	})
	register("GET /api/transfers/reviews", func(w http.ResponseWriter, r *http.Request) {
		limit := 50
		if raw := r.URL.Query().Get("limit"); raw != "" {
			value, err := strconv.Atoi(raw)
			if err != nil || value < 1 || value > 100 {
				transferAPIError(w, 400, "invalid_request")
				return
			}
			limit = value
		}
		rows, err := shop.QueryContext(r.Context(), transferReviewSelect+" ORDER BY updated_at DESC,review_id DESC LIMIT ?", limit)
		if err != nil {
			transferAPIError(w, 503, "review_storage_unavailable")
			return
		}
		defer rows.Close()
		results := []transferReviewRecord{}
		for rows.Next() {
			var record transferReviewRecord
			if err := rows.Scan(transferReviewScan(&record)...); err != nil {
				transferAPIError(w, 503, "review_storage_unavailable")
				return
			}
			results = append(results, record)
		}
		if err := rows.Err(); err != nil {
			transferAPIError(w, 503, "review_storage_unavailable")
			return
		}
		customerJSON(w, results)
	})
	register("POST /api/transfers/reviews", func(w http.ResponseWriter, r *http.Request) {
		kind := r.PostForm.Get("key_kind")
		keyID, kErr := strconv.ParseInt(r.PostForm.Get("key_id"), 10, 64)
		panelID, pErr := strconv.ParseInt(r.PostForm.Get("destination_panel_id"), 10, 64)
		inboundID, iErr := strconv.ParseInt(r.PostForm.Get("destination_inbound_id"), 10, 64)
		revision := r.PostForm.Get("preview_revision")
		idem := r.PostForm.Get("idempotency_key")
		if kErr != nil || pErr != nil || iErr != nil || !validDigest(revision) || !validTransferIdempotency(idem) || r.PostForm.Get("confirm") != "CREATE REVIEW" {
			transferAPIError(w, 400, "invalid_request")
			return
		}
		cookie, _ := r.Cookie(sessionCookie)
		now := transferClock(clock)
		verified, err := security.recentVerification(r.Context(), cookie.Value, now)
		if err != nil || !verified {
			transferAPIError(w, 403, "recent_security_verification_required")
			return
		}
		preview, code, err := buildTransferPreview(r.Context(), shop, panels, cache, capacity, clock, kind, keyID, panelID, inboundID)
		if err != nil {
			transferAPIError(w, code, transferErrorCode(err))
			return
		}
		if preview.PreviewRevision != revision {
			transferAPIError(w, 409, "preview_stale_refresh_required")
			return
		}
		if !preview.ExecutionEnabled {
			// This endpoint creates an administrative review record only. It does
			// not reserve capacity or change either remote or local key state.
		}
		reviewID, err := createTransferReview(r.Context(), shop, security, cookie.Value, preview, idem, now)
		if err != nil {
			transferAPIError(w, transferHTTPStatus(err), transferErrorCode(err))
			return
		}
		record, _, err := readTransferReview(r.Context(), shop, reviewID)
		if err != nil {
			transferAPIError(w, http.StatusServiceUnavailable, "review_storage_unavailable")
			return
		}
		w.WriteHeader(http.StatusCreated)
		customerJSON(w, map[string]any{"review_id": reviewID, "status": record.Status, "revision": record.Revision, "execution_enabled": false})
	})
	register("GET /api/transfers/reviews/{id}", func(w http.ResponseWriter, r *http.Request) {
		record, events, err := readTransferReview(r.Context(), shop, r.PathValue("id"))
		if err != nil {
			transferAPIError(w, 404, "review_not_found")
			return
		}
		customerJSON(w, map[string]any{"review": record, "events": events, "execution_enabled": false})
	})
	register("POST /api/transfers/reviews/{id}/decision", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		expectedStatus := r.PostForm.Get("expected_status")
		next := r.PostForm.Get("decision")
		expectedRevision, revErr := strconv.ParseInt(r.PostForm.Get("expected_revision"), 10, 64)
		if !validOperationUUID(id) || revErr != nil || expectedRevision < 1 || r.PostForm.Get("confirm") != "REVIEW" {
			transferAPIError(w, 400, "invalid_request")
			return
		}
		if next != "reviewed" && next != "deferred" && next != "rejected" {
			transferAPIError(w, 400, "invalid_decision")
			return
		}
		cookie, _ := r.Cookie(sessionCookie)
		now := transferClock(clock)
		verified, err := security.recentVerification(r.Context(), cookie.Value, now)
		if err != nil || !verified {
			transferAPIError(w, 403, "recent_security_verification_required")
			return
		}
		if err := decideTransferReview(r.Context(), shop, security, cookie.Value, id, expectedStatus, next, expectedRevision, now); err != nil {
			transferAPIError(w, transferHTTPStatus(err), transferErrorCode(err))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	register("POST /api/transfers/reviews/{id}/reconcile", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !validOperationUUID(id) || r.PostForm.Get("confirm") != "RECONCILE READ ONLY" {
			transferAPIError(w, 400, "invalid_request")
			return
		}
		cookie, _ := r.Cookie(sessionCookie)
		now := transferClock(clock)
		verified, err := security.recentVerification(r.Context(), cookie.Value, now)
		if err != nil || !verified {
			transferAPIError(w, 403, "recent_security_verification_required")
			return
		}
		evidence, err := observeTransferReview(r.Context(), shop, panels, cache, id, clock)
		if err != nil {
			transferAPIError(w, transferHTTPStatus(err), transferErrorCode(err))
			return
		}
		now = transferClock(clock)
		if err := appendTransferEvidence(r.Context(), shop, security, cookie.Value, id, evidence, now); err != nil {
			transferAPIError(w, transferHTTPStatus(err), transferErrorCode(err))
			return
		}
		customerJSON(w, map[string]any{"review_id": id, "evidence": evidence, "remote_mutations_performed": false, "key_mapping_changed": false})
	})
}

func transferHTTPStatus(err error) int {
	switch {
	case errors.Is(err, errInvalid):
		return http.StatusBadRequest
	case errors.Is(err, sql.ErrNoRows):
		return http.StatusNotFound
	case errors.Is(err, errPanelAuth):
		return http.StatusForbidden
	case errors.Is(err, errConflict):
		return http.StatusConflict
	case errors.Is(err, errPanelProtocol):
		return http.StatusBadGateway
	default:
		return http.StatusServiceUnavailable
	}
}

const transferReviewSelect = `SELECT review_id,key_kind,key_id,customer_id,source_panel_id,source_inbound_id,source_group_id,
	destination_panel_id,destination_inbound_id,destination_group_id,client_fingerprint,preview_revision,status,revision,
	created_by,created_username,created_role,updated_by,updated_username,updated_role,created_at,updated_at,last_note FROM go_transfer_reviews`

func transferReviewScan(record *transferReviewRecord) []any {
	return []any{&record.ID, &record.KeyKind, &record.KeyID, &record.CustomerID, &record.SourcePanel, &record.SourceInbound, &record.SourceGroup,
		&record.DestinationPanel, &record.DestinationInbound, &record.DestinationGroup, &record.Fingerprint, &record.PreviewRevision, &record.Status,
		&record.Revision, &record.CreatedBy, &record.CreatedUsername, &record.CreatedRole, &record.UpdatedBy, &record.UpdatedUsername, &record.UpdatedRole,
		&record.CreatedAt, &record.UpdatedAt, &record.LastNote}
}

func validDigest(value string) bool {
	if len(value) != 64 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func validTransferIdempotency(value string) bool {
	if len(value) < 16 || len(value) > 128 {
		return false
	}
	for _, r := range value {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

func optionalPositiveQuery(r *http.Request, key string) (int64, error) {
	values, ok := r.URL.Query()[key]
	if !ok {
		return 0, nil
	}
	if len(values) != 1 {
		return 0, errInvalid
	}
	value, err := strconv.ParseInt(values[0], 10, 64)
	if err != nil || value < 1 {
		return 0, errInvalid
	}
	return value, nil
}

func transferAPIError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
}

func createTransferReview(ctx context.Context, shop *sql.DB, security securityStore, token string, preview transferPreview, idempotency string, now time.Time) (string, error) {
	if len(preview.Destinations) != 1 {
		return "", errConflict
	}
	destination := preview.Destinations[0]
	id, err := operationUUID()
	if err != nil {
		return "", err
	}
	return id, financeTransaction(ctx, shop, func(c *sql.Conn) error {
		actor, username, err := mutationActor(ctx, security, token, now)
		if err != nil {
			return errPanelAuth
		}
		if verified, err := security.recentVerification(ctx, token, now); err != nil || !verified {
			return errPanelAuth
		}
		var prior transferReviewRecord
		err = c.QueryRowContext(ctx, transferReviewSelect+" WHERE idempotency_key=?", idempotency).Scan(transferReviewScan(&prior)...)
		if err == nil {
			if prior.KeyKind != preview.KeyKind || prior.KeyID != preview.KeyID || prior.DestinationPanel != destination.PanelID || prior.DestinationInbound != destination.InboundID || prior.PreviewRevision != preview.PreviewRevision {
				return errConflict
			}
			id = prior.ID
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		key, err := loadManagedCleanupKey(ctx, c, preview.KeyKind, preview.KeyID)
		if err != nil || key.Customer != preview.CustomerID || key.Panel != preview.SourcePanelID || key.Inbound != preview.SourceInboundID {
			return errConflict
		}
		blocked, err := transferKeyBlocked(ctx, c, key)
		if err != nil || len(blocked) > 0 {
			return errConflict
		}
		var liveGroup int64
		if err := c.QueryRowContext(ctx, `SELECT group_id FROM panel_group_assignments WHERE panel_id=?`, destination.PanelID).Scan(&liveGroup); err != nil || liveGroup != preview.SourceGroupID {
			return errConflict
		}
		stamp := now.UTC().Format(time.RFC3339Nano)
		candidate := &destination
		if !candidate.Recommended || candidate.Availability != "available" {
			return errConflict
		}
		_, err = c.ExecContext(ctx, `INSERT INTO go_transfer_reviews(review_id,idempotency_key,key_kind,key_id,customer_id,
			source_panel_id,source_inbound_id,source_group_id,destination_panel_id,destination_inbound_id,destination_group_id,
			client_fingerprint,preview_revision,status,revision,created_by,created_username,created_role,updated_by,updated_username,updated_role,created_at,updated_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,'pending_review',1,?,?,?,?,?,?,?,?)`, id, idempotency, preview.KeyKind, preview.KeyID, preview.CustomerID,
			preview.SourcePanelID, preview.SourceInboundID, preview.SourceGroupID, candidate.PanelID, candidate.InboundID, candidate.GroupID,
			preview.ClientFingerprint, preview.PreviewRevision, actor.ID, username, actor.Role, actor.ID, username, actor.Role, stamp, stamp)
		if err != nil {
			return errConflict
		}
		details, _ := json.Marshal(map[string]any{"preview_revision": preview.PreviewRevision, "source_panel_id": preview.SourcePanelID,
			"source_inbound_id": preview.SourceInboundID, "destination_panel_id": candidate.PanelID, "destination_inbound_id": candidate.InboundID,
			"remote_execution_enabled": false})
		_, err = c.ExecContext(ctx, `INSERT INTO go_transfer_review_events(review_id,actor_account_id,actor_username,actor_role,action,prior_status,new_status,evidence_json,created_at)
			VALUES(?,?,?,?,?,'','pending_review',?,?)`, id, actor.ID, username, actor.Role, "created", string(details), stamp)
		if err != nil {
			return err
		}
		_, err = c.ExecContext(ctx, `INSERT INTO capacity_audit(panel_id,inbound_id,actor_account_id,actor_username,actor_role,action,created_at)
			VALUES(?,?,?,?,?,'key_transfer_review_created',?)`, preview.SourcePanelID, preview.SourceInboundID, actor.ID, username, actor.Role, stamp)
		return err
	})
}

func previewDestination(preview transferPreview, panel, inbound int64) *transferDestinationPreview {
	for i := range preview.Destinations {
		if preview.Destinations[i].PanelID == panel && preview.Destinations[i].InboundID == inbound {
			return &preview.Destinations[i]
		}
	}
	return nil
}

func readTransferReview(ctx context.Context, shop *sql.DB, id string) (transferReviewRecord, []transferReviewEvent, error) {
	var record transferReviewRecord
	if !validOperationUUID(id) {
		return record, nil, errInvalid
	}
	if err := shop.QueryRowContext(ctx, transferReviewSelect+" WHERE review_id=?", id).Scan(transferReviewScan(&record)...); err != nil {
		return record, nil, err
	}
	rows, err := shop.QueryContext(ctx, `SELECT event_id,actor_account_id,actor_username,actor_role,action,prior_status,new_status,evidence_json,created_at
		FROM go_transfer_review_events WHERE review_id=? ORDER BY event_id LIMIT 100`, id)
	if err != nil {
		return record, nil, err
	}
	defer rows.Close()
	events := []transferReviewEvent{}
	for rows.Next() {
		var event transferReviewEvent
		var raw string
		if err := rows.Scan(&event.ID, &event.ActorID, &event.Username, &event.Role, &event.Action, &event.From, &event.To, &raw, &event.CreatedAt); err != nil {
			return record, nil, err
		}
		event.Evidence = json.RawMessage(raw)
		events = append(events, event)
	}
	return record, events, rows.Err()
}

func decideTransferReview(ctx context.Context, shop *sql.DB, security securityStore, token, id, expected, next string, revision int64, now time.Time) error {
	return financeTransaction(ctx, shop, func(c *sql.Conn) error {
		actor, username, err := mutationActor(ctx, security, token, now)
		if err != nil {
			return errPanelAuth
		}
		if verified, err := security.recentVerification(ctx, token, now); err != nil || !verified {
			return errPanelAuth
		}
		var current transferReviewRecord
		if !validOperationUUID(id) {
			return errInvalid
		}
		if err := c.QueryRowContext(ctx, transferReviewSelect+" WHERE review_id=?", id).Scan(transferReviewScan(&current)...); err != nil {
			return err
		}
		if current.Status != expected || current.Revision != revision || current.Status == "rejected" {
			return errConflict
		}
		if next == current.Status {
			return nil
		}
		if current.Status != "pending_review" && current.Status != "reviewed" && current.Status != "deferred" && current.Status != "reconciliation_required" {
			return errConflict
		}
		stamp := now.UTC().Format(time.RFC3339Nano)
		if _, err := c.ExecContext(ctx, `UPDATE go_transfer_reviews SET status=?,revision=revision+1,updated_by=?,updated_username=?,updated_role=?,updated_at=? WHERE review_id=? AND status=? AND revision=?`, next, actor.ID, username, actor.Role, stamp, id, expected, revision); err != nil {
			return err
		}
		details, _ := json.Marshal(map[string]any{"remote_execution_enabled": false})
		if _, err := c.ExecContext(ctx, `INSERT INTO go_transfer_review_events(review_id,actor_account_id,actor_username,actor_role,action,prior_status,new_status,evidence_json,created_at)
			VALUES(?,?,?,?,?,?,?,?,?)`, id, actor.ID, username, actor.Role, next, current.Status, next, string(details), stamp); err != nil {
			return err
		}
		_, err = c.ExecContext(ctx, `INSERT INTO capacity_audit(panel_id,inbound_id,actor_account_id,actor_username,actor_role,action,created_at)
			VALUES(?,?,?,?,?,'key_transfer_review_'||?,?)`, current.SourcePanel, current.SourceInbound, actor.ID, username, actor.Role, next, stamp)
		return err
	})
}

type transferPanelEvidence struct {
	Status                 string  `json:"status"`
	ObservedAt             string  `json:"observed_at,omitempty"`
	Complete               bool    `json:"complete"`
	InboundCount           int     `json:"inbound_count"`
	ExactMatches           int     `json:"exact_identity_matches"`
	ExpectedInboundMatches int     `json:"expected_inbound_matches"`
	UUIDMatches            int     `json:"uuid_matches"`
	EmailMatches           int     `json:"email_matches"`
	MatchedInbounds        []int64 `json:"matched_inbounds"`
	EnabledStates          []bool  `json:"enabled_states"`
}

type transferReconciliationEvidence struct {
	Source      transferPanelEvidence `json:"source"`
	Destination transferPanelEvidence `json:"destination"`
	Conclusion  string                `json:"conclusion"`
	Warning     string                `json:"warning"`
}

func observeTransferReview(ctx context.Context, shop *sql.DB, panels panelStore, cache *panelReadCache, id string, clock func() time.Time) (transferReconciliationEvidence, error) {
	var evidence transferReconciliationEvidence
	var record transferReviewRecord
	if !validOperationUUID(id) {
		return evidence, errInvalid
	}
	if err := shop.QueryRowContext(ctx, transferReviewSelect+" WHERE review_id=?", id).Scan(transferReviewScan(&record)...); err != nil {
		return evidence, err
	}
	if record.Status == "rejected" {
		return evidence, errConflict
	}
	key, err := loadManagedCleanupKey(ctx, shop, record.KeyKind, record.KeyID)
	if err != nil || key.Customer != record.CustomerID || key.Panel != record.SourcePanel || key.Inbound != record.SourceInbound {
		return evidence, errConflict
	}
	currentFingerprint := hashText(strings.Join([]string{strconv.FormatInt(key.Panel, 10), key.ClientID, key.Email, key.Subscription}, "\x00"))
	if currentFingerprint != record.Fingerprint {
		return evidence, errConflict
	}
	sourcePanel, err := cache.get(ctx, panels, record.SourcePanel)
	if err != nil {
		return evidence, errPanelTransport
	}
	sourceRows, sourceAt, err := sourcePanel.inboundsSnapshot(ctx)
	if err != nil {
		return evidence, errPanelProtocol
	}
	destPanel, err := cache.get(ctx, panels, record.DestinationPanel)
	if err != nil {
		return evidence, errPanelTransport
	}
	destRows, destAt, err := destPanel.inboundsSnapshot(ctx)
	if err != nil {
		return evidence, errPanelProtocol
	}
	checkedAt := transferClock(clock)
	if checkedAt.Before(sourceAt) || checkedAt.Sub(sourceAt) > capacityFreshness || checkedAt.Before(destAt) || checkedAt.Sub(destAt) > capacityFreshness {
		return evidence, errPanelTransport
	}
	evidence.Source = inspectTransferIdentity(sourceRows, sourceAt, record.SourceInbound, key.ClientID, key.Email, key.Subscription)
	evidence.Destination = inspectTransferIdentity(destRows, destAt, record.DestinationInbound, key.ClientID, key.Email, key.Subscription)
	switch {
	case !evidence.Source.Complete || !evidence.Destination.Complete:
		evidence.Conclusion = "incomplete_evidence"
	case evidence.Source.UUIDMatches > evidence.Source.ExactMatches || evidence.Source.EmailMatches > evidence.Source.ExactMatches || evidence.Destination.UUIDMatches > evidence.Destination.ExactMatches || evidence.Destination.EmailMatches > evidence.Destination.ExactMatches:
		evidence.Conclusion = "identity_conflict"
	case evidence.Source.ExactMatches > 1 || evidence.Destination.ExactMatches > 1:
		evidence.Conclusion = "identity_not_uniquely_verified"
	case evidence.Source.ExactMatches == 1 && evidence.Source.ExpectedInboundMatches != 1:
		evidence.Conclusion = "source_identity_on_unexpected_inbound"
	case evidence.Destination.ExactMatches == 1 && evidence.Destination.ExpectedInboundMatches != 1:
		evidence.Conclusion = "destination_identity_on_unexpected_inbound"
	case evidence.Source.ExactMatches == 1 && evidence.Destination.ExactMatches == 1:
		evidence.Conclusion = "identity_visible_on_both_panels"
	case evidence.Source.ExactMatches == 1 && evidence.Destination.ExactMatches == 0:
		evidence.Conclusion = "source_identity_present_destination_not_visible"
	case evidence.Source.ExactMatches == 0 && evidence.Destination.ExactMatches == 1:
		evidence.Conclusion = "source_identity_not_visible_destination_present"
	default:
		evidence.Conclusion = "identity_not_uniquely_verified"
	}
	evidence.Warning = "read-only panel enumeration does not prove deletion; unattached or out-of-band client records may not be represented"
	return evidence, nil
}

func inspectTransferIdentity(rows []panelInbound, at time.Time, targetInbound int64, id, email, subID string) transferPanelEvidence {
	e := transferPanelEvidence{Status: "unavailable", ObservedAt: at.UTC().Format(time.RFC3339Nano), InboundCount: len(rows), MatchedInbounds: []int64{}, EnabledStates: []bool{}}
	if len(rows) == 0 {
		return e
	}
	e.Complete, e.Status = true, "complete"
	for _, inbound := range rows {
		if inbound.TotalClients == nil || *inbound.TotalClients != len(inbound.clients) {
			e.Complete = false
		}
		for _, client := range inbound.clients {
			if client.ID == "" || client.Name == "" || client.SubscriptionID == "" {
				e.Complete = false
				continue
			}
			idMatch := client.ID == id
			emailMatch := strings.EqualFold(client.Name, email)
			if idMatch {
				e.UUIDMatches++
			}
			if emailMatch {
				e.EmailMatches++
			}
			if idMatch && emailMatch && client.SubscriptionID == subID {
				e.ExactMatches++
				e.MatchedInbounds = append(e.MatchedInbounds, inbound.ID)
				if inbound.ID == targetInbound {
					e.ExpectedInboundMatches++
				}
				if client.Enabled != nil {
					e.EnabledStates = append(e.EnabledStates, *client.Enabled)
				}
			}
		}
	}
	if !e.Complete {
		e.Status = "incomplete"
	}
	return e
}

func appendTransferEvidence(ctx context.Context, shop *sql.DB, security securityStore, token, id string, evidence transferReconciliationEvidence, now time.Time) error {
	if !validOperationUUID(id) {
		return errInvalid
	}
	return financeTransaction(ctx, shop, func(c *sql.Conn) error {
		actor, username, err := mutationActor(ctx, security, token, now)
		if err != nil {
			return errPanelAuth
		}
		if verified, err := security.recentVerification(ctx, token, now); err != nil || !verified {
			return errPanelAuth
		}
		var current transferReviewRecord
		if err := c.QueryRowContext(ctx, transferReviewSelect+" WHERE review_id=?", id).Scan(transferReviewScan(&current)...); err != nil {
			return err
		}
		if current.Status == "rejected" {
			return errConflict
		}
		encoded, err := json.Marshal(evidence)
		if err != nil || len(encoded) > 4096 {
			return errInvalid
		}
		stamp := now.UTC().Format(time.RFC3339Nano)
		newStatus := current.Status
		if evidence.Conclusion == "identity_conflict" || evidence.Conclusion == "identity_not_uniquely_verified" || evidence.Conclusion == "incomplete_evidence" {
			newStatus = "reconciliation_required"
		}
		if _, err := c.ExecContext(ctx, `UPDATE go_transfer_reviews SET status=?,revision=revision+1,updated_by=?,updated_username=?,updated_role=?,updated_at=? WHERE review_id=? AND revision=?`, newStatus, actor.ID, username, actor.Role, stamp, id, current.Revision); err != nil {
			return err
		}
		if _, err := c.ExecContext(ctx, `INSERT INTO go_transfer_review_events(review_id,actor_account_id,actor_username,actor_role,action,prior_status,new_status,evidence_json,created_at)
			VALUES(?,?,?,?,?,?,?,?,?)`, id, actor.ID, username, actor.Role, "reconciliation_observed", current.Status, newStatus, string(encoded), stamp); err != nil {
			return err
		}
		_, err = c.ExecContext(ctx, `INSERT INTO capacity_audit(panel_id,inbound_id,actor_account_id,actor_username,actor_role,action,created_at)
			VALUES(?,?,?,?,?,'key_transfer_reconciliation_observed',?)`, current.SourcePanel, current.SourceInbound, actor.ID, username, actor.Role, stamp)
		return err
	})
}

func validOperationUUID(value string) bool {
	if len(value) != 36 || value[8] != '-' || value[13] != '-' || value[18] != '-' || value[23] != '-' {
		return false
	}
	compact := strings.ReplaceAll(value, "-", "")
	decoded, err := hex.DecodeString(compact)
	return err == nil && len(decoded) == 16
}
