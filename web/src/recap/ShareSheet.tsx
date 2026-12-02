import { useEffect, useRef, useState, type ReactNode } from "react";
import { ChevronDown, Download, Share, X } from "lucide-react";
import { basePath, endpoints, type Recap } from "../api";
import { Modal, Switch, useData, useEscape, useToast } from "../ui";
import { usePage } from "../home/PageContext";
import type { Theme } from "../home/doc";
import { fmtRange, isoDay } from "./tiles";
import { imageGradient, readable } from "./color";
import { cardBlob, drawCard, VARIANTS, variantsFor, type CardOpts, type Palette, type Variant } from "./cards";

type Style = "theme" | "dark" | "light";
const STYLES: { value: Style; label: string }[] = [{ value: "theme", label: "Theme" }, { value: "dark", label: "Dark" }, { value: "light", label: "Light" }];

const DARK = { bg: "#121115", bg2: "#26212d", fg: "#ffffff" };
const LIGHT = { bg: "#f7f5f0", bg2: "#e9e3da", fg: "#141414" };

// image: the theme's background image as two colours, null while unknown or
// when it can't be read; the Dark style stands in then.
function palette(style: Style, th: Theme, accent: string, image: [string, string] | null): Palette {
  const dark = { ...DARK, accent };
  if (style === "light") return readable(LIGHT.bg, LIGHT.bg2, accent, { ...LIGHT, accent });
  if (style === "dark") return readable(DARK.bg, DARK.bg2, accent, dark);
  if (th.bg.kind === "image") {
    const [a, b] = image ?? [DARK.bg, DARK.bg2];
    return readable(a, b, accent, dark);
  }
  return readable(th.bg.color, th.bg.kind === "gradient" ? th.bg.color2 : th.bg.color, accent, dark);
}

// The theme's image background as gradient colours, once read.
function useImageColors(th: Theme) {
  const src = th.bg.kind === "image" ? th.bg.image : "";
  const [got, setGot] = useState<{ key: string; colors: [string, string] | null } | null>(null);
  const key = `${src}|${th.bg.dim}`;
  useEffect(() => {
    if (!src) return;
    let live = true;
    imageGradient(src, th.bg.dim).then((colors) => live && setGot({ key, colors }));
    return () => { live = false; };
  }, [src, th.bg.dim, key]);
  return src && got?.key === key ? got.colors : null;
}

// How a card names its period. A month still running is "so far".
function periodLabel(r: Recap) {
  const [y, m] = r.from.split("-").map(Number);
  const month = new Date(y, m - 1, 1).toLocaleDateString(undefined, { month: "long", year: "numeric" });
  switch (r.period) {
    case "month": return r.to === isoDay(new Date(y, m, 0)) ? month : `${month} so far`;
    case "year": return String(y);
    case "last_month": return new Date(y, m - 1, 1).toLocaleDateString(undefined, { month: "long", year: "numeric" });
    case "last_year": return String(y);
    case "this_year": return String(y);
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
  const image = useImageColors(page.doc.theme);
  const opts: CardOpts = {
    palette: palette(style, page.doc.theme, page.accent, image),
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
                  const p = palette(s.value, page.doc.theme, page.accent, image);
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
