# 01 · PWA installation (flow, UI, backend)

A PWA gives you two things this kit needs: an **icon on the home screen / desktop**, and, on iPhone, **permission to receive push at all**. Both styles follow the same flow; Rich style adds a server-editable guide.

## 1. What the browser needs before it will offer "Install"

| Requirement | Where | Notes |
|---|---|---|
| HTTPS (or `localhost`) | hosting | Service workers and push do not run on plain HTTP. |
| Web app manifest | `app/manifest.ts` → `/manifest.webmanifest` | `display: "standalone"`, `start_url`, `scope`, 192 and 512 PNG icons, one `maskable` icon. both styles use Next's `manifest.ts` convention. |
| Service worker | `public/sw.js` | Registered from the page. A `fetch` handler is no longer required for installability in current Chrome, but keep one if you want an offline page. |
| iOS extras | `app/layout.tsx` metadata | `icons.apple` (180×180 PNG) and `appleWebApp.capable`. iOS ignores most manifest icons. |

### Icons
Create these PNGs in `public/icons/` (the starter references them; nothing ships by default):
`icon-192.png`, `icon-512.png`, `icon-maskable-512.png` (logo inside the central 80% "safe zone"), `apple-touch-icon.png` (180×180, no transparency), `badge-96.png` (monochrome white-on-transparent, used for the Android status bar).

## 2. The install flow, by device

Browsers disagree, so the UI first **detects the device** (`lib/device.ts`) and then picks a plan (`install-guide.ts › planFor`):

| Device | What "Install" does |
|---|---|
| Chrome / Edge / Samsung Internet (Android, Windows, macOS, Linux, ChromeOS) | Uses the browser's own popup via the captured `beforeinstallprompt` event. If the event never fired, shows the menu steps (`android-menu` / `desktop-menu`). |
| Safari on iPhone / iPad | **No API exists.** Shows the *Share → Add to Home Screen → Add* steps (`ios-safari`). |
| Chrome / Firefox / others on iPhone | Cannot install. Tells the user to open the page in Safari (`ios-other`). |
| Safari on macOS 14+ | *Share → Add to Dock* (`mac-safari`). |
| In-app browsers (Facebook, Instagram, TikTok, …) | Cannot install or push. Tells the user to open the real browser (`open-in-browser`). |
| Firefox desktop | Unsupported (`unsupported`). |
| Already installed (`display-mode: standalone`) | Install UI is hidden (`plan.kind === "none"`). |

### The one tricky part: `beforeinstallprompt` fires early
Chrome fires it before React hydrates, so a normal `useEffect` listener misses it. Both styles capture it in an inline script that runs `beforeInteractive` and keep it on `window.__deferredInstallPrompt`; `use-install.ts` reads that with `useSyncExternalStore`. See `app/layout.snippet.tsx`.

```tsx
<Script id="install-prompt-capture" strategy="beforeInteractive">
  {`window.addEventListener("beforeinstallprompt",function(e){e.preventDefault();window.__deferredInstallPrompt=e;window.dispatchEvent(new Event("install-prompt-captured"));});`}
</Script>
```

## 3. UI pieces (all in `starter/nextjs/components/pwa/`)

