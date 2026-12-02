import { useCallback, useEffect, useRef, useState } from "react";
import { ExternalLink } from "lucide-react";
import { useSearchParams } from "react-router-dom";
import { ApiError, endpoints, type EquivalentItem, type MergePair, type PairSide, type ReviewItem } from "../api";
import { fmtDuration, fmtNum } from "../format";
import { Badge, Cover, Group, Segmented, useToast } from "../ui";
import { AdminHead, useQueue } from "./AdminLayout";

const PROVIDER: Record<string, string> = { musicbrainz: "MusicBrainz", spotify: "Spotify", apple: "Apple Music" };
const METHOD: Record<string, string> = { isrc: "ISRC", lookup: "Lookup", name: "Name", fuzzy: "Fuzzy", url_rel: "URL", mapping: "Mapping", submitted_id: "Submitted id", submitted_mbid: "Submitted id", manual: "Manual" };

function providerURL(p: string, id: string) {
  if (p === "musicbrainz") return `https://musicbrainz.org/recording/${id}`;
  if (p === "spotify") return `https://open.spotify.com/track/${id}`;
  if (p === "apple") return `https://music.apple.com/song/${id}`;
  return "";
}

type Tab = "duplicates" | "matches" | "apple";
const TABS: Tab[] = ["apple", "duplicates", "matches"];
const TAB_LABEL: Record<Tab, string> = { duplicates: "Duplicates", matches: "Matches", apple: "Apple Music" };

