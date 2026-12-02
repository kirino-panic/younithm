// Portrait share images of a flashback (1080 × 1920, story size), drawn on a
// canvas. Artwork comes from this site's /api/v1/art, so the canvas stays
// exportable.

import type { Recap, TopItem } from "../api";
import { fmtNum, hue } from "../format";

export const CARD_W = 1080;
export const CARD_H = 1920;

export type Variant = "overview" | "artist" | "tracks" | "albums";
export const VARIANTS: { value: Variant; label: string }[] = [
  { value: "overview", label: "Overview" },
  { value: "artist", label: "Artists" },
  { value: "tracks", label: "Tracks" },
  { value: "albums", label: "Albums" },
];

// The variants a recap has something to show for.
export function variantsFor(r: Recap): Variant[] {
  return VARIANTS.map((v) => v.value).filter((v) => {
    switch (v) {
      case "artist": return r.top.artists.length > 0;
      case "tracks": return r.top.tracks.length > 0;
      case "albums": return r.top.albums.length > 0;
    }
    return r.totals.plays > 0;
  });
}

export interface Palette { bg: string; bg2: string; fg: string; accent: string }
export interface CardOpts { palette: Palette; name: string; avatar: string; link: string; period: string }

// ---------- Images ----------

const images = new Map<string, Promise<HTMLImageElement | null>>();

export function load(src?: string): Promise<HTMLImageElement | null> {
  if (!src) return Promise.resolve(null);
  let p = images.get(src);
  if (!p) {
    p = new Promise((res) => {
      const img = new Image();
      img.decoding = "async";
      img.onload = () => res(img);
      img.onerror = () => { images.delete(src); res(null); };
      img.src = src;
    });
    images.set(src, p);
  }
  return p;
}

// The artwork each variant draws, loaded before drawing starts.
function artFor(v: Variant, r: Recap): TopItem[] {
  switch (v) {
    case "overview": return [r.top.artists[0], r.top.albums[0], r.top.tracks[0]].filter(Boolean);
    case "artist": return r.top.artists.slice(0, 10);
    case "tracks": return r.top.tracks.slice(0, 10);
    case "albums": return r.top.albums.slice(0, 10);
  }
  return [];
}

// Text waits for Inter, so the first card isn't drawn in a fallback font.
let fonts: Promise<unknown> | null = null;
export const FONT = `"Inter Variable", Inter, -apple-system, system-ui, sans-serif`;
export function fontsReady() {
  fonts ??= Promise.all([400, 500, 700, 800].map((w) => document.fonts.load(`${w} 40px "Inter Variable"`))).catch(() => {});
  return fonts;
}

// ---------- Drawing ----------

type Ctx = CanvasRenderingContext2D;
export type Art = Map<string, HTMLImageElement | null>;

// Draws variant v into canvas at the given scale (1 = full size).
export async function drawCard(canvas: HTMLCanvasElement, v: Variant, r: Recap, o: CardOpts, scale = 1) {
  r = tidy(r);
  o = { ...o, name: o.name.trim() };
  const items = [...artFor(v, r), ...(o.avatar ? [me(o)] : [])];
  const [, ...imgs] = await Promise.all([fontsReady(), ...items.map((i) => load(i.image))]);
  const art: Art = new Map(items.map((it, i) => [key(it), imgs[i] as HTMLImageElement | null]));
  canvas.width = Math.round(CARD_W * scale);
  canvas.height = Math.round(CARD_H * scale);
  const c = canvas.getContext("2d")!;
  c.setTransform(scale, 0, 0, scale, 0, 0);
  background(c, o.palette, CARD_W, CARD_H);
  const d = new Draw(c, o.palette, art, CARD_W, CARD_H, PAD);
  header(d, o);
  switch (v) {
    case "overview": overview(d, r); break;
    case "artist": topTen(d, r.top.artists, "Top artists", true); break;
    case "tracks": topTen(d, r.top.tracks, "Top tracks", false); break;
    case "albums": topTen(d, r.top.albums, "Top albums", false); break;
  }
  footer(d, o);
}

