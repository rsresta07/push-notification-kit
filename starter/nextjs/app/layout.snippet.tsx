// Merge into your root app/layout.tsx.
import type { Metadata } from "next";
import Script from "next/script";
import { ServiceWorkerRegister } from "@/components/pwa/ServiceWorkerRegister";

export const metadata: Metadata = {
  manifest: "/manifest.webmanifest",
  // iOS ignores most of the manifest: it needs these two for the home-screen icon and standalone mode.
  icons: { apple: "/icons/apple-touch-icon.png" }, // 180x180 PNG
  appleWebApp: { capable: true, title: "My App", statusBarStyle: "default" },
};

export default function RootLayout({ children }: { children: React.ReactNode }) {
  return (
    <html lang="en" suppressHydrationWarning>
      <body>
        {/* Chrome/Edge fire "beforeinstallprompt" very early, often before React hydrates. Keep the event so the
            Install button can use it later. strategy="beforeInteractive" runs this before the app code. */}
        <Script id="install-prompt-capture" strategy="beforeInteractive">
          {`window.addEventListener("beforeinstallprompt",function(e){e.preventDefault();window.__deferredInstallPrompt=e;window.dispatchEvent(new Event("install-prompt-captured"));});`}
        </Script>
        {children}
        <ServiceWorkerRegister />
      </body>
    </html>
  );
}
