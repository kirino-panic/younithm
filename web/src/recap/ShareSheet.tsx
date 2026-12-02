import { useEffect, useRef, useState, type ReactNode } from "react";
import { ChevronDown, Download, Share, X } from "lucide-react";
import { basePath, endpoints, type Recap } from "../api";
import { Modal, Switch, useData, useEscape, useToast } from "../ui";
import { usePage } from "../home/PageContext";
import type { Theme } from "../home/doc";
import { fmtRange, isoDay } from "./tiles";
import { cardBlob, drawCard, VARIANTS, variantsFor, type CardOpts, type Palette, type Variant } from "./cards";

type Style = "theme" | "dark" | "light";
const STYLES: { value: Style; label: string }[] = [{ value: "theme", label: "Theme" }, { value: "dark", label: "Dark" }, { value: "light", label: "Light" }];

// Light backgrounds take dark text.
function lightColor(hex: string) {
  const m = /^#?([0-9a-f]{6})$/i.exec(hex.trim());
  if (!m) return false;
  const n = parseInt(m[1], 16);
  const [r, g, b] = [n >> 16, (n >> 8) & 255, n & 255];
  return 0.2126 * r + 0.7152 * g + 0.0722 * b > 150;
}

function palette(style: Style, th: Theme, accent: string): Palette {
  if (style === "dark") return { bg: "#121115", bg2: "#26212d", fg: "#ffffff", accent };
  if (style === "light") return { bg: "#f7f5f0", bg2: "#e9e3da", fg: "#141414", accent };
  const bg = th.bg.color, bg2 = th.bg.kind === "gradient" ? th.bg.color2 : th.bg.color;
  return { bg, bg2, fg: lightColor(bg) ? "#141414" : "#ffffff", accent };
}

// How a card names its period. A month or year still running is "so far".
function periodLabel(r: Recap) {
  const [y, m] = r.from.split("-").map(Number);
  const month = new Date(y, m - 1, 1).toLocaleDateString(undefined, { month: "long", year: "numeric" });
  switch (r.period) {
    case "month": return r.to === isoDay(new Date(y, m, 0)) ? month : `${month} so far`;
    case "year": return r.to === `${y}-12-31` ? String(y) : `${y} so far`;
    case "last_month": return new Date(y, m - 1, 1).toLocaleDateString(undefined, { month: "long", year: "numeric" });
    case "last_year": return String(y);
    case "this_year": return `${y} so far`;
    case "all_time": return "All time";
  }
  return fmtRange(r.from, r.to);
}

const siteLink = () => `${location.host}${basePath}`;

// Phones can hand images to other apps; elsewhere they're saved.
const canShareFiles = (() => {
  try { return !!navigator.canShare?.({ files: [new File([""], "x.png", { type: "image/png" })] }); } catch { return false; }
})();

function download(f: File) {
  const url = URL.createObjectURL(f);
  const a = document.createElement("a");
  a.href = url;
  a.download = f.name;
  a.click();
  setTimeout(() => URL.revokeObjectURL(url), 10_000);
}

