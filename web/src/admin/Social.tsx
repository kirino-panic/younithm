import { useEffect, useRef, useState, type ReactNode } from "react";
import { basePath, endpoints, viewerTimeZone, withBase, withStepUp, ApiError, type SocialConfig, type SocialIdle, type SocialPreviewPost, type SocialStatus } from "../api";
import { ActionRow, Group, InfoTip, Modal, SettingRow, Status, Switch, useData, usePasswordPrompt, useToast } from "../ui";
import { usePage } from "../home/PageContext";
import { palette, STYLES, useImageColors, type Style } from "../recap/ShareSheet";
import { AdminHead } from "./AdminLayout";

const PERIODS = [
  { value: "week", label: "Weekly" },
  { value: "month", label: "Monthly" },
  { value: "year", label: "Yearly" },
];
const CARDS = [
  { value: "overview", label: "Overview" },
  { value: "artist", label: "Artists" },
  { value: "tracks", label: "Tracks" },
  { value: "albums", label: "Albums" },
];
const IMAGES = [{ value: "grid", label: "Grid" }, { value: "cards", label: "Card" }] as const;
const KINDS = [{ value: "albums", label: "Albums" }, { value: "artists", label: "Artists" }] as const;
const SIZES = [3, 4, 5].map((n) => ({ value: String(n), label: `${n}×${n}` }));
const CAPTIONS = [{ value: "none", label: "None" }, { value: "tiles", label: "On tiles" }, { value: "list", label: "List" }] as const;
const IDLE = [{ value: "nothing", label: "Nothing" }, { value: "custom", label: "Custom" }] as const;
const hourLabel = (h: number) => new Date(2000, 0, 1, h).toLocaleTimeString(undefined, { hour: "numeric" });
const HOURS = Array.from({ length: 24 }, (_, h) => ({ value: String(h), label: hourLabel(h) }));
const when = (iso: string) => new Date(iso).toLocaleString(undefined, { weekday: "short", month: "short", day: "numeric", hour: "numeric", minute: "2-digit" });
const message = (e: unknown, fallback: string) => (e instanceof ApiError && e.message && e.message !== e.code ? e.message : fallback);
const ownSite = () => `${location.host}${basePath}`.replace(/\/+$/, "");
// {link} points at the address the owner uses; posts need a time zone. A
// config missing either saves itself on opening.
const withSite = (c: SocialConfig): SocialConfig => ({ ...c, site: ownSite(), tz: c.tz || viewerTimeZone() });

// A setting chosen from a short list.
function Pick<T extends string>({ label, value, options, onChange }: { label: string; value: T; options: readonly { value: T; label: string }[]; onChange: (v: T) => void }) {
  return (
    <SettingRow label={label}>
      <select className="select social-select" aria-label={label} value={value} onChange={(e) => onChange(e.target.value as T)}>
        {options.map((o) => <option key={o.value} value={o.value}>{o.label}</option>)}
      </select>
    </SettingRow>
  );
}

// The Fediverse part isn't ready to ship: hidden until it is.
const FEDIVERSE = false;

const SONG_TAGS = "Available parameters: {artist}, {artists}, {title}, {album}";
const POST_TAGS = "Available parameters: {period}, {plays}, {minutes}, {top_artist}, {top_track}, {top_album}, {link}";

function TextRow({ label, tip, value, onChange }: { label: string; tip?: string; value: string; onChange: (v: string) => void }) {
  return (
    <SettingRow label={tip ? <span>{label}<InfoTip label={`${label} parameters`} text={tip} /></span> : label}>
      <input className="input row-input" aria-label={label} maxLength={200} value={value} onChange={(e) => onChange(e.target.value)} />
    </SettingRow>
  );
}