export function Review() {
  const toast = useToast();
  const [params, setParams] = useSearchParams();
  const { queue, reloadQueue } = useQueue();
  const [items, setItems] = useState<ReviewItem[] | null>(null);
  const [next, setNext] = useState<number | null>(null);
  const [pairs, setPairs] = useState<MergePair[] | null>(null);
  const [pairsNext, setPairsNext] = useState<number | null>(null);
  const [equivalents, setEquivalents] = useState<EquivalentItem[] | null>(null);

  // Counts changes to the pairs, so a slow refetch can't overwrite a newer one.
  const pairsSeq = useRef(0);
  const pairsNextRef = useRef(pairsNext);
  pairsNextRef.current = pairsNext;

  const load = useCallback(async () => {
    pairsSeq.current++;
    const [r, eq, p] = await Promise.all([endpoints.review().catch(() => null), endpoints.equivalents().catch(() => null), endpoints.mergePairs().catch(() => null)]);
    if (r) { setItems(r.items); setNext(r.next_after_id); }
    if (eq) setEquivalents(eq.items);
    if (p) { setPairs(p.items); setPairsNext(p.next_after_id); }
  }, []);
  useEffect(() => { load(); }, [load]);

  // New guesses arrive while matching runs; pick them up when the count moves.
  const pending = queue.review_pending || 0;
  const guesses = pending - (queue.equivalents_pending || 0);
  useEffect(() => { if (items && guesses > items.length && !next) load(); }, [guesses]); // eslint-disable-line react-hooks/exhaustive-deps
  const pairsPending = queue.pairs_pending || 0;
  useEffect(() => { if (pairs && pairsPending > pairs.length && !pairsNext) load(); }, [pairsPending]); // eslint-disable-line react-hooks/exhaustive-deps

  const morePairs = async () => {
    if (!pairsNext) return;
    const r = await endpoints.mergePairs(pairsNext);
    setPairs((cur) => [...(cur || []), ...r.items.filter((p) => !cur?.some((x) => x.id === p.id))]);
    setPairsNext(r.next_after_id);
  };

  // Refetches the pages shown. A merge changes other pairs too: those naming
  // the entry merged away go, and those naming the kept one have new details.
  const refreshPairs = useCallback(async () => {
    const seq = ++pairsSeq.current;
    const end = pairsNextRef.current ?? Infinity;
    const all: MergePair[] = [];
    let after: number | null = 0;
    do {
      const r: Awaited<ReturnType<typeof endpoints.mergePairs>> = await endpoints.mergePairs(after);
      all.push(...r.items);
      after = r.next_after_id;
    } while (after !== null && after < end);
    if (seq !== pairsSeq.current) return;
    setPairs(all);
    setPairsNext(after);
  }, []);

  const shift = useShiftHeld();

  // Merge or keep apart, with an undo that brings the pair back. A merge
  // keeps the top entry (a), or the one below it when asked.
  const decidePair = useCallback(async (p: MergePair, merge: boolean, below = false) => {
    try {
      const [from, into] = below ? [p.a.id, p.b.id] : [p.b.id, p.a.id];
      const res = merge
        ? await endpoints.merge(p.kind, from, into)
        : await endpoints.keepApart(p.kind, p.a.id, p.b.id);
      // Drop the cards this settles now; the refetch brings the rest up to date.
      pairsSeq.current++;
      const gone = merge ? from : null;
      setPairs((cur) => cur?.filter((x) => x.id !== p.id && !(x.kind === p.kind && (x.a.id === gone || x.b.id === gone))) || null);
      if (gone !== null && p.kind === "recording") {
        setItems((cur) => cur?.filter((i) => i.recording_id !== gone) || null);
        setEquivalents((cur) => cur?.filter((i) => i.recording_id !== gone) || null);
      }
      reloadQueue();
      refreshPairs().catch(() => {});
      toast({
        text: merge ? "Merged" : "Kept apart",
        action: {
          label: "Undo",
          run: () => endpoints.undo(res.edit_id).then(() => { load(); reloadQueue(); })
            .catch((e) => toast({ text: e instanceof ApiError ? e.message : "Couldn't undo." })),
        },
      });
    } catch (e) {
      toast({ text: e instanceof ApiError ? e.message : "That didn't work. Try again." });
      // Matching also merges tracks while this page is open.
      refreshPairs().catch(() => {});
    }
  }, [toast, reloadQueue, load, refreshPairs]);

  const more = async () => {
    if (!next) return;
    const r = await endpoints.review(next);
    setItems((cur) => [...(cur || []), ...r.items]);
    setNext(r.next_after_id);
  };

  const act = useCallback(async (id: number, fn: () => Promise<unknown>, msg: string) => {
    try {
      await fn();
      setItems((cur) => cur?.filter((i) => i.recording_id !== id) || null);
      toast({ text: msg });
      reloadQueue();
    } catch (e) {
      toast({ text: e instanceof ApiError ? e.message : "That didn't work. Try again." });
      throw e;
    }
  }, [toast, reloadQueue]);

  const decide = useCallback(async (e: EquivalentItem, fn: () => Promise<unknown>, msg: string) => {
    try {
      await fn();
      setEquivalents((cur) => cur?.filter((i) => !(i.recording_id === e.recording_id && i.song.id === e.song.id)) || null);
      toast({ text: msg });
      reloadQueue();
    } catch (err) {
      toast({ text: err instanceof ApiError ? err.message : "That didn't work. Try again." });
    }
  }, [toast, reloadQueue]);

  if (items === null || equivalents === null || pairs === null) return <AdminHead title="Review" />;
  const counts: Record<Tab, number> = {
    duplicates: Math.max(pairsPending, pairs.length),
    matches: Math.max(guesses, items.length),
    // Zero unless Apple Music is connected (the server checks its keys).
    apple: queue.equivalents_pending || 0,
  };
  // Apple Music shows only while it has retired ids to check.
  const shown = TABS.filter((t) => t !== "apple" || counts.apple > 0);
  // No tab chosen: open the first one with something in it.
  const asked = params.get("tab") as Tab | null;
  const tab: Tab = asked && shown.includes(asked) ? asked : shown.find((t) => counts[t] > 0) || "duplicates";
  const empty = <Group><div className="row-setting muted">All caught up.</div></Group>;
  return (
    <>
      <AdminHead title="Review" />
      <div style={{ marginBottom: 16 }}>
        <Segmented full label="Review section" value={tab} onChange={(v) => setParams({ tab: v }, { replace: true })}
          options={shown.map((t) => ({ value: t, label: <>{TAB_LABEL[t]}{counts[t] > 0 && <span className="num muted"> {fmtNum(counts[t])}</span>}</> }))} />
      </div>
      {tab === "duplicates" && (!pairs.length ? empty : (
        <div className="groups">
          {pairs.map((p) => <PairCard key={p.id} pair={p} shift={shift} decide={decidePair} />)}
          {pairsNext && <button className="btn" style={{ justifySelf: "center" }} onClick={morePairs}>Show more</button>}
        </div>
      ))}
      {tab === "matches" && (!items.length ? empty : (
        <div className="groups">
          {items.map((item) => <ReviewCard key={item.recording_id} item={item} act={act} />)}
          {next && <button className="btn" style={{ justifySelf: "center" }} onClick={more}>Show more</button>}
        </div>
      ))}
      {tab === "apple" && (!equivalents.length || !counts.apple ? empty : (
        <div className="groups">
          <div className="muted" style={{ display: "grid", gap: 8, fontSize: "var(--t-footnote)" }}>
            <p style={{ margin: 0 }}>Some tracks in your Apple Music history are linked to catalog IDs that Apple has retired. Apple Music occasionally retires IDs and replaces them with new ones. This often happens when a track is re-issued (e.g. remastered or rereleased), or labels or distributors change.</p>
            <p style={{ margin: 0 }}>Apple Music's catalog is telling Younithm that some of your tracks may match newer recordings or releases. Verify that Apple is correct - it is sometimes wrong.</p>
          </div>
          {equivalents.map((e) => <EquivalentCard key={`${e.recording_id}-${e.song.id}`} item={e} decide={decide} />)}
        </div>
      ))}
    </>
  );
}

