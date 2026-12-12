"use client";

import { useEffect, useState } from "react";
import { getInstallSteps } from "@/lib/api";
import { GUIDES, type GuideKey } from "./install-guide";

interface Step { title: string; text: string; image?: string | null }

/**
 * Step-by-step install instructions for the device's browser. Shows the built-in steps at once, then swaps in
 * the server-edited ones (Rich style's CMS) when the API has some for this platform. Style with your own UI kit.
 */
export function InstallGuideSheet({ guide, onClose }: { guide: GuideKey | null; onClose: () => void }) {
  const content = GUIDES[guide ?? "unsupported"];
  const [remote, setRemote] = useState<Step[] | null>(null);

  useEffect(() => {
    setRemote(null);
    if (!guide || !content.remotePlatform) return;
    let cancelled = false;
    getInstallSteps(content.remotePlatform)
      .then((rows) => {
        if (!cancelled && rows.length) setRemote(rows.map((r) => ({ title: r.title, text: r.description, image: r.image_url })));
      })
      .catch(() => {}); // keep the built-in steps
    return () => { cancelled = true; };
  }, [guide, content.remotePlatform]);

  if (guide === null) return null;
  const steps: Step[] = remote ?? content.steps;

  return (
    <div role="dialog" aria-modal="true" aria-labelledby="install-title" className="fixed inset-0 z-50 flex items-end justify-center sm:items-center">
      <div className="absolute inset-0 bg-black/50" onClick={onClose} />
      <div className="relative w-full max-w-md rounded-t-2xl bg-white p-5 shadow-xl sm:rounded-2xl dark:bg-neutral-900">
        <h2 id="install-title" className="text-lg font-semibold">{content.title}</h2>
        <p className="mt-1 text-sm text-neutral-500">{content.intro}</p>
        <ol className="mt-4 space-y-4">
          {steps.map((s, i) => (
            <li key={`${s.title}-${i}`} className="flex gap-3">
              <span className="flex size-7 shrink-0 items-center justify-center rounded-full bg-neutral-100 text-sm font-semibold dark:bg-neutral-800">{i + 1}</span>
              <div className="min-w-0">
                <p className="text-sm font-medium">{s.title}</p>
                <p className="text-sm text-neutral-500">{s.text}</p>
                {/* eslint-disable-next-line @next/next/no-img-element -- editor-supplied screenshot */}
                {s.image && <img src={s.image} alt="" className="mt-2 max-h-48 rounded-lg border" />}
              </div>
            </li>
          ))}
        </ol>
        <button type="button" onClick={onClose} className="mt-6 w-full rounded-lg bg-neutral-900 py-2.5 text-sm font-medium text-white dark:bg-white dark:text-neutral-900">
          Got it
        </button>
      </div>
    </div>
  );
}
