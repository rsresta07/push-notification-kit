//go:build integration

// Runs the SQL paths against a REAL, DISPOSABLE Postgres. It drops and recreates the kit's tables, so never
// point it at a database you care about.
//
//	TEST_DATABASE_URL=postgres://user@127.0.0.1:5432/scratch?sslmode=disable go test -tags integration ./notify
package notify

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// fakePusher stands in for FCM so delivery logic can be tested without Google.
type fakePusher struct {
	mu     sync.Mutex
	fail   bool
	prune  bool
	sent   []Message
	tokens [][]string
}

func (f *fakePusher) Enabled() bool { return true }
func (f *fakePusher) SendToTokens(_ context.Context, tokens []string, msg Message) SendResult {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent, f.tokens = append(f.sent, msg), append(f.tokens, tokens)
	var res SendResult
	for _, tk := range tokens {
		switch {
		case f.fail:
			res.Failure++
			res.Outcomes = append(res.Outcomes, Outcome{Token: tk, Err: "boom"})
		default:
			res.Success++
			res.Outcomes = append(res.Outcomes, Outcome{Token: tk, MessageID: "m-" + tk})
		}
	}
	return res
}

func testDB(t *testing.T) (*gorm.DB, *Repository) {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	db, err := gorm.Open(postgres.Open(url), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("../migrations/00001_push_notifications.sql")
	if err != nil {
		t.Fatal(err)
	}
	sql := string(raw)
	up := sql[strings.Index(sql, "-- +goose Up"):strings.Index(sql, "-- +goose Down")]
	down := sql[strings.Index(sql, "-- +goose Down"):]
	if err := db.Exec(down).Error; err != nil { // clean slate; also proves Down works
		t.Fatalf("down: %v", err)
	}
	if err := db.Exec(up).Error; err != nil {
		t.Fatalf("up: %v", err)
	}
	return db, NewRepository(db)
}

func status(t *testing.T, db *gorm.DB, id uuid.UUID) Notification {
	t.Helper()
	var n Notification
	if err := db.First(&n, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

func TestEnqueueDedupe(t *testing.T) {
	_, repo := testDB(t)
	ctx, user, key := context.Background(), uuid.New(), "k1"
	mk := func(k *string) *Notification { return &Notification{UserID: user, Title: "t", DedupeKey: k} }

	if ok, err := repo.Enqueue(ctx, mk(&key)); err != nil || !ok {
		t.Fatalf("first insert: ok=%v err=%v", ok, err)
	}
	if ok, err := repo.Enqueue(ctx, mk(&key)); err != nil || ok {
		t.Fatalf("duplicate must be ignored: ok=%v err=%v", ok, err)
	}
	for i := 0; i < 2; i++ { // no key = never deduplicated
		if ok, err := repo.Enqueue(ctx, mk(nil)); err != nil || !ok {
			t.Fatalf("nil key #%d: ok=%v err=%v", i, ok, err)
		}
	}
}

func TestClaimDueIsExclusive(t *testing.T) {
	_, repo := testDB(t)
	ctx := context.Background()
	for i := 0; i < 40; i++ {
		if _, err := repo.Enqueue(ctx, &Notification{UserID: uuid.New(), Title: "t"}); err != nil {
			t.Fatal(err)
		}
	}
	// A future row and a row with send_after in the future must not be claimed.
	_, _ = repo.Enqueue(ctx, &Notification{UserID: uuid.New(), Title: "later", SendAfter: time.Now().Add(time.Hour)})

	var wg sync.WaitGroup
	var mu sync.Mutex
	seen := map[uuid.UUID]int{}
	for w := 0; w < 4; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rows, err := repo.ClaimDue(ctx, 15, time.Minute)
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			for _, r := range rows {
				seen[r.ID]++
			}
			mu.Unlock()
		}()
	}
	wg.Wait()
	for id, n := range seen {
		if n != 1 {
			t.Fatalf("row %s claimed %d times", id, n)
		}
	}
	if len(seen) != 40 {
		t.Fatalf("claimed %d rows, want 40 (4 workers x 15 covers all 40)", len(seen))
	}
}

func TestStaleLockIsReclaimed(t *testing.T) {
	db, repo := testDB(t)
	ctx := context.Background()
	n := &Notification{UserID: uuid.New(), Title: "t"}
	_, _ = repo.Enqueue(ctx, n)
	if rows, _ := repo.ClaimDue(ctx, 10, time.Minute); len(rows) != 1 {
		t.Fatal("first claim")
	}
	if rows, _ := repo.ClaimDue(ctx, 10, time.Minute); len(rows) != 0 {
		t.Fatal("a fresh lock must not be re-claimed")
	}
	db.Exec("UPDATE notifications SET locked_at = NOW() - interval '10 minutes' WHERE id = ?", n.ID)
	if rows, _ := repo.ClaimDue(ctx, 10, time.Minute); len(rows) != 1 {
		t.Fatal("a stale lock must be re-claimed")
	}
}

func TestDispatcherPaths(t *testing.T) {
	db, repo := testDB(t)
	ctx := context.Background()
	withDevice, noDevice, optedOut := uuid.New(), uuid.New(), uuid.New()
	for _, u := range []uuid.UUID{withDevice, optedOut} {
		if err := repo.UpsertToken(ctx, &PushToken{UserID: u, Token: "tok-" + u.String(), DeviceType: "web"}); err != nil {
			t.Fatal(err)
		}
	}
	_ = repo.SetPref(ctx, optedOut, "billing", false)

	enq := func(u uuid.UUID, cat string) uuid.UUID {
		n := &Notification{UserID: u, Category: cat, Title: "hi", URL: "/x"}
		if _, err := repo.Enqueue(ctx, n); err != nil {
			t.Fatal(err)
		}
		return n.ID
	}
	a, b, c := enq(withDevice, "billing"), enq(noDevice, "billing"), enq(optedOut, "billing")
	other := enq(optedOut, "news") // opted out of billing only: news still pushes

	push := &fakePusher{}
	var fallbackFor []uuid.UUID
	d := NewDispatcher(repo, push, DispatcherOptions{Fallback: func(_ context.Context, n Notification) error {
		fallbackFor = append(fallbackFor, n.UserID)
		return nil
	}})
	d.RunOnce(ctx)

	if s := status(t, db, a); s.Status != StatusSent {
		t.Fatalf("user with device: %s", s.Status)
	}
	if s := status(t, db, other); s.Status != StatusSent {
		t.Fatalf("other category must still push: %s", s.Status)
	}
	for name, id := range map[string]uuid.UUID{"no device": b, "opted out": c} {
		if s := status(t, db, id); s.Status != StatusSent { // delivered by the fallback
			t.Fatalf("%s: want SENT via fallback, got %s", name, s.Status)
		}
	}
	if len(fallbackFor) != 2 {
		t.Fatalf("fallback calls = %d, want 2", len(fallbackFor))
	}
	// "nid" travels with the push so the web app can mark the inbox row read on tap.
	foundNID := false
	for _, m := range push.sent {
		if m.Data["nid"] == a.String() {
			foundNID = true
		}
	}
	if !foundNID {
		t.Fatal("push data must carry nid")
	}
	var logged int64
	db.Model(&Delivery{}).Where("notification_id = ?", a).Count(&logged)
	if logged != 1 {
		t.Fatalf("delivery log rows = %d, want 1", logged)
	}
}

func TestDispatcherNoDeviceNoFallbackIsSkipped(t *testing.T) {
	db, repo := testDB(t)
	ctx := context.Background()
	n := &Notification{UserID: uuid.New(), Title: "t"}
	_, _ = repo.Enqueue(ctx, n)
	NewDispatcher(repo, &fakePusher{}, DispatcherOptions{}).RunOnce(ctx)
	if s := status(t, db, n.ID); s.Status != StatusSkipped {
		t.Fatalf("want SKIPPED, got %s", s.Status)
	}
}

func TestDispatcherRetriesThenFails(t *testing.T) {
	db, repo := testDB(t)
	ctx, u := context.Background(), uuid.New()
	_ = repo.UpsertToken(ctx, &PushToken{UserID: u, Token: "tok-a"})
	n := &Notification{UserID: u, Title: "t"}
	_, _ = repo.Enqueue(ctx, n)
	d := NewDispatcher(repo, &fakePusher{fail: true}, DispatcherOptions{MaxAttempts: 2})

	d.RunOnce(ctx)
	s := status(t, db, n.ID)
	if s.Status != StatusPending || s.Attempts != 1 || !s.SendAfter.After(time.Now()) {
		t.Fatalf("after 1st failure want PENDING with back-off, got %s attempts=%d send_after=%v", s.Status, s.Attempts, s.SendAfter)
	}
	db.Exec("UPDATE notifications SET send_after = NOW() WHERE id = ?", n.ID) // skip the wait
	d.RunOnce(ctx)
	if s := status(t, db, n.ID); s.Status != StatusFailed {
		t.Fatalf("after MaxAttempts want FAILED, got %s", s.Status)
	}
}

func TestTokensMoveCapAndSweep(t *testing.T) {
	db, repo := testDB(t)
	repo.WithMaxDevices(3)
	ctx, a, b := context.Background(), uuid.New(), uuid.New()

	_ = repo.UpsertToken(ctx, &PushToken{UserID: a, Token: "shared"})
	_ = repo.UpsertToken(ctx, &PushToken{UserID: b, Token: "shared"}) // same browser, new user
	if got, _ := repo.TokensForUsers(ctx, []uuid.UUID{a}); len(got) != 0 {
		t.Fatal("token must move to the latest user")
	}
	if got, _ := repo.TokensForUsers(ctx, []uuid.UUID{b}); len(got) != 1 {
		t.Fatal("token must belong to the new user")
	}

	for i := 0; i < 6; i++ {
		_ = repo.UpsertToken(ctx, &PushToken{UserID: a, Token: "dev-" + string(rune('a'+i))})
		time.Sleep(5 * time.Millisecond)
	}
	got, _ := repo.TokensForUsers(ctx, []uuid.UUID{a})
	if len(got) != 3 {
		t.Fatalf("device cap: have %d, want 3", len(got))
	}

	db.Exec("UPDATE push_tokens SET updated_at = NOW() - interval '200 days' WHERE token = 'shared'")
	if n, _ := repo.PruneStaleTokens(ctx, 90*24*time.Hour); n != 1 {
		t.Fatalf("stale sweep removed %d, want 1", n)
	}
	// Unsubscribe is scoped to the caller.
	_ = repo.DeleteToken(ctx, b, "dev-f")
	if got, _ := repo.TokensForUsers(ctx, []uuid.UUID{a}); len(got) != 3 {
		t.Fatal("another user must not be able to delete a device")
	}
}

func TestCancelPendingAndCleanup(t *testing.T) {
	db, repo := testDB(t)
	ctx, u := context.Background(), uuid.New()
	k1, k2 := "bill:42:2:"+u.String(), "bill:43:2:"+u.String()
	n1, n2 := &Notification{UserID: u, Title: "a", DedupeKey: &k1}, &Notification{UserID: u, Title: "b", DedupeKey: &k2}
	_, _ = repo.Enqueue(ctx, n1)
	_, _ = repo.Enqueue(ctx, n2)
	svc := NewService(repo, &fakePusher{})
	if n, err := svc.Cancel(ctx, "bill:42:"); err != nil || n != 1 {
		t.Fatalf("cancel: n=%d err=%v", n, err)
	}
	if s := status(t, db, n1.ID); s.Status != StatusSkipped {
		t.Fatalf("cancelled row: %s", s.Status)
	}
	if s := status(t, db, n2.ID); s.Status != StatusPending {
		t.Fatalf("other row must stay PENDING: %s", s.Status)
	}
	// "_" and "%" in a prefix are literal, not wildcards.
	if n, _ := svc.Cancel(ctx, "bill_43"); n != 0 {
		t.Fatal("LIKE wildcards must be escaped")
	}

	db.Exec("UPDATE notifications SET status='SENT', created_at = NOW() - interval '200 days' WHERE id = ?", n1.ID)
	if n, _ := repo.DeleteOldNotifications(ctx, 90*24*time.Hour); n != 1 {
		t.Fatalf("cleanup removed %d, want 1", n)
	}
	st, err := repo.Stats(ctx)
	if err != nil || st.ByStatus[StatusPending] != 1 || st.OldestPending == nil {
		t.Fatalf("stats: %+v err=%v", st, err)
	}
}

// The whole chain: rule -> scheduler (twice) -> exactly one row -> dispatcher -> push.
func TestSchedulerToDispatcherEndToEnd(t *testing.T) {
	db, repo := testDB(t)
	ctx := context.Background()
	payer, receiver := uuid.New(), uuid.New()
	_ = repo.UpsertToken(ctx, &PushToken{UserID: payer, Token: "tok-payer"})
	_ = repo.UpsertToken(ctx, &PushToken{UserID: receiver, Token: "tok-receiver"})

	push := &fakePusher{}
	svc := NewService(repo, push)
	due := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	rule := &DueDateRule{RuleName: "bill", Category: "billing", HourLocal: 9, Load: func(context.Context, time.Time) ([]DueItem, error) {
		return []DueItem{
			{UserID: payer, EntityID: "b1", Label: "Bill", DueAt: due, TZ: "UTC", Offsets: []int{2}},
			{UserID: receiver, EntityID: "b1", Label: "Bill", DueAt: due, TZ: "UTC", Offsets: []int{0}},
		}, nil
	}}
	sch := NewScheduler(svc, time.Minute, rule)
	disp := NewDispatcher(repo, push, DispatcherOptions{})

	day := func(d, h int) time.Time { return time.Date(2026, 12, d, h, 0, 0, 0, time.UTC) }
	for _, now := range []time.Time{day(12, 10), day(13, 9), day(13, 9), day(13, 15), day(14, 10), day(15, 9), day(15, 12)} {
		sch.RunOnce(ctx, now)
		disp.RunOnce(ctx)
	}
	var total int64
	db.Model(&Notification{}).Count(&total)
	if total != 2 {
		t.Fatalf("notifications = %d, want exactly 2 (one per person)", total)
	}
	if len(push.tokens) != 2 || push.tokens[0][0] != "tok-payer" || push.tokens[1][0] != "tok-receiver" {
		t.Fatalf("push order/recipients wrong: %v", push.tokens)
	}
}

func TestAudienceNotifyDedupes(t *testing.T) {
	db, repo := testDB(t)
	ctx := context.Background()
	svc := NewService(repo, &fakePusher{})
	u1, u2 := uuid.New(), uuid.New()
	aud := Audience(func(context.Context) ([]uuid.UUID, error) { return []uuid.UUID{u1, u2}, nil })
	in := NotifyInput{Category: "news", Message: Message{Title: "Hello"}, DedupeKey: "announce-1"}
	if n, err := svc.NotifyAudience(ctx, aud, in); err != nil || n != 2 {
		t.Fatalf("first: n=%d err=%v", n, err)
	}
	if n, _ := svc.NotifyAudience(ctx, aud, in); n != 0 {
		t.Fatalf("repeat must create nothing, got %d", n)
	}
	var c int64
	db.Model(&Notification{}).Count(&c)
	if c != 2 {
		t.Fatalf("rows = %d", c)
	}
	_ = errors.New // keep import used if tests above change
}
