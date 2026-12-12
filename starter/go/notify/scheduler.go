package notify

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Candidate is what a Rule decides should be sent. The scheduler turns it into a notification row; the
// DedupeKey stops it being created twice.
type Candidate struct {
	UserID    uuid.UUID
	Category  string
	Message   Message
	DedupeKey string
	SendAfter time.Time
}

// Rule finds the notifications that should exist right now. It must be a pure read: no sending, no writes.
// The scheduler calls it on every tick, so it will return the same candidates many times; DedupeKey is what
// makes that harmless.
type Rule interface {
	Name() string
	Find(ctx context.Context, now time.Time) ([]Candidate, error)
}

// Scheduler runs rules on a ticker (the Compact style pattern: an in-process goroutine, default every 10 minutes).
// Run it in every instance: Enqueue is idempotent, so two instances do not double-send.
type Scheduler struct {
	svc      *Service
	rules    []Rule
	interval time.Duration
}

func NewScheduler(svc *Service, interval time.Duration, rules ...Rule) *Scheduler {
	if interval <= 0 {
		interval = 10 * time.Minute
	}
	return &Scheduler{svc: svc, rules: rules, interval: interval}
}

func (s *Scheduler) Start(ctx context.Context) {
	go func() {
		t := time.NewTicker(s.interval)
		defer t.Stop()
		s.RunOnce(ctx, time.Now())
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-t.C:
				s.RunOnce(ctx, now)
			}
		}
	}()
}

func (s *Scheduler) RunOnce(ctx context.Context, now time.Time) {
	for _, rule := range s.rules {
		found, err := rule.Find(ctx, now)
		if err != nil {
			slog.Error("notify: rule failed", "rule", rule.Name(), "error", err)
			continue
		}
		created := 0
		for _, c := range found {
			ok, err := s.svc.Notify(ctx, NotifyInput{
				UserID: c.UserID, Category: c.Category, Message: c.Message,
				DedupeKey: c.DedupeKey, SendAfter: c.SendAfter,
			})
			if err != nil {
				slog.Error("notify: enqueue", "rule", rule.Name(), "error", err)
				continue
			}
			if ok {
				created++
			}
		}
		if created > 0 {
			slog.Info("notify: rule queued notifications", "rule", rule.Name(), "created", created)
		}
	}
}

// ---- a generic, ready-to-use rule: "something is due on a date" ----------------------------------------

// DueItem is one thing with a due date and a person to tell about it (a bill, an appointment, a task,
// a subscription renewal, ...). Your query returns these; the rule does the date maths.
type DueItem struct {
	UserID   uuid.UUID
	EntityID string    // stable id of the thing, used in the dedupe key and as the notification tag
	Label    string    // "Invoice INV-1042", "Dentist appointment"
	DueAt    time.Time // the due date (only the calendar day in TZ matters)
	TZ       string    // IANA zone of the recipient or the place, e.g. "Asia/Kathmandu". Empty = UTC
	URL      string    // where tapping the notification goes
	// Offsets overrides the rule's OffsetsDays for this recipient. Use it when different people need
	// different timing for the same thing (payer: 2 days before, receiver: on the day).
	Offsets []int
}

// DueDateRule sends reminders N days before, on, and after the due date, at a local hour, once each.
type DueDateRule struct {
	RuleName string
	Category string
	// OffsetsDays: 7, 3, 1 = that many days BEFORE the due day; 0 = on the day; -1, -3 = that many days overdue.
	OffsetsDays []int
	// HourLocal: do not send before this hour in the item's time zone (default 9).
	HourLocal int
	// CatchUpDays makes a reminder survive downtime. 0 = strict: a reminder is only created on its exact day,
	// so if the server was down all day it is lost. N > 0 = it may be created up to N days late (the text then
	// reports the real number of days left). A late reminder is never created once the next offset's day
	// has arrived, and it is still sent only once because the dedupe key does not change.
	CatchUpDays int
	// Load returns every item that could still need a reminder: due within max(OffsetsDays) days from now, or
	// overdue by up to |min(OffsetsDays)|+CatchUpDays days, and not already paid / done. Filter that in SQL.
	Load func(ctx context.Context, now time.Time) ([]DueItem, error)
	// Text builds the notification for an item and the real days until it is due (negative = overdue).
	// Nil uses DefaultDueText.
	Text func(it DueItem, daysUntilDue int) (title, body string)
}