| File | Job |
|---|---|
| `ServiceWorkerRegister.tsx` | Registers `/sw.js` (`updateViaCache: "none"`), reloads once when a *new* worker takes control, starts token sync. Mount once in the root layout. |
| `use-install.ts` | Hook: `{ available, install, guide, closeGuide, device }`. Hides everything when installed. |
| `install-guide.ts` | The device → plan table and the **built-in** step text (works with no backend). |
| `InstallGuideSheet.tsx` | Modal/bottom-sheet with the steps. Shows built-ins immediately, then replaces them with the API's steps if any exist for that platform. |
| `InstallBanner.tsx` | Floating prompt after a 1.5 s delay. **X** hides for the session, **Later** snoozes 3 days (localStorage). Mount it on the home page. |
| `NotificationsToggle.tsx` | Turn push on/off, send a test. Shows *"add to Home Screen first"* on iPhone tabs, and has an *Inspect state* button for support. |
| `NotificationBell.tsx` | Header bell with an unread badge and the in-app inbox list (works even when a push was missed). |
| `NotificationPreferences.tsx` | Per-category push on/off switches (edit the `CATEGORIES` list to match your server's categories). |

Style them with your UI kit; they use plain Tailwind classes only.

### Rich style's variant: ask for notifications right after install
Rich style has a `MobilePushNotificationPrompt` dialog (24 h cool-down) that: on **iOS not installed** shows the install guide; on **other platforms** asks to enable push; on **denied** explains how to unblock in browser settings and offers *Recheck*. If you want that, call `enablePush()` from a dialog button and reuse `detectDevice()`. The toggle in this kit covers the same states without the dialog.

## 4. Backend: server-editable install steps (optional)

Why: wording changes, screenshots, new OS versions, translations, without a deploy. Skip it if the built-in text is enough; the UI works with no backend.

Table `pwa_instructions` (in the migration): `platform`, `step_number`, `title`, `description`, `image_url`, `is_active`. Platforms used: `ios_safari`, `ios_other_browser`, `android_chrome` (any `[a-z0-9_]{2,50}` is accepted, add `desktop_chrome`, etc.).

| Method | Path | Auth | Purpose |
|---|---|---|---|
| GET | `/pwa-instructions?platform=ios_safari` | public | Active steps, ordered by `step_number`. The install sheet calls this. |
| GET | `/admin/pwa-instructions[?platform=]` | admin | All steps including inactive. |
| POST | `/admin/pwa-instructions` | admin | Body `{ platform, instructions: [{ step_number, title, description, image_url, is_active }] }`. **Replaces all steps of that platform in one transaction** (Rich style behaviour, so ids change on every save). |
| DELETE | `/admin/pwa-instructions/:id` | admin | Remove one step. |

Code: `starter/go/notify/handler.go` (`PublicInstructions`, `SaveInstructions`, …) and `repository.go` (`ReplaceInstructions`). Mount the admin routes behind your own admin middleware (pass `nil` to `RegisterRoutes` to leave them off). An editor screen is not included; it is a plain form over `POST /admin/pwa-instructions`.

## 5. Service worker rules that matter (`public/sw.js`)

1. **One** worker that handles `push` and `notificationclick`. Rich style's `firebase-messaging-sw.js` only does `importScripts("/sw.js")` so a second push listener can never exist. `lib/firebase.ts` always passes the registration to `getToken`, so Firebase never registers its own.
2. Every push **must** call `showNotification`. iOS revokes subscriptions that receive pushes silently.
3. Serve `sw.js` with `Cache-Control: no-cache` and `Service-Worker-Allowed: /` (`next.config.snippet.ts`).
4. Do **not** cache API answers or authenticated pages unless you design for it. Compact style caches nothing but an offline page; Rich style precaches the shell and uses network-first for pages (see its `public/sw.js`); that is the heavier choice and needs a cache version bump on every deploy.
5. Handle `pushsubscriptionchange`: the worker cannot mint a new token (only a page can), so it messages open tabs to re-register; otherwise the next page load re-registers (`lib/push.ts › startPushSync`).

## 6. iOS rules (the most common source of "it works on Android only")

- iOS/iPadOS **16.4+**, and the site must be **added to the Home Screen**; push does not exist in a Safari tab.
- `Notification.requestPermission()` must run **directly inside a tap handler**. Any `await` before it can make iOS silently refuse. `enablePush()` calls it first on purpose.
- The user must open the app **from the home-screen icon**, not Safari.
- Always show a notification for each push (rule 2 above).
- Only Safari can install on iPhone; Chrome/Firefox on iOS get the "open in Safari" guide.
- Behaviour on iOS has changed between releases and regions. Re-test on a real device each major iOS version.
