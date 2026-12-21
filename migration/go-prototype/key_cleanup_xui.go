package main

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

var errUnsafeCleanupAdapter = errors.New("automatic cleanup requires an atomic remote identity and expiry guard")
var errCleanupEvidenceIncomplete = errors.New("remote cleanup identity evidence is incomplete")

type cleanupCapability string

const (
	cleanupVerifiedAutomatic cleanupCapability = "verified_automatic"
	cleanupReadOnly          cleanupCapability = "read_only"
	cleanupUnsupported       cleanupCapability = "unsupported"
	cleanupManualReview      cleanupCapability = "manual_review"
)

// An exact version is a prerequisite for selecting a reviewed read adapter.
// A configured or reported version never grants deletion authority.
func upstreamCleanupCapability(version string) cleanupCapability {
	switch version {
	case "v3.12.0":
		return cleanupReadOnly
	case "v2.8.11":
		return cleanupManualReview
	default:
		return cleanupUnsupported
	}
}

type xuiCleanupReader struct {
	version string
	panel   int64
	client  *xuiClient
	now     func() time.Time
}

func (r xuiCleanupReader) CleanupCapability() cleanupCapability {
	return upstreamCleanupCapability(r.version)
}

func (r xuiCleanupReader) Probe(ctx context.Context, key managedCleanupKey) (cleanupProbe, error) {
	if r.CleanupCapability() != cleanupReadOnly || r.client == nil || r.now == nil || r.panel != key.Panel {
		return cleanupProbe{}, errUnsafeCleanupAdapter
	}
	at := r.now()
	snapshot, err := r.client.readClient(ctx, key.Email)
	if errors.Is(err, sql.ErrNoRows) {
		// The lookup key is an email, not a verified UUID inventory.
		return cleanupProbe{}, errCleanupEvidenceIncomplete
	}
	if err != nil {
		return cleanupProbe{}, err
	}
	if len(snapshot.InboundIDs) != 1 || snapshot.InboundIDs[0] != key.Inbound || snapshot.ID != key.ClientID ||
		snapshot.Email != key.Email || snapshot.SubID != key.Subscription {
		return cleanupProbe{}, errConflict
	}
	if end := r.now(); end.Before(at) || end.Sub(at) > capacityFreshness {
		return cleanupProbe{}, errCleanupEvidenceIncomplete
	}
	return cleanupProbe{Observation: cleanupObservation{Panel: r.panel, Inbound: key.Inbound, ClientID: snapshot.ID,
		Email: snapshot.Email, Subscription: snapshot.SubID, ExpiryMS: snapshot.Expiry, ReadAt: at}}, nil
}

func (xuiCleanupReader) DeleteIfUnchanged(context.Context, managedCleanupKey, cleanupObservation) error {
	return errUnsafeCleanupAdapter
}

type cleanupPreview struct {
	Capability        cleanupCapability `json:"capability"`
	ConfirmedExpiryMS int64             `json:"confirmed_expiry_ms,omitempty"`
	DueAt             *time.Time        `json:"due_at,omitempty"`
	RetentionElapsed  bool              `json:"retention_elapsed"`
	AutomaticDeletion bool              `json:"automatic_deletion"`
}

// previewManagedCleanup has no database mutations or remote delete path.
func previewManagedCleanup(ctx context.Context, db *sql.DB, reader xuiCleanupReader, kind string, id int64, now time.Time) (cleanupPreview, error) {
	result := cleanupPreview{Capability: reader.CleanupCapability()}
	key, err := loadManagedCleanupKey(ctx, db, kind, id)
	if err != nil {
		return result, err
	}
	probe, err := reader.Probe(ctx, key)
	if err != nil {
		return result, err
	}
	var enabled bool
	var days int
	if err := db.QueryRowContext(ctx, "SELECT cleanup_enabled,retention_days FROM key_retention_policy WHERE id=1").Scan(&enabled, &days); err != nil {
		return result, err
	}
	e := probe.Observation
	result.ConfirmedExpiryMS = e.ExpiryMS
	if due, elapsed := cleanupDue(now, e.ExpiryMS, days, enabled, true, true, !now.Before(e.ReadAt) && now.Sub(e.ReadAt) <= capacityFreshness, false); !due.IsZero() {
		result.DueAt = &due
		result.RetentionElapsed = elapsed
	}
	return result, nil
}
