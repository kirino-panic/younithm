import type { ReactNode } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { endpoints, type Recap, type RecapPeriod, type TopItem, type TopKind } from "../api";
import { fmtNum, ranks } from "../format";
import { useSession } from "../session";
import { Cover, Segmented, useData } from "../ui";
import { AdminHead } from "../admin/AdminLayout";
import { Private, withParams } from "../library/Library";
import { Chart } from "../entities/Entities";

const PERIODS: { value: RecapPeriod; label: string }[] = [
  { value: "last_week", label: "Last week" },
  { value: "last_month", label: "Last month" },
  { value: "last_year", label: "Last year" },
  { value: "this_year", label: "This year" },
  { value: "all_time", label: "All time" },
  { value: "custom", label: "Custom" },
];
const DEFAULT_PERIOD: RecapPeriod = "last_month";

// The sections in page order.
export const RECAP_SECTIONS = ["totals", "top", "patterns", "discoveries"] as const;
export type RecapSection = (typeof RECAP_SECTIONS)[number];

// Charts show days up to this many, months beyond.
const DAILY_MAX = 62;

// ---------- Dates (local days as YYYY-MM-DD) ----------

const DAY = /^\d{4}-\d{2}-\d{2}$/;
const pad = (n: number) => String(n).padStart(2, "0");
const isoDay = (d: Date) => `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
const parseDay = (s: string) => { const [y, m, d] = s.split("-").map(Number); return new Date(y, m - 1, d); };
const addDays = (d: Date, n: number) => new Date(d.getFullYear(), d.getMonth(), d.getDate() + n);
const dayFmt = new Intl.DateTimeFormat(undefined, { year: "numeric", month: "short", day: "numeric" });
const fmtRange = (from: string, to: string) => dayFmt.formatRange(parseDay(from), parseDay(to));
const fmtShort = (s: string) => parseDay(s).toLocaleDateString(undefined, { month: "short", day: "numeric" });
const hourLabel = (h: string | number) => new Date(2000, 0, 1, Number(h)).toLocaleTimeString(undefined, { hour: "numeric" });
const plays = (n: number) => `${fmtNum(n)} ${n === 1 ? "play" : "plays"}`;

// ---------- Page ----------

export function RecapPage() {
  const { admin } = useSession();
  const site = useData(() => (admin ? Promise.resolve(null) : endpoints.site()), [admin]);
  const [params, setParams] = useSearchParams();
  const p = params.get("period");
  const period = PERIODS.some((o) => o.value === p) ? (p as RecapPeriod) : DEFAULT_PERIOD;
  const today = new Date();
  const from = params.get("from") || isoDay(addDays(today, -29));
  const to = params.get("to") || isoDay(today);
  const set = (patch: Record<string, string | null>) => setParams((q) => withParams(q, patch), { replace: true });
  const choose = (v: RecapPeriod) =>
    set(v === "custom" ? { period: v, from, to } : { period: v === DEFAULT_PERIOD ? null : v, from: null, to: null });
  const valid = period !== "custom" || (DAY.test(from) && DAY.test(to) && from <= to);

  if (!admin && site.loading) return null;
  if (!admin && site.data?.sections.recap === false) return <Private title="Recap" />;

  return (
    <div className="page recap">
      <AdminHead title="Recap" />
      <div className="recap-bar">
        <div className="recap-periods">
          <Segmented label="Period" value={period} onChange={choose} options={PERIODS} />
        </div>
        {period === "custom" && (
          <div className="recap-custom">
            <input type="date" className="input" aria-label="From" value={from} onChange={(e) => set({ from: e.target.value || null })} />
            <span className="faint" aria-hidden>–</span>
            <input type="date" className="input" aria-label="To" value={to} onChange={(e) => set({ to: e.target.value || null })} />
          </div>
        )}
      </div>
      {valid
        ? <RecapBody period={period} from={from} to={to} />
        : <p className="recap-error" role="alert">Pick a start date on or before the end date.</p>}
    </div>
  );
}

function RecapBody({ period, from, to }: { period: RecapPeriod; from: string; to: string }) {
  const custom = period === "custom";
  const q = useData(() => endpoints.recap(period, from, to), [period, custom ? from : "", custom ? to : ""]);
  if (!q.data) {
    if (q.loading) return null;
    return <div className="card"><div className="empty">Couldn't load the recap.</div></div>;
  }
  const r = q.data;
  return (
    <div className={q.loading ? "recap-body recap-stale" : "recap-body"}>
      <p className="recap-range muted num">
        {fmtRange(r.from, r.to)}{r.previous && <> · compared with {fmtRange(r.previous.from, r.previous.to)}</>}
      </p>
      {r.totals.plays === 0
        ? <div className="card"><div className="empty">No listens in this period.</div></div>
        : <div className="stack">{RECAP_SECTIONS.filter((s) => shown(s, r)).map((s) => <Section key={s} id={s} r={r} />)}</div>}
    </div>
  );
}

// Over all time every artist is a discovery, so that section has nothing to say.
const shown = (s: RecapSection, r: Recap) => !(s === "discoveries" && r.period === "all_time");

function Section({ id, r }: { id: RecapSection; r: Recap }) {
  switch (id) {
    case "totals": return <Totals r={r} />;
    case "top": return <TopLists r={r} />;
    case "patterns": return <Patterns r={r} />;
    case "discoveries": return <Discoveries r={r} />;
  }
}

function Tile({ title, end, children }: { title: string; end?: ReactNode; children: ReactNode }) {
  return (
    <section className="tile tile-auto">
      <div className="tile-title"><span>{title}</span>{end}</div>
      {children}
    </section>
  );
}

// ---------- Totals ----------

// Every stat has a label, a value and a line under it: the change against the
// previous period, or a detail.
function Totals({ r }: { r: Recap }) {
  const t = r.totals, p = r.previous_totals;
  const counts: [string, number, number | undefined][] = [
    ["Minutes", t.listened_ms / 60000, p ? p.listened_ms / 60000 : undefined],
    ["Plays", t.plays, p?.plays],
    ["Artists", t.distinct_artists, p?.distinct_artists],
    ["Tracks", t.distinct_tracks, p?.distinct_tracks],
  ];
  const s = r.longest_streak;
  return (
    <section className="tile tile-auto">
      <div className="recap-totals">
        {counts.map(([label, now, before]) => (
          <Stat key={label} label={label} value={fmtNum(now)} foot={before === undefined ? null : <Change now={now} before={before} />} />
        ))}
        {r.busiest_day && <Stat label="Busiest day" value={fmtShort(r.busiest_day.date)} foot={plays(r.busiest_day.plays)} />}
        {s && <Stat label="Longest streak" value={`${fmtNum(s.days)} ${s.days === 1 ? "day" : "days"}`}
          foot={s.days > 1 ? `${fmtShort(s.from)} – ${fmtShort(s.to)}` : fmtShort(s.from)} />}
      </div>
    </section>
  );
}

function Stat({ label, value, foot }: { label: string; value: string; foot: ReactNode }) {
  return (
    <div className="stat">
      <span className="stat-label">{label}</span>
      <span className="recap-big num">{value}</span>
      {foot !== null && <span className="recap-foot num">{foot}</span>}
    </div>
  );
}

// Change against the previous period, in whole percent.
function Change({ now, before }: { now: number; before: number }) {
  if (before < 1) return <>–</>;
  const pct = Math.round(((now - before) / before) * 100);
  const tone = pct > 0 ? "up" : pct < 0 ? "down" : "";
  return (
    <span className={`recap-change ${tone}`} title="Compared with the previous period">
      {pct > 0 ? "+" : pct < 0 ? "−" : "±"}{Math.abs(pct)}%
    </span>
  );
}

// ---------- Top lists ----------

const PATH: Record<TopKind, string> = { artists: "artist", albums: "album", tracks: "track" };

function TopLists({ r }: { r: Recap }) {
  return (
    <div className="recap-grid-3">
      <Tile title="Top artists"><Rows kind="artists" items={r.top.artists} /></Tile>
      <Tile title="Top tracks"><Rows kind="tracks" items={r.top.tracks} /></Tile>
      <Tile title="Top albums"><Rows kind="albums" items={r.top.albums} /></Tile>
    </div>
  );
}

function Rows({ kind, items, ranked = true }: { kind: TopKind; items: TopItem[]; ranked?: boolean }) {
  if (!items.length) return <div className="tile-empty">None</div>;
  const rk = ranks(items.map((i) => i.plays));
  return (
    <div className="list">
      {items.map((it, i) => {
        const body = (
          <>
            {ranked && <span className="list-rank num">{String(rk[i]).padStart(2, "0")}</span>}
            <Cover name={it.name} src={it.image} size={36} round={kind === "artists"} />
            <span className="list-main">
              <span className="list-title truncate">{it.name}</span>
              {it.artist && <span className="list-sub truncate">{it.artist}</span>}
            </span>
            <span className="list-end list-count num" aria-label={plays(it.plays)}>{fmtNum(it.plays)}</span>
          </>
        );
        return it.id
          ? <Link key={i} to={`/${PATH[kind]}/${it.id}`} className="list-row">{body}</Link>
          : <div key={i} className="list-row">{body}</div>;
      })}
    </div>
  );
}

// ---------- Patterns ----------

// Every day (or month) of the period, empty ones included, so gaps show.
function timeline(r: Recap): { daily: boolean; points: { label: string; plays: number }[] } {
  const start = parseDay(r.from), end = parseDay(r.to);
  const byDay = new Map(r.per_day.map((d) => [d.date, d.plays]));
  const days: { label: string; plays: number }[] = [];
  for (let d = start; d <= end; d = addDays(d, 1)) days.push({ label: isoDay(d), plays: byDay.get(isoDay(d)) ?? 0 });
  if (days.length <= DAILY_MAX) return { daily: true, points: days };
  const months: { label: string; plays: number }[] = [];
  for (const d of days) {
    const m = d.label.slice(0, 7);
    if (months.length && months[months.length - 1].label === m) months[months.length - 1].plays += d.plays;
    else months.push({ label: m, plays: d.plays });
  }
  return { daily: false, points: months };
}

function Patterns({ r }: { r: Recap }) {
  const { daily, points } = timeline(r);
  const unit = daily ? "day" : "month";
  const avg = points.length ? r.totals.plays / points.length : 0;
  const axis = (l: string) => daily ? fmtShort(l) : parseDay(l + "-01").toLocaleDateString(undefined, { month: "short", year: "numeric" });
  const mid = points[Math.floor((points.length - 1) / 2)];
  const hours = r.per_hour.map((n, h) => ({ label: String(h), plays: n }));
  const peak = r.per_hour.indexOf(Math.max(...r.per_hour));
  return (
    <div className="recap-grid-2">
      <Tile title={`Plays by ${unit}`} end={<span className="faint num">{fmtNum(avg)} a {unit} on average</span>}>
        <Chart points={points} />
        <Axis labels={[axis(points[0].label), axis(mid.label), axis(points[points.length - 1].label)]} />
      </Tile>
      <Tile title="Plays by hour" end={<span className="faint">Peak at {hourLabel(peak)}</span>}>
        <Chart points={hours} label={hourLabel} ariaLabel="Plays by hour" />
        <Axis labels={[hourLabel(0), hourLabel(12), hourLabel(23)]} />
      </Tile>
    </div>
  );
}

function Axis({ labels }: { labels: string[] }) {
  return <div className="recap-axis faint num" aria-hidden>{labels.map((l, i) => <span key={i}>{l}</span>)}</div>;
}

// ---------- Discoveries ----------

function Discoveries({ r }: { r: Recap }) {
  const d = r.discoveries;
  const count = `${fmtNum(d.artists)} ${d.artists === 1 ? "artist" : "artists"} · ${fmtNum(d.tracks)} ${d.tracks === 1 ? "track" : "tracks"}`;
  return (
    <Tile title="New discoveries" end={<span className="faint num">{count}</span>}>
      {!d.artists && !d.tracks ? <div className="tile-empty">Nothing new this time</div> : (
        <div className="recap-disc">
          <div><div className="recap-sub">Artists</div><Rows kind="artists" items={d.top_artists} ranked={false} /></div>
          <div><div className="recap-sub">Tracks</div><Rows kind="tracks" items={d.top_tracks} ranked={false} /></div>
        </div>
      )}
    </Tile>
  );
}