export function ShareSheet({ r, onClose }: { r: Recap; onClose: () => void }) {
  const page = usePage();
  const toast = useToast();
  const profile = useData(() => endpoints.profile(), []);
  const variants = variantsFor(r);
  const [v, setV] = useState<Variant>(variants[0]);
  const [style, setStyle] = useState<Style>("theme");
  const [link, setLink] = useState(true);
  const [busy, setBusy] = useState(false);
  const [more, setMore] = useState(false);
  const opts: CardOpts = {
    palette: palette(style, page.doc.theme, page.accent),
    name: profile.data?.display_name || "",
    avatar: profile.data?.avatar || "",
    link: link ? siteLink() : "",
    period: periodLabel(r),
  };
  const sig = JSON.stringify(opts);

  const files = async (vs: Variant[]) => Promise.all(vs.map(async (x) => {
    const c = document.createElement("canvas");
    await drawCard(c, x, r, opts);
    return new File([await cardBlob(c)], `flashback-${r.period}-${x}.png`, { type: "image/png" });
  }));

  const act = async (vs: Variant[], share: boolean) => {
    if (busy) return;
    setBusy(true);
    try {
      const fs = await files(vs);
      if (share && canShareFiles) {
        try { await navigator.share({ files: fs }); } catch (e) { if ((e as Error).name !== "AbortError") throw e; }
      } else fs.forEach(download);
    } catch {
      toast({ text: "Couldn't make the image. Try again." });
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal onClose={onClose} wide>
      <div className="share">
        <div className="share-head">
          <h3>Share flashback</h3>
          <button className="btn btn-plain btn-icon" onClick={onClose} aria-label="Close"><X size={18} /></button>
        </div>
        <div className="share-main">
          <Card className="share-preview" v={v} r={r} opts={opts} sig={sig} scale={0.5} />
          <div className="share-side">
            <div className="share-thumbs" role="radiogroup" aria-label="Image">
              {variants.map((x) => (
                <button key={x} type="button" role="radio" aria-checked={x === v} className="share-thumb" onClick={() => setV(x)}>
                  <Card v={x} r={r} opts={opts} sig={sig} scale={0.15} />
                  <span>{VARIANTS.find((o) => o.value === x)!.label}</span>
                </button>
              ))}
            </div>
            <div className="row-setting">
              <span className="muted">Style</span>
              <div className="share-swatches" role="radiogroup" aria-label="Style">
                {STYLES.map((s) => {
                  const p = palette(s.value, page.doc.theme, page.accent);
                  return (
                    <button key={s.value} type="button" role="radio" aria-checked={style === s.value} aria-label={s.label} title={s.label}
                      className="share-swatch" style={{ background: `linear-gradient(160deg, ${p.bg}, ${p.bg2})` }} onClick={() => setStyle(s.value)} />
                  );
                })}
              </div>
            </div>
            <label className="row-setting">
              <span className="muted">Site link</span>
              <Switch label="Site link" checked={link} onChange={setLink} />
            </label>
            <div className="share-actions">
              {canShareFiles && <button className="btn" disabled={busy} onClick={() => act([v], false)}><Download size={16} />Save</button>}
              {/* The selected card; all of them sit behind the chevron. */}
              <div className="split">
                <button className="btn btn-primary" disabled={busy} onClick={() => act([v], true)}>
                  {canShareFiles ? <><Share size={16} />Share</> : <><Download size={16} />Save</>}
                </button>
                {variants.length > 1 && (
                  <button className="btn btn-primary btn-icon" disabled={busy} aria-label="More" aria-haspopup="menu" aria-expanded={more} onClick={() => setMore((m) => !m)}>
                    <ChevronDown size={16} />
                  </button>
                )}
                {more && (
                  <SplitMenu onClose={() => setMore(false)}>
                    {canShareFiles && <button role="menuitem" className="menu-item" onClick={() => { setMore(false); act(variants, true); }}><Share size={16} />Share all</button>}
                    <button role="menuitem" className="menu-item" onClick={() => { setMore(false); act(variants, false); }}><Download size={16} />Save all</button>
                  </SplitMenu>
                )}
              </div>
            </div>
          </div>
        </div>
      </div>
    </Modal>
  );
}

// One card, redrawn when anything it shows changes (sig).
function Card({ v, r, opts, sig, scale, className }: { v: Variant; r: Recap; opts: CardOpts; sig: string; scale: number; className?: string }) {
  const ref = useRef<HTMLCanvasElement>(null);
  useEffect(() => {
    const c = ref.current;
    if (c) drawCard(c, v, r, opts, scale);
  }, [v, r, sig, scale]); // eslint-disable-line react-hooks/exhaustive-deps
  return <canvas ref={ref} className={className} aria-hidden />;
}

// The menu under a split button's chevron. Escape or a click outside closes it.
function SplitMenu({ onClose, children }: { onClose: () => void; children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);
  useEscape(onClose, true);
  useEffect(() => {
    const h = (e: PointerEvent) => { if (!ref.current?.parentElement?.contains(e.target as Node)) onClose(); };
    document.addEventListener("pointerdown", h);
    return () => document.removeEventListener("pointerdown", h);
  }, [onClose]);
  return <div ref={ref} className="popover split-menu" role="menu">{children}</div>;
}
