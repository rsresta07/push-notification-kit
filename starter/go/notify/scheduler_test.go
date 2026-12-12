package notify

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
)

// Something is due 15 Dec. The payer is reminded 2 days before (13 Dec), the receiver on the day (15 Dec), both at 09:00 local.
func TestDueDateRule_DifferentTimingPerRecipient(t *testing.T) {
	payer, receiver := uuid.New(), uuid.New()
	due := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	rule := &DueDateRule{
		RuleName: "bill", Category: "billing", HourLocal: 9,
		Load: func(context.Context, time.Time) ([]DueItem, error) {
			return []DueItem{
				{UserID: payer, EntityID: "bill-1", Label: "Bill", DueAt: due, TZ: "Asia/Kathmandu", URL: "/bill/1", Offsets: []int{2}},
				{UserID: receiver, EntityID: "bill-1", Label: "Bill", DueAt: due, TZ: "Asia/Kathmandu", URL: "/bill/1", Offsets: []int{0}},
			}, nil
		},
	}
	kt, _ := time.LoadLocation("Asia/Kathmandu")
	at := func(d, h int) time.Time { return time.Date(2026, 12, d, h, 0, 0, 0, kt) }

	cases := []struct {
		name string
		now  time.Time
		want []uuid.UUID
	}{
		{"12 Dec: nobody yet", at(12, 10), nil},
		{"13 Dec 08:00: before the reminder hour", at(13, 8), nil},
		{"13 Dec 09:10: payer only", at(13, 9), []uuid.UUID{payer}},
		{"14 Dec: nobody (strict rule, no catch-up)", at(14, 10), nil},
		{"15 Dec 09:10: receiver only", at(15, 9), []uuid.UUID{receiver}},
		{"16 Dec: nobody (overdue not configured)", at(16, 10), nil},
	}
	for _, c := range cases {
		got, err := rule.Find(context.Background(), c.now)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != len(c.want) {
			t.Fatalf("%s: got %d candidates, want %d", c.name, len(got), len(c.want))
		}
		for i, w := range c.want {
			if got[i].UserID != w {
				t.Fatalf("%s: wrong recipient", c.name)
			}
		}
	}

	// The same tick evaluated twice must produce the same dedupe key (that is what makes repeats harmless).
	a, _ := rule.Find(context.Background(), at(13, 9))
	b, _ := rule.Find(context.Background(), at(13, 15))
	if a[0].DedupeKey != b[0].DedupeKey {
		t.Fatalf("dedupe key changed between ticks: %q vs %q", a[0].DedupeKey, b[0].DedupeKey)
	}
}

func TestCalendarDaysBetween(t *testing.T) {
	a := time.Date(2026, 12, 12, 23, 59, 0, 0, time.UTC)
	b := time.Date(2026, 12, 15, 0, 1, 0, 0, time.UTC)
	if got := CalendarDaysBetween(a, b); got != 3 {
		t.Fatalf("got %d, want 3", got)
	}
}

// With CatchUpDays the same reminders survive a day of downtime, and are still deduplicated.
func TestDueDateRule_CatchUp(t *testing.T) {
	user := uuid.New()
	due := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	rule := &DueDateRule{
		RuleName: "bill", Category: "billing", HourLocal: 9, OffsetsDays: []int{3, 1, 0}, CatchUpDays: 1,
		Load: func(context.Context, time.Time) ([]DueItem, error) {
			return []DueItem{{UserID: user, EntityID: "b1", Label: "Bill", DueAt: due, TZ: "UTC"}}, nil
		},
	}
	at := func(d int) time.Time { return time.Date(2026, 12, d, 10, 0, 0, 0, time.UTC) }
	count := func(d int) (n int, key, title string) {
		got, _ := rule.Find(context.Background(), at(d))
		if len(got) > 0 {
			key, title = got[0].DedupeKey, got[0].Message.Title
		}
		return len(got), key, title
	}

	if n, _, _ := count(11); n != 0 {
		t.Fatalf("11 Dec: want nothing, got %d", n)
	}
	n12, k12, _ := count(12) // days=3 -> the "3 days before" reminder
	if n12 != 1 {
		t.Fatalf("12 Dec: want 1, got %d", n12)
	}
	// Server was down on the 12th: on the 13th (days=2) the 3-day reminder is created late, same key.
	n13, k13, title13 := count(13)
	if n13 != 1 || k13 != k12 {
		t.Fatalf("13 Dec: want the same 3-day reminder (late), got n=%d key=%q vs %q", n13, k13, k12)
	}
	if title13 != "Bill is due soon" { // text reflects the REAL 2 days left
		t.Fatalf("13 Dec title: %q", title13)
	}
	// The 14th is the 1-day reminder's own day: only that one, never a stale 3-day one.
	if n, k, _ := count(14); n != 1 || k == k12 {
		t.Fatalf("14 Dec: want only the 1-day reminder, got n=%d key=%q", n, k)
	}
	// 16 Dec (1 day overdue): the "on the day" reminder may still go out once, late.
	if n, _, title := count(16); n != 1 || title != "Bill is overdue" {
		t.Fatalf("16 Dec: want the late due-day reminder, got n=%d %q", n, title)
	}
	if n, _, _ := count(17); n != 0 {
		t.Fatalf("17 Dec: want nothing, got %d", n)
	}
}

func TestLocationOrUTC_BadZoneFallsBack(t *testing.T) {
	if locationOrUTC("Not/AZone") != time.UTC {
		t.Fatal("bad zone must fall back to UTC")
	}
}
