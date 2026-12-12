# 04 · Scheduled reminders and direct messages

Two ways to message people:

| | **Direct** | **Scheduled / recorded** |
|---|---|---|
| Trigger | Something just happened (new message, new order, status change) | A date is approaching (due, expiring, appointment) |
| Call | `svc.SendNow(ctx, userIDs, msg)` | A `Rule` that the scheduler runs, or `svc.Notify(...)` with `SendAfter` |
| Stored? | No | Yes: `notifications` row (inbox, retry, dedupe, audit) |
| Typical use | New order → staff, new chat message, status change | "Pickup due today", "payment due in 2 days" |

## 1. "Ticker", "cron job", "queue": what they mean here

All three answer one question: **who wakes the code up at the right time?**

| Option | What it is | Use when |
|---|---|---|
| **Ticker (what the starter and Compact style use)** | A timer *inside your API process* (`time.NewTicker(10 * time.Minute)` in a goroutine). Every tick it asks the database "what needs a message now?" | One service, reminders that are accurate to within a few minutes. No extra infrastructure. |
| **Cron job** | The same idea, but the timer lives *outside* the app: Linux `crontab`, a Kubernetes `CronJob`, Cloud Scheduler, GitHub Actions. It runs a command or calls an endpoint on a schedule. | You do not want timers in the API process, you run many replicas and want exactly one runner, or the host (serverless) cannot keep a goroutine alive. |
| **Redis queue (asynq, BullMQ, …)** | A job queue. Producers push jobs, workers pull them, with delayed jobs, retries and back-off built in. | Many thousands of messages per minute, separate worker processes, or you already run Redis. |

They are not exclusive: the *decision* (which reminders exist today) and the *delivery* (send to FCM) are two steps. The starter does both with tickers and **Postgres as the queue**:

1. `Scheduler` tick: runs `Rule.Find` → inserts rows into `notifications` (`ON CONFLICT (dedupe_key) DO NOTHING`).
2. `Dispatcher` tick: claims due rows (`FOR UPDATE SKIP LOCKED`) → FCM → `SENT`, or retry, or fallback.

Because inserts are idempotent and claims are exclusive, **running the same ticker in 5 API replicas is safe**. If you prefer cron, call `scheduler.RunOnce(ctx, time.Now())` and `dispatcher.RunOnce(ctx)` from a CLI command (`go run ./cmd/notify-tick`) and let cron or a Kubernetes CronJob run it every 5-10 minutes; nothing else changes.

You do **not** need Redis to start. Add it when Postgres polling becomes the bottleneck or you need worker isolation.

## 2. Worked example: different people, different days

> Today is **12 Dec**. Something is due on **15 Dec**. The **payer** must be told on **13 Dec** (2 days before). The **receiver** must be told on **15 Dec** (the due day).

(For example a customer and an account manager, a member and an organiser, or a borrower and a lender. The mechanics are identical for any pair.)

### Step 1: describe the two reminders once

`DueDateRule` takes a query that returns *items*, one per recipient, each with its own timing (`Offsets`):

```go
rule := &notify.DueDateRule{
    RuleName: "payment-due",
    Category: "billing",
    HourLocal: 9, // do not send before 09:00 in the item's time zone
    Load: func(ctx context.Context, now time.Time) ([]notify.DueItem, error) {
        // One row per (payment, recipient role). Only things not yet settled, due within the next week.
        var rows []struct {
            PaymentID string; Label string; DueDate time.Time; TZ string
            PayerID, ReceiverID uuid.UUID
        }
        err := db.WithContext(ctx).Raw(`
            SELECT p.id::text AS payment_id, p.label, p.due_date, p.tz, p.payer_id, p.receiver_id
            FROM payments p
            WHERE p.status = 'UNPAID'
              AND p.due_date BETWEEN ?::date - 1 AND ?::date + 7`, now, now).Scan(&rows).Error
        if err != nil { return nil, err }

        var out []notify.DueItem
        for _, r := range rows {
            url := "/payments/" + r.PaymentID
            out = append(out,
                notify.DueItem{UserID: r.PayerID,    EntityID: r.PaymentID, Label: r.Label, DueAt: r.DueDate, TZ: r.TZ, URL: url, Offsets: []int{2}}, // 2 days before
                notify.DueItem{UserID: r.ReceiverID, EntityID: r.PaymentID, Label: r.Label, DueAt: r.DueDate, TZ: r.TZ, URL: url, Offsets: []int{0}}, // on the day
            )
        }
        return out, nil
    },
}
notify.NewScheduler(svc, 10*time.Minute, rule).Start(ctx)
```

