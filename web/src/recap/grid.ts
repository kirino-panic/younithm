// A flashback's top albums or artists as a square grid of artwork (3 × 3 and
// up), drawn on a canvas like the cards. With captions as a list, the list
// sits beside the grid on a landscape image.

import type { Recap, TopItem } from "../api";
import { fmtNum } from "../format";
import { background, Draw, FONT, fontsReady, footer, header, key, load, me, playCount, tidy, type Art, type CardOpts } from "./cards";

export type GridKind = "albums" | "artists";
export type GridCaptions = "none" | "tiles" | "list";
export interface GridOpts { kind: GridKind; size: 3 | 4 | 5; captions: GridCaptions }

export const GRID_SIZES = [3, 4, 5] as const;

const PAD = 64;
const GAP = 8;
const TOP = 200; // where the grid starts, under the header

// The image's size for these options.
export function gridSize(g: GridOpts) {
  return g.captions === "list" ? { w: 1920, h: 1080 } : { w: 1080, h: 1350 };
}

export async function drawGrid(canvas: HTMLCanvasElement, r: Recap, o: CardOpts, g: GridOpts, scale = 1) {
  r = tidy(r);
  o = { ...o, name: o.name.trim() };
  const items = r.top[g.kind].slice(0, g.size * g.size);
  const all = [...items, ...(o.avatar ? [me(o)] : [])];
  const [, ...imgs] = await Promise.all([fontsReady(), ...all.map((i) => load(i.image))]);
  const art: Art = new Map(all.map((it, i) => [key(it), imgs[i] as HTMLImageElement | null]));
  const { w, h } = gridSize(g);
  canvas.width = Math.round(w * scale);
  canvas.height = Math.round(h * scale);
  const c = canvas.getContext("2d")!;
  c.setTransform(scale, 0, 0, scale, 0, 0);
  background(c, o.palette, w, h);
  const d = new Draw(c, o.palette, art, w, h, PAD);
  header(d, o);

  // The grid is square: full width on portrait, the height between header
  // and footer on landscape.
  const side = g.captions === "list" ? h - TOP - 136 : w - PAD * 2;
  const cell = (side - GAP * (g.size - 1)) / g.size;
  for (let i = 0; i < g.size * g.size; i++) {
    const x = PAD + (i % g.size) * (cell + GAP), y = TOP + Math.floor(i / g.size) * (cell + GAP);
    const it = items[i];
    if (!it) { empty(d, x, y, cell); continue; }
    d.cover(it, x, y, cell);
    if (g.captions === "tiles") caption(d, it, x, y, cell);
  }
  if (g.captions === "list") list(d, items, PAD + side + PAD, TOP, w - PAD * 3 - side, side);
  footer(d, o);
}

// A cell with nothing to show yet.
function empty(d: Draw, x: number, y: number, size: number) {
  const c = d.c;
  c.save();
  c.globalAlpha = 0.08;
  c.fillStyle = d.p.fg;
  c.beginPath();
  c.roundRect(x, y, size, size, Math.max(8, size * 0.04));
  c.fill();
  c.restore();
}

// Name (and artist) over a dark fade at the bottom of the tile.
function caption(d: Draw, it: TopItem, x: number, y: number, size: number) {
  const c = d.c;
  c.save();
  c.beginPath();
  c.roundRect(x, y, size, size, Math.max(8, size * 0.04));
  c.clip();
  const f = c.createLinearGradient(0, y + size * 0.45, 0, y + size);
  f.addColorStop(0, "rgba(0,0,0,0)");
  f.addColorStop(1, "rgba(0,0,0,0.85)");
  c.fillStyle = f;
  c.fillRect(x, y, size, size);
  c.restore();
  const pad = Math.round(size * 0.07), name = Math.round(size * 0.085), sub = Math.round(size * 0.07), max = size - pad * 2;
  const base = y + size - pad;
  if (it.artist) {
    d.text(it.artist, x + pad, base, sub, 500, 0.8, { max, color: "#fff" });
    d.text(it.name, x + pad, base - sub - name * 0.3, name, 700, 1, { max, color: "#fff" });
  } else d.text(it.name, x + pad, base, name, 700, 1, { max, color: "#fff" });
  plays(d, it.plays, x + size, y, size);
}

// The play count on a dark pill in the tile's top right corner.
function plays(d: Draw, n: number, right: number, top: number, size: number) {
  const c = d.c, s = Math.round(size * 0.065), inset = Math.round(size * 0.04), px = s * 0.55;
  c.font = `600 ${s}px ${FONT}`;
  const w = c.measureText(fmtNum(n)).width + s * 0.92 + px * 2, h = s * 1.7;
  const x = right - inset - w, y = top + inset;
  c.save();
  c.fillStyle = "rgba(0,0,0,0.6)";
  c.beginPath();
  c.roundRect(x, y, w, h, h / 2);
  c.fill();
  c.restore();
  playCount(d, n, right - inset - px, y + h / 2 + s * 0.36, s, 1, "#fff");
}

// Ranked rows in one column, or two once there are more than nine.
function list(d: Draw, items: TopItem[], x: number, y: number, w: number, h: number) {
  const cols = items.length > 9 ? 2 : 1, per = Math.ceil(items.length / cols) || 1;
  const gap = 48, colW = (w - gap * (cols - 1)) / cols, row = h / Math.max(per, 5);
  const size = Math.min(34, Math.round(row * 0.36)), sub = Math.round(size * 0.8);
  items.forEach((it, i) => {
    const cx = x + Math.floor(i / per) * (colW + gap), mid = y + (i % per) * row + row / 2;
    const rank = size * 1.7, tw = colW - rank - size * 3.6;
    d.text(String(i + 1), cx, mid + size * 0.36, size, 700, 0.38);
    if (it.artist) {
      d.text(it.name, cx + rank, mid - size * 0.12, size, 600, 1, { max: tw });
      d.text(it.artist, cx + rank, mid + sub * 1.05, sub, 400, 0.62, { max: tw });
    } else d.text(it.name, cx + rank, mid + size * 0.36, size, 600, 1, { max: tw });
    playCount(d, it.plays, cx + colW, mid + size * 0.36, sub, 0.62);
  });
}