// The now-playing switch, its text, and what shows while nothing plays.
function NowPlaying({ label, tip, on, template, idle, noSpot, onChange }: {
  label: string; tip: string; on: boolean; template: string; idle: SocialIdle; noSpot: boolean;
  onChange: (p: { now_playing?: boolean; template?: string; idle?: SocialIdle }) => void;
}) {
  const head: ReactNode = <span>{label}{on && <InfoTip label="Where it shows" text={tip} />}</span>;
  return (
    <>
      <SettingRow label={head}>
        <Switch label={label} checked={on} onChange={(v) => onChange({ now_playing: v })} />
      </SettingRow>
      {on && (
        <>
          <TextRow label="Text" tip={SONG_TAGS} value={template} onChange={(v) => onChange({ template: v })} />
          <Pick label="When nothing is playing" value={idle.custom ? "custom" : "nothing"} options={IDLE}
            onChange={(v) => onChange({ idle: { ...idle, custom: v === "custom" } })} />
          {idle.custom && <TextRow label="Last played text" tip={SONG_TAGS} value={idle.template} onChange={(v) => onChange({ idle: { ...idle, template: v } })} />}
          {noSpot && <SettingRow label="Waiting"><span className="muted truncate">Profile is missing {"{younithm}"}</span></SettingRow>}
        </>
      )}
    </>
  );
}