The `Offsets` meaning: `2` = two days **before** the due day, `0` = on the due day, `-1` = one day **overdue**. Use `Offsets: []int{7, 3, 1}` for a ladder of reminders. This exact scenario is a unit test: `TestDueDateRule_DifferentTimingPerRecipient`.

### Step 2: what happens, tick by tick (time zone Asia/Kathmandu, due 15 Dec)

| Moment | What the ticker does | Result |
|---|---|---|
| 12 Dec, any time | `Find` computes `days = 3` for both items; neither matches offset 2 or 0 | nothing created |
| 13 Dec 08:50 | `days = 2` matches the payer's offset, but local hour < 9 | nothing yet |
| **13 Dec 09:00-09:10** (first tick after 09:00) | Payer's item matches → `Notify` inserts row with `dedupe_key = payment-due:<id>:2:<payerID>` | **payer's row `PENDING`** |
| a few seconds later | Dispatcher claims the row, loads the payer's tokens, sends via FCM | **push arrives, even if the app is closed**; row `SENT` |
| 13 Dec 09:20, 09:30 … | `Find` returns the same candidate again; insert hits the unique `dedupe_key` and is ignored | no duplicate |
| 14 Dec | `days = 1`; no offset matches | nothing |
| **15 Dec 09:00-09:10** | `days = 0` matches the receiver's offset → row inserted | **receiver's push** |
| payment gets paid on 14 Dec | The SQL (`status = 'UNPAID'`) no longer returns it | the 15 Dec reminder is never created |

How the phone gets it with the app closed: the dispatcher calls FCM; FCM keeps the message and hands it to the device's push service; the browser wakes `sw.js`, which calls `showNotification`. If the phone is off, FCM holds the message until the **TTL** expires (set `Message.TTLSeconds` so a day-old "due tomorrow" is not delivered stale). If the person has **no registered device**, the row has nobody to send to and goes to the `Fallback` (email/SMS) or is marked `SKIPPED`; the inbox entry stays visible in the app either way.

### Alternative: schedule at creation time instead of scanning

When the payment is created, enqueue both messages for the future instead of letting a rule find them later:

```go
loc, _ := time.LoadLocation(tz)
at := func(day time.Time, daysBefore int) time.Time {
    d := day.In(loc).AddDate(0, 0, -daysBefore)
    return time.Date(d.Year(), d.Month(), d.Day(), 9, 0, 0, 0, loc)
}
svc.Notify(ctx, notify.NotifyInput{UserID: payerID,    Category: "billing", SendAfter: at(due, 2),
    DedupeKey: "payment-due:" + id + ":2:" + payerID.String(),
    Message: notify.Message{Title: "Payment due in 2 days", URL: "/payments/" + id, Tag: "payment-" + id}})
svc.Notify(ctx, notify.NotifyInput{UserID: receiverID, Category: "billing", SendAfter: at(due, 0),
    DedupeKey: "payment-due:" + id + ":0:" + receiverID.String(),
    Message: notify.Message{Title: "Payment due today", URL: "/payments/" + id, Tag: "payment-" + id}})
```

If the payment is paid or its date changes, cancel what is queued: `svc.Cancel(ctx, "payment-due:"+id+":")`.

| | Rule scan (DueDateRule) | Schedule at creation |
|---|---|---|
| Handles edits and payments automatically | **Yes**: the query is the truth | No: you must call `Cancel` and re-enqueue everywhere the date can change |
| Cost per tick | One query | Zero, but one row per future reminder stored |
| Risk | A wide query on a huge table (index `due_date`) | Forgotten cancel = a wrong reminder |

Use the **rule scan** by default; use creation-time scheduling for one-off events (an appointment 24 h before) where edits are rare.

## 3. Time zones, hours and DST

- Store the **IANA zone** (`Asia/Kathmandu`) of the recipient or the place; never a fixed offset. `DueItem.TZ` empty means UTC.
- `CalendarDaysBetween` compares calendar dates, not 24-hour blocks, so daylight-saving shifts do not move a reminder by a day.
- **Downtime / catch-up.** With the default `CatchUpDays: 0` a reminder is only created on its exact day, so a server that is down all day misses it. Set `CatchUpDays: 1` (or more) and a missed reminder is created late instead, with the text showing the real days left. It never goes out after the next offset's day has arrived, and the unchanged dedupe key still guarantees one send. Make sure your `Load` query reaches back far enough (offset + `CatchUpDays`).
- `HourLocal` is a *not before* gate, evaluated every tick. The message goes out at the first tick after that hour (with a 10-minute tick, within 10 minutes). Shorten the interval for tighter timing.
- Quiet hours: never wake people at 03:00. `HourLocal` already prevents early sends; add an upper bound if you send overdue notices late in the day.

