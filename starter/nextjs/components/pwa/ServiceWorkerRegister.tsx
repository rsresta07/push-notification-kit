"use client";

import { useEffect } from "react";
import { hasAuthToken, markRead } from "@/lib/api";
import { startPushSync } from "@/lib/push";

/** Registers /sw.js once the page has loaded and keeps the push token in sync. Mount once in the root layout. */
export function ServiceWorkerRegister() {
  useEffect(() => {
    if (!("serviceWorker" in navigator)) return;

    // Rich: reload once when a NEW worker takes over a page that was already controlled, so the page and the
    // worker never run different versions. Skip the first install (no previous controller).
    const hadController = Boolean(navigator.serviceWorker.controller);
    let reloading = false;
    const onController = () => {
      if (hadController && !reloading) {
        reloading = true;
        window.location.reload();
      }
    };
    navigator.serviceWorker.addEventListener("controllerchange", onController);

    // updateViaCache: "none" so a new sw.js is picked up on the next visit, never from the HTTP cache.
    navigator.serviceWorker
      .register("/sw.js", { scope: "/", updateViaCache: "none" })
      .then((reg) => reg.update().catch(() => {}))
      .catch((error: unknown) => console.error("Service worker registration failed", error));

    // Tapping a notification opens the app with ?nid=<notification id>: mark that inbox row read, then tidy the URL.
    const url = new URL(window.location.href);
    const nid = url.searchParams.get("nid");
    if (nid) {
      url.searchParams.delete("nid");
      window.history.replaceState(null, "", url.pathname + url.search + url.hash);
      if (hasAuthToken()) void markRead(nid).catch(() => {});
    }

    const stopSync = startPushSync();
    return () => {
      navigator.serviceWorker.removeEventListener("controllerchange", onController);
      stopSync();
    };
  }, []);
  return null;
}
