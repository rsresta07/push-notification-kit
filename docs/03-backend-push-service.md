# 03 · Backend push service (Go)

Code: `starter/go/notify/`. It compiles on its own (`go build ./...`) and depends on Gin, GORM, `firebase.google.com/go/v4`, `google.golang.org/api` and `github.com/google/uuid`. It does not import anything from your app.

## 1. Pieces

| File | Responsibility |
|---|---|
| `model.go` | `PushToken`, `Notification`, `PwaInstruction`, `Message` |
| `config.go` | Env → `Config` (key, TTL, payload mode, web config) |
| `repository.go` | All SQL |
| `sender.go` | FCM client; **single** and **multicast** send; prune dead tokens |
| `service.go` | `Subscribe`, `SendNow`, `Notify`, `Cancel` |
| `dispatcher.go` | Delivers queued/scheduled rows with retry + fallback (the Compact style sends inline instead) |
| `scheduler.go` | Rules on a ticker, `DueDateRule` |
| `handler.go` | HTTP routes + inbox + preferences + install-steps CMS |
| `ratelimit.go` | Per-user limiter for subscribe/unsubscribe/test (in memory, per process) |
| `maintenance.go` | Daily housekeeping: stale devices, old finished rows, health log line |
| `audience.go` | `Audience` resolver, `SendToAudience`, `NotifyAudience` |
| `fallback_email.go` | SMTP email fallback for the dispatcher |
| `integration_test.go`, `handler_integration_test.go` | SQL and HTTP tests (build tag `integration`) |

## 2. Database ([migration](../starter/go/migrations/00001_push_notifications.sql))

```
push_tokens        id, user_id, token UNIQUE, device_type, user_agent, created_at, updated_at
notifications      id, user_id, category, title, body, url, tag, data jsonb,
                   dedupe_key UNIQUE (nullable), status, send_after, attempts, last_error,
                   locked_at, sent_at, read_at, created_at
notification_prefs    user_id, category, push_enabled      (missing row = enabled)
notification_deliveries  notification_id, token_prefix, status, message_id, error   (one row per device attempt)
pwa_instructions   id, platform, step_number, title, description, image_url, is_active, ...
```

- **`push_tokens.token UNIQUE`** and upsert-on-conflict: a device that signs in as a different user *moves* to that user, so a shared browser never keeps notifying the previous person. (Both styles.)
- **Cascade deletes**: add `REFERENCES users(id) ON DELETE CASCADE` on both `user_id` columns (left out so the migration runs in any schema).
- **`notifications`** is the in-app inbox and the outbox. `dedupe_key` replaces the separate "already sent" key table of the Compact style (and fixes its weakness that keys were not per recipient).
- The Compact style also *dropped and recreated* its table when it switched from raw Web Push subscriptions (`endpoint`, `p256dh`, `auth`) to FCM tokens. Do not store both unless you want Rich style's VAPID fallback (§7).

## 3. Routes (`RegisterRoutes`)

| Method | Path | Auth | Purpose |
|---|---|---|---|
| GET | `/notifications/push/config` | public | Firebase web config for the browser |
| GET | `/notifications/push/status` | user | `{ enabled, devices }` |
| POST | `/notifications/push/subscribe` | user | `{ token, device_type }` |
| POST | `/notifications/push/unsubscribe` | user | `{ token }`, **scoped to the caller** |
| POST | `/notifications/push/test` | user | push to my own devices; 409 if none |
| GET | `/notifications` | user | inbox (`limit`, `offset`) |
| GET / PUT | `/notifications/preferences` | user | list / set push on-off per category |
| GET | `/notifications/unread-count` | user | badge number |
| POST | `/notifications/:id/read`, `/read-all` | user | mark read |
| GET/POST/DELETE | `/pwa-instructions`, `/admin/pwa-instructions…` | public / admin | install steps (optional CMS) |

The Compact style exposes only `status`, `subscribe`, `unsubscribe`, `test` and stores just `{ token }`; the Rich style adds `device_type`, the public config endpoint and the install-steps CMS. The inbox routes are new in this kit. If you need to match an existing client that uses `/fcm/subscribe`, mount the same handler under that alias too.