function useShiftHeld() {
  const [held, setHeld] = useState(false);
  useEffect(() => {
    const key = (e: KeyboardEvent) => setHeld(e.shiftKey);
    // A release outside the window sends no keyup.
    const blur = () => setHeld(false);
    window.addEventListener("keydown", key);
    window.addEventListener("keyup", key);
    window.addEventListener("blur", blur);
    return () => {
      window.removeEventListener("keydown", key);
      window.removeEventListener("keyup", key);
      window.removeEventListener("blur", blur);
    };
  }, []);
  return held;
}

// Two tracks that may be one song, each with its albums, length and plays;
// or two albums that may be one, each with its artists, date and tracks.
function PairCard({ pair, shift, decide }: { pair: MergePair; shift: boolean; decide: (p: MergePair, merge: boolean, below?: boolean) => Promise<void> }) {
  const Row = pair.kind === "release" ? AlbumRow : PairRow;
  return (
    <Group>
      <Row side={pair.a} />
      <Row side={pair.b} />
      <Actions>
        <button className="btn" onClick={() => decide(pair, false)}>Keep apart</button>
        {/* Wide enough for either label, so Keep apart doesn't move. */}
        <button className="btn btn-primary" style={{ minWidth: 120, justifyContent: "center" }}
          onClick={(e) => decide(pair, true, e.shiftKey)}>{shift ? "Merge below" : "Merge"}</button>
      </Actions>
    </Group>
  );
}

type Decide = (e: EquivalentItem, fn: () => Promise<unknown>, msg: string) => Promise<void>;

