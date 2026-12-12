/** What the install and push flows need to know about this device (the Compact-style detector, extended with the Rich-style checks). */
export type DeviceOS = "ios" | "android" | "macos" | "windows" | "linux" | "chromeos" | "unknown";
export type DeviceBrowser = "safari" | "chrome" | "firefox" | "edge" | "samsung" | "in_app" | "unknown";

export interface DeviceInfo {
  os: DeviceOS;
  browser: DeviceBrowser;
  /** Running as an installed app (home screen, dock or desktop window). */
  standalone: boolean;
}

export const SERVER_DEVICE: DeviceInfo = { os: "unknown", browser: "unknown", standalone: false };

type NavigatorExtras = Navigator & { standalone?: boolean; userAgentData?: { platform?: string } };

export function detectDevice(): DeviceInfo {
  if (typeof navigator === "undefined") return SERVER_DEVICE;
  const nav = navigator as NavigatorExtras;
  const ua = nav.userAgent;
  const platform = nav.userAgentData?.platform?.toLowerCase() ?? "";

  const standalone =
    ["standalone", "fullscreen", "minimal-ui"].some((mode) => window.matchMedia(`(display-mode: ${mode})`).matches) ||
    nav.standalone === true || // iOS Safari
    document.referrer.startsWith("android-app://"); // Android TWA

  // iPadOS in "desktop" mode reports itself as a Mac with a touch screen.
  const ios = /iPhone|iPad|iPod/i.test(ua) || (nav.platform === "MacIntel" && nav.maxTouchPoints > 1);
  const android = platform === "android" || /Android/i.test(ua);
  let os: DeviceOS = "unknown";
  if (ios) os = "ios";
  else if (android) os = "android";
  else if (/CrOS/i.test(ua)) os = "chromeos";
  else if (platform === "macos" || /Macintosh|Mac OS X/i.test(ua)) os = "macos";
  else if (platform === "windows" || /Windows/i.test(ua)) os = "windows";
  else if (platform === "linux" || /Linux/i.test(ua)) os = "linux";

  let browser: DeviceBrowser = "unknown";
  // In-app browsers (Facebook, Instagram, TikTok, ...) cannot install or receive push: send people to the real browser.
  if (/FBAN|FBAV|Instagram|musical_ly|ByteLocale|Line\/|Twitter|MicroMessenger|Snapchat|GSA/i.test(ua)) browser = "in_app";
  else if (/Edg|EdgiOS|EdgA/i.test(ua)) browser = "edge";
  else if (/SamsungBrowser/i.test(ua)) browser = "samsung";
  else if (/Firefox|FxiOS/i.test(ua)) browser = "firefox";
  else if (/CriOS|Chrome|Chromium/i.test(ua)) browser = "chrome";
  else if (/Safari/i.test(ua)) browser = "safari";

  return { os, browser, standalone };
}
