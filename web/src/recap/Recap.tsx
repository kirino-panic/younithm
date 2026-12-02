import { useRef, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { Share } from "lucide-react";
import { endpoints } from "../api";
import { useSession } from "../session";
import { useData, useTitle } from "../ui";
import { Private, withParams } from "../library/Library";
import { usePage } from "../home/PageContext";
import { Board, type BoardLens } from "../home/Board";
import { textOptions } from "../home/Home";
import { DEFAULT_RECAP, isoDay, parseDay, RECAP_METRICS, RECAP_TILES, RecapData, shownFor } from "./tiles";
import type { TileDef } from "../home/doc";
import { ShareSheet } from "./ShareSheet";
import { pickParams, PeriodPicker, readPick } from "./PeriodPicker";

// The recap board sits under "recap" in the page document; until it is
// changed, the default layout stands in.
const RECAP: BoardLens = { get: (d) => d.recap ?? DEFAULT_RECAP, set: (d, b) => ({ ...d, recap: b }) };

export function RecapPage() {
  const { admin } = useSession();
  const page = usePage();
  const site = useData(() => (admin ? Promise.resolve(null) : endpoints.site()), [admin]);
  const [params, setParams] = useSearchParams();
  const today = new Date();
  const pick = readPick(params, today);
  const key = "at" in pick ? isoDay(pick.at) : pick.tab === "custom" ? `${pick.from}|${pick.to}` : "";
  const q = useData(() => endpoints.recap(pick.tab, "at" in pick ? isoDay(pick.at) : pick.tab === "custom" ? pick.from : "", pick.tab === "custom" ? pick.to : ""),
    [pick.tab, key]);
  // The first listen bounds the picker; keep it while the next period loads.
  const firstRef = useRef<string>();
  if (q.data?.first) firstRef.current = q.data.first;
  const first = parseDay(firstRef.current || isoDay(today));
  const [sharing, setSharing] = useState(false);
  useTitle("Flashback");

  if (!admin && site.loading) return null;
  if (!admin && site.data?.sections.recap === false) return <Private title="Flashback" />;

  const r = q.data;
  const canShare = !!r && r.totals.plays > 0 && !page.editing;
  // Title with Share under it on the left, the period on the right; phones stack them.
  const header = (
    <div className="recap-head">
      <div className="recap-side">
        <h1>Flashback</h1>
        {canShare && <button className="btn" onClick={() => setSharing(true)}><Share size={16} />Share</button>}
      </div>
      {sharing && r && <ShareSheet r={r} onClose={() => setSharing(false)} />}
      <PeriodPicker value={pick} first={first} today={today} range={r ? { from: r.from, to: r.to } : undefined}
        onPick={(p) => setParams((cur) => withParams(cur, pickParams(p, today)), { replace: true })} />
    </div>
  );

  // Outside editing, a period with nothing to show gets one message instead of empty tiles.
  const blank = q.error && !r ? "Couldn't load the recap." : r && r.totals.plays === 0 ? "No listens in this period." : null;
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