// A song Apple now lists in place of the one played: the export's id was
// retired, and nothing in the catalogue says whether the replacement is the
// same recording, so the person decides. Laid out as Matches is: the track,
// then the replacement with what differs marked.
function EquivalentCard({ item, decide }: { item: EquivalentItem; decide: Decide }) {
  const s = item.song;
  const isrcs = item.links.filter((l) => l.provider === "isrc").map((l) => l.id);
  const c: Candidate = {
    link_id: 0, provider: "apple", provider_id: s.id, method: "", confidence: 1, known: true,
    title: s.title, artists: s.artists, duration_ms: s.duration_ms, isrcs: s.isrcs,
    release_details: s.album ? [{ title: s.album, date: s.date }] : [], release_count: s.album ? 1 : 0,
  };
  return (
    <Group>
      <TrackHead title={item.title} image={item.image} durationMs={item.duration_ms} plays={item.plays}
        artist={item.artist} albums={item.albums} links={item.links} />
      <CandidateRow item={item} c={c} isrcs={isrcs} caption="Apple Music's match" />
      <Actions>
        <button className="btn" onClick={() => decide(item, () => endpoints.rejectEquivalent(item.recording_id, s.id), "Not linked")}>Don't link</button>
        <button className="btn btn-primary" onClick={() => decide(item, () => endpoints.acceptEquivalent(item.recording_id, s.id), "Linked")}>Link</button>
      </Actions>
    </Group>
  );
}

function PairRow({ side }: { side: PairSide }) {
  return <TrackHead title={side.title} image={side.image} durationMs={side.duration_ms} plays={side.plays}
    artist={side.artists} albums={side.albums} links={side.links} />;
}

// An album of a Duplicates pair, laid out as a track is: cover, what tells it
// apart (year, tracks, plays), album artists, and the catalogues it holds.
function AlbumRow({ side }: { side: PairSide }) {
  const held = new Set(side.links.map((l) => l.provider));
  const upcs = side.links.filter((l) => l.provider === "upc").map((l) => l.id);
  const tracks = side.tracks || 0;
  const head = ["Album", side.date?.slice(0, 4), `${fmtNum(tracks)} ${tracks === 1 ? "track" : "tracks"}`,
    `${fmtNum(side.plays)} ${side.plays === 1 ? "play" : "plays"}`].filter(Boolean).join(" · ");
  return (
    <div className="row-setting" style={{ alignItems: "flex-start", paddingTop: 12, paddingBottom: 12, gap: 12 }}>
      <Cover name={side.title} src={side.image} size={48} />
      <span className="list-main" style={{ gap: 3 }}>
        <span className="list-title">{side.title}<span className="faint num" style={{ fontWeight: 400 }}> {head}</span></span>
        {side.artists
          ? <span className="list-sub truncate" title={side.artists}>{side.artists}</span>
          : <span className="list-sub faint">No album artist</span>}
        <span style={{ display: "flex", gap: 6, flexWrap: "wrap", marginTop: 4 }}>
          {CATALOGUES.filter((p) => held.has(p)).map((p) => <Badge key={p} tone="success">{PROVIDER[p]}</Badge>)}
          {upcs.slice(0, 2).map((u) => <Badge key={u}>{u}</Badge>)}
        </span>
      </span>
    </div>
  );
}