func (r *DueDateRule) Name() string { return r.RuleName }

func (r *DueDateRule) Find(ctx context.Context, now time.Time) ([]Candidate, error) {
	items, err := r.Load(ctx, now)
	if err != nil {
		return nil, err
	}
	hour := r.HourLocal
	if hour <= 0 || hour > 23 {
		hour = 9
	}
	text := r.Text
	if text == nil {
		text = DefaultDueText
	}
	var out []Candidate
	for _, it := range items {
		loc := locationOrUTC(it.TZ)
		local := now.In(loc)
		if local.Hour() < hour {
			continue
		}
		days := CalendarDaysBetween(local, it.DueAt.In(loc)) // >0 future, 0 today, <0 overdue
		offsets := r.OffsetsDays
		if len(it.Offsets) > 0 {
			offsets = it.Offsets
		}
		sorted := append([]int(nil), offsets...)
		sort.Sort(sort.Reverse(sort.IntSlice(sorted))) // earliest reminder first: 7, 3, 1, 0, -1
		for idx, off := range sorted {
			// The window in which this reminder may be created: its own day, plus CatchUpDays late, but not
			// into the day of the next offset (a "due in 7 days" must not appear once it is due in 3).
			lower := off - r.CatchUpDays
			if idx+1 < len(sorted) && lower <= sorted[idx+1] {
				lower = sorted[idx+1] + 1
			}
			if days > off || days < lower {
				continue
			}
			title, body := text(it, days)
			out = append(out, Candidate{
				UserID:   it.UserID,
				Category: r.Category,
				Message:  Message{Title: title, Body: body, URL: it.URL, Tag: r.RuleName + "-" + it.EntityID},
				// One notification per recipient, per item, per offset. Never repeats on later ticks.
				DedupeKey: fmt.Sprintf("%s:%s:%d:%s", r.RuleName, it.EntityID, off, it.UserID),
			})
		}
	}
	return out, nil
}

var warnedZones sync.Map

// locationOrUTC resolves an IANA zone. A bad name falls back to UTC, but says so once per name in the log
// instead of silently sending at the wrong hour.
func locationOrUTC(tz string) *time.Location {
	if tz == "" {
		return time.UTC
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		if _, seen := warnedZones.LoadOrStore(tz, true); !seen {
			slog.Warn("notify: unknown time zone, using UTC", "tz", tz)
		}
		return time.UTC
	}
	return loc
}

// DefaultDueText is plain English; replace it per project (and per language).
func DefaultDueText(it DueItem, off int) (string, string) { // off = real days until due
	switch {
	case off > 1:
		return it.Label + " is due soon", fmt.Sprintf("Due in %d days.", off)
	case off == 1:
		return it.Label + " is due tomorrow", "Due tomorrow."
	case off == 0:
		return it.Label + " is due today", "Due today."
	default:
		return it.Label + " is overdue", fmt.Sprintf("Overdue by %d day(s).", -off)
	}
}

// CalendarDaysBetween counts whole calendar days from a to b using each one's own wall-clock date
// (DST-safe: it compares dates, not 24-hour blocks).
func CalendarDaysBetween(a, b time.Time) int {
	ad := time.Date(a.Year(), a.Month(), a.Day(), 0, 0, 0, 0, time.UTC)
	bd := time.Date(b.Year(), b.Month(), b.Day(), 0, 0, 0, 0, time.UTC)
	return int(bd.Sub(ad).Hours() / 24)
}