export function Social() {
  const st = useData(() => endpoints.social(), []);
  const [status, setStatus] = useState<SocialStatus | null>(null);
  const [draft, setDraft] = useState<SocialConfig | null>(null);
  const toast = useToast();
  const page = usePage();
  const image = useImageColors(page.doc.theme);
  useEffect(() => {
    if (st.data) { setStatus(st.data); setDraft(withSite(st.data.config)); }
  }, [st.data]);

  // Changes save themselves shortly after the last one, and when leaving.
  const resolved = (c: SocialConfig) => palette(c.style as Style, page.doc.theme, page.accent, image);
  const latest = useRef(draft);
  latest.current = draft;
  const pending = useRef<(() => void) | null>(null);
  const body = draft && JSON.stringify(draft);
  const saved = status && JSON.stringify(status.config);
  useEffect(() => {
    if (!draft || !status || body === saved) return;
    const sent = draft;
    const run = async () => {
      pending.current = null;
      try {
        const s = await endpoints.setSocial({ ...sent, palette: resolved(sent) });
        setStatus(s);
        // Take the server's tidied copy unless there have been edits since.
        if (latest.current === sent) setDraft(s.config);
      } catch (e) {
        toast({ text: message(e, "Couldn't save.") });
      }
    };
    pending.current = run;
    const id = setTimeout(run, 700);
    return () => clearTimeout(id);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [body, saved]);
  useEffect(() => () => { pending.current?.(); }, []);

  if (!status || !draft) return <AdminHead title="Social" />;

  const update = (s: SocialStatus) => { setStatus(s); setDraft(withSite(s.config)); };
  const dirty = body !== saved;
  const set = (f: (c: SocialConfig) => SocialConfig) => setDraft((c) => (c ? f(c) : c));

  return (
    <>
      <AdminHead title="Social" />
      <div className="groups">
        <Bluesky status={status} draft={draft} set={set} onChange={update} />
        {status.bluesky.connected && <Flashbacks status={status} draft={draft} set={set} onChange={update} dirty={dirty} pal={resolved(draft)} />}
        {FEDIVERSE && <Fediverse status={status} draft={draft} set={set} onChange={update} />}
      </div>
    </>
  );
}

interface Part {
  status: SocialStatus;
  draft: SocialConfig;
  set: (f: (c: SocialConfig) => SocialConfig) => void;
  onChange: (s: SocialStatus) => void;
}

function Bluesky({ status, draft, set, onChange }: Part) {
  const ask = usePasswordPrompt();
  const toast = useToast();
  const [handle, setHandle] = useState("");
  const [pw, setPw] = useState("");
  const [pds, setPds] = useState("");
  const [busy, setBusy] = useState(false);
  const b = status.bluesky;

  const connect = async () => {
    setBusy(true);
    try {
      onChange(await withStepUp(() => endpoints.connectBluesky(handle, pw, pds), ask));
      setHandle(""); setPw(""); setPds("");
    } catch (e) {
      toast({ text: message(e, "Couldn't connect to Bluesky.") });
    } finally {
      setBusy(false);
    }
  };
  const disconnect = async () => {
    try { onChange(await endpoints.disconnectBluesky()); } catch (e) { toast({ text: message(e, "Couldn't disconnect.") }); }
  };

  if (!b.connected) {
    return (
      <div>
        <Group title="Bluesky" info={<InfoTip label="About connecting Bluesky" text="Generate an app password in Bluesky under Settings › Privacy and security › App passwords. Leave Server blank to use the default bsky.social." />}>
          <SettingRow label="Handle"><input className="input row-input" aria-label="Handle" placeholder="you.bsky.social" autoComplete="off" spellCheck={false} value={handle} onChange={(e) => setHandle(e.target.value)} /></SettingRow>
          <SettingRow label="App password"><input className="input row-input" aria-label="App password" type="password" autoComplete="off" placeholder="xxxx-xxxx-xxxx-xxxx" value={pw} onChange={(e) => setPw(e.target.value)} /></SettingRow>
          <SettingRow label="Server"><input className="input row-input" aria-label="Server" placeholder="bsky.social" autoComplete="off" spellCheck={false} value={pds} onChange={(e) => setPds(e.target.value)} /></SettingRow>
          <ActionRow disabled={busy || !handle.trim() || !pw.trim()} onClick={connect}>Connect</ActionRow>
        </Group>
      </div>
    );
  }
  return (
    <Group title="Bluesky">
      <SettingRow label="Account"><Status ok={!b.error} label={`@${b.handle}`} /></SettingRow>
      <NowPlaying label="Now playing in bio" tip="Choose where you'd like now playing info to display by adding {younithm} to your Bluesky bio."
        on={draft.bluesky.now_playing} template={draft.bluesky.template} idle={draft.bluesky.idle} noSpot={b.no_spot}
        onChange={(p) => set((c) => ({ ...c, bluesky: { ...c.bluesky, ...p } }))} />
      {b.error && <SettingRow label="Last error"><span className="error-text truncate">{b.error}</span></SettingRow>}
      <ActionRow danger onClick={disconnect}>Disconnect</ActionRow>
    </Group>
  );
}

function Flashbacks({ status, draft, set, onChange, dirty, pal }: Part & { dirty: boolean; pal: { bg: string; bg2: string; fg: string; accent: string } }) {
  const toast = useToast();
  const [confirm, setConfirm] = useState<{ period: string; label: string } | null>(null);
  const [posting, setPosting] = useState(false);
  const [preview, setPreview] = useState(false);
  const fb = draft.bluesky;
  const setB = (p: Partial<SocialConfig["bluesky"]>) => set((c) => ({ ...c, bluesky: { ...c.bluesky, ...p } }));
  const setGrid = (p: Partial<SocialConfig["bluesky"]["grid"]>) => setB({ grid: { ...fb.grid, ...p } });
  const b = status.bluesky;
  const period = fb.periods[0] || "month";
  const next = b.next.find((n) => n.period === period);
  const grid = fb.image === "grid";

  // The preview tries the chosen period first: its newest one may have nothing in it yet.
  const order = [period, ...PERIODS.map((p) => p.value).filter((p) => p !== period)];
  const params = { image: fb.image, kind: fb.grid.kind, size: String(fb.grid.size), captions: fb.grid.captions, cards: fb.cards.join(","), site: ownSite(), show_url: String(draft.show_url), text: fb.text, ...pal };

  const post = async () => {
    if (!confirm) return;
    setPosting(true);
    try {
      const r = await endpoints.postFlashback(confirm.period);
      onChange(r.status);
      toast({ text: "Posted to Bluesky" });
    } catch (e) {
      toast({ text: message(e, "Couldn't post.") });
    } finally {
      setPosting(false);
      setConfirm(null);
    }
  };

  return (
    <div>
      <Group title="Flashback posts">
        <SettingRow label="Post flashbacks">
          <Switch label="Post flashbacks" checked={fb.flashbacks} onChange={(v) => setB({ flashbacks: v })} />
        </SettingRow>
        {fb.flashbacks && (
          <>
            <Pick label="Period" value={period} options={PERIODS} onChange={(v) => setB({ periods: [v] })} />
            <Pick label="Posts at" value={String(fb.hour)} options={HOURS} onChange={(v) => setB({ hour: Number(v) })} />
            {next && !dirty && <SettingRow label="Next post"><span className="muted">{when(next.due)}</span></SettingRow>}
            <Pick label="Image" value={fb.image} options={IMAGES} onChange={(v) => setB({ image: v })} />
            {grid ? (
              <>
                <Pick label="Show" value={fb.grid.kind} options={KINDS} onChange={(kind) => setGrid({ kind })} />
                <Pick label="Size" value={String(fb.grid.size)} options={SIZES} onChange={(v) => setGrid({ size: Number(v) })} />
                <Pick label="Captions" value={fb.grid.captions} options={CAPTIONS} onChange={(captions) => setGrid({ captions })} />
              </>
            ) : (
              <Pick label="Card" value={fb.cards[0] || "overview"} options={CARDS} onChange={(v) => setB({ cards: [v] })} />
            )}
            <Pick label="Style" value={draft.style} options={STYLES} onChange={(v) => set((c) => ({ ...c, style: v }))} />
            <SettingRow label="Show URL">
              <Switch label="Show URL" checked={draft.show_url} onChange={(v) => set((c) => ({ ...c, show_url: v }))} />
            </SettingRow>
            <div className="row-setting row-stack">
              <span>Post text<InfoTip label="Post text parameters" text={POST_TAGS} /></span>
              <textarea className="textarea" aria-label="Post text" rows={3} maxLength={200} value={fb.text} onChange={(e) => setB({ text: e.target.value })} />
            </div>
            <ActionRow onClick={() => setPreview(true)}>Preview</ActionRow>
            {b.post_error && <SettingRow label="Last error"><span className="error-text truncate">{b.post_error}</span></SettingRow>}
            {b.last_post && (
              <SettingRow label="Last post">
                <a href={b.last_post.url} target="_blank" rel="noreferrer" className="truncate">{b.last_post.label}</a>
              </SettingRow>
            )}
            {!dirty && b.latest.map((l) => <ActionRow key={l.period} onClick={() => setConfirm(l)}>Post {l.label} now</ActionRow>)}
          </>
        )}
      </Group>
      {preview && <PostPreview params={{ ...params, periods: order.join(",") }} period={period} onClose={() => setPreview(false)} />}
      {confirm && (
        <Modal onClose={() => setConfirm(null)}>
          <div style={{ display: "grid", gap: 12 }}>
            <h3 style={{ fontSize: 17 }}>Post {confirm.label}?</h3>
            <p className="muted">This posts to @{b.handle} on Bluesky now.</p>
            <div style={{ display: "flex", gap: 8, justifyContent: "flex-end", marginTop: 4 }}>
              <button className="btn" onClick={() => setConfirm(null)}>Cancel</button>
              <button className="btn btn-primary" disabled={posting} onClick={post}>Post</button>
            </div>
          </div>
        </Modal>
      )}
    </div>
  );
}

function Fediverse({ status, draft, set, onChange }: Part) {
  const ask = usePasswordPrompt();
  const toast = useToast();
  const [instance, setInstance] = useState("");
  const [token, setToken] = useState("");
  const [busy, setBusy] = useState(false);
  const f = status.fediverse;

  const connect = async () => {
    setBusy(true);
    try {
      onChange(await withStepUp(() => endpoints.connectFediverse(instance, token), ask));
      setInstance(""); setToken("");
    } catch (e) {
      toast({ text: message(e, "Couldn't connect.") });
    } finally {
      setBusy(false);
    }
  };
  const disconnect = async () => {
    try { onChange(await endpoints.disconnectFediverse()); } catch (e) { toast({ text: message(e, "Couldn't disconnect.") }); }
  };

  if (!f.connected) {
    return (
      <div>
        <Group title="Fediverse" info={<InfoTip label="About connecting the Fediverse" text="Create an application in your server's settings (Development on Mastodon) with the read:accounts and write:accounts scopes. Mastodon, Akkoma, and GoToSocial only." />}>
          <SettingRow label="Server"><input className="input row-input" aria-label="Server" placeholder="mastodon.social" autoComplete="off" spellCheck={false} value={instance} onChange={(e) => setInstance(e.target.value)} /></SettingRow>
          <SettingRow label="Access token"><input className="input row-input" aria-label="Access token" type="password" autoComplete="off" value={token} onChange={(e) => setToken(e.target.value)} /></SettingRow>
          <ActionRow disabled={busy || !instance.trim() || !token.trim()} onClick={connect}>Connect</ActionRow>
        </Group>
      </div>
    );
  }
  return (
    <Group title="Fediverse">
      <SettingRow label="Account"><Status ok={!f.error} label={f.account || ""} /></SettingRow>
      <NowPlaying label="Now playing in profile" tip="Choose where you'd like now playing info to display by adding {younithm} to your bio or a profile field."
        on={draft.fediverse.now_playing} template={draft.fediverse.template} idle={draft.fediverse.idle} noSpot={f.no_spot}
        onChange={(p) => set((c) => ({ ...c, fediverse: { ...c.fediverse, ...p } }))} />
      {f.error && <SettingRow label="Last error"><span className="error-text truncate">{f.error}</span></SettingRow>}
      <ActionRow danger onClick={disconnect}>Disconnect</ActionRow>
    </Group>
  );
}

// The flashback post as it would look on Bluesky, from the settings being edited.
function PostPreview({ params, period, onClose }: { params: Record<string, string>; period: string; onClose: () => void }) {
  const [post, setPost] = useState<SocialPreviewPost | null>(null);
  const [state, setState] = useState<"loading" | "empty" | "error" | "ready">("loading");
  const [loaded, setLoaded] = useState(false);
  const key = JSON.stringify(params);
  useEffect(() => {
    let live = true;
    endpoints.previewPost(params).then(
      (p) => { if (live) { setPost(p); setState("ready"); } },
      (e) => { if (live) setState(e instanceof ApiError && e.status === 404 ? "empty" : "error"); },
    );
    return () => { live = false; };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key]);
  const { periods: _p, text: _t, ...img } = params;
  const src = post && withBase(`/api/v1/admin/social/preview?${new URLSearchParams({ ...img, period: post.period, i: "0" })}`);
  const who = post?.name || post?.handle || "";

  return (
    <Modal wide onClose={onClose}>
      <div className="social-preview">
        {state === "loading" && <p className="faint">Loading…</p>}
        {state === "empty" && <p className="faint">Nothing to show yet.</p>}
        {state === "error" && <p className="error-text">Couldn't load the preview.</p>}
        {post && src && (
          <>
            <article className="bsky-post" aria-label="Post preview">
              <div className="bsky-avatar" aria-hidden="true">{post.avatar ? <img src={post.avatar} alt="" /> : who.slice(0, 1).toUpperCase()}</div>
              <div className="bsky-body">
                <div className="bsky-head">
                  <span className="bsky-name truncate">{who}</span>
                  <span className="bsky-meta truncate">@{post.handle} · now</span>
                </div>
                {post.text && <p className="bsky-text"><Linked text={post.text} link={post.link} /></p>}
                <img className="bsky-image" src={src} alt={post.alt} style={{ aspectRatio: `${post.width} / ${post.height}`, opacity: loaded ? 1 : 0.4 }}
                  onLoad={() => setLoaded(true)} />
              </div>
            </article>
            {post.period !== period && <p className="faint">Last {period} had no plays, so this shows {post.label}.</p>}
          </>
        )}
        <div style={{ display: "flex", justifyContent: "flex-end" }}>
          <button className="btn" onClick={onClose}>Done</button>
        </div>
      </div>
    </Modal>
  );
}

// text with link shown as a link, as Bluesky does.
function Linked({ text, link }: { text: string; link?: string }) {
  if (!link || !text.includes(link)) return <>{text}</>;
  const [before, ...rest] = text.split(link);
  return <>{before}<a href={link} target="_blank" rel="noreferrer">{link}</a>{rest.join(link)}</>;
}