// A track of the library as both Duplicates and Matches show it: cover,
// length and plays, artist, the albums its plays came from, and the
// catalogues it holds (and, when one is being sought, the one it lacks).
function TrackHead({ title, image, durationMs, plays, artist, albums, links, sought = [] }: {
  title: string; image?: string; durationMs?: number | null; plays: number; artist: string;
  albums: { title: string; plays: number }[]; links: { provider: string; id: string }[]; sought?: string[];
}) {
  const held = new Set(links.map((l) => l.provider));
  const isrcs = links.filter((l) => l.provider === "isrc").map((l) => l.id);
  const head = [durationMs ? fmtDuration(durationMs) : "", `${fmtNum(plays)} ${plays === 1 ? "play" : "plays"}`].filter(Boolean).join(" · ");
  return (
    <div className="row-setting" style={{ alignItems: "flex-start", paddingTop: 12, paddingBottom: 12, gap: 12 }}>
      <Cover name={title} src={image} size={48} />
      <span className="list-main" style={{ gap: 3 }}>
        <span className="list-title">{title}<span className="faint num" style={{ fontWeight: 400 }}> {head}</span></span>
        <span className="list-sub truncate" title={artist}>{artist}</span>
        {!albums.length && <span className="list-sub faint">No album</span>}
        {albums.slice(0, 3).map((a) => (
          <span key={a.title} className="list-sub truncate" title={a.title}>{a.title}{a.plays > 0 && <span className="faint num"> · {fmtNum(a.plays)}</span>}</span>
        ))}
        {albums.length > 3 && <span className="list-sub faint">+{albums.length - 3} more albums</span>}
        <span style={{ display: "flex", gap: 6, flexWrap: "wrap", marginTop: 4 }}>
          {CATALOGUES.filter((p) => held.has(p) || sought.includes(p)).map((p) => held.has(p)
            ? <Badge key={p} tone="success">{PROVIDER[p]}</Badge>
            : <Badge key={p} tone="warning">No {PROVIDER[p]}</Badge>)}
          {isrcs.slice(0, 2).map((i) => <Badge key={i}>{i}</Badge>)}
        </span>
      </span>
    </div>
  );
}

// A card's buttons, right-aligned on one row, the main choice last.
function Actions({ children }: { children: React.ReactNode }) {
  return <div className="row-setting" style={{ justifyContent: "flex-end", gap: 8, paddingTop: 10, paddingBottom: 10 }}>{children}</div>;
}

type Act = (id: number, fn: () => Promise<unknown>, msg: string) => Promise<void>;

const norm = (x?: string | null) => (x || "").toLowerCase().replace(/\s+/g, " ").trim();
// Letters and digits only, so "Song - Extended Version" and "Song (Extended Version)" agree.
const loose = (x?: string | null) => (x || "").toLowerCase().replace(/[^\p{L}\p{N}]+/gu, "");
const CATALOGUES = ["spotify", "apple", "musicbrainz"];

// One track of the library and the catalogue entries that may be it. The
// track's own side comes first, with the catalogues it already holds, so what
// is missing and what each guess shares with it can be read at a glance.
function ReviewCard({ item, act }: { item: ReviewItem; act: Act }) {
  const [url, setUrl] = useState("");
  const id = item.recording_id;
  const manual = (e: React.FormEvent) => {
    e.preventDefault();
    if (url.trim()) act(id, () => endpoints.manualLink(id, url.trim()), "Linked").then(() => setUrl(""), () => {});
  };
  const isrcs = item.links.filter((l) => l.provider === "isrc").map((l) => l.id);
  const sought = [...new Set(item.candidates.map((c) => c.provider))];
  return (
    <Group>
      <TrackHead title={item.title} image={item.image} durationMs={item.duration_ms} plays={item.plays}
        artist={item.artist} albums={item.albums} links={item.links} sought={sought} />
      {item.candidates.slice(0, 3).map((c) => <CandidateRow key={c.link_id} item={item} c={c} isrcs={isrcs}
        link={() => act(id, () => endpoints.confirmLink(c.link_id), "Linked").catch(() => {})} />)}
      <form className="row-setting" onSubmit={manual}>
        <input className="input" style={{ flex: 1 }} placeholder={sought.length ? `Specify ${sought.map((p) => PROVIDER[p] || p).join(" or ")} link` : "MusicBrainz, Spotify or Apple Music link"} aria-label="Link manually"
          value={url} onChange={(e) => setUrl(e.target.value)} />
        <button className="btn" type="submit" disabled={!url.trim()}>Link</button>
      </form>
      <Actions>
        <button className="btn" onClick={() => act(id, () => endpoints.rematch(id), "Searching again").catch(() => {})}>Search again</button>
        <button className="btn" onClick={() => act(id, () => Promise.all(item.candidates.map((c) => endpoints.rejectLink(c.link_id))), "Rejected").catch(() => {})}>None of these</button>
      </Actions>
    </Group>
  );
}