## 4. Deduplication keys (the rule that prevents spam)

Format: `<rule>:<entity id>:<offset>:<recipient id>`. It must include **the recipient** (Compact style's original keys did not, which is fine for one broadcast per day but breaks when two people need separate messages) and **the offset**, or "2 days before" and "on the day" would suppress each other. If an event should repeat (every overdue day), add the date: `…:overdue:2026-12-16:<user>`.

Compact style's alternative: `Claim(key)` before sending and `Release(keys)` if nobody received it, so a day with no registered device is retried when someone turns notifications on later. The outbox gives you the same effect with `PENDING` retries and `SKIPPED` rows (you can re-queue `SKIPPED` rows from a job if you want that behaviour).

## 5. Direct messages

```go
// New chat message to one user. Same Tag per conversation replaces the previous notification instead of stacking.
svc.SendNow(ctx, []uuid.UUID{recipient}, notify.Message{
    Title: sender.Name,
    Body:  preview,
    URL:   "/chat/" + convID,
    Tag:   "chat-" + convID,
    Data:  map[string]string{"type": "direct_message", "conversation_id": convID},
})
```

- **Do not push to the user who is looking at the screen.** FCM suppresses the system banner when the app is focused; show an in-app toast from the `PUSH_RECEIVED` message instead (see docs/02).
- **Do not push for messages the user already read.** Check read state/presence before sending (Rich style's DM flow does this in `directmessage`).
- **Group sends**: pass many user ids; one multicast call per 500 devices.
- **Groups defined by a rule** ("everyone with permission X"): pass an `Audience` function to `SendToAudience` (immediate) or `NotifyAudience` (recorded, one deduped row per person).
- **Also write an inbox row** when the message must be findable later: call `Notify` with `SendAfter` zero instead of `SendNow`. The dispatcher sends it within its interval (30 s by default). For real-time chat use `SendNow` and store the message in your own message table.

## 6. Fallback channels (email / SMS / WhatsApp)

Push is best-effort (docs/05). For anything with consequences, set `DispatcherOptions.Fallback`. The kit ships an SMTP email fallback:

```go
fallback := notify.NewEmailFallback(notify.SMTPConfigFromEnv(),
    func(ctx context.Context, id uuid.UUID) (string, error) { /* user id -> email */ },
    os.Getenv("FRONTEND_URL"),
    "billing", "reminder") // only these categories are emailed
```

It also runs when the user switched push off for that category. (It has not been tested against a live SMTP server in this kit: send yourself a message first.) For SMS/WhatsApp write your own function with this shape:

```go
Fallback: func(ctx context.Context, n notify.Notification) error {
    if n.Category != "billing" { return errors.New("no fallback for this category") }
    return mailer.Send(ctx, userEmail(n.UserID), n.Title, n.Body+"\n"+appURL+n.URL)
},
```

It runs when the user has **no device**, or push failed after `MaxAttempts`. Returning `nil` marks the row `SENT`; an error marks it `FAILED`/`SKIPPED` with the reason in `last_error`.

## 7. Redis / asynq variant (sketch, not included in the starter or tested)

Keep `Scheduler` unchanged. Replace the Postgres dispatcher with a queue:

```go
// producer: when a Rule finds a candidate
client.Enqueue(asynq.NewTask("notify:send", payload), asynq.ProcessAt(c.SendAfter), asynq.TaskID(c.DedupeKey), asynq.MaxRetry(5))
// worker
mux.HandleFunc("notify:send", func(ctx context.Context, t *asynq.Task) error { /* load tokens → sender.SendToTokens */ })
```

`TaskID` gives the same idempotency as `dedupe_key` while the task is retained. Keep writing the inbox row to Postgres so the in-app list does not depend on Redis.

## 8. Operating it
- Each scheduler tick logs `rule queued notifications created=N`; alert if a rule that normally creates rows creates none for days.
- `StartMaintenance` (see `maintenance.go`) logs a health line (counts per status, age of the oldest due `PENDING` row): alert when `failed` grows or the oldest pending age passes ~15 minutes. It runs daily by default; set a shorter `Interval` if you alert on it.
- The same job deletes finished rows (`SENT`/`SKIPPED`/`FAILED`) older than 90 days and devices not seen for 90 days (both configurable). Pending rows are never deleted.
- Add an index that matches each rule's `WHERE` (for example `(status, due_date)` on your own table).
- Per-device results are in `notification_deliveries`: `SELECT * FROM notification_deliveries WHERE notification_id = '…'`.
- Two replicas starting at once is fine. A replica that crashes mid-send leaves rows `PROCESSING`; they are re-claimed after `LockTimeout` (5 minutes).