Contract changes: if you rename a path or field, change `lib/api.ts` in the same change. The response envelope is `{ success, message, data }`; the client unwraps `data` (`api()` in `lib/api.ts`). Align both to your app's existing envelope.

## 4. Sending: single vs multicast

`Sender.SendToTokens(ctx, tokens, msg)` chooses automatically:

| Tokens | Call | Why |
|---|---|---|
| exactly 1 | `client.Send` (Compact) | One request, error attaches to that device. |
| 2 or more | `client.SendEachForMulticast` in batches of **500** (Rich) | Hard FCM limit per call; one HTTP round trip per batch. Per-token results come back in `Responses[i]` so dead tokens are found and pruned. |

Notes:
- Do not use the deprecated `SendMulticast`; use `SendEachForMulticast` (already done).
- Tokens are de-duplicated and trimmed first, so a user with the same device registered twice is not messaged twice.
- The Rich style sends from a **goroutine** and returns immediately (fire and forget, lower latency for the request that triggered it, but results are only in logs). Compact style sends **synchronously** and returns the count (the starter does this; call it from your own `go func()` if a request must not wait).
- Sending is **never** allowed to fail the business action that caused it: `SendNow` logs and counts, it does not return an error.

## 5. Payload: Compact style vs Rich style (`PUSH_PAYLOAD_MODE`)

**`data` (Compact style, default)**: `Data: { title, body, url, tag, icon, …your keys }` plus `Webpush.Headers { TTL, Urgency: high }`. The service worker builds the notification, so it looks the same everywhere. All values must be **strings**. You *must* have a service worker that shows a notification for every push.

**`notification` (Rich)**: `Notification{title, body}` + `Data` + `Webpush.Notification{icon, badge, tag}` + `APNS` (priority 10, `apns-collapse-id` = tag, default sound) + `Android` (high priority, `CollapseKey` = tag). More options, and it keeps working if you later add native apps. Gotchas learned in Rich:
- `Webpush.FCMOptions.Link` **must be `https://`**, otherwise FCM rejects the *whole* multicast. The starter only sets it for https URLs (so `http://localhost` still works) and the worker falls back to `data.url`.
- The web icon URL and click link are not valid Android fields; only `Data` and tag are sent to Android.
- Do **not** also use Firebase's `onBackgroundMessage` display in a service worker, or each push shows twice. The kit's worker is the only display path.

Reserved data keys: `from`, `message_type`, and anything starting with `google` or `gcm`. `title/body/url/tag/icon` are set last so callers cannot override them by accident.

**TTL and urgency.** `TTL` is how long FCM keeps a message for an offline device. Compact style uses 6 h (`21600`); Rich style's VAPID path uses 24 h. Pick per message type: "due tomorrow" should not arrive three days later, so use a short TTL for time-sensitive reminders and pass `Message.TTLSeconds`. `Urgency: high` is what makes Android/Chrome deliver promptly.

## 6. Pruning dead tokens

After every send, tokens for which FCM answers **UNREGISTERED** are deleted (both styles). The Compact style also deletes on **INVALID_ARGUMENT**; that code can also mean *your payload was bad* (for example a non-https link), which would wrongly wipe healthy devices, so the starter makes it opt-in: `PUSH_PRUNE_INVALID_ARGUMENT=true`.

## 7. Optional: legacy VAPID fallback (Rich style only)

The Rich style keeps a second table `user_push_subscriptions (endpoint, p256dh, auth)` and sends with `webpush-go` **only to users with no FCM token**. Today every client registers through FCM, so that path is dormant. Add it only if you have old subscriptions to migrate. The risk is subtle: if a client ever creates a native VAPID subscription with a *different* application-server key and then calls `getToken`, FCM signs with the wrong key and Apple answers 403. Rich style handles this with `dropForeignPushSubscription`. Staying FCM-only avoids all of it. **The starter is FCM-only.**

## 8. Wiring (see `cmd/example/main.go`)

