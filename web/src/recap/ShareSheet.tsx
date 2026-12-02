import { useEffect, useRef, useState } from "react";
import { Download, Share, X } from "lucide-react";
import { basePath, endpoints, type Recap } from "../api";
import { Modal, Switch, useData, useToast } from "../ui";
import { usePage } from "../home/PageContext";
import type { Theme } from "../home/doc";
import { fmtRange } from "./tiles";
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

function periodLabel(r: Recap) {
  const [y, m] = r.from.split("-").map(Number);
  switch (r.period) {
    case "last_month": return new Date(y, m - 1, 1).toLocaleDateString(undefined, { month: "long", year: "numeric" });
    case "last_year": return String(y);
    case "this_year": return `${y} so far`;
    case "all_time": return "All time";
  }
  return fmtRange(r.from, r.to);
}

const siteLink = () => `${location.host}${basePath}/recap`;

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
  const opts: CardOpts = {
    palette: palette(style, page.doc.theme, page.accent),
    name: profile.data?.display_name || "",
    link: link ? siteLink() : "",
    period: periodLabel(r),
  };
  const sig = JSON.stringify(opts);

  const files = async (vs: Variant[]) => Promise.all(vs.map(async (x) => {
    const c = document.createElement("canvas");
    await drawCard(c, x, r, opts);
    return new File([await cardBlob(c)], `recap-${r.period}-${x}.png`, { type: "image/png" });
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
          <h3>Share recap</h3>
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
              {variants.length > 1 && <button className="btn" disabled={busy} onClick={() => act(variants, true)}>{canShareFiles ? "Share all" : "Save all"}</button>}
              {canShareFiles && <button className="btn" disabled={busy} onClick={() => act([v], false)}><Download size={16} />Save</button>}
              <button className="btn btn-primary" disabled={busy} onClick={() => act([v], true)}>
                {canShareFiles ? <><Share size={16} />Share</> : <><Download size={16} />Save image</>}
              </button>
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
