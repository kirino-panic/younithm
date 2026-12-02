import { createContext, useContext, type ReactNode } from "react";
import { Link } from "react-router-dom";
import { BarChart3, CalendarDays, Clock, ListOrdered, Sparkles } from "lucide-react";
import type { Recap, TopItem, TopKind } from "../api";
import { fmtNum, rank } from "../format";
import { Cover } from "../ui";
import { Chart } from "../entities/Entities";
import { TILES, type Specs } from "../home/tiles";
import { newId, type BoardDoc, type TileDef, type TileType } from "../home/doc";

// The recap page's tiles. All of them read the one recap loaded for the
// period picked at the top of the page.

const Ctx = createContext<Recap | undefined>(undefined);
export const RecapData = Ctx.Provider;
const useRecap = () => useContext(Ctx);

// ---------- Dates (local days as YYYY-MM-DD) ----------

const pad = (n: number) => String(n).padStart(2, "0");
export const isoDay = (d: Date) => `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
export const parseDay = (s: string) => { const [y, m, d] = s.split("-").map(Number); return new Date(y, m - 1, d); };
export const addDays = (d: Date, n: number) => new Date(d.getFullYear(), d.getMonth(), d.getDate() + n);
const dayFmt = new Intl.DateTimeFormat(undefined, { year: "numeric", month: "short", day: "numeric" });
export const fmtRange = (from: string, to: string) => dayFmt.formatRange(parseDay(from), parseDay(to));
const fmtShort = (s: string) => parseDay(s).toLocaleDateString(undefined, { month: "short", day: "numeric" });
const hourLabel = (h: string | number) => new Date(2000, 0, 1, Number(h)).toLocaleTimeString(undefined, { hour: "numeric" });
const plays = (n: number) => `${fmtNum(n)} ${n === 1 ? "play" : "plays"}`;

// Charts show days up to this many, months beyond.
const DAILY_MAX = 62;

// ---------- Specs ----------

export const RECAP_METRICS: [string, string][] = [
  ["minutes", "Minutes"], ["plays", "Plays"], ["artists", "Artists"], ["tracks", "Tracks"], ["busiest", "Busiest day"], ["streak", "Longest streak"],
];
const KINDS = [{ value: "artists", label: "Artists" }, { value: "tracks", label: "Tracks" }, { value: "albums", label: "Albums" }];

export const RECAP_TILES: Specs = {
  recap_stats: {
    label: "Stats", icon: BarChart3,
    sizes: [{ label: "Wide", w: 12, h: 3 }, { label: "Medium", w: 6, h: 5 }, { label: "Small", w: 4, h: 5 }],
    resize: { minW: 3, minH: 3, maxW: 12, maxH: 8 },
    opts: { metrics: RECAP_METRICS.map(([k]) => k) }, options: [], mobile: "auto",
    render: (t) => <StatsTile t={t} />,
  },
  recap_top: {
    label: "Top list", icon: ListOrdered,
    sizes: [{ label: "Standard", w: 4, h: 12 }, { label: "Wide", w: 6, h: 12 }],
    opts: { kind: "artists" }, options: [{ key: "kind", label: "Show", choices: KINDS }], mobile: "grow",
    render: (t) => <TopTile kind={(t.opts.kind as TopKind) || "artists"} />,
  },
  recap_timeline: {
    label: "Plays over time", icon: CalendarDays,
    sizes: [{ label: "Medium", w: 6, h: 6 }, { label: "Wide", w: 12, h: 6 }, { label: "Small", w: 4, h: 6 }],
    resize: { minW: 4, minH: 4, maxW: 12, maxH: 10 }, opts: {}, options: [], mobile: 240,
    render: () => <TimelineTile />,
  },
  recap_hours: {
    label: "Plays by hour", icon: Clock,
    sizes: [{ label: "Medium", w: 6, h: 6 }, { label: "Wide", w: 12, h: 6 }, { label: "Small", w: 4, h: 6 }],
    resize: { minW: 4, minH: 4, maxW: 12, maxH: 10 }, opts: {}, options: [], mobile: 240,
    render: () => <HoursTile />,
  },
  recap_discoveries: {
    label: "Discoveries", icon: Sparkles,
    sizes: [{ label: "Wide", w: 12, h: 7 }, { label: "Medium", w: 6, h: 7 }],
    opts: { show: "both" },
    options: [{ key: "show", label: "Show", choices: [{ value: "both", label: "Both" }, { value: "artists", label: "Artists" }, { value: "tracks", label: "Tracks" }] }],
    mobile: "grow",
    render: (t) => <DiscoveriesTile show={String(t.opts.show || "both")} />,
  },
  text: TILES.text,
  divider: TILES.divider,
};

const at = (type: TileType, x: number, y: number, w: number, h: number, opts: Record<string, unknown> = {}): TileDef =>
  ({ id: newId(), type, x, y, w, h, opts });

// The layout until the owner changes it.
export const DEFAULT_RECAP: BoardDoc = {
  tiles: [
    at("recap_stats", 0, 0, 12, 3, { metrics: RECAP_METRICS.map(([k]) => k) }),
    at("recap_top", 0, 3, 4, 12, { kind: "artists" }),
    at("recap_top", 4, 3, 4, 12, { kind: "tracks" }),
    at("recap_top", 8, 3, 4, 12, { kind: "albums" }),
    at("recap_timeline", 0, 15, 6, 6),
    at("recap_hours", 6, 15, 6, 6),
    at("recap_discoveries", 0, 21, 12, 7, { show: "both" }),
  ],
};

// Over all time every artist is a discovery, so that tile has nothing to say.
export const shownFor = (r?: Recap) => (t: TileDef) => !(t.type === "recap_discoveries" && r?.period === "all_time");

// ---------- Tiles ----------

function Title({ children, end }: { children: ReactNode; end?: ReactNode }) {
  return <div className="tile-title"><span className="truncate">{children}</span>{end}</div>;
}

function StatsTile({ t }: { t: TileDef }) {
  const r = useRecap();
  const metrics = (t.opts.metrics as string[]) || [];
  if (!r) return null;
  const now = r.totals, before = r.previous_totals;
  const count = (label: string, n: number, p?: number) =>
    <Stat key={label} label={label} value={fmtNum(n)} foot={p === undefined ? null : <><Change now={n} before={p} /> <span className="faint">vs {vs}</span></>} />;
  const vs = prevName(r);
  const s = r.longest_streak;
  const stat = (k: string) => {
    switch (k) {
      case "minutes": return count("Minutes", now.listened_ms / 60000, before ? before.listened_ms / 60000 : undefined);
      case "plays": return count("Plays", now.plays, before?.plays);
      case "artists": return count("Artists", now.distinct_artists, before?.distinct_artists);
      case "tracks": return count("Tracks", now.distinct_tracks, before?.distinct_tracks);
      case "busiest": return r.busiest_day && <Stat key={k} label="Busiest day" value={fmtShort(r.busiest_day.date)} foot={plays(r.busiest_day.plays)} />;
      case "streak": return s && <Stat key={k} label="Longest streak" value={`${fmtNum(s.days)} ${s.days === 1 ? "day" : "days"}`}
        foot={s.days > 1 ? `${fmtShort(s.from)} – ${fmtShort(s.to)}` : fmtShort(s.from)} />;
    }
    return null;
  };
  return <div className="tile-body recap-totals">{RECAP_METRICS.filter(([k]) => metrics.includes(k)).map(([k]) => stat(k))}</div>;
}

// Every stat has a label, a value and a line under it: the change against the
// previous period, or a detail.
function Stat({ label, value, foot }: { label: string; value: string; foot: ReactNode }) {
  return (
    <div className="stat">
      <span className="recap-big num">{value}</span>
      <span className="stat-label">{label}</span>
      {foot !== null && <span className="recap-foot num">{foot}</span>}
    </div>
  );
}

// A short name for the period a recap is compared with: "Oct", "2025", or
// "week before" and "before" where a name would be long.
function prevName(r: Recap) {
  const p = r.previous;
  if (!p) return "";
  switch (r.period) {
    case "month": case "last_month": return parseDay(p.from).toLocaleDateString(undefined, { month: "short" });
    case "year": case "last_year": case "this_year": return p.from.slice(0, 4);
    case "week": case "last_week": return "week before";
  }
  return "before";
}

// Change against the previous period, in whole percent.
function Change({ now, before }: { now: number; before: number }) {
  if (before < 1) return <>–</>;
  const pct = Math.round(((now - before) / before) * 100);
  const tone = pct > 0 ? "up" : pct < 0 ? "down" : "";
  return (
    <span className={`recap-change ${tone}`}>
      {pct > 0 ? "+" : pct < 0 ? "−" : "±"}{Math.abs(pct)}%
    </span>
  );
}

const PATH: Record<TopKind, string> = { artists: "artist", albums: "album", tracks: "track" };
const TOP_TITLE: Record<TopKind, string> = { artists: "Top artists", tracks: "Top tracks", albums: "Top albums" };

function TopTile({ kind }: { kind: TopKind }) {
  const r = useRecap();
  return (
    <>
      <Title>{TOP_TITLE[kind]}</Title>
      {r && <Rows kind={kind} items={r.top[kind].slice(0, 10)} />}
    </>
  );
}

function Rows({ kind, items, ranked = true }: { kind: TopKind; items: TopItem[]; ranked?: boolean }) {
  if (!items.length) return <div className="tile-empty">No listens yet</div>;
  return (
    <div className="tile-body list">
      {items.map((it, i) => {
        const body = (
          <>
            {ranked && <span className="list-rank num">{rank(i)}</span>}
            <Cover name={it.name} src={it.image} size={36} round={kind === "artists"} />
            <span className="list-main">
              <span className="list-title truncate">{it.name}</span>
              {it.artist && <span className="list-sub truncate">{it.artist}</span>}
            </span>
            <span className="list-end num" aria-label={plays(it.plays)}>{fmtNum(it.plays)}</span>
          </>
        );
        return it.id
          ? <Link key={i} to={`/${PATH[kind]}/${it.id}`} className="list-row">{body}</Link>
          : <div key={i} className="list-row">{body}</div>;
      })}
    </div>
  );
}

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

function TimelineTile() {
  const r = useRecap();
  if (!r) return <Title>Plays over time</Title>;
  const { daily, points } = timeline(r);
  const unit = daily ? "day" : "month";
  const avg = points.length ? r.totals.plays / points.length : 0;
  const axis = (l: string) => daily ? fmtShort(l) : parseDay(l + "-01").toLocaleDateString(undefined, { month: "short", year: "numeric" });
  const mid = points[Math.floor((points.length - 1) / 2)];
  return (
    <>
      <Title end={<span className="faint num">{fmtNum(avg)} a {unit} on average</span>}>Plays by {unit}</Title>
      <Chart points={points} />
      <Axis labels={[axis(points[0].label), axis(mid.label), axis(points[points.length - 1].label)]} />
    </>
  );
}

function HoursTile() {
  const r = useRecap();
  if (!r) return <Title>Plays by hour</Title>;
  const hours = r.per_hour.map((n, h) => ({ label: String(h), plays: n }));
  const peak = r.per_hour.indexOf(Math.max(...r.per_hour));
  return (
    <>
      <Title end={<span className="faint">Peak at {hourLabel(peak)}</span>}>Plays by hour</Title>
      <Chart points={hours} label={hourLabel} ariaLabel="Plays by hour" />
      <Axis labels={[hourLabel(0), hourLabel(12), hourLabel(23)]} />
    </>
  );
}

function Axis({ labels }: { labels: string[] }) {
  return <div className="recap-axis faint num" aria-hidden>{labels.map((l, i) => <span key={i}>{l}</span>)}</div>;
}

function DiscoveriesTile({ show }: { show: string }) {
  const r = useRecap();
  if (!r) return <Title>New discoveries</Title>;
  const d = r.discoveries;
  if (r.period === "all_time") return <><Title>New discoveries</Title><div className="tile-empty">Not shown for all time</div></>;
  const count = `${fmtNum(d.artists)} ${d.artists === 1 ? "artist" : "artists"} · ${fmtNum(d.tracks)} ${d.tracks === 1 ? "track" : "tracks"}`;
  const artists = show !== "tracks", tracks = show !== "artists";
  return (
    <>
      <Title end={<span className="faint num">{count}</span>}>New discoveries</Title>
      {!d.artists && !d.tracks ? <div className="tile-empty">Nothing new this time</div> : (
        <div className="tile-body recap-disc">
          {artists && <div>{tracks && <div className="recap-sub">Artists</div>}<Rows kind="artists" items={d.top_artists} ranked={false} /></div>}
          {tracks && <div>{artists && <div className="recap-sub">Tracks</div>}<Rows kind="tracks" items={d.top_tracks} ranked={false} /></div>}
        </div>
      )}
    </>
  );
}
