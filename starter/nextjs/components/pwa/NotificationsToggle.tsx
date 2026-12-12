"use client";

import { useEffect, useState } from "react";
import { sendTestPush } from "@/lib/api";
import { detectDevice } from "@/lib/device";
import { isFcmSupported } from "@/lib/firebase";
import { diagnosePush, disablePush, enablePush, lastPushError, pushApisPresent, storedToken, syncPush } from "@/lib/push";

type State = "loading" | "unsupported" | "needs-install" | "denied" | "off" | "on";

const HINTS: Record<State, string> = {
  loading: "",
  unsupported: "This browser cannot show notifications.",
  "needs-install": "On iPhone, add the app to your Home Screen first (Share, then Add to Home Screen), then open it from there.",
  denied: "Blocked in the browser settings. Allow notifications for this site, then reload.",
  off: "",
  on: "",
};

/** Turn push notifications on or off for this browser or installed app. Put it in Settings (and/or a first-run prompt). */
export function NotificationsToggle() {
  const [state, setState] = useState<State>("loading");
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<string | null>(null);
  const [diag, setDiag] = useState<string | null>(null);

  useEffect(() => {
    let cancelled = false;
    (async (): Promise<State> => {
      const d = detectDevice();
      if (!pushApisPresent() || !(await isFcmSupported())) return d.os === "ios" && !d.standalone ? "needs-install" : "unsupported";
      if (Notification.permission === "denied") return "denied";
      if (!storedToken()) return "off";
      void syncPush(); // already on: quietly keep the API's copy current
      return "on";
    })().then((s) => { if (!cancelled) setState(s); });
    return () => { cancelled = true; };
  }, []);

  async function toggle() {
    setBusy(true);
    setMessage(null);
    try {
      if (state === "on") {
        await disablePush();
        setState("off");
      } else {
        const r = await enablePush(); // runs the permission prompt: must be inside this click handler
        setState(r === "on" ? "on" : r === "denied" ? "denied" : r === "error" ? "off" : "unsupported");
        if (r === "error") setMessage(lastPushError);
      }
    } finally {
      setBusy(false);
    }
  }

  async function test() {
    setBusy(true);
    try {
      await sendTestPush();
      setMessage("Test sent. Lock your phone or check the notification tray.");
    } catch (e) {
      setMessage(e instanceof Error ? e.message : "Could not send the test.");
    } finally {
      setBusy(false);
    }
  }

  async function inspect() {
    const d = await diagnosePush();
    setDiag(Object.entries(d).map(([k, v]) => `${k}: ${String(v)}`).join(" | "));
  }

  if (state === "loading") return null;
  const canToggle = state === "on" || state === "off";
  return (
    <div className="flex flex-wrap items-center justify-between gap-3">
      <div className="min-w-0">
        <p className="text-sm font-medium">Notifications</p>
        {(HINTS[state] || message) && <p className="text-xs text-neutral-500">{message ?? HINTS[state]}</p>}
        <button type="button" onClick={inspect} className="text-xs text-neutral-400 underline">Inspect state</button>
        {diag && <p className="mt-1 break-all rounded bg-neutral-100 p-2 font-mono text-[11px] text-neutral-600 dark:bg-neutral-800">{diag}</p>}
      </div>
      {canToggle && (
        <div className="flex shrink-0 items-center gap-1">
          {state === "on" && <button type="button" onClick={test} disabled={busy} className="px-3 py-1.5 text-sm text-neutral-600">Test</button>}
          <button type="button" onClick={toggle} disabled={busy} className="rounded-lg bg-neutral-900 px-3 py-1.5 text-sm font-medium text-white disabled:opacity-50 dark:bg-white dark:text-neutral-900">
            {state === "on" ? "Turn off" : "Turn on"}
          </button>
        </div>
      )}
    </div>
  );
}
