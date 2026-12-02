// Portrait share images of a recap (1080 × 1920, story size), drawn on a
// canvas. Artwork comes from this site's /api/v1/art, so the canvas stays
// exportable.

import type { Recap, TopItem } from "../api";
import { fmtNum, hue } from "../format";

export const CARD_W = 1080;
export const CARD_H = 1920;

export type Variant = "overview" | "minutes" | "artist" | "tracks" | "albums" | "discoveries";
export const VARIANTS: { value: Variant; label: string }[] = [
  { value: "overview", label: "Overview" },
  { value: "minutes", label: "Minutes" },
  { value: "artist", label: "Top artist" },
  { value: "tracks", label: "Top tracks" },
  { value: "albums", label: "Top albums" },
  { value: "discoveries", label: "Discoveries" },
];

// The variants a recap has something to show for.
export function variantsFor(r: Recap): Variant[] {
  return VARIANTS.map((v) => v.value).filter((v) => {
    switch (v) {
      case "artist": return r.top.artists.length > 0;
      case "tracks": return r.top.tracks.length > 0;
      case "albums": return r.top.albums.length > 0;
      case "discoveries": return r.period !== "all_time" && r.discoveries.artists + r.discoveries.tracks > 0;
    }
    return r.totals.plays > 0;
  });
}

export interface Palette { bg: string; bg2: string; fg: string; accent: string }
export interface CardOpts { palette: Palette; name: string; link: string; period: string }

// ---------- Images ----------

const images = new Map<string, Promise<HTMLImageElement | null>>();

function load(src?: string): Promise<HTMLImageElement | null> {
  if (!src) return Promise.resolve(null);
  let p = images.get(src);
  if (!p) {
    p = new Promise((res) => {
      const img = new Image();
      img.decoding = "async";
      img.onload = () => res(img);
      img.onerror = () => res(null);
      img.src = src;
    });
    images.set(src, p);
  }
  return p;
}

// The artwork each variant draws, loaded before drawing starts.
function artFor(v: Variant, r: Recap): TopItem[] {
  switch (v) {
    case "overview": return r.top.artists.slice(0, 4);
    case "artist": return r.top.artists.slice(0, 5);
    case "tracks": return r.top.tracks.slice(0, 1);
    case "albums": return r.top.albums.slice(0, 4);
    case "discoveries": return r.discoveries.top_artists.slice(0, 3);
  }
  return [];
}

// Text waits for Inter, so the first card isn't drawn in a fallback font.
let fonts: Promise<unknown> | null = null;
const FONT = `"Inter Variable", Inter, -apple-system, system-ui, sans-serif`;
function fontsReady() {
  fonts ??= Promise.all([400, 500, 700, 800].map((w) => document.fonts.load(`${w} 40px "Inter Variable"`))).catch(() => {});
  return fonts;
}

// ---------- Drawing ----------

type Ctx = CanvasRenderingContext2D;
type Art = Map<string, HTMLImageElement | null>;

// Draws variant v into canvas at the given scale (1 = full size).
export async function drawCard(canvas: HTMLCanvasElement, v: Variant, r: Recap, o: CardOpts, scale = 1) {
  const items = artFor(v, r);
  const [, ...imgs] = await Promise.all([fontsReady(), ...items.map((i) => load(i.image))]);
  const art: Art = new Map(items.map((it, i) => [key(it), imgs[i] as HTMLImageElement | null]));
  canvas.width = Math.round(CARD_W * scale);
  canvas.height = Math.round(CARD_H * scale);
  const c = canvas.getContext("2d")!;
  c.setTransform(scale, 0, 0, scale, 0, 0);
  background(c, o.palette);
  const d = new Draw(c, o.palette, art);
  header(d, o);
  switch (v) {
    case "overview": overview(d, r); break;
    case "minutes": minutes(d, r); break;
    case "artist": topArtist(d, r); break;
    case "tracks": topList(d, r.top.tracks, "Top tracks", false); break;
    case "albums": topAlbums(d, r); break;
    case "discoveries": discoveries(d, r); break;
  }
  footer(d, o);
}

export function cardBlob(canvas: HTMLCanvasElement): Promise<Blob> {
  return new Promise((res, rej) => canvas.toBlob((b) => (b ? res(b) : rej(new Error("no image"))), "image/png"));
}

const key = (it: TopItem) => `${it.id ?? ""}|${it.name}|${it.image ?? ""}`;
const PAD = 96;
const INNER = CARD_W - PAD * 2;