type Candidate = ReviewItem["candidates"][number];

// A guess, shown against the track and indented under its text: what agrees
// reads plainly, what differs is marked.
type Ours = { title: string; artist: string; duration_ms?: number | null; albums: { title: string }[] };

function CandidateRow({ item, c, isrcs, link, caption }: { item: Ours; c: Candidate; isrcs: string[]; link?: () => void; caption?: string }) {
  const ours = new Set(item.albums.map((a) => norm(a.title)));
  const titleOff = !!c.title && loose(c.title) !== loose(item.title);
  const rels = [...(c.release_details || [])].sort((a, b) => Number(ours.has(norm(b.title))) - Number(ours.has(norm(a.title)))).slice(0, 3);
  const extra = Math.max(0, (c.release_count || 0) - rels.length);
  const artist = norm(item.artist);
  const sameArtists = !!c.artists?.length && c.artists.every((a) => artist.includes(norm(a)));
  const lengthOff = !!(c.duration_ms && item.duration_ms && Math.abs(c.duration_ms - item.duration_ms) > 3000);
  const sameISRC = c.isrcs?.find((i) => isrcs.includes(i));
  const url = providerURL(c.provider, c.provider_id);
  const meta = [!caption && (PROVIDER[c.provider] || c.provider), c.method && `by ${(METHOD[c.method] || c.method).toLowerCase()}`, sameISRC ? "same ISRC" : c.isrcs?.[0]].filter(Boolean).join(" · ");
  return (
    <div className="row-setting" style={{ alignItems: "flex-start", paddingTop: 10, paddingBottom: 10, paddingLeft: 60, gap: 12 }}>
      <span className="list-main" style={{ gap: 3 }}>
        {caption && <span className="list-sub muted" style={{ marginBottom: 2 }}>{caption}</span>}
        <span className="list-title">
          <span style={titleOff ? { color: "var(--warning)" } : undefined}>{c.title || c.provider_id}</span>
          {c.disambiguation && <span className="muted" style={{ fontWeight: 400 }}> ({c.disambiguation})</span>}
          {!!c.duration_ms && <span className="num" style={{ fontWeight: 400, color: lengthOff ? "var(--warning)" : "var(--label-3)" }}> {fmtDuration(c.duration_ms)}</span>}
        </span>
        {!c.known && <span className="list-sub faint">No details fetched</span>}
        {c.known && !!c.artists?.length && <span className="list-sub truncate" style={sameArtists ? undefined : { color: "var(--warning)" }} title={c.artists.join(", ")}>{c.artists.join(", ")}</span>}
        {rels.map((r, i) => {
          const played = ours.has(norm(r.title));
          const when = [r.date?.slice(0, 4), r.type, r.status && r.status !== "official" ? r.status : ""].filter(Boolean).join(" · ");
          return <span key={i} className={`list-sub truncate${played ? "" : " faint"}`} title={[r.title, when].filter(Boolean).join(" · ")}>{r.title}{when && <span className="faint"> · {when}</span>}</span>;
        })}
        {extra > 0 && <span className="list-sub faint">+{extra} more albums</span>}
        <span className="list-sub faint" style={{ display: "flex", gap: 6, alignItems: "center" }}>
          {meta}
          {url && <a href={url} target="_blank" rel="noreferrer noopener" aria-label={`Open in ${PROVIDER[c.provider] || c.provider}`} style={{ color: "inherit", display: "inline-flex" }}><ExternalLink size={12} /></a>}
        </span>
      </span>
      {link && (
        <span style={{ display: "flex", gap: 10, alignItems: "center" }}>
          <span className="muted num">{Math.round(c.confidence * 100)}%</span>
          <button className="btn" onClick={link}>Link</button>
        </span>
      )}
    </div>
  );
}
