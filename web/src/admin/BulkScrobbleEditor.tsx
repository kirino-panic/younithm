import { useCallback, useState } from "react";
import { ApiError, endpoints, type BulkSet } from "../api";
import { Autocomplete, Sheet, useToast } from "../ui";

type Pick = { id: number; name: string } | null;
type Album = { kind: "keep" } | { kind: "none" } | { kind: "existing"; id: number; name: string };

const UNITS = [["60", "minutes"], ["3600", "hours"], ["86400", "days"]] as const;

// Edits the selected scrobbles as one change, so one Undo restores them all.
// "album" shows only the album, for Move to album.
export function BulkScrobbleEditor({ ids, only, onClose, onSaved }: { ids: number[]; only?: "album"; onClose: () => void; onSaved: () => void }) {
  const toast = useToast();
  const [track, setTrack] = useState<Pick>(null);
  const [album, setAlbum] = useState<Album>({ kind: "keep" });
  const [shift, setShift] = useState("");
  const [unit, setUnit] = useState("60");
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");

  const searchTracks = useCallback((q: string) => endpoints.search("recording", q).then((r) => r.items), []);
  const searchAlbums = useCallback((q: string) => endpoints.search("release", q).then((r) => r.items), []);

  const n = Number(shift);
  const shiftValid = shift.trim() === "" || (Number.isInteger(n) && n !== 0);
  const set: BulkSet = {};
  if (track) set.recording_id = track.id;
  if (album.kind === "none") set.release_id = null;
  if (album.kind === "existing") { set.release_id = album.id; set.link_release = true; }
  if (shift.trim() !== "" && shiftValid) set.shift_seconds = n * Number(unit);
  const changed = Object.keys(set).length > 0;
  const count = ids.length === 1 ? "1 scrobble" : `${ids.length} scrobbles`;

  const save = async () => {
    setBusy(true); setErr("");
    try {
      const pv = await endpoints.bulkPreview(ids, set);
      if (!pv.would_change) { onClose(); toast({ text: "Nothing to change" }); return; }
      const r = await endpoints.bulkApply(ids, set, pv.matched);
      onSaved(); onClose();
      const done = pv.would_change === 1 ? "1 scrobble updated" : `${pv.would_change} scrobbles updated`;
      toast({ text: done, action: { label: "Undo", run: () => endpoints.undo(r.edit_id).then(onSaved).catch(() => toast({ text: "Couldn't undo." })) } });
    } catch (e) {
      setErr(e instanceof ApiError && e.message ? e.message : "Couldn't save.");
      setBusy(false);
    }
  };

  return (
    <Sheet wide title={only === "album" ? `Move ${count} to album` : `Edit ${count}`} onClose={onClose}
      footer={<><button className="btn" onClick={onClose}>Cancel</button><button className="btn btn-primary" disabled={busy || !changed || !shiftValid} onClick={save}>Save</button></>}>
      {!only && (
        <section>
          <div className="section-label">Track</div>
          <div className="vlist" style={{ gap: 6 }}>
            <div className="edit-row">
              <span className="grow truncate">{track ? track.name : <span className="faint">Unchanged</span>}</span>
              {track && <button className="btn btn-plain" onClick={() => setTrack(null)}>Reset</button>}
            </div>
            <Autocomplete label="Re-link to a track" placeholder="Search for a track" search={searchTracks}
              onPick={(v) => v.id && setTrack({ id: v.id, name: v.name })} />
            {track && album.kind === "keep" && <p className="faint" style={{ fontSize: 12 }}>Each album is kept only if the track is on it.</p>}
          </div>
        </section>
      )}

      <section>
        <div className="section-label">Album</div>
        <div className="vlist" style={{ gap: 6 }}>
          <div className="edit-row">
            <span className="grow truncate">
              {album.kind === "existing" ? album.name : album.kind === "none" ? "No album" : <span className="faint">Unchanged</span>}
            </span>
            {album.kind !== "keep" && <button className="btn btn-plain" onClick={() => setAlbum({ kind: "keep" })}>Reset</button>}
            {album.kind !== "none" && <button className="btn btn-plain" onClick={() => setAlbum({ kind: "none" })}>Remove</button>}
          </div>
          <Autocomplete autoFocus={only === "album"} label="Change album" placeholder="Search for an album" search={searchAlbums}
            onPick={(v) => v.id && setAlbum({ kind: "existing", id: v.id, name: v.name })} />
          {album.kind === "existing" && <p className="faint" style={{ fontSize: 12 }}>Tracks not on it yet are added to it.</p>}
        </div>
      </section>

      {!only && (
        <section>
          <div className="section-label">Shift played time</div>
          <div className="edit-row" style={{ gap: 8 }}>
            <input className="input num" style={{ width: 96 }} inputMode="numeric" aria-label="Shift by" placeholder="0"
              value={shift} onChange={(e) => setShift(e.target.value)} />
            <select className="input" style={{ width: "auto" }} aria-label="Unit" value={unit} onChange={(e) => setUnit(e.target.value)}>
              {UNITS.map(([v, l]) => <option key={v} value={v}>{l}</option>)}
            </select>
            <span className="faint" style={{ fontSize: 12 }}>Negative moves earlier.</span>
          </div>
        </section>
      )}

      {err && <p role="alert" style={{ color: "var(--danger)", fontSize: 13 }}>{err}</p>}
    </Sheet>
  );
}
