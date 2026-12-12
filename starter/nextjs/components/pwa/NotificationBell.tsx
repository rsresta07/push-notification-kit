"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { getInbox, getUnreadCount, markAllRead, markRead, type InboxItem } from "@/lib/api";

/**
 * Bell with an unread badge and a dropdown of recent notifications: the in-app inbox, the source of truth
 * when a push was missed. It refreshes when the tab gains focus and when the service worker reports a push
 * ("PUSH_RECEIVED"). Mount it in your header. Style with your own UI kit.
 */
export function NotificationBell() {
  const [count, setCount] = useState(0);
  const [open, setOpen] = useState(false);
  const [items, setItems] = useState<InboxItem[] | null>(null);
  const box = useRef<HTMLDivElement>(null);

  const refreshCount = useCallback(() => {
    getUnreadCount().then((r) => setCount(r.count)).catch(() => {});
  }, []);

  useEffect(() => {
    refreshCount();
    const onVisible = () => document.visibilityState === "visible" && refreshCount();
    const onMessage = (e: MessageEvent) => {
      if (e.data?.type === "PUSH_RECEIVED") {
        refreshCount();
        setItems(null); // reload the list next time it opens
      }
    };
    document.addEventListener("visibilitychange", onVisible);
    navigator.serviceWorker?.addEventListener("message", onMessage);
    return () => {
      document.removeEventListener("visibilitychange", onVisible);
      navigator.serviceWorker?.removeEventListener("message", onMessage);
    };
  }, [refreshCount]);

  // Close when clicking outside.
  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => { if (box.current && !box.current.contains(e.target as Node)) setOpen(false); };
    document.addEventListener("mousedown", onDown);
    return () => document.removeEventListener("mousedown", onDown);
  }, [open]);

  async function toggle() {
    const next = !open;
    setOpen(next);
    if (next && items === null) setItems(await getInbox(20).catch(() => []));
  }

  async function openItem(n: InboxItem) {
    if (!n.read_at) {
      setItems((list) => list?.map((x) => (x.id === n.id ? { ...x, read_at: new Date().toISOString() } : x)) ?? null);
      setCount((c) => Math.max(0, c - 1));
      void markRead(n.id).catch(() => {});
    }
    setOpen(false);
    window.location.assign(n.url || "/");
  }

  async function readAll() {
    await markAllRead().catch(() => {});
    setCount(0);
    setItems((list) => list?.map((x) => ({ ...x, read_at: x.read_at ?? new Date().toISOString() })) ?? null);
  }

  return (
    <div ref={box} className="relative">
      <button type="button" onClick={toggle} aria-label={`Notifications${count ? `, ${count} unread` : ""}`} aria-expanded={open} className="relative p-2">
        <svg viewBox="0 0 24 24" className="size-6" fill="none" stroke="currentColor" strokeWidth={1.8} strokeLinecap="round" strokeLinejoin="round" aria-hidden>
          <path d="M6 8a6 6 0 1 1 12 0c0 7 3 9 3 9H3s3-2 3-9" />
          <path d="M10.3 21a1.94 1.94 0 0 0 3.4 0" />
        </svg>
        {count > 0 && (
          <span className="absolute right-0 top-0 min-w-4 rounded-full bg-red-600 px-1 text-center text-[10px] font-semibold leading-4 text-white">
            {count > 99 ? "99+" : count}
          </span>
        )}
      </button>

      {open && (
        <div role="menu" className="absolute right-0 z-40 mt-2 w-80 max-w-[90vw] overflow-hidden rounded-xl bg-white shadow-xl ring-1 ring-black/10 dark:bg-neutral-900">
          <div className="flex items-center justify-between border-b px-3 py-2">
            <p className="text-sm font-semibold">Notifications</p>
            {count > 0 && <button type="button" onClick={readAll} className="text-xs text-neutral-500 underline">Mark all read</button>}
          </div>
          <ul className="max-h-96 overflow-y-auto">
            {items === null && <li className="p-4 text-sm text-neutral-500">Loading…</li>}
            {items?.length === 0 && <li className="p-4 text-sm text-neutral-500">Nothing yet.</li>}
            {items?.map((n) => (
              <li key={n.id}>
                <button type="button" onClick={() => openItem(n)} className={`block w-full px-3 py-2.5 text-left hover:bg-neutral-50 dark:hover:bg-neutral-800 ${n.read_at ? "" : "bg-blue-50/60 dark:bg-blue-950/30"}`}>
                  <p className="text-sm font-medium">{n.title}</p>
                  {n.body && <p className="line-clamp-2 text-xs text-neutral-500">{n.body}</p>}
                  <p className="mt-0.5 text-[11px] text-neutral-400">{new Date(n.created_at).toLocaleString()}</p>
                </button>
              </li>
            ))}
          </ul>
        </div>
      )}
    </div>
  );
}
