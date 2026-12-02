// Colours for the share cards: reading theme colours, keeping text readable on
// them, and turning an image background into a gradient.

type Rgb = [number, number, number];

let probe: CanvasRenderingContext2D | null = null;

// Any CSS colour as RGB (alpha ignored), or null if it isn't one. The canvas
// does the parsing, so "#fff", "rgb(…)" and named colours all work.
export function parseColor(s: string): Rgb | null {
  probe ??= document.createElement("canvas").getContext("2d");
  if (!probe || !s) return null;
  const read = (sentinel: string) => {
    probe!.fillStyle = sentinel;
    probe!.fillStyle = s.trim();
    return String(probe!.fillStyle);
  };
  const a = read("#000000");
  if (a !== read("#ffffff")) return null; // unchanged from the sentinel: not a colour
  const hex = /^#([0-9a-f]{6})$/i.exec(a);
  if (hex) {
    const n = parseInt(hex[1], 16);
    return [n >> 16, (n >> 8) & 255, n & 255];
  }
  const m = /rgba?\(([\d.]+),\s*([\d.]+),\s*([\d.]+)/.exec(a);
  return m ? [+m[1], +m[2], +m[3]] : null;
}

export const toHex = (c: Rgb) => "#" + c.map((v) => Math.round(Math.max(0, Math.min(255, v))).toString(16).padStart(2, "0")).join("");

// t = 0 gives a, t = 1 gives b.
const mix = (a: Rgb, b: Rgb, t: number): Rgb => [a[0] + (b[0] - a[0]) * t, a[1] + (b[1] - a[1]) * t, a[2] + (b[2] - a[2]) * t];

// WCAG relative luminance and contrast ratio.
function luminance(c: Rgb) {
  const [r, g, b] = c.map((v) => {
    const s = v / 255;
    return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}
function contrast(a: Rgb, b: Rgb) {
  const [x, y] = [luminance(a), luminance(b)].sort((p, q) => q - p);
  return (x + 0.05) / (y + 0.05);
}

const WHITE: Rgb = [255, 255, 255];
const INK: Rgb = [20, 20, 20];
// Secondary text is drawn at this opacity (see cards.ts).
const SECONDARY = 0.62;

// Text on bg passes when primary text reaches 4.5:1 and secondary text 3:1
// (it is all 24px or larger).
const readableOn = (fg: Rgb, bg: Rgb) => contrast(fg, bg) >= 4.5 && contrast(mix(bg, fg, SECONDARY), bg) >= 3;

// The least shift of bg toward `away` that makes fg readable on it.
function settle(bg: Rgb, fg: Rgb, away: Rgb): Rgb {
  if (readableOn(fg, bg)) return bg;
  let lo = 0, hi = 1;
  for (let i = 0; i < 16; i++) {
    const t = (lo + hi) / 2;
    if (readableOn(fg, mix(bg, away, t))) hi = t; else lo = t;
  }
  return mix(bg, away, hi);
}

export interface Colors { bg: string; bg2: string; fg: string; accent: string }

// A card palette from two background colours and an accent. Text is white or
// near-black, whichever reads better across both ends; an end it doesn't read
// on is darkened or lightened just enough. The accent is pulled toward the
// text colour until icons stand out (3:1) from both ends.
export function readable(bg: string, bg2: string, accent: string, fallback: Colors): Colors {
  const a = parseColor(bg), b = parseColor(bg2) ?? a;
  if (!a || !b) return fallback;
  const worst = (fg: Rgb) => Math.min(contrast(fg, a), contrast(fg, b));
  const fg = worst(WHITE) >= worst(INK) ? WHITE : INK;
  const away = fg === WHITE ? ([0, 0, 0] as Rgb) : WHITE;
  const x = settle(a, fg, away), y = settle(b, fg, away);
  let acc = parseColor(accent) ?? fg;
  for (let t = 0; t < 1 && Math.min(contrast(acc, x), contrast(acc, y)) < 3; t += 0.05) acc = mix(acc, fg, 0.05 / (1 - t));
  return { bg: toHex(x), bg2: toHex(y), fg: toHex(fg), accent: toHex(acc) };
}

// ---------- Image backgrounds ----------

// The colour of pixels from..to (RGBA data): the average of the most common
// hue, weighted toward colourful pixels, so a busy image doesn't average out
// to grey. A near-grey stretch gives its plain average.
function dominant(d: Uint8ClampedArray, from: number, to: number): Rgb {
  const bins = Array.from({ length: 12 }, () => ({ w: 0, s: [0, 0, 0] }));
  const all = { w: 0, s: [0, 0, 0] };
  for (let p = from; p < to; p++) {
    const i = p * 4, a = d[i + 3] / 255;
    const r = d[i], g = d[i + 1], b = d[i + 2];
    const max = Math.max(r, g, b), min = Math.min(r, g, b), c = max ? (max - min) / max : 0;
    all.w += a; all.s[0] += r * a; all.s[1] += g * a; all.s[2] += b * a;
    if (max === min) continue;
    let h = max === r ? ((g - b) / (max - min)) % 6 : max === g ? (b - r) / (max - min) + 2 : (r - g) / (max - min) + 4;
    if (h < 0) h += 6;
    const bin = bins[Math.floor(h * 2) % 12], wt = a * c * c;
    bin.w += wt; bin.s[0] += r * wt; bin.s[1] += g * wt; bin.s[2] += b * wt;
  }
  const best = bins.reduce((x, y) => (y.w > x.w ? y : x));
  const pick = best.w / Math.max(all.w, 1) >= 0.02 ? best : all;
  return pick.w ? [pick.s[0] / pick.w, pick.s[1] / pick.w, pick.s[2] / pick.w] : [0, 0, 0];
}

const sampled = new Map<string, Promise<[Rgb, Rgb] | null>>();

// The average colours of the top and bottom thirds of an image, or null when
// it can't be read: it failed to load, or it's on another site that doesn't
// allow it (CORS). Failures aren't remembered, so a later try can work.
function sample(src: string): Promise<[Rgb, Rgb] | null> {
  let p = sampled.get(src);
  if (!p) {
    p = new Promise((res) => {
      const img = new Image();
      img.crossOrigin = "anonymous";
      img.onload = () => {
        try {
          const w = 12, h = 18;
          const cv = document.createElement("canvas");
          cv.width = w;
          cv.height = h;
          const c = cv.getContext("2d")!;
          c.drawImage(img, 0, 0, w, h);
          const d = c.getImageData(0, 0, w, h).data;
          res([dominant(d, 0, w * (h / 3)), dominant(d, w * ((h * 2) / 3), w * h)]);
        } catch {
          res(null);
        }
      };
      img.onerror = () => res(null);
      img.src = src;
    });
    sampled.set(src, p);
    p.then((v) => { if (!v) sampled.delete(src); });
  }
  return p;
}

// An image background as two gradient colours, dimmed the way the page dims
// it, or null when the image can't be read.
export async function imageGradient(src: string, dim: number): Promise<[string, string] | null> {
  const v = await sample(src);
  if (!v) return null;
  const k = 1 - Math.max(0, Math.min(1, dim));
  return [toHex(v[0].map((x) => x * k) as Rgb), toHex(v[1].map((x) => x * k) as Rgb)];
}
