# 05 · Features, drawbacks and improvements

## Features

| Area | What you get |
|---|---|
| Delivery | Push to **closed** apps and tabs on Android, desktop Chrome/Edge/Firefox/Safari 16+, and iOS/iPadOS 16.4+ installed PWAs, through one Firebase integration |
| Install | Device-aware install flow: native prompt, Safari/Mac/Android/desktop how-tos, in-app-browser detection, snoozing banner, optional server-editable steps |
| Targeting | Per user, every device of that user; many users in one call (multicast, 500 per batch) |
| Reliability | Retry with back-off, exclusive claims across replicas (`SKIP LOCKED`), once-only delivery via `dedupe_key`, dead-token pruning, stale-lock recovery |
| Scheduling | Pluggable `Rule`s, a ready `DueDateRule` (before / on / after a date, per-recipient timing, per-item time zone, local-hour gate), future `SendAfter`, `Cancel` |
| Inbox | Notification history, unread count, mark read, a ready `NotificationBell` component; tapping a push marks its row read |
| Preferences | Per-user, per-category push opt-out (API + `NotificationPreferences` component); the dispatcher honours it and the inbox/fallback still apply |
| Fallback | Built-in SMTP email fallback (`NewEmailFallback`) plus a hook for SMS/WhatsApp, used when there is no device, the user opted out of push, or push keeps failing |
| Ops | Disabled gracefully without credentials, test endpoint, token rotation handled, two payload styles, per-device delivery log, daily housekeeping + health log line, rate limits, per-user device cap, replaceable sender (`Pusher` interface) |

## Drawbacks and limits (be honest with stakeholders)

1. **Push is best-effort, not guaranteed.** Users can deny permission, uninstall, turn on battery saver / Do Not Disturb, or clear site data. FCM may delay or drop messages (low-priority and TTL-expired ones especially). **Never make a legally or financially critical notice push-only.**
2. **iOS is the weak link.** Needs iOS 16.4+, the app **installed to the Home Screen**, permission asked inside a tap, and every push shown. Many users never install. Behaviour differs across iOS versions. Expect the lowest opt-in rate there.
3. **Opt-in is low and permission is hard to recover.** A blocked permission cannot be re-requested from a page; users must go to browser settings. Ask at the right moment (after value is clear), never on first load.
4. **Desktop browsers must be running** (in the background is enough). If Chrome is fully quit, messages wait for the next launch, up to the TTL.
5. **In-app browsers and some privacy browsers cannot receive push** (Facebook/Instagram/TikTok webviews, Brave unless the Google-services setting is on).
6. **Tokens go stale.** Long-idle or reinstalled browsers get new tokens; old ones return UNREGISTERED. The kit prunes after a failed send, so *the first* message to a dead token is lost, and a user with only dead tokens looks "reachable" until then.
7. **No delivery or read receipts from FCM.** `Success` means FCM accepted the message, not that the user saw it. The kit records `SENT`, not "delivered". Use the inbox `read_at` or click tracking for engagement.
8. **Payload limits.** About 4 KB per message; data values are strings only; some keys are reserved. Do not put sensitive details in the push body (lock-screens show it, and Google/Apple relay it).
9. **Polling, not exact timing.** A 10-minute ticker means reminders fire up to 10 minutes after the target hour. The dispatcher adds up to its own interval (30 s). Fine for reminders, not for to-the-second alarms.
10. **Vendor dependency.** Messages pass through Google (and Apple/Mozilla for their browsers). A Firebase outage or a quota change affects you. The sender is isolated in `sender.go` so a different provider (OneSignal, raw Web Push with VAPID) can replace it.
11. **Service-worker caching traps.** If you add offline caching (Rich style), a stale worker can serve an old app. Version your cache and keep `sw.js` uncached.
12. **Reminder timing lives in code.** Users can switch a category off, but the `DueDateRule` offsets (how many days before) are developer-set; per-user lead times need a small extension of the preferences table.
13. **Time zone data must be right.** `DueItem.TZ` must be correct; a wrong zone sends at the wrong hour. DST is handled. An unknown zone name falls back to UTC and is now **logged once** (`notify: unknown time zone`), so watch for it.
14. **Dispatcher on Postgres.** Polling every 30 s with a partial index is fine to tens of thousands of messages per hour; beyond that move to a real queue (docs/04 §7).

