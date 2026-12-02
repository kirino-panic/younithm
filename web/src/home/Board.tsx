import { createContext, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState, type ComponentProps, type ReactNode } from "react";
import GridLayout, { type Layout } from "react-grid-layout";
import { ArrowDown, ArrowUp, Eye, EyeOff, Maximize2, Minimize2, Palette, Plus, Trash2, Undo2 } from "lucide-react";
import { usePage } from "./PageContext";
import { fitSize, snapX, type Specs } from "./tiles";
import { mirrorsDesktop, mobileLayout, newId, type BoardDoc, type MobileItem, type PageDoc, type TileDef, type TileType } from "./doc";
import { PersonalizePanel } from "./PersonalizePanel";
import { Modal, Segmented, Switch, useToast } from "../ui";

// A page of tiles the owner arranges: a 12-column grid on desktop, a
// two-column flow on phones. The home and recap pages each have one, kept in
// the same page document and edited with the same rail button.

// The grid at its box's width. The width is read before the first paint and
// kept current as the box resizes, so the tiles never show at a guessed width
// and slide into place.
function Grid(props: Omit<ComponentProps<typeof GridLayout>, "width">) {
  const ref = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(0);
  useLayoutEffect(() => {
    const el = ref.current!;
    setWidth(el.offsetWidth);
    const ro = new ResizeObserver(() => setWidth(el.offsetWidth));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  return <div ref={ref}>{width > 0 && <GridLayout {...props} width={width} />}</div>;
}
const ADD = "__add";

// Where a board lives in the page document.
export interface BoardLens {
  get: (d: PageDoc) => BoardDoc;
  set: (d: PageDoc, b: BoardDoc) => PageDoc;
}

// Extra controls in a tile's popover, past its size and options.
export type MoreOptions = (t: TileDef, setOpt: (k: string, v: unknown) => void) => ReactNode;

interface BoardCtx { specs: Specs; update: (fn: (b: BoardDoc) => BoardDoc) => void; more?: MoreOptions }
const Ctx = createContext<BoardCtx | null>(null);
const useBoard = () => useContext(Ctx)!;

export function useNarrow() {
  const q = "(max-width: 719px)";
  const [narrow, set] = useState(() => window.matchMedia(q).matches);
  useEffect(() => {
    const m = window.matchMedia(q);
    const h = () => set(m.matches);
    m.addEventListener("change", h);
    return () => m.removeEventListener("change", h);
  }, []);
  return narrow;
}

export function Board({ specs, lens, header, more, show, scope, className = "" }: {
  specs: Specs; lens: BoardLens; header?: ReactNode; more?: MoreOptions;
  show?: (t: TileDef) => boolean; // outside editing, tiles this rejects are left out
  scope: "home" | "recap"; className?: string;
}) {
  const page = usePage();
  const narrow = useNarrow();
  const toast = useToast();
  const [selected, setSelected] = useState<string | null>(null);
  const [picker, setPicker] = useState(false);
  const [theme, setTheme] = useState(false);
  const [view, setView] = useState<"desktop" | "mobile">("desktop");
  const editing = page.editing && !narrow;
  const board = lens.get(page.doc);
  const tiles = editing || !show ? board.tiles : board.tiles.filter(show);
  const update = (fn: (b: BoardDoc) => BoardDoc) => page.update((d) => lens.set(d, fn(lens.get(d))));
  const ctx: BoardCtx = { specs, update, more };

  const mirror = mirrorsDesktop(board);
  useEffect(() => { if (!page.editing) { setSelected(null); setTheme(false); setView("desktop"); } }, [page.editing]);
  useEffect(() => { if (mirror) setView("desktop"); }, [mirror]);

  const layout = useMemo<Layout[]>(() => {
    const l: Layout[] = tiles.map((t) => {
      const spec = specs[t.type];
      if (!spec) return { i: t.id, x: t.x, y: t.y, w: t.w, h: t.h };
      const z = fitSize(spec, t.w, t.h);
      const r = spec.resize;
      return r ? { i: t.id, x: snapX(t.x, z.w), y: t.y, w: z.w, h: z.h, minW: r.minW, minH: r.minH, maxW: r.maxW, maxH: r.maxH, isResizable: editing }
        : { i: t.id, x: snapX(t.x, z.w), y: t.y, w: z.w, h: z.h, isResizable: false };
    });
    if (editing) {
      const bottom = tiles.reduce((m, t) => Math.max(m, t.y + t.h), 0);
      // Full width and pushed far down, so layout compaction always settles it under the last tile.
      l.push({ i: ADD, x: 0, y: bottom + 1000, w: 12, h: 2, isDraggable: false, isResizable: false });
    }
    return l;
  }, [tiles, editing, specs]);

  const commit = (l: Layout[]) => {
    update((b) => ({
      ...b,
      tiles: b.tiles.map((t) => {
        const p = l.find((x) => x.i === t.id);
        return p ? { ...t, x: snapX(p.x, p.w), y: p.y, w: p.w, h: p.h } : t;
      }),
    }));
  };

  const addTile = (type: TileType) => {
    const spec = specs[type]!;
    const bottom = tiles.reduce((m, t) => Math.max(m, t.y + t.h), 0);
    const t: TileDef = { id: newId(), type, x: 0, y: bottom, w: spec.sizes[0].w, h: spec.sizes[0].h, opts: { ...spec.opts } };
    update((b) => ({ ...b, tiles: [...b.tiles, t] }));
    setPicker(false);
    setSelected(t.id);
  };

  const publish = async () => {
    try {
      await page.publish();
      toast({ text: "Saved" });
    } catch {
      toast({ text: "Couldn't save. Try again." });
    }
  };

  const floatbar = editing && (
    <div className="floatbar" onClick={(e) => e.stopPropagation()}>
      <button className="btn btn-icon" onClick={page.undo} disabled={!page.canUndo} aria-label="Undo"><Undo2 size={16} /></button>
      {!mirror && <Segmented label="Layout" value={view} onChange={setView} options={[{ value: "desktop", label: "Desktop" }, { value: "mobile", label: "Mobile" }]} />}
      <button className="btn" onClick={() => setTheme(true)}><Palette size={16} />Personalize</button>
      <button className="btn btn-plain" onClick={page.discard}>Cancel</button>
      <button className="btn btn-primary" onClick={publish}>Done</button>
    </div>
  );

  // Render tiles only once the saved layout is known: the default layout has
  // different tile ids, so showing it first would mount every tile twice.
  if (!page.loaded) return <div className={`page ${className}`} />;

  if (narrow) {
    const shown = new Set(tiles.map((t) => t.id));
    return (
      <Ctx.Provider value={ctx}>
        <div className={`page ${className}`}>
          {header}
          <MobileTiles items={mobileLayout(board).filter((m) => !m.hidden && shown.has(m.id))} tiles={tiles} />
        </div>
      </Ctx.Provider>
    );
  }

  if (editing && view === "mobile") {
    return (
      <Ctx.Provider value={ctx}>
        <div className={`page editing ${className}`}>
          <div className="phone">{header}<MobileTiles items={mobileLayout(board)} tiles={tiles} editable /></div>
          {floatbar}
        </div>
      </Ctx.Provider>
    );
  }

  return (
    <Ctx.Provider value={ctx}>
      <div className={`page${editing ? " editing" : ""} ${className}`} onClick={() => setSelected(null)}>
        {header}
        <Grid
          layout={layout}
          cols={12}
          rowHeight={40}
          margin={[12, 12]}
          containerPadding={[0, 0]}
          isDraggable={editing}
          isResizable={editing}
          compactType="vertical"
          draggableCancel=".no-drag"
          onDragStop={(l, from, to) => {
            if (from.x === to.x && from.y === to.y) setSelected(to.i); // a click, not a drag
            else commit(l);
          }}
          onResizeStop={(l, from, to) => { if (from.w !== to.w || from.h !== to.h) commit(l); }}
        >
          {tiles.map((t) => {
            const spec = specs[t.type];
            if (!spec) return <div key={t.id} />;
            const isSel = selected === t.id;
            return (
              <div key={t.id} className={isSel ? "selected" : ""} style={{ zIndex: isSel ? 5 : undefined }}
                onClick={(e) => { if (editing) { e.stopPropagation(); setSelected(t.id); } }}>
                <div className={`tile tile-${t.type}${spec.plain && !editing ? " tile-plain" : ""}`} style={editing ? { pointerEvents: "auto" } : undefined}>
                  <div style={editing ? { pointerEvents: "none", display: "contents" } : { display: "contents" }}>{spec.render(t)}</div>
                </div>
                {isSel && <TilePopover t={t} mirror={mirror} onClose={() => setSelected(null)} />}
              </div>
            );
          })}
          {editing && (
            <div key={ADD}>
              <button className="add-tile no-drag" onClick={(e) => { e.stopPropagation(); setPicker(true); }}><Plus size={16} />Add tile</button>
            </div>
          )}
        </Grid>

        {floatbar}
        {picker && <TilePicker onPick={addTile} onClose={() => setPicker(false)} />}
        {theme && <PersonalizePanel scope={scope} onClose={() => setTheme(false)} />}
      </div>
    </Ctx.Provider>
  );
}

function TilePopover({ t, mirror, onClose }: { t: TileDef; mirror: boolean; onClose: () => void }) {
  const { specs, update, more } = useBoard();
  const spec = specs[t.type]!;
  const set = (patch: Partial<TileDef>) => update((b) => ({ ...b, tiles: b.tiles.map((x) => (x.id === t.id ? { ...x, ...patch } : x)) }));
  const setOpt = (k: string, v: unknown) => set({ opts: { ...t.opts, [k]: v } });
  const remove = () => { update((b) => ({ ...b, tiles: b.tiles.filter((x) => x.id !== t.id) })); onClose(); };

  return (
    <div className="popover no-drag" style={{ top: 8, right: 8 }} onClick={(e) => e.stopPropagation()} onMouseDown={(e) => e.stopPropagation()}>
      <div className="popover-title">{spec.label}</div>
      {spec.sizes.length > 1 && (
        <label className="row-setting">
          <span className="muted">Size</span>
          <select className="select" style={{ width: 130 }} value={spec.sizes.find((z) => z.w === t.w && z.h === t.h)?.label ?? (spec.resize ? "Custom" : fitSize(spec, t.w, t.h).label)}
            onChange={(e) => { const z = spec.sizes.find((x) => x.label === e.target.value)!; set({ w: z.w, h: z.h, x: snapX(t.x, z.w) }); }}>
            {spec.resize && !spec.sizes.some((z) => z.w === t.w && z.h === t.h) && <option value="Custom">Custom · {t.w}×{t.h}</option>}
            {spec.sizes.map((z) => <option key={z.label} value={z.label}>{z.label} · {z.w}×{z.h}</option>)}
          </select>
        </label>
      )}
      {spec.options.map((o) => (
        <label key={o.key} className="row-setting">
          <span className="muted">{o.label}</span>
          <select className="select" style={{ width: 130 }} value={String(t.opts[o.key] ?? o.fallback?.(t) ?? o.choices[0].value)} onChange={(e) => setOpt(o.key, e.target.value)}>
            {o.choices.map((c) => <option key={c.value} value={c.value}>{c.label}</option>)}
          </select>
        </label>
      ))}
      {more?.(t, setOpt)}
      {mirror && (
        <div className="row-setting">
          <span className="muted">Show on mobile</span>
          <Switch label="Show on mobile" checked={!t.hideMobile} onChange={(v) => set({ hideMobile: !v })} />
        </div>
      )}
      <div className="popover-foot">
        <button className="btn btn-plain btn-icon btn-danger" onClick={remove} aria-label="Remove tile"><Trash2 size={16} /></button>
      </div>
    </div>
  );
}

function TilePicker({ onPick, onClose }: { onPick: (t: TileType) => void; onClose: () => void }) {
  const { specs } = useBoard();
  return (
    <Modal onClose={onClose}>
      <h3 style={{ fontSize: 17 }}>Add tile</h3>
      <div style={{ display: "grid", gridTemplateColumns: "repeat(auto-fill, minmax(140px, 1fr))", gap: 8 }}>
        {(Object.keys(specs) as TileType[]).map((k) => {
          const { icon: Icon, label } = specs[k]!;
          return (
            <button key={k} className="btn" style={{ height: 64, flexDirection: "column", gap: 6 }} onClick={() => onPick(k)}>
              <Icon size={20} strokeWidth={1.8} />{label}
            </button>
          );
        })}
      </div>
    </Modal>
  );
}

// The phone layout: a two-column flow. Public pages render it as is; the
// editor adds controls to move, resize and hide each tile.
function MobileTiles({ items, tiles, editable }: { items: MobileItem[]; tiles: TileDef[]; editable?: boolean }) {
  const { specs, update } = useBoard();
  const byId = new Map(tiles.map((t) => [t.id, t]));
  const patch = (id: string, p: Partial<MobileItem>) =>
    update((b) => ({ ...b, mobile: mobileLayout(b).map((m) => (m.id === id ? { ...m, ...p } : m)) }));
  const move = (i: number, dir: number) =>
    update((b) => {
      const l = mobileLayout(b);
      [l[i], l[i + dir]] = [l[i + dir], l[i]];
      return { ...b, mobile: l };
    });
  return (
    <div className="stack-grid">
      {items.map((m, i) => {
        const t = byId.get(m.id);
        const spec = t && specs[t.type];
        if (!t || !spec) return null;
        const h = spec.mobile === "auto" || spec.mobile === "grow" ? undefined
          : typeof spec.mobile === "number" ? spec.mobile : Math.min(460, Math.max(160, t.h * 34));
        const cls = `tile tile-${t.type}${spec.plain && !editable ? " tile-plain" : ""}${spec.mobile === "grow" ? " tile-auto" : ""}`;
        return (
          <div key={t.id} className={`${m.span === 2 ? "span-2 " : ""}${editable ? "m-edit" : ""}${m.hidden ? " m-hidden" : ""}`} style={{ height: h }}>
            <div className={cls}>{spec.render(t)}</div>
            {editable && (
              <div className="m-ctl" onClick={(e) => e.stopPropagation()}>
                <button className="btn btn-icon" aria-label="Move up" disabled={i === 0} onClick={() => move(i, -1)}><ArrowUp size={15} /></button>
                <button className="btn btn-icon" aria-label="Move down" disabled={i === items.length - 1} onClick={() => move(i, 1)}><ArrowDown size={15} /></button>
                <button className="btn btn-icon" aria-label={m.span === 2 ? "Make half width" : "Make full width"} onClick={() => patch(m.id, { span: m.span === 2 ? 1 : 2 })}>
                  {m.span === 2 ? <Minimize2 size={15} /> : <Maximize2 size={15} />}
                </button>
                <button className="btn btn-icon" aria-label={m.hidden ? "Show on mobile" : "Hide on mobile"} onClick={() => patch(m.id, { hidden: !m.hidden || undefined })}>
                  {m.hidden ? <EyeOff size={15} /> : <Eye size={15} />}
                </button>
              </div>
            )}
          </div>
        );
      })}
    </div>
  );
}
