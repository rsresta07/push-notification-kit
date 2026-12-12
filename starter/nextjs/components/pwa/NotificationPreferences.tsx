"use client";

import { useEffect, useState } from "react";
import { getPrefs, setPref } from "@/lib/api";

/** Categories your app sends. Match the `Category` strings used on the server (rules and Notify calls). */
const CATEGORIES: { key: string; label: string }[] = [
  { key: "reminder", label: "Reminders" },
  { key: "billing", label: "Billing and due dates" },
  { key: "message", label: "Messages" },
];

/**
 * Per-category switches for PUSH. Turning one off stops pushes for that category only: the item still shows in
 * the in-app inbox, and an email/SMS fallback (if configured for that category) still applies.
 */
export function NotificationPreferences() {
  const [off, setOff] = useState<Set<string> | null>(null);
  const [busy, setBusy] = useState<string | null>(null);

  useEffect(() => {
    getPrefs().then((rows) => setOff(new Set(rows.filter((r) => !r.push_enabled).map((r) => r.category)))).catch(() => setOff(new Set()));
  }, []);

  async function toggle(key: string) {
    if (!off) return;
    const enable = off.has(key);
    setBusy(key);
    try {
      await setPref(key, enable);
      const next = new Set(off);
      enable ? next.delete(key) : next.add(key);
      setOff(next);
    } finally {
      setBusy(null);
    }
  }

  if (!off) return null;
  return (
    <fieldset className="space-y-2">
      <legend className="text-sm font-medium">Push notifications for</legend>
      {CATEGORIES.map((c) => (
        <label key={c.key} className="flex items-center justify-between gap-3 text-sm">
          {c.label}
          <input type="checkbox" checked={!off.has(c.key)} disabled={busy === c.key} onChange={() => toggle(c.key)} className="size-4" />
        </label>
      ))}
    </fieldset>
  );
}