## Status of the starter

**Verified**
- `go vet`, `go build`, unit tests (rule timing, catch-up, time zones).
- **Integration tests against a real, disposable PostgreSQL 16** (`-tags integration`, also run with `-race`): migration up/down/up; `Enqueue` dedupe; `ClaimDue` exclusivity across 4 concurrent workers and stale-lock recovery; dispatcher paths (sent, no device, opted out, fallback, retry with back-off, FAILED after max attempts); device move/cap/stale sweep; scoped unsubscribe; `Cancel` with LIKE-escaping; cleanup and stats; the full chain *rule → scheduler (run repeatedly) → exactly one row per person → dispatcher*; audience dedupe; and the HTTP routes (auth, preferences, inbox, install steps, rate limit 429). See docs/06 §1 for how to run them.
- The Next.js starter type-checks with `tsc --strict`.

**Not verified (needs your environment)**
- Real **FCM** delivery (the integration tests use a fake `Pusher`), real browsers and phones, especially iPhone.
- The **SMTP** fallback against a live mail server.
- Running the Next.js files inside a full Next.js build.

**Known gaps**
- No SMS/WhatsApp client (the email fallback and the hook exist).
- No admin editor screen for install steps.
- Rate limiting is **per process** (in memory); with N replicas the limit is N times larger.
- The housekeeping/health line runs every 24 h by default; set `MaintenanceOptions.Interval` shorter (for example 5 minutes) if you alert on it.
- Quiet hours, per-user lead times, digesting, click analytics beyond "read", FCM topics and native-app tokens are not implemented.

## Improvements: status

| # | Improvement | Status | Where / what is left |
|---|---|---|---|
| 1 | Per-user preferences | **Done (category opt-out)** | `notification_prefs`, `GET/PUT /notifications/preferences`, dispatcher check, `NotificationPreferences.tsx`. Left: per-user lead days, quiet hours |
| 2 | Email/SMS fallback | **Done for email** | `fallback_email.go` (SMTP, `SMTP_*` env, category allow-list). Left: SMS/WhatsApp client; live SMTP test |
| 3 | Catch-up window | **Done** | `DueDateRule.CatchUpDays`; late reminders keep the same dedupe key and report the real days left |
| 4 | Delivery log | **Done** | `notification_deliveries` (token prefix only), written per device by the dispatcher |
| 5 | Stale token sweep | **Done** | `StartMaintenance` / `RunMaintenance` (default 90 days). Left: FCM `ValidateOnly` dry-run |
| 6 | Click / read tracking | **Done (read)** | Push carries `nid`; tap opens `?nid=` and `ServiceWorkerRegister` marks it read. Left: click analytics |
| 7 | Rate limits and device cap | **Done** | `RateLimit` on subscribe/unsubscribe/test; `PUSH_MAX_DEVICES` (default 20). Limiter is per process |
| 8 | Batching / digesting | Not done | Product decision (what to group, when); use `Tag` to collapse repeats meanwhile |
| 9 | Quiet hours and locale | Partial | Locale: `DueDateRule.Text` is per rule/language. Quiet hours: only the `HourLocal` lower bound |
| 10 | Audience resolver | **Done** | `Audience`, `SendToAudience`, `NotifyAudience` (per-user dedupe). Left: FCM topics for very large broadcasts |
| 11 | Metrics and alerts | Partial | `RunMaintenance` logs counts per status and the age of the oldest due `PENDING` row; `Repository.Stats` for your own endpoint. Left: a metrics exporter |
| 12 | Client observability | **Done** | `diagnosePush()` and an "Inspect state" button in `NotificationsToggle` (never shows the token) |
| 13 | Native apps later | Not done | `notification` payload mode already carries APNs/Android blocks |
| 14 | Provider abstraction | **Done (interface)** | `Pusher`; `Service` and `Dispatcher` depend on it; tests use a fake. No second provider is shipped |
| 15 | Inbox UI | **Done** | `NotificationBell.tsx` (badge, list, mark read) over the inbox routes |

## When push is the wrong tool
Legal notices, receipts, password resets, anything that must be provable: use email/SMS and keep push as the faster, optional layer on top. Push also is not a good fit for anything the user cannot act on, or for very high frequency messages: both cause users to revoke permission, which you cannot undo.
