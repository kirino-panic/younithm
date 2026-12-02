import { useSyncExternalStore } from "react";

// Clock format, set by the owner in Settings. "auto" follows the viewer's
// locale. Cached so a reload doesn't flash the other format.
export type Clock = "auto" | "12" | "24";
const CLOCK_KEY = "younithm.clock";
let clock: Clock = (() => {
  try {
    const v = localStorage.getItem(CLOCK_KEY);
    return v === "12" || v === "24" ? v : "auto";
  } catch { return "auto"; }
})();
const clockSubs = new Set<() => void>();

export function setClock(c: Clock) {
  if (c !== "12" && c !== "24") c = "auto";
  if (c === clock) return;
  clock = c;
  try { localStorage.setItem(CLOCK_KEY, c); } catch { /* private mode */ }
  clockSubs.forEach((f) => f());
}

// Re-renders the caller when the clock format changes.
export const useClock = () => useSyncExternalStore((f) => { clockSubs.add(f); return () => clockSubs.delete(f); }, () => clock);

// Options to spread into toLocale*String calls that show a time.
export const clockOpts = (): Intl.DateTimeFormatOptions =>
  clock === "24" ? { hourCycle: "h23" } : clock === "12" ? { hourCycle: "h12" } : {};

// An hour of the day on its own: "1 PM", or "13:00" on a 24-hour clock.
export function fmtHour(h: number | string) {
  const d = new Date(2000, 0, 1, Number(h));
  return clock === "24"
    ? d.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit", hourCycle: "h23" })
    : d.toLocaleTimeString(undefined, { hour: "numeric", ...clockOpts() });
}

export const fmtNum = (n: number) => new Intl.NumberFormat().format(Math.round(n));

export function fmtAgo(iso: string) {
  const t = new Date(iso).getTime();
  const s = Math.max(0, (Date.now() - t) / 1000);
  if (s < 60) return "now";
  if (s < 3600) return `${Math.floor(s / 60)}m`;
  if (s < 86400) return `${Math.floor(s / 3600)}h`;
  if (s < 86400 * 7) return `${Math.floor(s / 86400)}d`;
  const d = new Date(iso);
  const year = d.getFullYear() !== new Date().getFullYear() ? "numeric" : undefined;
  return d.toLocaleDateString(undefined, { year, month: "short", day: "numeric" });
}

// The year shows only when it isn't this year's.
export function fmtDate(iso: string) {
  const d = new Date(iso);
  const year = d.getFullYear() !== new Date().getFullYear() ? "numeric" : undefined;
  return d.toLocaleString(undefined, { year, month: "short", day: "numeric", hour: clock === "24" ? "2-digit" : "numeric", minute: "2-digit", ...clockOpts() });
}

export function fmtDuration(ms?: number | null) {
  if (!ms) return "";
  const s = Math.round(ms / 1000);
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`;
}

// A list position as shown: 01, 02… The server breaks ties, so every row
// has its own.
export const rank = (i: number) => String(i + 1).padStart(2, "0");

// Stable hue from a string, for placeholder covers.
export function hue(s: string) {
  let h = 0;
  for (let i = 0; i < s.length; i++) h = (h * 31 + s.charCodeAt(i)) >>> 0;
  return h % 360;
}

export const fmtDay = (iso: string) =>
  new Date(iso).toLocaleDateString(undefined, { year: "numeric", month: "short", day: "numeric" });
