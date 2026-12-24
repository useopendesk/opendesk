// Higher contrast, per browser like the theme (Settings → Profile → Appearance): on, the
// customer's messages get a darker two-pixel frame and a soft lift, so in a busy ticket they
// stand apart from the team's tinted replies and notes (messageFrame in
// tickets/detail/messageFrame.ts). Off by default.

import { useSyncExternalStore } from "react";

const KEY = "od-high-contrast";
const listeners = new Set<() => void>();

function read(): boolean {
  try {
    return localStorage.getItem(KEY) === "on";
  } catch {
    return false;
  }
}

let enabled = read();

export function setHighContrast(on: boolean) {
  enabled = on;
  try {
    if (on) localStorage.setItem(KEY, "on");
    else localStorage.removeItem(KEY);
  } catch {
    /* storage unavailable */
  }
  listeners.forEach((l) => l());
}

export function highContrastOn(): boolean {
  return enabled;
}

if (typeof window !== "undefined") {
  // Another tab changed it.
  window.addEventListener("storage", (e) => {
    if (e.key !== KEY && e.key !== null) return;
    enabled = read();
    listeners.forEach((l) => l());
  });
}

// Stable across renders, so a reader subscribes once.
function subscribe(cb: () => void) {
  listeners.add(cb);
  return () => {
    listeners.delete(cb);
  };
}

function snapshot() {
  return enabled;
}

export function useHighContrast(): boolean {
  return useSyncExternalStore(subscribe, snapshot, snapshot);
}
