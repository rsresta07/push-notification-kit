# Push Notification + PWA Kit

A project-agnostic guide and copy-paste starter for **installable web apps (PWA)** and **Firebase Cloud Messaging (FCM) web push**, including **scheduled reminders** and **direct messages**. It was distilled from two working systems. Rather than name them, this kit calls their two approaches **Compact style** and **Rich style**, and every design choice says which one it follows:

| | **Compact style** | **Rich style** |
|---|---|---|
| Stack | Go (Gin, GORM, Goose) + Next.js | Go (Gin, GORM) + Next.js |
| Character | Small, strict, data-only push | Multi-platform push, install-guide CMS |
| Sending | One token at a time (`client.Send`) | Multicast, 500 tokens per call (`SendEachForMulticast`) |
| Payload | **Data-only**; the service worker builds the notification | **notification + data** plus webpush / APNs / Android blocks |
| What the original used it for | Timed reminders (ticker) and new-order alerts to staff | Direct messages and webhook-triggered alerts |
| Install flow | Device detection, native prompt, static guides, snoozing banner | Same idea, plus **server-editable guide steps** and a push opt-in dialog |
| Fallback | None | Legacy VAPID web push when a user has no FCM token |

> **These columns describe the two original systems, not limits of the styles.** In the starter the style only decides how a message is *built and sent* (`PUSH_PAYLOAD_MODE`; single or multicast is picked automatically by recipient count). Whether you send *now* (`SendNow`), *later* (`Notify` with `SendAfter`) or *on a schedule* (a `Rule` run by the scheduler) is chosen per call and works the same with either style.

The starter takes the strongest part of each and lets you switch between the two styles with one setting.

> **Verification status.** Verified: the Go starter passes `go vet`, `go build`, unit tests, and **integration tests against a real disposable PostgreSQL** (SQL claim/dedupe, dispatcher retry/fallback/opt-out, device cap, scheduler end to end, HTTP routes; also under `-race`). The Next.js starter type-checks with `tsc --strict`. **Not verified:** real Firebase delivery, real browsers/phones (especially iPhone), a live SMTP server, and the Next.js files inside a full app build. Do the device checklist in [docs/06](docs/06-testing-and-troubleshooting.md) before relying on it. Full status: [docs/05](docs/05-features-drawbacks-improvements.md).

## What is included

| Area | Included |
|---|---|
| Install (PWA) | Manifest, icons checklist, service worker, device-aware install flow (native prompt, iPhone/Mac/Android/desktop guides, in-app-browser detection), snoozing banner, optional server-editable guide steps |
| Push (FCM) | Token registration and refresh, single and multicast send, Compact and Rich payload styles, dead-token pruning, test endpoint, per-device delivery log |
| Messaging | Direct send to users or an audience, recorded notifications with retry, scheduled sends, cancel |
| Reminders | Rule scheduler, `DueDateRule` (before/on/after a date, per-recipient timing, time zones, catch-up after downtime), once-only delivery |
| User experience | Inbox bell with unread count, tap-to-mark-read, per-category push opt-out, "Inspect state" diagnostic |
| Reliability and ops | Postgres outbox (safe with many replicas), email fallback, rate limits, device cap, housekeeping and health log, replaceable sender (`Pusher`) |
| Tests | Unit tests plus integration tests against a real Postgres (docs/06) |

What it does **not** include: SMS/WhatsApp, an admin editor for install steps, digests, quiet hours, native-app tokens. Features, limits and a status table: [docs/05](docs/05-features-drawbacks-improvements.md).

## Read in this order

1. [docs/01-pwa-install.md](docs/01-pwa-install.md): manifest, icons, service worker, the install flow (UI + backend CMS), iOS rules.
2. [docs/02-firebase-and-client.md](docs/02-firebase-and-client.md): Firebase project setup, keys, the browser side (permission, token, refresh).
3. [docs/03-backend-push-service.md](docs/03-backend-push-service.md): Go service, tables, routes, single vs multicast, payload styles, pruning.
4. [docs/04-scheduling-and-direct-messaging.md](docs/04-scheduling-and-direct-messaging.md): "ticker vs cron vs Redis", a worked reminder example, direct messages.
5. [docs/05-features-drawbacks-improvements.md](docs/05-features-drawbacks-improvements.md): what you get, what it cannot do, what to improve.
6. [docs/06-testing-and-troubleshooting.md](docs/06-testing-and-troubleshooting.md): test plan, "it does not arrive" checklist.

## Architecture

