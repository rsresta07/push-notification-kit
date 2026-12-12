package notify

import (
	"context"
	"log/slog"
	"time"
)

// MaintenanceOptions controls the housekeeping job.
type MaintenanceOptions struct {
	Interval             time.Duration // default 24h
	StaleTokenAfter      time.Duration // default 90 days: devices not seen since then are deleted
	KeepNotificationsFor time.Duration // default 90 days: finished inbox rows older than this are deleted
}

// StartMaintenance runs housekeeping on a ticker and logs a health snapshot each time:
//
//	push_tokens        stale devices removed (fewer wasted sends, honest "reachable" counts)
//	notifications      old finished rows removed so the table does not grow forever
//	stats              counts per status and the age of the oldest due PENDING row: alert on these
//
// Safe in every replica: the deletes are idempotent.
func StartMaintenance(ctx context.Context, repo *Repository, opt MaintenanceOptions) {
	if opt.Interval <= 0 {
		opt.Interval = 24 * time.Hour
	}
	if opt.StaleTokenAfter <= 0 {
		opt.StaleTokenAfter = 90 * 24 * time.Hour
	}
	if opt.KeepNotificationsFor <= 0 {
		opt.KeepNotificationsFor = 90 * 24 * time.Hour
	}
	go func() {
		t := time.NewTicker(opt.Interval)
		defer t.Stop()
		for {
			RunMaintenance(ctx, repo, opt)
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}

// RunMaintenance does one pass. Exposed for tests and cron-style hosts.
func RunMaintenance(ctx context.Context, repo *Repository, opt MaintenanceOptions) {
	if n, err := repo.PruneStaleTokens(ctx, opt.StaleTokenAfter); err != nil {
		slog.Error("notify: prune stale tokens", "error", err)
	} else if n > 0 {
		slog.Info("notify: removed stale devices", "count", n)
	}
	if n, err := repo.DeleteOldNotifications(ctx, opt.KeepNotificationsFor); err != nil {
		slog.Error("notify: delete old notifications", "error", err)
	} else if n > 0 {
		slog.Info("notify: removed old notifications", "count", n)
	}
	st, err := repo.Stats(ctx)
	if err != nil {
		slog.Error("notify: stats", "error", err)
		return
	}
	attrs := []any{"pending", st.ByStatus[StatusPending], "sent", st.ByStatus[StatusSent], "skipped", st.ByStatus[StatusSkipped], "failed", st.ByStatus[StatusFailed]}
	if st.OldestPending != nil {
		attrs = append(attrs, "oldest_due_pending_age", time.Since(*st.OldestPending).Round(time.Second).String())
	}
	slog.Info("notify: health", attrs...)
}
