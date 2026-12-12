// Minimal API client. Replace with your own (axios, a typed client, ...). The server envelope is
// { success, message, data } (see starter/go/notify/handler.go); adjust `unwrap` if yours differs.

const API_URL = process.env.NEXT_PUBLIC_API_URL ?? "http://localhost:8080/api/v1";

let tokenGetter: () => string | null = () => null;
/** Call once at startup: how to read the signed-in user's access token (memory, cookie, ...). */
export function setAuthTokenGetter(fn: () => string | null) {
  tokenGetter = fn;
}
export const hasAuthToken = () => tokenGetter() !== null;

export class ApiError extends Error {
  constructor(message: string, public status: number) {
    super(message);
  }
}

export async function api<T = unknown>(path: string, init: RequestInit & { json?: unknown } = {}): Promise<T> {
  const headers = new Headers(init.headers);
  const token = tokenGetter();
  if (token) headers.set("Authorization", `Bearer ${token}`);
  if (init.json !== undefined) headers.set("Content-Type", "application/json");
  const res = await fetch(`${API_URL}${path}`, {
    ...init,
    headers,
    body: init.json !== undefined ? JSON.stringify(init.json) : init.body,
    // credentials: "include", // if your auth is a cookie
  });
  const body = await res.json().catch(() => ({}));
  if (!res.ok) throw new ApiError(body?.message ?? `Request failed (${res.status})`, res.status);
  return (body?.data ?? null) as T;
}

// ---- notification endpoints (contract: docs/03-backend-push-service.md) ----------------------------------

export interface WebConfigResponse {
  enabled: boolean;
  config: { api_key: string; auth_domain: string; project_id: string; storage_bucket: string; messaging_sender_id: string; app_id: string; vapid_key: string };
}
export const getWebConfig = () => api<WebConfigResponse>("/notifications/push/config");
export const getPushStatus = () => api<{ enabled: boolean; devices: number }>("/notifications/push/status");
export const subscribePush = (token: string, deviceType: string) =>
  api("/notifications/push/subscribe", { method: "POST", json: { token, device_type: deviceType } });
export const unsubscribePush = (token: string) => api("/notifications/push/unsubscribe", { method: "POST", json: { token } });
export const sendTestPush = () => api<{ sent: number }>("/notifications/push/test", { method: "POST" });

export interface InboxItem { id: string; title: string; body: string; url: string; category: string; read_at?: string | null; created_at: string }
export const getInbox = (limit = 30, offset = 0) => api<InboxItem[]>(`/notifications?limit=${limit}&offset=${offset}`);
export const getUnreadCount = () => api<{ count: number }>("/notifications/unread-count");
export const markRead = (id: string) => api(`/notifications/${id}/read`, { method: "POST" });
export const markAllRead = () => api("/notifications/read-all", { method: "POST" });

export interface Pref { category: string; push_enabled: boolean }
/** Categories the user switched push OFF for. A category that is not listed is enabled. */
export const getPrefs = () => api<Pref[]>("/notifications/preferences");
export const setPref = (category: string, pushEnabled: boolean) =>
  api("/notifications/preferences", { method: "PUT", json: { category, push_enabled: pushEnabled } });

export interface InstallStep { id: string; platform: string; step_number: number; title: string; description: string; image_url?: string | null }
export const getInstallSteps = (platform: string) => api<InstallStep[]>(`/pwa-instructions?platform=${encodeURIComponent(platform)}`);
