"use client";

import { useEffect, useState, useSyncExternalStore } from "react";
import { InstallGuideSheet } from "./InstallGuideSheet";
import { useInstall } from "./use-install";

const SNOOZE_KEY = "app_install_snoozed_until";
const SESSION_KEY = "app_install_dismissed";
const SNOOZE_MS = 3 * 24 * 60 * 60 * 1000; // Compact: 3 days. Rich style's push prompt: 24 h.
const NAME = process.env.NEXT_PUBLIC_APP_NAME ?? "the app";

const noSubscription = () => () => {};
function hiddenByChoice() {
  try {
    return sessionStorage.getItem(SESSION_KEY) === "1" || Date.now() < Number(localStorage.getItem(SNOOZE_KEY) ?? 0);
  } catch {
    return false;
  }
}

/** Offers to install the app: X hides it for this visit, "Later" for three days. Mount it on your home/dashboard page. */
export function InstallBanner() {
  const { available, install, guide, closeGuide } = useInstall();
  const snoozed = useSyncExternalStore(noSubscription, hiddenByChoice, () => true); // true on the server: no flash
  const [hidden, setHidden] = useState(false);
  const [ready, setReady] = useState(false);

  // A short delay, so the banner does not jump in with the first paint.
  useEffect(() => {
    const t = setTimeout(() => setReady(true), 1500);
    return () => clearTimeout(t);
  }, []);

  function dismiss(forDays: boolean) {
    setHidden(true);
    try {
      if (forDays) localStorage.setItem(SNOOZE_KEY, String(Date.now() + SNOOZE_MS));
      else sessionStorage.setItem(SESSION_KEY, "1");
    } catch { /* storage blocked: hidden until the next page load */ }
  }

  const show = ready && !hidden && !snoozed && available;
  return (
    <>
      {show && (
        <aside role="region" aria-label="Install the app" className="fixed inset-x-3 bottom-3 z-30 rounded-xl bg-white p-4 shadow-lg ring-1 ring-black/10 md:left-auto md:w-96 dark:bg-neutral-900">
          <button type="button" onClick={() => dismiss(false)} aria-label="Close" className="absolute right-2 top-2 p-2 text-neutral-500">✕</button>
          <div className="flex items-center gap-3 pr-8">
            {/* eslint-disable-next-line @next/next/no-img-element */}
            <img src="/icons/icon-192.png" alt="" className="size-11 shrink-0 rounded-xl" />
            <div>
              <p className="text-sm font-semibold">Install {NAME}</p>
              <p className="text-xs text-neutral-500">Opens full screen from your home screen, with alerts.</p>
            </div>
          </div>
          <div className="mt-3 grid grid-cols-2 gap-2">
            <button type="button" onClick={install} className="rounded-lg bg-neutral-900 py-2 text-sm font-medium text-white dark:bg-white dark:text-neutral-900">Install</button>
            <button type="button" onClick={() => dismiss(true)} className="rounded-lg py-2 text-sm text-neutral-600">Later</button>
          </div>
        </aside>
      )}
      <InstallGuideSheet guide={guide} onClose={closeGuide} />
    </>
  );
}