export function cardBlob(canvas: HTMLCanvasElement): Promise<Blob> {
  return new Promise((res, rej) => canvas.toBlob((b) => (b ? res(b) : rej(new Error("no image"))), "image/png"));
}

// Names without stray spaces at either end.
export function tidy(r: Recap): Recap {
  const t = (xs: TopItem[]) => xs.map((x) => ({ ...x, name: x.name.trim(), artist: x.artist?.trim() }));
  return { ...r, top: { ...r.top, artists: t(r.top.artists), tracks: t(r.top.tracks), albums: t(r.top.albums) } };
}

// Text split into what readers see as characters, so cutting never breaks an
// emoji, a flag or a letter with its marks.
const segmenter = typeof Intl !== "undefined" && "Segmenter" in Intl ? new Intl.Segmenter() : null;
const graphemes = (s: string): string[] => (segmenter ? Array.from(segmenter.segment(s), (x) => x.segment) : Array.from(s));

// The first character, capitalised when that keeps it one character ("ß" stays).
function initial(s: string) {
  const [g = "?"] = graphemes(s.trim());
  const up = g.toUpperCase();
  return graphemes(up).length === 1 ? up : g;
}

export const key = (it: TopItem) => `${it.id ?? ""}|${it.name}|${it.image ?? ""}`;
const PAD = 96;
const INNER = CARD_W - PAD * 2;

export function background(c: Ctx, p: Palette, w: number, h: number) {
  const g = c.createLinearGradient(0, 0, w * 0.4, h);
  g.addColorStop(0, p.bg);
  g.addColorStop(1, p.bg2);
  c.fillStyle = g;
  c.fillRect(0, 0, w, h);
}

// w, h: the image's size; pad: its margin, where the header and footer sit.
export class Draw {
  constructor(public c: Ctx, public p: Palette, public art: Art, public w: number, public h: number, public pad: number) {}

  // alpha: 1 for primary text, lower for secondary.
  text(s: string, x: number, y: number, size: number, weight = 400, alpha = 1, opts: { align?: CanvasTextAlign; max?: number; color?: string } = {}) {
    const c = this.c;
    c.font = `${weight} ${size}px ${FONT}`;
    c.fillStyle = opts.color ?? this.p.fg;
    c.globalAlpha = alpha;
    c.textAlign = opts.align ?? "left";
    c.textBaseline = "alphabetic";
    c.fillText(opts.max ? this.fit(s, opts.max) : s, x, y);
    c.globalAlpha = 1;
  }

  // s cut with an ellipsis to fit max pixels in the current font. The cut text
  // is isolated (FSI … PDI), so a right-to-left name gets its ellipsis on the
  // left, at its end.
  fit(s: string, max: number) {
    const c = this.c;
    if (c.measureText(s).width <= max) return s;
    const gs = graphemes(s);
    const cut = (n: number) => "\u2068" + gs.slice(0, n).join("").trimEnd() + "…\u2069";
    let lo = 0, hi = gs.length;
    while (lo < hi) {
      const mid = (lo + hi + 1) >> 1;
      if (c.measureText(cut(mid)).width <= max) lo = mid; else hi = mid - 1;
    }
    return cut(lo);
  }

  // The largest size up to `size` at which s fits max pixels, down to `min`.
  sizeFor(s: string, size: number, weight: number, max: number, min = size / 2) {
    const c = this.c;
    for (; size > min; size -= 2) {
      c.font = `${weight} ${size}px ${FONT}`;
      if (c.measureText(s).width <= max) break;
    }
    return size;
  }

  cover(it: TopItem, x: number, y: number, size: number, round = false) {
    const c = this.c;
    const img = this.art.get(key(it));
    c.save();
    c.beginPath();
    if (round) c.arc(x + size / 2, y + size / 2, size / 2, 0, Math.PI * 2);
    else c.roundRect(x, y, size, size, Math.max(8, size * 0.04));
    c.clip();
    if (img) {
      // Cover the square, cropping the longer side.
      const s = Math.min(img.naturalWidth, img.naturalHeight);
      c.drawImage(img, (img.naturalWidth - s) / 2, (img.naturalHeight - s) / 2, s, s, x, y, size, size);
    } else {
      c.fillStyle = `hsl(${hue(it.name || "?")} 32% 34%)`;
      c.fillRect(x, y, size, size);
      c.fillStyle = "#fff";
      c.globalAlpha = 0.85;
      c.font = `600 ${Math.round(size * 0.38)}px ${FONT}`;
      c.textAlign = "center";
      c.textBaseline = "middle";
      c.fillText(initial(it.name), x + size / 2, y + size / 2 + size * 0.02);
      c.globalAlpha = 1;
    }
    c.restore();
  }
}