```go
cfg    := notify.ConfigFromEnv()
repo   := notify.NewRepository(db)
sender := notify.NewSender(ctx, cfg, repo)       // Enabled()==false without credentials; nothing breaks
svc    := notify.NewService(repo, sender)
h      := notify.NewHandler(svc, repo, cfg, func(c *gin.Context) (uuid.UUID, bool) { /* read your auth context */ })
notify.RegisterRoutes(api, h, authMiddleware, adminMiddleware)   // adminMiddleware may be nil
notify.NewDispatcher(repo, sender, notify.DispatcherOptions{Fallback: notify.NewEmailFallback(...)}).Start(ctx)
notify.StartMaintenance(ctx, repo, notify.MaintenanceOptions{})   // stale devices, old rows, health log
notify.NewScheduler(svc, 10*time.Minute, myRules...).Start(ctx)
```

Calling it from business code:

```go
// immediate, many people, no record (a chat message, a live alert)
svc.SendNow(ctx, []uuid.UUID{userA, userB}, notify.Message{Title: "New message", Body: text, URL: "/inbox/42", Tag: "chat-42"})

// recorded + retried + shows in the inbox (anything the user should be able to find later)
svc.Notify(ctx, notify.NotifyInput{UserID: id, Category: "billing", Message: msg, DedupeKey: "invoice-created:42:" + id.String()})
```

### Replacing FCM (the `Pusher` interface)
`Service` and `Dispatcher` depend on `notify.Pusher` (`Enabled()` and `SendToTokens(ctx, tokens, msg) SendResult`), not on `*Sender`. To use another provider, implement those two methods and pass it to `NewService` / `NewDispatcher`; return one `Outcome` per token so the delivery log stays accurate. The integration tests use exactly this with a fake.

### Delivery log and opt-out
Each dispatcher send writes one `notification_deliveries` row per device (`SENT`, `FAILED` or `PRUNED`, with the FCM message id or error, and a 12-character token prefix only). A user who switched a category off in `notification_prefs` gets no push for it, but the inbox row stays and the email fallback (if configured) still runs.

## 9. Configuration reference

| Env var | Meaning | Default |
|---|---|---|
| `FIREBASE_SERVICE_ACCOUNT` | Service-account JSON, raw or base64 | – (push disabled) |
| `FIREBASE_CREDENTIALS_FILE` | Path to the same JSON (dev only) | – |
| `FIREBASE_PROJECT_ID` | Project id | from the key |
| `FRONTEND_URL` | Resolves relative `url`/`icon` for notification-mode links | – |
| `PUSH_PAYLOAD_MODE` | `data` or `notification` | `data` |
| `PUSH_TTL_SECONDS` | Default message lifetime | `21600` |
| `PUSH_PRUNE_INVALID_ARGUMENT` | Also delete tokens on INVALID_ARGUMENT | `false` |
| `PUSH_MAX_DEVICES` | Devices kept per user (oldest-seen dropped); 0 = no cap | `20` |
| `SMTP_HOST`, `SMTP_PORT`, `SMTP_USERNAME`, `SMTP_PASSWORD`, `SMTP_FROM` | Email fallback; password is a secret | – |
| `FIREBASE_WEB_API_KEY`, `_AUTH_DOMAIN`, `_STORAGE_BUCKET`, `_MESSAGING_SENDER_ID`, `_APP_ID`, `_VAPID_KEY` | Public web config served by `/push/config` | – |

## 10. Security checklist
- The service-account key is read from env/secret store only; never logged or returned. Token strings are logged only as a 12-character prefix.
- Unsubscribe is scoped to the caller (`user_id = ? AND token = ?`). The Compact style deletes by token alone; do not copy that.
- `subscribe`/`unsubscribe` are limited to 30 and `test` to 5 requests per minute per user (`RateLimit`; per process, so put a gateway limit in front for a strict global cap).
- Devices per user are capped (`PUSH_MAX_DEVICES`, default 20; the least recently seen are dropped).
- Rely on your authorization layer to decide **who** may be messaged; `SendNow` trusts its caller.
