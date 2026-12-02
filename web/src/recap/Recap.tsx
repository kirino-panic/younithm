import { useState } from "react";
import { useSearchParams } from "react-router-dom";
import { Share } from "lucide-react";
import { endpoints, type RecapPeriod } from "../api";
import { useSession } from "../session";
import { Segmented, useData, useTitle } from "../ui";
import { Private, withParams } from "../library/Library";
import { usePage } from "../home/PageContext";
import { Board, useNarrow, type BoardLens } from "../home/Board";
import { textOptions } from "../home/Home";
import { addDays, DEFAULT_RECAP, fmtRange, isoDay, RECAP_METRICS, RECAP_TILES, RecapData, shownFor } from "./tiles";
import type { TileDef } from "../home/doc";
import { ShareSheet } from "./ShareSheet";

const PERIODS: { value: RecapPeriod; label: string }[] = [
  { value: "last_week", label: "Last week" },
  { value: "last_month", label: "Last month" },
  { value: "last_year", label: "Last year" },
  { value: "this_year", label: "This year" },
  { value: "all_time", label: "All time" },
  { value: "custom", label: "Custom" },
];
const DEFAULT_PERIOD: RecapPeriod = "last_month";
const DAY = /^\d{4}-\d{2}-\d{2}$/;

// The recap board sits under "recap" in the page document; until it is
// changed, the default layout stands in.
const RECAP: BoardLens = { get: (d) => d.recap ?? DEFAULT_RECAP, set: (d, b) => ({ ...d, recap: b }) };

export function RecapPage() {
  const { admin } = useSession();
  const page = usePage();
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
  const custom = period === "custom";
  const q = useData(() => (valid ? endpoints.recap(period, from, to) : Promise.resolve(undefined)),
    [period, valid, custom ? from : "", custom ? to : ""]);
  const [sharing, setSharing] = useState(false);
  const narrow = useNarrow();
  useTitle("Recap");

  if (!admin && site.loading) return null;
  if (!admin && site.data?.sections.recap === false) return <Private title="Recap" />;

  const r = q.data;
  const canShare = !!r && valid && r.totals.plays > 0 && !page.editing;
  const dates = (
    <div className="recap-custom">
      <input type="date" className="input" aria-label="From" value={from} onChange={(e) => set({ from: e.target.value || null })} />
      <span className="faint" aria-hidden>–</span>
      <input type="date" className="input" aria-label="To" value={to} onChange={(e) => set({ to: e.target.value || null })} />
    </div>
  );
  // Title with Share under it on the left; the period, any custom dates and
  // the range they cover on the right. Phones stack the two.
  const header = (
    <div className="recap-head">
      <div className="recap-side">
        <h1>Recap</h1>
        {canShare && <button className="btn" onClick={() => setSharing(true)}><Share size={16} />Share</button>}
      </div>
      {sharing && r && <ShareSheet r={r} onClose={() => setSharing(false)} />}
      <div className="recap-controls">
        {/* Six periods don't fit across a phone, so there they're a menu. */}
        {narrow ? (
          <select className="select recap-select" aria-label="Period" value={period} onChange={(e) => choose(e.target.value as RecapPeriod)}>
            {PERIODS.map((o) => <option key={o.value} value={o.value}>{o.label}</option>)}
          </select>
        ) : <Segmented label="Period" value={period} onChange={choose} options={PERIODS} />}
        {custom && dates}
        {!valid ? <p className="recap-error" role="alert">Pick a start date on or before the end date.</p>
          : r && <p className="lib-count faint num">
            {fmtRange(r.from, r.to)}{r.previous && <> · compared with {fmtRange(r.previous.from, r.previous.to)}</>}
          </p>}
      </div>
    </div>
  );

  // Outside editing, a period with nothing to show gets one message instead of empty tiles.
  const blank = !valid ? "" : q.error && !r ? "Couldn't load the recap." : r && r.totals.plays === 0 ? "No listens in this period." : null;
  if (blank !== null && !page.editing) {
    return (
      <div className="page recap">
        {header}
        {blank && <div className="card"><div className="empty">{blank}</div></div>}
      </div>
    );
  }

  return (
    <RecapData value={r}>
      <Board specs={RECAP_TILES} lens={RECAP} header={header} more={moreOptions} show={shownFor(r)} scope="recap"
        className={`recap${q.loading && r ? " recap-stale" : ""}`} />
    </RecapData>
  );
}

function moreOptions(t: TileDef, setOpt: (k: string, v: unknown) => void) {
  if (t.type !== "recap_stats") return textOptions(t, setOpt);
  const cur = (t.opts.metrics as string[]) || [];
  return (
    <div className="popover-block" style={{ display: "grid", gridTemplateColumns: "1fr 1fr", gap: 6, fontSize: 13 }}>
      {RECAP_METRICS.map(([k, l]) => (
        <label key={k} style={{ display: "flex", gap: 6, alignItems: "center" }}>
          <input type="checkbox" checked={cur.includes(k)} onChange={(e) => setOpt("metrics", e.target.checked ? [...cur, k] : cur.filter((x) => x !== k))} />{l}
        </label>
      ))}
    </div>
  );
}
