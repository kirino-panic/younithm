// The Flashback period control: arrows either side of a button naming the
// period, which opens a popover to pick a week, month, year, all time or a
// custom range. Everything that changes lives in the popover, so the header
// keeps one size whatever is picked.

import { useEffect, useRef, useState } from "react";
import { ChevronDown, ChevronLeft, ChevronRight } from "lucide-react";
import { Segmented, useEscape } from "../ui";
import { addDays, fmtRange, isoDay, parseDay } from "./tiles";

export type Tab = "week" | "month" | "year" | "all_time" | "custom";
export type Unit = "week" | "month" | "year";
export const TABS: Tab[] = ["week", "month", "year", "all_time", "custom"];
export const isUnit = (t: Tab): t is Unit => t === "week" || t === "month" || t === "year";

export type Pick = { tab: Unit; at: Date } | { tab: "all_time" } | { tab: "custom"; from: string; to: string };

// The first day of the week (from Monday), month or year holding d, and n of them on.
export function startOf(u: Unit, d: Date) {
  if (u === "week") return addDays(d, -((d.getDay() + 6) % 7));
  return u === "month" ? new Date(d.getFullYear(), d.getMonth(), 1) : new Date(d.getFullYear(), 0, 1);
}
export function step(u: Unit, d: Date, n: number) {
  if (u === "week") return addDays(d, 7 * n);
  return u === "month" ? new Date(d.getFullYear(), d.getMonth() + n, 1) : new Date(d.getFullYear() + n, 0, 1);
}
const endOf = (u: Unit, d: Date) => addDays(step(u, d, 1), -1);
const monthName = (d: Date, month: "long" | "short" = "long") => d.toLocaleDateString(undefined, { month, year: "numeric" });
export function unitLabel(u: Unit, d: Date) {
  if (u === "week") return fmtRange(isoDay(d), isoDay(addDays(d, 6)));
  return u === "month" ? monthName(d) : String(d.getFullYear());
}

const TAB_LABELS: Record<Tab, string> = { week: "Week", month: "Month", year: "Year", all_time: "All time", custom: "Custom" };
const same = (a: Date, b: Date) => isoDay(a) === isoDay(b);

export function PeriodPicker({ value, first, today, range, onPick }: {
  value: Pick; first: Date; today: Date;
  range?: { from: string; to: string }; // the dates on screen, to start a custom range from
  onPick: (p: Pick) => void;
}) {
  const [open, setOpen] = useState(false);
  const unit = isUnit(value.tab) ? value.tab : null;
  const at = "at" in value ? value.at : null;
  const label = unit && at ? unitLabel(unit, at) : value.tab === "custom" ? fmtRange(value.from, value.to) : "All time";
  const pick = (p: Pick) => { setOpen(false); onPick(p); };
  return (
    <div className="period">
      <button className="btn btn-icon" aria-label={unit ? `Previous ${unit}` : "Previous"} disabled={!unit || !at || at <= startOf(unit, first)}
        onClick={() => unit && at && onPick({ tab: unit, at: step(unit, at, -1) })}><ChevronLeft size={16} /></button>
      <button className="btn period-label" aria-haspopup="dialog" aria-expanded={open} onClick={() => setOpen((o) => !o)}>
        <span className="period-text num">{label}</span><ChevronDown size={16} />
      </button>
      <button className="btn btn-icon" aria-label={unit ? `Next ${unit}` : "Next"} disabled={!unit || !at || at >= startOf(unit, today)}
        onClick={() => unit && at && onPick({ tab: unit, at: step(unit, at, 1) })}><ChevronRight size={16} /></button>
      {open && <Popover value={value} first={first} today={today} range={range} onPick={pick} onClose={() => setOpen(false)} />}
    </div>
  );
}