function background(c: Ctx, p: Palette) {
  const g = c.createLinearGradient(0, 0, CARD_W * 0.4, CARD_H);
  g.addColorStop(0, p.bg);
  g.addColorStop(1, p.bg2);
  c.fillStyle = g;
  c.fillRect(0, 0, CARD_W, CARD_H);
}

class Draw {
  constructor(public c: Ctx, public p: Palette, public art: Art) {}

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

  // s cut with an ellipsis to fit max pixels in the current font.
  fit(s: string, max: number) {
    const c = this.c;
    if (c.measureText(s).width <= max) return s;
    let lo = 0, hi = s.length;
    while (lo < hi) {
      const mid = (lo + hi + 1) >> 1;
      if (c.measureText(s.slice(0, mid).trimEnd() + "…").width <= max) lo = mid; else hi = mid - 1;
    }
    return s.slice(0, lo).trimEnd() + "…";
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
      c.fillText((it.name || "?").trim().charAt(0).toUpperCase(), x + size / 2, y + size / 2 + size * 0.02);
      c.globalAlpha = 1;
    }
    c.restore();
  }
}

function header(d: Draw, o: CardOpts) {
  d.text(o.period, PAD, PAD + 44, 40, 600, 0.62, { max: INNER });
}

function footer(d: Draw, o: CardOpts) {
  const y = CARD_H - PAD;
  d.text(o.name || "Recap", PAD, y, 36, 700, 1, { max: INNER / 2 });
  if (o.link) d.text(o.link, CARD_W - PAD, y, 30, 400, 0.62, { align: "right", max: INNER / 2 });
}

const plays = (n: number) => `${fmtNum(n)} ${n === 1 ? "play" : "plays"}`;
const minutesOf = (r: Recap) => r.totals.listened_ms / 60000;

// Change against the previous period, or "" when there is none.
function change(now: number, before?: number) {
  if (!before || before < 1) return "";
  const pct = Math.round(((now - before) / before) * 100);
  return `${pct > 0 ? "+" : pct < 0 ? "−" : "±"}${Math.abs(pct)}% vs before`;
}

// A numbered list: rank, title and subtitle, plays on the right.
function list(d: Draw, items: TopItem[], x: number, y: number, w: number, row = 96, size = 40, withPlays = true) {
  items.slice(0, 5).forEach((it, i) => {
    const top = y + i * row;
    d.text(String(i + 1), x, top + size, size, 700, 0.38);
    const tx = x + size * 1.4;
    const tw = w - (tx - x) - (withPlays ? size * 3 : 0);
    d.text(it.name, tx, top + size, size, 600, 1, { max: tw });
    if (it.artist) d.text(it.artist, tx, top + size + size * 0.95, size * 0.72, 400, 0.62, { max: tw });
    if (withPlays) d.text(fmtNum(it.plays), x + w, top + size, size * 0.8, 500, 0.62, { align: "right" });
  });
}

function overview(d: Draw, r: Recap) {
  const y0 = 260;
  const gap = 24, size = (INNER - gap) / 2;
  const tops = r.top.artists.slice(0, 4);
  tops.forEach((it, i) => d.cover(it, PAD + (i % 2) * (size + gap), y0 + Math.floor(i / 2) * (size + gap), size));
  let y = y0 + (tops.length > 2 ? 2 : 1) * (size + gap) + 40;
  const half = INNER / 2;
  d.text("Minutes", PAD, y + 30, 30, 500, 0.62);
  d.text(fmtNum(minutesOf(r)), PAD, y + 120, 88, 800, 1, { max: half - 20 });
  d.text("Plays", PAD + half, y + 30, 30, 500, 0.62);
  d.text(fmtNum(r.totals.plays), PAD + half, y + 120, 88, 800, 1, { max: half - 20 });
  y += 200;
  d.text("Top artists", PAD, y, 30, 500, 0.62);
  d.text("Top tracks", PAD + half, y, 30, 500, 0.62);
  y += 24;
  const small = (items: TopItem[], x: number) => items.slice(0, 5).forEach((it, i) => {
    d.text(`${i + 1}`, x, y + 44 + i * 62, 34, 700, 0.38);
    d.text(it.name, x + 44, y + 44 + i * 62, 34, 600, 1, { max: half - 70 });
  });
  small(r.top.artists, PAD);
  small(r.top.tracks, PAD + half);
}