// The owner's picture as an item, so it loads and draws like any artwork.
export const me = (o: CardOpts): TopItem => ({ name: o.name, image: o.avatar, plays: 0 });

// "Uni's November 2026", the name stronger; the owner's picture on the right.
export function header(d: Draw, o: CardOpts) {
  const { w, pad } = d, size = 80, y = pad + 44;
  if (o.avatar) d.cover(me(o), w - pad - size, pad + 30 - size / 2, size, true);
  let x = pad, max = w - pad * 2 - (o.avatar ? size + 32 : 0);
  if (o.name) {
    d.c.font = `600 40px ${FONT}`;
    const who = d.fit(o.name, max / 2) + "\u2019s ";
    d.text(who, x, y, 40, 600, 1);
    const w = d.c.measureText(who).width;
    x += w;
    max -= w;
  }
  d.text(o.period, x, y, 40, 600, 0.62, { max });
}

// "Younithm" on the left, the site link on the right.
export function footer(d: Draw, o: CardOpts) {
  const { w, h, pad } = d, y = h - pad;
  d.text("Younithm", pad, y, 36, 700, 1);
  if (o.link) d.text(o.link, w - pad, y, 30, 400, 0.62, { align: "right", max: (w - pad * 2) / 2 });
}

const plays = (n: number) => `${fmtNum(n)} ${n === 1 ? "play" : "plays"}`;
const minutesOf = (r: Recap) => r.totals.listened_ms / 60000;


// Lucide icon paths (24 × 24, stroked).
const ICONS = {
  minutes: ["M22 12a10 10 0 1 1-20 0a10 10 0 1 1 20 0", "M12 6v6l4 2"],
  plays: ["M6 3 20 12 6 21Z"],
  artists: ["M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2", "M13 7a4 4 0 1 1-8 0a4 4 0 1 1 8 0", "M22 21v-2a4 4 0 0 0-3-3.87", "M16 3.13a4 4 0 0 1 0 7.75"],
  tracks: ["M9 18V5l12-2v13", "M9 18a3 3 0 1 1-6 0a3 3 0 1 1 6 0", "M21 16a3 3 0 1 1-6 0a3 3 0 1 1 6 0"],
};

// A play count with a small filled play glyph before it, ending at x.
export function playCount(d: Draw, n: number, x: number, y: number, size: number, alpha: number, color?: string) {
  const s = fmtNum(n);
  d.text(s, x, y, size, 600, alpha, { align: "right", color });
  const w = d.c.measureText(s).width, g = size * 0.62;
  const c = d.c;
  c.save();
  c.globalAlpha = alpha;
  c.fillStyle = color ?? d.p.fg;
  c.translate(x - w - g - size * 0.3, y - size * 0.36 - g / 2);
  c.scale(g / 24, g / 24);
  c.beginPath();
  c.moveTo(5, 2); c.lineTo(22, 12); c.lineTo(5, 22);
  c.closePath();
  c.fill();
  c.restore();
}

function icon(d: Draw, paths: string[], x: number, y: number, size: number) {
  const c = d.c;
  c.save();
  c.translate(x, y);
  c.scale(size / 24, size / 24);
  c.strokeStyle = d.p.accent;
  c.lineWidth = 2;
  c.lineCap = "round";
  c.lineJoin = "round";
  paths.forEach((p) => c.stroke(new Path2D(p)));
  c.restore();
}

