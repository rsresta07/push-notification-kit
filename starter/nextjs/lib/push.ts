import { hasAuthToken, subscribePush, unsubscribePush } from "./api";
import { detectDevice } from "./device";
import { deleteFcmToken, explainFcmError, getFcmToken, isFcmSupported } from "./firebase";

const TOKEN_KEY = "push_fcm_token";
const SYNCED_KEY = "push_fcm_synced_at";
// An unchanged token is not re-POSTed more often than this. Short enough that a token the server pruned
// is repaired soon; long enough that tab switching does not become a request per switch.
const RESYNC_AFTER_MS = 15 * 60 * 1000;

export type PushResult = "on" | "denied" | "unsupported" | "error";
export let lastPushError: string | null = null;

const read = (k: string) => { try { return localStorage.getItem(k); } catch { return null; } };
const write = (k: string, v: string | null) => { try { v === null ? localStorage.removeItem(k) : localStorage.setItem(k, v); } catch { /* storage blocked */ } };

export const storedToken = () => read(TOKEN_KEY);

/** Cheap, synchronous pre-check. The real check is `isFcmSupported()`. */
export const pushApisPresent = () =>
  typeof window !== "undefined" && "serviceWorker" in navigator && "PushManager" in window && "Notification" in window;

/** Stored with the token so you can see who uses the PWA vs a browser tab, and pick iOS-specific behaviour. */
function deviceType(): string {
  const d = detectDevice();
  if (d.os === "ios") return d.standalone ? "ios-pwa" : "ios-web";
  if (d.os === "android") return d.standalone ? "android-pwa" : "android-web";
  return d.standalone ? "pwa" : "web";
}

/** Gets the FCM token for this browser and tells the API. Permission must already be granted. */
async function register(force: boolean): Promise<string | null> {
  if (!hasAuthToken()) return null; // never register a device for nobody
  const registration = await navigator.serviceWorker.ready;
  const token = await getFcmToken(registration);
  if (!token) return null;

  const before = storedToken();
  if (!force && before === token && Date.now() - Number(read(SYNCED_KEY) ?? 0) < RESYNC_AFTER_MS) return token;

  // FCM rotated the token: the API keys rows on the token, so drop the old row or every message arrives twice.
  if (before && before !== token) await unsubscribePush(before).catch(() => {});
  await subscribePush(token, deviceType());
  write(TOKEN_KEY, token);
  write(SYNCED_KEY, String(Date.now()));
  return token;
}

/**
 * Turn notifications on. MUST be called straight from a click/tap handler. iOS Safari resolves
 * requestPermission() as not granted when it runs after an await, outside the user gesture, so it is the
 * FIRST thing this function does.
 */
export async function enablePush(): Promise<PushResult> {
  lastPushError = null;
  if (!pushApisPresent()) return "unsupported";
  const permission = await Notification.requestPermission(); // first await in the call chain on purpose
  if (permission !== "granted") return "denied";
  try {
    if (!(await isFcmSupported())) return "unsupported";
    return (await register(true)) ? "on" : "unsupported";
  } catch (err) {
    lastPushError = explainFcmError(err);
    return "error";
  }
}

/** Quietly keep the API's copy of the token current. Safe on page load, focus and `online`; never prompts. */
export async function syncPush(force = false): Promise<void> {
  if (!pushApisPresent() || Notification.permission !== "granted") return;
  try {
    await register(force);
  } catch {
    /* offline, or API down: the next focus retries */
  }
}

export async function disablePush(): Promise<void> {
  const token = storedToken();
  if (token) await unsubscribePush(token).catch(() => {});
  await deleteFcmToken().catch(() => {});
  write(TOKEN_KEY, null);
  write(SYNCED_KEY, null);
}

/** Wire the service worker's "your subscription died" message and tab-focus re-sync. Returns a cleanup function. */
export function startPushSync(): () => void {
  if (!("serviceWorker" in navigator)) return () => {};
  const onMessage = (e: MessageEvent) => { if (e.data?.type === "PUSH_SUBSCRIPTION_CHANGE") void syncPush(true); };
  const onVisible = () => { if (document.visibilityState === "visible") void syncPush(); };
  navigator.serviceWorker.addEventListener("message", onMessage);
  document.addEventListener("visibilitychange", onVisible);
  window.addEventListener("online", onVisible);
  void syncPush();
  return () => {
    navigator.serviceWorker.removeEventListener("message", onMessage);
    document.removeEventListener("visibilitychange", onVisible);
    window.removeEventListener("online", onVisible);
  };
}

export interface PushDiagnostics {
  standalone: boolean;
  os: string;
  browser: string;
  permission: NotificationPermission | "n/a";
  pushApis: boolean;
  fcmSupported: boolean;
  serviceWorker: "active" | "installing" | "waiting" | "none";
  swScope: string | null;
  hasToken: boolean;
  signedIn: boolean;
}

/** A support snapshot for "why don't I get notifications?". It never includes the token itself. */
export async function diagnosePush(): Promise<PushDiagnostics> {
  const d = detectDevice();
  const reg = "serviceWorker" in navigator ? await navigator.serviceWorker.getRegistration() : undefined;
  return {
    standalone: d.standalone,
    os: d.os,
    browser: d.browser,
    permission: typeof Notification === "undefined" ? "n/a" : Notification.permission,
    pushApis: pushApisPresent(),
    fcmSupported: await isFcmSupported().catch(() => false),
    serviceWorker: reg?.active ? "active" : reg?.installing ? "installing" : reg?.waiting ? "waiting" : "none",
    swScope: reg?.scope ?? null,
    hasToken: Boolean(storedToken()),
    signedIn: hasAuthToken(),
  };
}
