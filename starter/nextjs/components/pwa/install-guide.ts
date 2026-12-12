import type { DeviceInfo } from "@/lib/device";

export type GuideKey = "ios-safari" | "ios-other" | "mac-safari" | "android-menu" | "desktop-menu" | "open-in-browser" | "unsupported";

export interface Guide {
  title: string;
  intro: string;
  steps: { title: string; text: string }[];
  /** Platform key of the server-editable steps (GET /pwa-instructions?platform=...). Undefined = static only. */
  remotePlatform?: string;
}

// Static, built-in steps (Compact). They are the fallback when the API is down or has no steps for the platform.
export const GUIDES: Record<GuideKey, Guide> = {
  "ios-safari": {
    title: "Install on your iPhone or iPad",
    intro: "Follow these steps in Safari. Notifications only work after the app is on your Home Screen.",
    remotePlatform: "ios_safari",
    steps: [
      { title: "Tap the Share button", text: "The square with an arrow pointing up, at the bottom of Safari (top right on iPad)." },
      { title: "Choose Add to Home Screen", text: "Scroll down the list of actions until you see it." },
      { title: "Tap Add", text: "It is in the top right corner. Open the app from your Home Screen, then turn notifications on." },
    ],
  },
  "ios-other": {
    title: "Open this page in Safari",
    intro: "iPhones only install apps from Safari.",
    remotePlatform: "ios_other_browser",
    steps: [
      { title: "Copy this page's address", text: "Copy the link from the address bar of this browser." },
      { title: "Open Safari and paste it", text: "Open the Safari app, paste the link and go to the page." },
      { title: "Tap Share, then Add to Home Screen", text: "Then tap Add in the top right corner." },
    ],
  },
  "mac-safari": {
    title: "Install on your Mac",
    intro: "Follow these steps in Safari (macOS Sonoma or newer).",
    steps: [
      { title: "Open the Share menu", text: "Click the Share button in the Safari toolbar, or open the File menu." },
      { title: "Choose Add to Dock", text: "The app is listed with its icon." },
      { title: "Click Add", text: "It now opens from the Dock in its own window." },
    ],
  },
  "android-menu": {
    title: "Install on your phone",
    intro: "The browser did not offer an install button, so use its menu.",
    remotePlatform: "android_chrome",
    steps: [
      { title: "Open the browser menu", text: "Tap the three dots (⋮) in the top right corner." },
      { title: "Tap Install app", text: "On some versions it is called Add to Home screen." },
      { title: "Confirm", text: "Tap Install in the popup. The app appears on your home screen." },
    ],
  },
  "desktop-menu": {
    title: "Install on your computer",
    intro: "The browser did not offer an install button, so use its menu.",
    steps: [
      { title: "Look for the install icon", text: "At the right end of the address bar there is a small monitor icon with a down arrow." },
      { title: "Or open the browser menu", text: "Choose Install (Chrome) or Apps > Install this site as an app (Edge)." },
      { title: "Confirm", text: "Click Install. The app opens in its own window." },
    ],
  },
  "open-in-browser": {
    title: "Open this page in your browser",
    intro: "Apps like Facebook, Instagram or TikTok open links in a small built-in browser that cannot install.",
    steps: [
      { title: "Open the menu", text: "Tap the three dots or the share icon of this in-app browser." },
      { title: "Choose Open in browser", text: "Pick Safari on iPhone, or Chrome on Android." },
      { title: "Install from there", text: "Tap Install again once the page opens." },
    ],
  },
  unsupported: {
    title: "This browser cannot install apps",
    intro: "Firefox on a computer does not support installing web apps.",
    steps: [
      { title: "Use Chrome, Edge or Safari", text: "Open this page in one of them." },
      { title: "Install from there", text: "You will see an Install button, or the steps for that browser." },
    ],
  },
};

/** What the Install button does on this device: the browser's own popup, or a how-to for the browser. */
export type InstallPlan = { kind: "none" } | { kind: "native"; fallback: GuideKey } | { kind: "guide"; guide: GuideKey };

export function planFor(device: DeviceInfo): InstallPlan {
  if (device.standalone || device.os === "unknown") return { kind: "none" }; // already installed, or SSR
  if (device.browser === "in_app") return { kind: "guide", guide: "open-in-browser" };
  if (device.os === "ios") return { kind: "guide", guide: device.browser === "safari" ? "ios-safari" : "ios-other" };
  if (device.os === "macos" && device.browser === "safari") return { kind: "guide", guide: "mac-safari" };
  if (device.browser === "firefox") return device.os === "android" ? { kind: "guide", guide: "android-menu" } : { kind: "guide", guide: "unsupported" };
  if (device.browser === "safari") return { kind: "guide", guide: "unsupported" };
  // Chrome, Edge, Samsung Internet: the browser's own install popup, with the menu steps if it is not offered yet.
  return { kind: "native", fallback: device.os === "android" ? "android-menu" : "desktop-menu" };
}
