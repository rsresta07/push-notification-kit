import { getApp, getApps, initializeApp, type FirebaseApp } from "firebase/app";
import { getWebConfig } from "./api";

interface WebConfig { apiKey: string; authDomain?: string; projectId: string; storageBucket?: string; messagingSenderId: string; appId: string; vapidKey: string }

// Compact: values come from NEXT_PUBLIC_* env vars at build time.
const fromEnv: Partial<WebConfig> = {
  apiKey: process.env.NEXT_PUBLIC_FIREBASE_API_KEY,
  authDomain: process.env.NEXT_PUBLIC_FIREBASE_AUTH_DOMAIN,
  projectId: process.env.NEXT_PUBLIC_FIREBASE_PROJECT_ID,
  storageBucket: process.env.NEXT_PUBLIC_FIREBASE_STORAGE_BUCKET,
  messagingSenderId: process.env.NEXT_PUBLIC_FIREBASE_MESSAGING_SENDER_ID,
  appId: process.env.NEXT_PUBLIC_FIREBASE_APP_ID,
  vapidKey: process.env.NEXT_PUBLIC_FIREBASE_VAPID_KEY,
};
const complete = (c: Partial<WebConfig>): c is WebConfig => Boolean(c.apiKey && c.projectId && c.messagingSenderId && c.appId && c.vapidKey);

let resolved: WebConfig | null = null;

/**
 * Compact style reads env vars only. Rich style falls back to the API (GET /notifications/push/config) when the env is
 * empty, so one build can serve several environments. Both are supported: env first, then the API.
 */
export async function getFirebaseConfig(): Promise<WebConfig | null> {
  if (resolved) return resolved;
  if (complete(fromEnv)) return (resolved = fromEnv);
  try {
    const res = await getWebConfig();
    const c = res.config;
    const remote: Partial<WebConfig> = {
      apiKey: c.api_key, authDomain: c.auth_domain, projectId: c.project_id, storageBucket: c.storage_bucket,
      messagingSenderId: c.messaging_sender_id, appId: c.app_id, vapidKey: c.vapid_key,
    };
    if (res.enabled && complete(remote)) return (resolved = remote);
  } catch {
    /* not configured */
  }
  return null;
}

/** True when the env has everything. When false, `getFirebaseConfig()` may still succeed through the API. */
export const firebaseConfiguredInEnv = complete(fromEnv);

async function app(): Promise<{ app: FirebaseApp; vapidKey: string } | null> {
  const cfg = await getFirebaseConfig();
  if (!cfg) return null;
  const { vapidKey, ...firebaseOptions } = cfg;
  return { app: getApps().length ? getApp() : initializeApp(firebaseOptions), vapidKey };
}

/** Whether this browser can do FCM at all (needs Push API + service worker; iOS Safari tabs fail, installed PWAs pass). */
export async function isFcmSupported(): Promise<boolean> {
  if (typeof window === "undefined") return false;
  const { isSupported } = await import("firebase/messaging");
  return isSupported();
}

/** This browser's FCM token. Loaded on demand: the messaging code is only needed once someone turns notifications on. */
export async function getFcmToken(registration: ServiceWorkerRegistration): Promise<string | null> {
  if (!(await isFcmSupported())) return null;
  const ctx = await app();
  if (!ctx) return null;
  const { getMessaging, getToken } = await import("firebase/messaging");
  // ALWAYS pass the registration: otherwise Firebase registers its own /firebase-messaging-sw.js scope.
  const token = await getToken(getMessaging(ctx.app), { vapidKey: ctx.vapidKey, serviceWorkerRegistration: registration });
  return token || null;
}

/** Deletes this browser's token at Firebase, so no more messages arrive. */
export async function deleteFcmToken(): Promise<void> {
  if (!(await isFcmSupported())) return;
  const ctx = await app();
  if (!ctx) return;
  const { getMessaging, deleteToken } = await import("firebase/messaging");
  await deleteToken(getMessaging(ctx.app));
}

/** Messages that arrive while the app is OPEN and focused go here, not to the service worker's showNotification. */
export async function onForegroundMessage(handler: (data: Record<string, string>) => void): Promise<() => void> {
  if (!(await isFcmSupported())) return () => {};
  const ctx = await app();
  if (!ctx) return () => {};
  const { getMessaging, onMessage } = await import("firebase/messaging");
  return onMessage(getMessaging(ctx.app), (payload) => handler({ ...(payload.data ?? {}), title: payload.notification?.title ?? payload.data?.title ?? "", body: payload.notification?.body ?? payload.data?.body ?? "" }));
}

/** Plain-English reasons for the failures people actually hit. */
export function explainFcmError(err: unknown): string {
  const raw = err instanceof Error ? err.message : String(err);
  if (/installations|Failed to fetch|NetworkError|CSP|Content Security/i.test(raw))
    return "Could not reach Firebase. Allow firebaseinstallations.googleapis.com and fcmregistrations.googleapis.com (and any CSP).";
  if (/push service (error|not available)|Registration failed/i.test(raw))
    return "This browser blocks push notifications. In Brave, enable “Use Google services for push messaging”, then restart it.";
  if (/applicationServerKey|vapid/i.test(raw)) return "The VAPID key looks wrong. Check NEXT_PUBLIC_FIREBASE_VAPID_KEY (Firebase > Cloud Messaging > Web Push certificates).";
  return raw;
}