```
 Browser / installed PWA                                   Your API (Go)                          Google
 ───────────────────────                                   ─────────────                          ──────
 manifest + icons ──► installable
 sw.js (push, click) ◄──────────────── data message ◄───── notify.Sender ◄───────────────────────► FCM
 FCM SDK getToken() ─── token ──► POST /notifications/push/subscribe ─► push_tokens (1 row/device)

 App events ─────────► notify.Service.SendNow(users, msg)  ── immediate, multicast, no record
 Scheduler (ticker) ─► Rule.Find() ─► Service.Notify() ─► notifications (inbox + outbox, dedupe_key)
                                                              │
 Dispatcher (ticker) ◄── claims due rows (FOR UPDATE SKIP LOCKED) ──► Sender ──► FCM ──► device
                                                              └─► Fallback (email / SMS) if no device
```

Why the device gets the message while the app is **closed**: FCM talks to the browser's push service (Google/Apple/Mozilla), which wakes the **service worker** even when no tab exists. Your server never needs the app to be open. Details and limits: [docs/05](docs/05-features-drawbacks-improvements.md).

## Folder map

```
push-notification-kit/
├── README.md
├── docs/                         the guide (6 files)
└── starter/
    ├── go/                       module "notifykit"; copy notify/ into your API
    │   ├── .env.example          API variables (Firebase key, TTL, payload mode)
    │   ├── migrations/00001_push_notifications.sql   Goose format
    │   ├── notify/               model, config, repository, sender (Pusher), service, dispatcher, scheduler,
    │   │                         handler, ratelimit, maintenance, audience, fallback_email (+ unit and integration tests)
    │   └── cmd/example/main.go   wiring example (dev auth stub)
    └── nextjs/                   copy into your Next.js app (paths use the "@/" alias)
        ├── app/manifest.ts, app/layout.snippet.tsx
        ├── public/sw.js, firebase-messaging-sw.js, offline.html
        ├── lib/api.ts, device.ts, firebase.ts, push.ts
        ├── components/pwa/   ServiceWorkerRegister, use-install, install-guide, InstallGuideSheet, InstallBanner,
        │                     NotificationsToggle, NotificationBell, NotificationPreferences
        ├── next.config.snippet.ts
        └── .env.example
```

## Quick start (about 30 minutes)

1. **Firebase**: create a project, add a Web app, generate a Web Push key pair, download a service-account key ([docs/02](docs/02-firebase-and-client.md)).
2. **API**: run the migration (5 tables: devices, notifications, preferences, delivery log, install steps); copy `starter/go/notify/` into your module (change the import path in `cmd/example`); `go get firebase.google.com/go/v4 github.com/gin-gonic/gin github.com/google/uuid gorm.io/gorm google.golang.org/api` (plus `gorm.io/driver/postgres` if you copy the example); wire it as in `cmd/example/main.go` (routes, dispatcher, scheduler rules, maintenance, optional email fallback); copy the variables from `starter/go/.env.example`; set `FIREBASE_SERVICE_ACCOUNT`.
3. **Web**: `npm i firebase`; copy the Next.js files; fill `.env.local` from `.env.example`; add real icons to `public/icons/`; mount `<ServiceWorkerRegister/>` (root layout), `<InstallBanner/>` (home page), `<NotificationsToggle/>` (settings), and optionally `<NotificationBell/>` (header) and `<NotificationPreferences/>` (settings; edit its category list); call `setAuthTokenGetter` once.
4. **Try it**: open over HTTPS (or `localhost`), sign in, press *Turn on*, press *Test*. On iPhone, install to the Home Screen first.

## Run the tests

```
cd starter/go
go vet ./... && go test ./notify                       # unit tests, no database needed
TEST_DATABASE_URL='postgres://user@127.0.0.1:5432/scratch?sslmode=disable' \
  go test -tags integration -count=1 -race ./notify    # SQL, dispatcher and HTTP tests: use a THROWAWAY database, it drops the kit's tables
```

## Two decisions to make first

| Decision | Choose **Compact** when… | Choose **Rich** when… |
|---|---|---|
| `PUSH_PAYLOAD_MODE` | `data`: you only target web/PWA, you want one identical look on every browser, you control the service worker | `notification`: you may add native iOS/Android apps later, you want image/collapse/sound options per platform |
| Sending | one device per user, few recipients: `Send` is simplest (the starter does this automatically for a single token) | many devices per message (broadcasts, accounts with many users): multicast (automatic above one token) |
| Install guide text | rarely changes: keep `GUIDES` in code | non-developers must edit steps or add screenshots: use the `pwa_instructions` CMS (already wired, falls back to code) |
