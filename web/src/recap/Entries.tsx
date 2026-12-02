// Leaving entries out of share images. Nothing is saved: the choice lasts as
// long as the share sheet, and the page itself doesn't change.

import { Plus, X } from "lucide-react";
import type { Recap, TopItem, TopKind } from "../api";
import { Cover } from "../ui";
import type { Variant } from "./cards";
import type { GridOpts } from "./grid";

const TITLE: Record<TopKind, string> = { artists: "Artists", tracks: "Tracks", albums: "Albums" };

// The lists an image draws from, and how many entries of each it shows.
export type Lists = [TopKind, number][];

export function cardLists(v: Variant): Lists {
  switch (v) {
    case "overview": return [["artists", 5], ["tracks", 5], ["albums", 1]];
    case "artist": return [["artists", 10]];
    case "tracks": return [["tracks", 10]];
    case "albums": return [["albums", 10]];
  }
}

export const gridLists = (g: GridOpts): Lists => [[g.kind, g.size * g.size]];

const entry = (kind: TopKind, it: TopItem) => JSON.stringify([kind, it.id, it.name, it.artist]);

// The recap without the entries left out; those behind them move up.
export function leaveOut(r: Recap, out: ReadonlySet<string>): Recap {
  const keep = (kind: TopKind) => r.top[kind].filter((it) => !out.has(entry(kind, it)));
  return { ...r, top: { ...r.top, artists: keep("artists"), tracks: keep("tracks"), albums: keep("albums") } };
}

export function Entries({ r, lists, out, onChange, onDone }: {
  r: Recap; lists: Lists; out: ReadonlySet<string>; onChange: (out: ReadonlySet<string>) => void; onDone: () => void;
}) {
  const shown = leaveOut(r, out);
  const toggle = (k: string) => {
    const next = new Set(out);
    if (!next.delete(k)) next.add(k);
    onChange(next);
  };
  const row = (kind: TopKind, it: TopItem, removed: boolean) => {
    const k = entry(kind, it);
    return (
      <li key={k} className={`share-entry${removed ? " share-entry-out" : ""}`}>
        <Cover name={it.name} src={it.image} size={28} round={kind === "artists"} />
        <span className="list-main">
          <span className="list-title truncate">{it.name}</span>
          {it.artist && <span className="list-sub truncate">{it.artist}</span>}
        </span>
        <button type="button" className="btn btn-plain btn-icon" onClick={() => toggle(k)}
          aria-label={`${removed ? "Add back" : "Remove"} ${it.name}`} title={removed ? "Add back" : "Remove"}>
          {removed ? <Plus size={16} /> : <X size={16} />}
        </button>
      </li>
    );
  };
  return (
    <div className="share-entries">
      <div className="share-entries-head">
        <h4>Entries</h4>
        {out.size > 0 && <button type="button" className="btn btn-plain" onClick={() => onChange(new Set())}>Reset</button>}
        <button type="button" className="btn" onClick={onDone}>Done</button>
      </div>
      <div className="share-entries-list">
        {lists.map(([kind, n]) => {
          const removed = r.top[kind].filter((it) => out.has(entry(kind, it)));
          if (!r.top[kind].length) return null;
          return (
            <section key={kind}>
              <h4 className="recap-sub">{TITLE[kind]}</h4>
              <ul>{shown.top[kind].slice(0, n).map((it) => row(kind, it, false))}</ul>
              {removed.length > 0 && (
                <>
                  <h4 className="recap-sub">Removed</h4>
                  <ul>{removed.map((it) => row(kind, it, true))}</ul>
                </>
              )}
            </section>
          );
        })}
      </div>
    </div>
  );
}