function minutes(d: Draw, r: Recap) {
  const cy = CARD_H / 2 - 120;
  const m = minutesOf(r);
  d.text("Minutes listened", CARD_W / 2, cy - 170, 48, 500, 0.62, { align: "center" });
  d.text(fmtNum(m), CARD_W / 2, cy + 20, m >= 1e6 ? 170 : 220, 800, 1, { align: "center", max: INNER, color: d.p.accent });
  const ch = change(m, r.previous_totals ? r.previous_totals.listened_ms / 60000 : undefined);
  if (ch) d.text(ch, CARD_W / 2, cy + 110, 40, 600, 0.62, { align: "center" });
  const stats: [string, number][] = [["Plays", r.totals.plays], ["Artists", r.totals.distinct_artists], ["Tracks", r.totals.distinct_tracks]];
  const col = INNER / 3, y = cy + 360;
  stats.forEach(([label, n], i) => {
    const x = PAD + col * i + col / 2;
    d.text(fmtNum(n), x, y, 72, 800, 1, { align: "center", max: col - 20 });
    d.text(label, x, y + 56, 32, 500, 0.62, { align: "center" });
  });
}

function topArtist(d: Draw, r: Recap) {
  const [first, ...rest] = r.top.artists;
  d.text("Top artist", PAD, 250, 48, 500, 0.62);
  const size = 640;
  d.cover(first, (CARD_W - size) / 2, 320, size, true);
  d.text(first.name, CARD_W / 2, 1080, 84, 800, 1, { align: "center", max: INNER });
  d.text(plays(first.plays), CARD_W / 2, 1150, 40, 500, 1, { align: "center", color: d.p.accent });
  if (rest.length) {
    const y = 1260, size2 = 72;
    rest.slice(0, 4).forEach((it, i) => {
      const top = y + i * 104;
      d.text(String(i + 2), PAD, top + 50, 40, 700, 0.38);
      d.cover(it, PAD + 60, top, size2, true);
      d.text(it.name, PAD + 160, top + 50, 40, 600, 1, { max: INNER - 160 - 140 });
      d.text(fmtNum(it.plays), CARD_W - PAD, top + 50, 34, 500, 0.62, { align: "right" });
    });
  }
}

function topList(d: Draw, items: TopItem[], title: string, round: boolean) {
  d.text(title, PAD, 250, 48, 500, 0.62);
  const size = 560;
  d.cover(items[0], (CARD_W - size) / 2, 320, size, round);
  list(d, items, PAD, 960, INNER, 132, 48);
}

function topAlbums(d: Draw, r: Recap) {
  const items = r.top.albums;
  d.text("Top albums", PAD, 250, 48, 500, 0.62);
  const gap = 24, size = (INNER - gap) / 2;
  items.slice(0, 4).forEach((it, i) => d.cover(it, PAD + (i % 2) * (size + gap), 300 + Math.floor(i / 2) * (size + gap), size));
  const rows = items.length > 2 ? 2 : 1;
  list(d, items, PAD, 300 + rows * (size + gap) + 30, INNER, 104, 40);
}

function discoveries(d: Draw, r: Recap) {
  const x = r.discoveries;
  d.text("New to me", PAD, 250, 48, 500, 0.62);
  d.text(`${fmtNum(x.artists)} ${x.artists === 1 ? "artist" : "artists"}`, PAD, 400, 120, 800, 1, { max: INNER, color: d.p.accent });
  d.text(`${fmtNum(x.tracks)} ${x.tracks === 1 ? "track" : "tracks"}`, PAD, 520, 96, 800, 1, { max: INNER });
  const tops = x.top_artists.slice(0, 3);
  const gap = 32, size = (INNER - gap * 2) / 3;
  tops.forEach((it, i) => d.cover(it, PAD + i * (size + gap), 620, size, true));
  const y = tops.length ? 620 + size + 80 : 640;
  if (x.top_artists.length) {
    d.text("Top new artists", PAD, y, 32, 500, 0.62);
    list(d, x.top_artists, PAD, y + 30, INNER, 96, 40);
  }
  if (x.top_tracks.length && y + 30 + x.top_artists.length * 96 < CARD_H - 520) {
    const y2 = y + 30 + Math.min(5, x.top_artists.length) * 96 + 50;
    d.text("Top new tracks", PAD, y2, 32, 500, 0.62);
    list(d, x.top_tracks.slice(0, 3), PAD, y2 + 30, INNER, 104, 40);
  }
}