function Popover({ value, first, today, range, onPick, onClose }: {
  value: Pick; first: Date; today: Date; range?: { from: string; to: string };
  onPick: (p: Pick) => void; onClose: () => void;
}) {
  const ref = useRef<HTMLDivElement>(null);
  useEscape(onClose, true);
  useEffect(() => {
    const h = (e: PointerEvent) => { if (!ref.current?.parentElement?.contains(e.target as Node)) onClose(); };
    document.addEventListener("pointerdown", h);
    return () => document.removeEventListener("pointerdown", h);
  }, [onClose]);

  const at = "at" in value ? value.at : startOf("month", today);
  const [tab, setTab] = useState<Tab>(value.tab === "all_time" ? "month" : value.tab);
  // What the grids show: a year of months, or a month of weeks.
  const [year, setYear] = useState(at.getFullYear());
  const [month, setMonth] = useState(startOf("month", at));
  const [from, setFrom] = useState(value.tab === "custom" ? value.from : range?.from ?? isoDay(addDays(today, -29)));
  const [to, setTo] = useState(value.tab === "custom" ? value.to : range?.to ?? isoDay(today));

  const out = (u: Unit, d: Date) => d > today || endOf(u, d) < first;
  const chosen = (u: Unit, d: Date) => value.tab === u && same(value.at, d);
  const nav = (title: string, prev: boolean, next: boolean, go: (n: number) => void) => (
    <div className="period-nav">
      <button className="btn btn-plain btn-icon" aria-label="Previous" disabled={!prev} onClick={() => go(-1)}><ChevronLeft size={16} /></button>
      <span className="period-nav-title num">{title}</span>
      <button className="btn btn-plain btn-icon" aria-label="Next" disabled={!next} onClick={() => go(1)}><ChevronRight size={16} /></button>
    </div>
  );

  let body;
  if (tab === "month") {
    body = <>
      {nav(String(year), year > first.getFullYear(), year < today.getFullYear(), (n) => setYear(year + n))}
      <div className="period-grid">
        {Array.from({ length: 12 }, (_, i) => new Date(year, i, 1)).map((d) => (
          <button key={isoDay(d)} className="period-cell" aria-pressed={chosen("month", d)} disabled={out("month", d)} onClick={() => onPick({ tab: "month", at: d })}>
            {d.toLocaleDateString(undefined, { month: "short" })}
          </button>
        ))}
      </div>
    </>;
  } else if (tab === "year") {
    const years: Date[] = [];
    for (let y = first.getFullYear(); y <= today.getFullYear(); y++) years.push(new Date(y, 0, 1));
    body = (
      <div className="period-grid">
        {years.map((d) => (
          <button key={isoDay(d)} className="period-cell num" aria-pressed={chosen("year", d)} onClick={() => onPick({ tab: "year", at: d })}>{d.getFullYear()}</button>
        ))}
      </div>
    );
  } else if (tab === "week") {
    const weeks: Date[] = [];
    for (let w = startOf("week", month); w <= endOf("month", month); w = addDays(w, 7)) weeks.push(w);
    body = <>
      {nav(monthName(month), month > startOf("month", first), month < startOf("month", today), (n) => setMonth(step("month", month, n)))}
      <div className="period-week period-days" aria-hidden>
        {Array.from({ length: 7 }, (_, k) => <span key={k}>{new Date(2024, 0, 1 + k).toLocaleDateString(undefined, { weekday: "narrow" })}</span>)}
      </div>
      {weeks.map((w) => (
        <button key={isoDay(w)} className="period-week" aria-label={unitLabel("week", w)} aria-pressed={chosen("week", w)} disabled={out("week", w)}
          onClick={() => onPick({ tab: "week", at: w })}>
          {Array.from({ length: 7 }, (_, k) => addDays(w, k)).map((d) => (
            <span key={isoDay(d)} className={`num${d.getMonth() !== month.getMonth() ? " faint" : ""}`}>{d.getDate()}</span>
          ))}
        </button>
      ))}
    </>;
  } else {
    const ok = !!from && !!to && from <= to;
    body = (
      <div className="period-custom">
        <label><span className="muted">From</span><input type="date" className="input" value={from} max={isoDay(today)} onChange={(e) => setFrom(e.target.value)} /></label>
        <label><span className="muted">To</span><input type="date" className="input" value={to} max={isoDay(today)} onChange={(e) => setTo(e.target.value)} /></label>
        <button className="btn btn-primary" disabled={!ok} onClick={() => onPick({ tab: "custom", from, to })}>Apply</button>
      </div>
    );
  }

  // One-click shortcuts to the periods people want most.
  const quick: [string, Unit, number][] = [
    ["This week", "week", 0], ["This month", "month", 0], ["This year", "year", 0],
    ["Last week", "week", -1], ["Last month", "month", -1], ["Last year", "year", -1],
  ];

  return (
    <div ref={ref} className="popover period-pop" role="dialog" aria-label="Period">
      <div className="period-quick">
        {quick.map(([label, u, n]) => {
          const d = step(u, startOf(u, today), n);
          return <button key={label} className="period-cell" aria-pressed={chosen(u, d)} disabled={out(u, d)} onClick={() => onPick({ tab: u, at: d })}>{label}</button>;
        })}
      </div>
      <Segmented label="Period" full value={tab} options={TABS.map((t) => ({ value: t, label: TAB_LABELS[t] }))}
        onChange={(t) => (t === "all_time" ? onPick({ tab: "all_time" }) : setTab(t))} />
      <div className="period-body">{body}</div>
    </div>
  );
}

// Parses ?period, ?at, ?from and ?to into a pick; by default, last month.
export function readPick(params: URLSearchParams, today: Date): Pick {
  const p = params.get("period") as Tab | null;
  const tab: Tab = p && TABS.includes(p) ? p : "month";
  const DAY = /^\d{4}-\d{2}-\d{2}$/;
  if (tab === "all_time") return { tab };
  if (tab === "custom") {
    const from = params.get("from") || "", to = params.get("to") || "";
    return DAY.test(from) && DAY.test(to) && from <= to ? { tab, from, to } : { tab: "month", at: lastMonth(today) };
  }
  const a = params.get("at") || "";
  const at = DAY.test(a) && parseDay(a) <= today ? startOf(tab, parseDay(a)) : tab === "month" ? lastMonth(today) : startOf(tab, today);
  return { tab, at };
}

const lastMonth = (today: Date) => step("month", startOf("month", today), -1);

// The URL for a pick; last month, the default, leaves it bare.
export function pickParams(p: Pick, today: Date): Record<string, string | null> {
  const none = { period: null, at: null, from: null, to: null };
  if (p.tab === "all_time") return { ...none, period: "all_time" };
  if (p.tab === "custom") return { ...none, period: "custom", from: p.from, to: p.to };
  if (p.tab === "month" && same(p.at, lastMonth(today))) return none;
  return { ...none, period: p.tab === "month" ? null : p.tab, at: isoDay(p.at) };
}
