import { usePage } from "./PageContext";
import { statsCap, TILES } from "./tiles";
import { defaultGreeting, renderGreeting, type TileDef } from "./doc";
import { Board, type BoardLens } from "./Board";
import { useData } from "../ui";
import { endpoints } from "../api";
import { useSession } from "../session";

// The home board is the page document's top level.
const HOME: BoardLens = { get: (d) => d, set: (d, b) => ({ ...d, ...b }) };

export function HomePage() {
  return <Board specs={TILES} lens={HOME} header={<Greeting />} more={moreOptions} scope="home" />;
}

const ALL_METRICS = [["plays", "Plays"], ["minutes", "Minutes"], ["tracks", "Tracks"], ["artists", "Artists"], ["days", "Days active"], ["avg", "Avg. daily"]];

function moreOptions(t: TileDef, setOpt: (k: string, v: unknown) => void) {
  if (t.type === "stats") {
    const cur = (t.opts.metrics as string[]) || [];
    const cap = statsCap(t);
    return (
      <div className="popover-block" style={{ display: "grid", gridTemplateColumns: "1fr 1fr", gap: 6, fontSize: 13 }}>
        {ALL_METRICS.map(([k, l]) => (
          <label key={k} style={{ display: "flex", gap: 6, alignItems: "center" }}>
            <input type="checkbox" checked={cur.includes(k)} disabled={!cur.includes(k) && cur.length >= cap} onChange={(e) => setOpt("metrics", e.target.checked ? [...cur, k] : cur.filter((x) => x !== k))} />{l}
          </label>
        ))}
      </div>
    );
  }
  return textOptions(t, setOpt);
}

// Separator and text tiles, offered on every board.
export function textOptions(t: TileDef, setOpt: (k: string, v: unknown) => void) {
  if (t.type === "divider") {
    return <div className="popover-block"><input className="input" placeholder="Label (optional)" maxLength={60} value={String(t.opts.label || "")} onChange={(e) => setOpt("label", e.target.value)} /></div>;
  }
  if (t.type === "text") {
    return <div className="popover-block"><textarea className="textarea" rows={3} value={String(t.opts.text || "")} onChange={(e) => setOpt("text", e.target.value)} style={{ fontFamily: "var(--font)" }} /></div>;
  }
  return null;
}

function Greeting() {
  const { doc } = usePage();
  const { me, admin } = useSession();
  const profile = useData(() => endpoints.profile(), []);
  const g = { ...defaultGreeting, ...doc.greeting };
  if (!g.show) return null;
  const name = profile.data?.display_name || "";
  const text = admin ? renderGreeting(g.owner, name || me?.username || "") : renderGreeting(g.visitor, name || "Someone");
  if (!text) return null;
  return <h1 className="greeting">{text}</h1>;
}
