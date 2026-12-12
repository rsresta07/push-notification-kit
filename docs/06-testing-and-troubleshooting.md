# 06 · Testing and troubleshooting

> The Go starter is covered by unit tests and by integration tests that ran against a disposable PostgreSQL (docs/05, "Status of the starter"). Real FCM delivery, real devices and live SMTP have **not** been exercised: run the device and delivery parts of this plan once per environment before trusting it.

## 1. Verification plan

### API (from the Go module directory)
```
go vet ./... && go build ./... && go test ./notify
```
### Automated SQL / dispatcher / HTTP tests
Start a throwaway Postgres (never a database you care about: the tests drop and recreate the kit's tables), then:
```
TEST_DATABASE_URL='postgres://user@127.0.0.1:5432/scratch?sslmode=disable' \
  go test -tags integration -count=1 -race ./notify
```
They use a fake `Pusher`, so no Firebase is needed. Without `TEST_DATABASE_URL` they are skipped.

Then, by hand, against a **scratch** Postgres (never a shared database):
1. Run `migrations/00001_push_notifications.sql` (Goose: `goose postgres "$DATABASE_URL" up`; then `down`, then `up` again to prove the down migration).
2. Start `cmd/example` with `FIREBASE_SERVICE_ACCOUNT` set. The log must **not** say "push is disabled".
3. `curl -H "X-User-ID: <uuid>" localhost:8080/api/v1/notifications/push/status` → `{"data":{"enabled":true,"devices":0}}` (dev auth stub only).

### Web
1. Serve over HTTPS or `http://localhost`. Open DevTools → Application → **Service Workers**: `sw.js` is *activated*. Application → **Manifest**: no errors, icons load, "Installable".
2. Sign in, press **Turn on**, accept the prompt. Check `push_tokens` has one row for your user.
3. Press **Test**. Expect a notification **with the tab open and also after closing the tab** (that is the whole point).
4. Press **Turn off**; the row disappears and *Test* no longer works (409).

### Scheduling (use a clock you control)
1. Insert an item due in 2 days for user A and 0 days for user B (docs/04 §2).
2. Call `scheduler.RunOnce(ctx, <a time after the local reminder hour>)` then `dispatcher.RunOnce(ctx)`.
3. Expect one `notifications` row per user with `status=SENT`; call both again and expect **no new rows** (dedupe).
4. Remove all of the user's tokens and repeat with a new item: the row ends `SKIPPED` (or goes through `Fallback`).
5. Pay/settle the item before its day and confirm no row is created.

### Devices (real ones, not emulators)
| Check | Android Chrome | iPhone (installed PWA) | Desktop Chrome |
|---|---|---|---|
| Install prompt/guide correct | ✔ native prompt | ✔ Share steps shown in Safari; "open in Safari" in Chrome | ✔ install icon |
| Push with app **closed** | ✔ | ✔ (after Home Screen install + permission) | ✔ (browser running) |
| Tap opens the right page | ✔ | ✔ | ✔ |
| Same `tag` replaces, not stacks | ✔ | ✔ | ✔ |
| Token refresh after reinstall | ✔ | ✔ | ✔ |

## 2. "It does not arrive": checklist (top to bottom)

| # | Question | How to check | Typical fix |
|---|---|---|---|
| 1 | Is push enabled on the server? | `/push/status` → `enabled` | Set `FIREBASE_SERVICE_ACCOUNT`; restart. Look for the startup warning. |
| 2 | Does the user have a token row? | `SELECT * FROM push_tokens WHERE user_id=…` | Turn notifications on in that browser; check `denied`/`needs-install` states. |
| 3 | Did FCM accept it? | Server log: `success/failure/pruned` counts and the 12-char token prefix | `UNREGISTERED` = token dead (pruned automatically). `SENDER_ID_MISMATCH` = the token belongs to another Firebase project: web config and service account must be the **same project**. |
| 4 | Is the worker alive and showing? | DevTools → Application → Service Workers → *Push* test button | Worker must call `showNotification` for every push (iOS). Check console of the worker for errors. |
| 5 | Is the OS allowing it? | OS notification settings for the browser/app, Focus/Do Not Disturb, battery saver | Enable; on iOS open Settings → Notifications → the installed app. |
| 6 | Is the page focused? | Foreground app = no system banner | Handle `PUSH_RECEIVED` in-page (toast). |
| 7 | Did the message expire? | `TTL` shorter than the offline time | Raise `Message.TTLSeconds` for non-urgent messages. |

## 3. Common failures and causes

| Symptom | Cause | Fix |
|---|---|---|
| `getToken` throws "Registration failed" / "push service error" | Browser blocks Google push (Brave default), or VAPID key wrong | Brave: enable "Use Google services for push messaging" and restart. Re-copy the Web Push key pair. |
| "Failed to fetch" / "Installations" error | CSP or firewall blocks `firebaseinstallations.googleapis.com` / `fcmregistrations.googleapis.com` | Allow them (docs/02 §5). |
| Works on Android/desktop, not on iPhone | Not installed to Home Screen; permission asked after an `await`; opened from Safari instead of the icon | docs/01 §6. |
| Permission prompt never appears | Already `denied`; or requested on page load (browsers suppress it) | Ask only from a tap; explain how to unblock. |
| Every notification arrives twice | Two workers (Firebase's own `firebase-messaging-sw.js` plus yours) or notification-mode payload **and** an `onBackgroundMessage` display; or a stale token row for the same device | One worker only; always pass `serviceWorkerRegistration`; client unsubscribes the old token on rotation. |
| Whole multicast fails with INVALID_ARGUMENT | `fcm_options.link` not `https://` in notification mode | The starter omits the link for non-https URLs; fix your `FRONTEND_URL`/`url`. |
| Healthy devices vanish from `push_tokens` | Pruning on INVALID_ARGUMENT after a payload bug | Keep `PUSH_PRUNE_INVALID_ARGUMENT=false`. |
| Reminder sent twice | Dedupe key missing the recipient or offset, or rule creates a new key each tick (for example includes `now`) | Key = `<rule>:<entity>:<offset>:<user>`; nothing time-varying. |
| Reminder never sent | No device and no fallback; wrong `TZ`; `HourLocal` after the last tick of the day; item filtered out by the `Load` query; server was down all day (no catch-up) | Check `notifications.status/last_error`; see docs/05 improvement 3. |
| Notification shows an old icon/title after a deploy | Worker not updated | `sw.js` must be `no-cache`; `updateViaCache: "none"`; bump cache names if you cache. |
| Push never arrives but the inbox row exists | The user switched push off for that category (`notification_prefs`), or has no device | `SELECT * FROM notification_prefs WHERE user_id=…`; the row status is `SENT` (via fallback) or `SKIPPED` |
| `notification_deliveries` shows `FAILED` / `PRUNED` | FCM rejected the token (see `error`); `PRUNED` means it was dead and deleted | Ask the user to turn notifications on again |
| HTTP 429 on subscribe/test | Per-user rate limit (30/min, test 5/min) | Wait a minute; a client in a retry loop is the usual cause |
| Log says `unknown time zone` | `DueItem.TZ` is not an IANA name | Fix the data; until then that item runs on UTC |
| Reminder arrives a day late | `CatchUpDays` > 0 and the server missed the day | Intended; check why the server was down |
| Rows stuck `PROCESSING` | A worker crashed mid-send | They are re-claimed after `LockTimeout`; lower it if needed. |

## 4. Safe diagnostics to add
A small "Inspect state" button (`NotificationsToggle` could host it) that prints: standalone yes/no, `Notification.permission`, `isFcmSupported()`, service-worker scope, token present yes/no. Never print the token in full or send it to analytics.

## 5. Deployment notes
- Secrets: `FIREBASE_SERVICE_ACCOUNT` in your secret manager; never in the image, repo, or logs. Rotate it if exposed.
- `NEXT_PUBLIC_*` are build-time: rebuild after changing; in Docker pass them as build args.
- Run the same code in every API replica: dedupe and `SKIP LOCKED` make that safe.
- Run migrations before starting the new version; the dispatcher needs the `notifications` table.
- Add alerts: oldest `PENDING` row older than 15 minutes; `FAILED` count rising; `Success=0` for a category that normally has traffic.
