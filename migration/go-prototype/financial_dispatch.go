package main

import (
	"context"
	"database/sql"
	"sync"
	"time"
)

// One dispatcher per runtime guard. A successful provider delivery can be
// repeated after process death before ack, so pass the stable notice ID to it.
type financialDispatcher struct {
	mu    sync.Mutex
	store *sql.DB
	send  func(context.Context, financialNotice) error
}

func (d *financialDispatcher) drain(ctx context.Context, now time.Time) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	items, err := pendingFinancialNotices(ctx, d.store, 20)
	if err != nil {
		return err
	}
	for _, item := range items {
		if err := d.send(ctx, item); err != nil {
			return err
		}
		if err := acknowledgeFinancialNotice(ctx, d.store, item.ID, now); err != nil {
			return err
		}
	}
	return nil
}
