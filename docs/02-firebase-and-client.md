# 02 · Firebase project and the browser side

## 1. Create the Firebase project (once per product)

Use **a separate Firebase project per product**. Compact style has its own project and never uses Rich style's credentials; do the same. Never copy a service-account file or `GoogleService-Info.plist` from another project.

1. Firebase console → **Add project** (Analytics not needed).
2. **Project settings → General → Your apps → Web (`</>`)** → register an app. Copy the config object (`apiKey`, `authDomain`, `projectId`, `storageBucket`, `messagingSenderId`, `appId`). These are **public**.
3. **Project settings → Cloud Messaging → Web configuration → Web Push certificates → Generate key pair.** This is the **VAPID key** (public). Without it `getToken` fails.
4. Confirm the **Firebase Cloud Messaging API (V1)** is enabled (it is by default for new projects).
5. **Project settings → Service accounts → Generate new private key.** This JSON is a **secret**. It goes only into server environment/secret storage.

| Value | Where it goes | Secret? |
|---|---|---|
| Web config (6 values) + VAPID key | `NEXT_PUBLIC_FIREBASE_*` in the web build, **or** served by the API (`GET /notifications/push/config`) | No |
| Service-account JSON | API env `FIREBASE_SERVICE_ACCOUNT` (raw or base64) or `FIREBASE_CREDENTIALS_FILE` (local only) | **Yes**: never commit, log, or return it |

The Compact style keeps the key as a string in `config.yml` (`push.firebase_service_account`, git-ignored); Rich style accepts raw JSON, base64 JSON, or a file path via env (`FIREBASE_SERVICE_ACCOUNT` › `FIREBASE_CREDENTIALS_JSON` › `FIREBASE_CREDENTIALS_FILE`). The starter accepts raw/base64/file.

> Rich style's repo contains a service-account JSON and plist at its root. Treat that as an example of what **not** to do: keep keys out of the working tree or ensure they are git-ignored.

### Web config: env vs API
- **Compact style**: `NEXT_PUBLIC_FIREBASE_*` only. Simple; values are inlined at build time, so a different environment means a different build.
- **Rich style**: env first, otherwise `GET /notifications/push/fcm/config` (adds `?platform=ios` to swap iOS-specific `apiKey`/`appId`). One build serves many environments.
- **Starter**: env first, then `GET /notifications/push/config` (`lib/firebase.ts › getFirebaseConfig`). Leave the env empty to use only the API.

## 2. Browser flow, step by step

```
page load ─► register /sw.js ─► startPushSync()            (never prompts; only refreshes if already granted)
user taps "Turn on" ─► Notification.requestPermission()    (FIRST await, inside the tap)
                    ─► isFcmSupported()? ─► navigator.serviceWorker.ready
                    ─► getToken(messaging, { vapidKey, serviceWorkerRegistration })
                    ─► POST /notifications/push/subscribe { token, device_type }
                    ─► remember token in localStorage
focus / online / pushsubscriptionchange ─► syncPush()      (re-register if token changed; 15-min throttle)
user taps a notification ─► app opens at url?nid=<id> ─► ServiceWorkerRegister marks that inbox row read, removes ?nid
user taps "Turn off" ─► POST /unsubscribe ─► deleteToken() ─► forget token
```

Implemented in `starter/nextjs/lib/push.ts` and `lib/firebase.ts`. Notes on each decision:

- **Permission first, in the tap.** iOS (see docs/01 §6).
- **Dynamic `import("firebase/messaging")`.** The messaging bundle loads only when someone turns notifications on (Compact).
- **`isSupported()`** from the Firebase SDK is the real support check: it is false in iOS Safari tabs and in some privacy browsers.
- **Always pass `serviceWorkerRegistration`**, otherwise Firebase registers `/firebase-messaging-sw.js` with its own scope and you can get two workers.
- **Token rotation.** FCM can issue a new token. The API keys rows on the token, so when it changes the client **unsubscribes the old token first** (Rich) or every message arrives once per stale token. The Compact style does the same in `refreshPush`.
- **Throttle.** An unchanged token is not re-POSTed more than every 15 minutes (Rich). Short enough to repair a token the server pruned, long enough that tab switching is cheap.
- **Never register without a signed-in user** (`hasAuthToken()`): a token row must belong to someone.
- **`device_type`** (`web`, `pwa`, `ios-pwa`, `ios-web`, `android-pwa`, `android-web`) is stored with the token. It is only for analytics and debugging; nothing branches on it.
- **Tap tracking.** The server adds `nid` (the notification id) to every push it sends from the dispatcher; the service worker appends it to the URL it opens, and `ServiceWorkerRegister` marks the inbox row read and cleans the URL. Pushes sent with `SendNow` carry no `nid` and are not tracked.
- **Foreground messages.** If the app is open and focused, FCM does *not* show a system notification. The worker posts `PUSH_RECEIVED` to open tabs and `onForegroundMessage()` exists in `lib/firebase.ts`; use either to show an in-app toast and refresh the inbox badge. Pick one so you do not toast twice.

## 3. Handling denied / unsupported states (UI copy)

| State | Cause | Message to show |
|---|---|---|
| `needs-install` | iPhone, not running from Home Screen | "Add the app to your Home Screen first." |
| `denied` | Permission blocked | "Blocked in browser settings. Allow notifications for this site, then reload." (A page cannot re-ask after a block.) |
| `unsupported` | No Push API, in-app browser, privacy browser | "This browser cannot show notifications." |
| `error` | Firebase unreachable, bad VAPID key, Brave setting | `explainFcmError()` returns the usual causes in plain English. |

## 4. Environment files

`starter/nextjs/.env.example` lists every variable. Remember `NEXT_PUBLIC_*` values are baked in at build time; after changing them rebuild (and for Docker, pass them as build args).

## 5. Content-Security-Policy
If you set a CSP, allow: `firebaseinstallations.googleapis.com`, `fcmregistrations.googleapis.com`, `fcm.googleapis.com` in `connect-src`, and `worker-src 'self'`. Blocked calls show up as the opaque "Installations" error that `explainFcmError` translates.
