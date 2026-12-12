/* One service worker for installability, push notifications and (optionally) an offline page.
 * the Rich style keeps a second file, firebase-messaging-sw.js, that only does importScripts("/sw.js"): see that file.
 * It never caches pages or API answers (Compact). To cache the app shell (Rich) add it in the fetch handler. */

const OFFLINE_CACHE = "app-offline-v1";
const OFFLINE_URL = "/offline.html"; // optional: create public/offline.html, or delete the offline code below
const DEFAULT_ICON = "/icons/icon-192.png";
const DEFAULT_BADGE = "/icons/badge-96.png"; // monochrome PNG, Android status bar

self.addEventListener("install", (event) => {
  event.waitUntil(caches.open(OFFLINE_CACHE).then((c) => c.add(OFFLINE_URL)).catch(() => {}));
  self.skipWaiting();
});

self.addEventListener("activate", (event) => {
  event.waitUntil(
    caches
      .keys()
      .then((keys) => Promise.all(keys.filter((k) => k !== OFFLINE_CACHE).map((k) => caches.delete(k))))
      .then(() => self.clients.claim()),
  );
});

// Pages that fail because the device is offline show the offline page; everything else goes to the network.
self.addEventListener("fetch", (event) => {
  if (event.request.mode !== "navigate") return;
  event.respondWith(fetch(event.request).catch(() => caches.match(OFFLINE_URL).then((r) => r || Response.error())));
});

// ---- push -------------------------------------------------------------------------------------------
// FCM delivers either
//   data-only        -> { data: { title, body, url, tag, ... }, from, fcmMessageId }       (Compact mode)
//   notification+data-> { notification: { title, body, ... }, data: { url, tag, ... }, fcmOptions: { link } } (Rich mode)
// Both are handled. EVERY push MUST end in showNotification: iOS Safari revokes a subscription that
// receives pushes without showing anything.
self.addEventListener("push", (event) => {
  let payload = {};
  try {
    payload = event.data ? event.data.json() : {};
  } catch {
    payload = { notification: { body: event.data ? event.data.text() : "" } };
  }
  const n = payload.notification || {};
  const d = payload.data || {};
  const title = n.title || d.title || payload.title || "New notification";
  const body = n.body || d.body || payload.body || "";
  const tag = n.tag || d.tag || undefined;
  const url = (payload.fcmOptions && payload.fcmOptions.link) || d.url || payload.url || "/";

  const show = self.registration.showNotification(title, {
    body,
    tag,
    renotify: Boolean(tag), // a repeat with the same tag alerts again instead of replacing silently
    icon: n.icon || d.icon || DEFAULT_ICON,
    badge: n.badge || d.badge || DEFAULT_BADGE,
    data: { url, ...d },
  }).catch(() =>
    // A remote icon that fails to load must not lose the notification.
    self.registration.showNotification(title, { body, tag, data: { url, ...d } }),
  );

  // Tell any open tab, so the page can show an in-app toast / refresh its inbox (the Rich style does this).
  const tell = self.clients
    .matchAll({ type: "window", includeUncontrolled: true })
    .then((list) => list.forEach((c) => c.postMessage({ type: "PUSH_RECEIVED", payload: { title, body, url, tag } })))
    .catch(() => {});

  event.waitUntil(Promise.all([show, tell]));
});

// Tapping a notification focuses an open window of the app (and goes to the page), or opens one.
self.addEventListener("notificationclick", (event) => {
  event.notification.close();
  // The page marks the inbox row read from this "nid" query parameter (ServiceWorkerRegister removes it).
  const data = event.notification.data || {};
  const u = new URL(data.url || "/", self.location.origin);
  if (data.nid) u.searchParams.set("nid", data.nid);
  const target = u.href;
  event.waitUntil(
    self.clients.matchAll({ type: "window", includeUncontrolled: true }).then(async (windows) => {
      const open = windows.find((w) => new URL(w.url).origin === self.location.origin);
      if (open) {
        await open.focus();
        if ("navigate" in open) await open.navigate(target);
        return;
      }
      await self.clients.openWindow(target);
    }),
  );
});

// The browser dropped or rotated this origin's push subscription (storage eviction, permission reset,
// browser update; iOS more often than Android). Every FCM token derived from it is dead and only a PAGE
// can mint a new one (getToken lives in the window SDK): tell open tabs to re-register. With no tab open,
// the next page load re-registers on its own (see lib/push.ts syncPush).
self.addEventListener("pushsubscriptionchange", (event) => {
  event.waitUntil(
    self.clients
      .matchAll({ type: "window", includeUncontrolled: true })
      .then((list) => list.forEach((c) => c.postMessage({ type: "PUSH_SUBSCRIPTION_CHANGE" })))
      .catch(() => {}),
  );
});
