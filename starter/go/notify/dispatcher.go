package notify

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
)

// Fallback is called when push cannot reach the user (no registered device, or every attempt failed).
// Plug email / SMS / WhatsApp in here. Return nil when the fallback delivered it; the row becomes SENT.
// Return an error (or leave Fallback nil) and the row becomes SKIPPED / FAILED.
type Fallback func(ctx context.Context, n Notification) error

type DispatcherOptions struct {
	Interval    time.Duration // how often to look for due rows (default 30s)
	BatchSize   int           // rows claimed per round (default 100)
	MaxAttempts int           // push attempts before FAILED (default 5)
	LockTimeout time.Duration // a PROCESSING row older than this is re-claimed (default 5m)
	Fallback    Fallback
}

// Dispatcher delivers PENDING notifications whose send_after has passed. Safe to run in every API
// instance: rows are claimed with FOR UPDATE SKIP LOCKED.
type Dispatcher struct {
	repo   *Repository
	sender Pusher
	opt    DispatcherOptions
}

func NewDispatcher(repo *Repository, sender Pusher, opt DispatcherOptions) *Dispatcher {
	if opt.Interval <= 0 {
		opt.Interval = 30 * time.Second
	}
	if opt.BatchSize <= 0 {
		opt.BatchSize = 100
	}
	if opt.MaxAttempts <= 0 {
		opt.MaxAttempts = 5
	}
	if opt.LockTimeout <= 0 {
		opt.LockTimeout = 5 * time.Minute
	}
	return &Dispatcher{repo: repo, sender: sender, opt: opt}
}

// Start runs until ctx is cancelled.
func (d *Dispatcher) Start(ctx context.Context) {
	if !d.sender.Enabled() && d.opt.Fallback == nil {
		slog.Warn("notify: dispatcher not started (no Firebase credentials and no fallback)")
		return
	}
	go func() {
		t := time.NewTicker(d.opt.Interval)
		defer t.Stop()
		d.RunOnce(ctx)
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				d.RunOnce(ctx)
			}
		}
	}()
}

// RunOnce claims and delivers one batch. Exposed so tests and cron-style hosts can drive it.
func (d *Dispatcher) RunOnce(ctx context.Context) {
	rows, err := d.repo.ClaimDue(ctx, d.opt.BatchSize, d.opt.LockTimeout)
	if err != nil {
		slog.Error("notify: claim due", "error", err)
		return
	}
	if len(rows) == 0 {
		return
	}

	// One token query for the whole batch.
	ids := make([]uuid.UUID, 0, len(rows))
	for _, n := range rows {
		ids = append(ids, n.UserID)
	}
	tokens, err := d.repo.TokensForUsers(ctx, ids)
	if err != nil {
		slog.Error("notify: load tokens", "error", err)
		for _, n := range rows {
			_ = d.repo.MarkRetry(ctx, n.ID, "load tokens: "+err.Error(), time.Now().Add(time.Minute))
		}
		return
	}
	byUser := map[uuid.UUID][]string{}
	for _, t := range tokens {
		byUser[t.UserID] = append(byUser[t.UserID], t.Token)
	}
	// Users who switched push off for a category: no push, but the inbox row and the fallback still apply.
	disabled, err := d.repo.PushDisabled(ctx, ids)
	if err != nil {
		slog.Error("notify: load preferences", "error", err) // fail open: better a push than silence
		disabled = map[string]bool{}
	}

	for _, n := range rows {
		devices := byUser[n.UserID]
		if disabled[n.UserID.String()+"|"+n.Category] {
			devices = nil
		}
		d.deliver(ctx, n, devices)
	}
}

func (d *Dispatcher) deliver(ctx context.Context, n Notification, tokens []string) {
	if len(tokens) > 0 {
		// "nid" lets the web app mark the inbox row read when the notification is tapped.
		data := map[string]string{"nid": n.ID.String()}
		for k, v := range n.Data {
			data[k] = v
		}
		res := d.sender.SendToTokens(ctx, tokens, Message{
			Title: n.Title, Body: n.Body, URL: n.URL, Tag: n.Tag, Data: data,
		})
		if err := d.repo.LogDeliveries(ctx, n.ID, res.Outcomes); err != nil {
			slog.Warn("notify: delivery log", "error", err)
		}
		if res.Success > 0 {
			_ = d.repo.MarkSent(ctx, n.ID)
			return
		}
		// Every device failed (or was pruned). Transient errors are retried with a growing delay.
		if res.Pruned < len(tokens) && n.Attempts < d.opt.MaxAttempts {
			backoff := time.Duration(1<<uint(n.Attempts)) * time.Minute // 2m, 4m, 8m, ...
			_ = d.repo.MarkRetry(ctx, n.ID, "push failed: "+res.String(), time.Now().Add(backoff))
			return
		}
	}

	// No device at all, or push is exhausted: hand over to the fallback channel if there is one.
	if d.opt.Fallback != nil {
		if err := d.opt.Fallback(ctx, n); err == nil {
			_ = d.repo.MarkSent(ctx, n.ID)
			return
		} else {
			_ = d.repo.MarkFinal(ctx, n.ID, StatusFailed, "fallback: "+err.Error())
			return
		}
	}
	status := StatusSkipped // the inbox row stays visible in the app; nobody had a device
	if len(tokens) > 0 {
		status = StatusFailed
	}
	_ = d.repo.MarkFinal(ctx, n.ID, status, fmt.Sprintf("not delivered (%d devices)", len(tokens)))
}
