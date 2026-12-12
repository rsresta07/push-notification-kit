"use client";

import { useCallback, useMemo, useState, useSyncExternalStore } from "react";
import { SERVER_DEVICE, detectDevice, type DeviceInfo } from "@/lib/device";
import { planFor, type GuideKey } from "./install-guide";

/** Chrome and Edge's install prompt event, which TypeScript's DOM types do not include. */
interface BeforeInstallPromptEvent extends Event {
  prompt: () => Promise<void>;
  userChoice: Promise<{ outcome: "accepted" | "dismissed" }>;
}

declare global {
  interface Window {
    /** Kept by the inline <Script> in the root layout, which runs before React and would otherwise miss the event. */
    __deferredInstallPrompt?: BeforeInstallPromptEvent | null;
  }
}

const EVENTS = ["install-prompt-captured", "appinstalled"];

function subscribe(callback: () => void) {
  EVENTS.forEach((e) => window.addEventListener(e, callback));
  const standalone = window.matchMedia("(display-mode: standalone)");
  standalone.addEventListener("change", callback);
  return () => {
    EVENTS.forEach((e) => window.removeEventListener(e, callback));
    standalone.removeEventListener("change", callback);
  };
}

// useSyncExternalStore needs a stable snapshot, so the device is a string until it changes.
const deviceKey = () => JSON.stringify(detectDevice());
const promptSnapshot = () => window.__deferredInstallPrompt ?? null;

/**
 * Everything the install button and banner need: whether to show them, and what pressing Install does
 * (the browser's own popup on Chrome/Edge, a how-to sheet on iPhone, Mac Safari and the rest).
 */
export function useInstall() {
  const key = useSyncExternalStore(subscribe, deviceKey, () => JSON.stringify(SERVER_DEVICE));
  const device = useMemo<DeviceInfo>(() => JSON.parse(key) as DeviceInfo, [key]);
  const prompt = useSyncExternalStore(subscribe, promptSnapshot, () => null);
  const [guide, setGuide] = useState<GuideKey | null>(null);

  const plan = planFor(device);
  const available = plan.kind !== "none";

  const install = useCallback(async () => {
    if (plan.kind === "guide") return setGuide(plan.guide);
    if (plan.kind !== "native") return;
    if (!prompt) return setGuide(plan.fallback); // the browser has not offered the prompt (yet)
    await prompt.prompt();
    const { outcome } = await prompt.userChoice;
    // A prompt can be used once; afterwards the browser either installed the app or fires a new event.
    window.__deferredInstallPrompt = null;
    window.dispatchEvent(new Event("install-prompt-captured"));
    if (outcome === "accepted") window.dispatchEvent(new Event("appinstalled"));
  }, [plan, prompt]);

  return { available, install, guide, closeGuide: () => setGuide(null), device };
}
