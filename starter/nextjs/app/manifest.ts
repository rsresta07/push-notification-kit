import type { MetadataRoute } from "next";

// Served at /manifest.webmanifest. Needs real PNGs in /public/icons (see docs/01-pwa-install.md, "Icons").
const NAME = process.env.NEXT_PUBLIC_APP_NAME ?? "My App";

export default function manifest(): MetadataRoute.Manifest {
  return {
    id: "/",                 // stable identity: changing start_url later does not make a "new" app
    name: NAME,
    short_name: NAME.slice(0, 12),
    description: "Replace with a one-line description.",
    start_url: "/",          // Rich style uses "/dashboard"; keep it inside `scope`
    scope: "/",
    display: "standalone",   // required for iOS notifications and for the install prompt
    orientation: "portrait",
    background_color: "#ffffff",
    theme_color: "#111827",
    icons: [
      { src: "/icons/icon-192.png", sizes: "192x192", type: "image/png" },
      { src: "/icons/icon-512.png", sizes: "512x512", type: "image/png" },
      { src: "/icons/icon-maskable-512.png", sizes: "512x512", type: "image/png", purpose: "maskable" },
    ],
  };
}