// A tile of artwork with its label and name over a dark fade at the bottom.
function captioned(d: Draw, it: TopItem, label: string, x: number, y: number, size: number) {
  d.cover(it, x, y, size);
  const c = d.c;
  c.save();
  c.beginPath();
  c.roundRect(x, y, size, size, Math.max(8, size * 0.04));
  c.clip();
  const g = c.createLinearGradient(0, y + size * 0.3, 0, y + size);
  g.addColorStop(0, "rgba(0,0,0,0)");
  g.addColorStop(1, "rgba(0,0,0,0.88)");
  c.fillStyle = g;
  c.fillRect(x, y, size, size);
  c.restore();
  const big = size > 400, pad = big ? 32 : 22;
  const nameSize = big ? 52 : 34, labelSize = big ? 30 : 24;
  d.text(it.name, x + pad, y + size - pad, nameSize, 800, 1, { max: size - pad * 2, color: "#fff" });
  d.text(label, x + pad, y + size - pad - nameSize - 6, labelSize, 500, 0.8, { max: size - pad * 2, color: "#fff" });
}

function overview(d: Draw, r: Recap) {
  // Top artist large; top album and top track stacked beside it.
  const top = 220, gap = 24, big = (INNER - gap / 2) / 1.5, small = (big - gap) / 2;
  const [artist] = r.top.artists, [album] = r.top.albums, [track] = r.top.tracks;
  if (artist) captioned(d, artist, "Top artist", PAD, top, big);
  if (album) captioned(d, album, "Top album", PAD + big + gap, top, small);
  if (track) captioned(d, track, "Top track", PAD + big + gap, top + small + gap, small);

  // Plays and minutes. The three sections get equal space between them and
  // the footer; the right column lines up with Top tracks below.
  const half = INNER / 2, right = PAD + half + 32;
  let y = top + big + 96;
  const stat = (paths: string[], n: number, label: string, x: number) => {
    icon(d, paths, x, y + 26, 64);
    const s = fmtNum(n), max = half - 130;
    d.text(s, x + 96, y + 64, d.sizeFor(s, 80, 800, max), 800, 1, { max });
    d.text(label, x + 96, y + 112, 32, 500, 0.62);
  };
  stat(ICONS.plays, r.totals.plays, "Plays", PAD);
  stat(ICONS.minutes, minutesOf(r), "Minutes", right);

  // Top five artists and tracks, each with its play count.
  y += 248;
  const colW = half - 32;
  const col = (paths: string[], title: string, items: TopItem[], x: number) => {
    icon(d, paths, x, y - 34, 40);
    d.text(title, x + 60, y, 38, 700, 1);
    items.slice(0, 5).forEach((it, i) => {
      const ry = y + 80 + i * 104;
      d.text(String(i + 1), x, ry, 36, 700, 0.38);
      d.text(it.name, x + 52, ry, 36, 600, 1, { max: colW - 52 });
      d.text(plays(it.plays), x + 52, ry + 38, 28, 500, 0.62, { max: colW - 52 });
    });
  };
  col(ICONS.artists, "Top artists", r.top.artists, PAD);
  col(ICONS.tracks, "Top tracks", r.top.tracks, right);
}

// The top ten as one list, laid out the same for artists, tracks and albums:
// rank, artwork, name (and artist), play count.
function topTen(d: Draw, items: TopItem[], title: string, round: boolean) {
  d.text(title, PAD, 250, 48, 700, 1);
  const row = 144, thumb = 112;
  items.slice(0, 10).forEach((it, i) => {
    const top = 310 + i * row, mid = top + thumb / 2;
    d.text(String(i + 1), PAD, mid + 14, 38, 700, 0.38);
    d.cover(it, PAD + 72, top, thumb, round);
    const tx = PAD + 72 + thumb + 32, tw = CARD_W - PAD - tx - 160;
    if (it.artist) {
      d.text(it.name, tx, mid - 4, 40, 600, 1, { max: tw });
      d.text(it.artist, tx, mid + 38, 30, 400, 0.62, { max: tw });
    } else d.text(it.name, tx, mid + 14, 40, 600, 1, { max: tw });
    playCount(d, it.plays, CARD_W - PAD, mid + 12, 34, 0.62);
  });
}
