// The work of motion.ts useMoves and usePaced (the rules are said there). Its own file: brought
// after the first screen.
import { createElement, useEffect, useRef, useState, type ReactNode } from "react";
import { wasFlip } from "./pending";
import { movedFor } from "./seen";
import { motion, reduced } from "./motion";
import { moveLog } from "./motionlog";

/** A list's rows as useMoves follows them: the order last drawn and the one being drawn; where
 *  the rows were, read before a change of order; which list it is. */
export type Moves = { drawn?: string; next?: string; before?: Spots | null; scope?: string };

/** As the list is drawn. */
export function draws(s: Moves, root: HTMLElement | null, order: string, scope = "") {
  // Another list in the same place (the next chat): nothing of it was anywhere before.
  if (scope !== (s.scope ?? "")) ((s.scope = scope), (s.drawn = undefined), (s.before = null));
  s.next = order;
  if (order !== s.drawn && s.drawn !== undefined && !s.before && root) s.before = spotsOf(root);
}

/** Once it is drawn. */
export function drawn(s: Moves, root: HTMLElement | null, enter: boolean) {
  const before = s.before;
  const moved = s.drawn !== undefined && s.next !== s.drawn;
  s.drawn = s.next;
  s.before = null;
  if (moved && before && root) play(root, before, enter);
}

/** When the user last did something (a press, a key, a drop): what changes right after is theirs,
 *  and is not made to wait. */
let actedAt = -1e9;
if (typeof window !== "undefined") for (const k of ["pointerup", "keydown", "drop"]) addEventListener(k, () => (actedAt = performance.now()), true);
const ACTED = 1500;

/** The beat: at most one change of order a beat in a list that reorders of itself. */
export const BEAT = 700;
/** How long a change of order waits (ms; 0: it is drawn now), the last drawn at last: the first
 *  after a quiet beat is drawn at once, one that follows another within the beat at the beat's
 *  end; the user's own never waits. */
export function paceWait(last: number, now = performance.now(), urgent = now - actedAt < ACTED): number {
  return urgent ? 0 : Math.max(0, last + BEAT - now);
}

/** Where each row marked data-flip="<key>" inside root is drawn now (with a move under way, where
 *  that has it), from root's own corner: scrolling, and root itself moving, are no movement. A
 *  row in a part held at root's top as it scrolls (sticky, marked data-held: the sidebar's 收藏)
 *  is where it is on the screen: root's scroll changing does not move it.
 *  null: root is not shown (every row reads as at its corner). */
type Spots = Map<string, { x: number; y: number }>;
export function spotsOf(root: HTMLElement): Spots | null {
  if (root.offsetParent === null) return null;
  const o = root.getBoundingClientRect();
  const out: Spots = new Map();
  for (const el of root.querySelectorAll<HTMLElement>("[data-flip]")) {
    const r = el.getBoundingClientRect();
    const held = el.closest("[data-held]");
    out.set(el.dataset.flip!, { x: r.left - o.left + root.scrollLeft, y: r.top - o.top + (held && root.contains(held) ? 0 : root.scrollTop) });
  }
  return out;
}

/** How a row goes from where it was (dx, dy from where it is) to its place: the reorder's time,
 *  the long move's for one going far. */
export const moveOf = (dx: number, dy: number): { frames: Keyframe[]; duration: number } => ({ frames: [{ transform: `translate(${dx}px,${dy}px)` }, { transform: "none" }], duration: motion.dur(Math.abs(dy) > 160 ? 4 : 3) });

const moving = new WeakMap<Element, Animation[]>();

/** The rows of root, drawn in their new places, moved there from where before has them. */
export function play(root: HTMLElement, before: Spots, enter: boolean) {
  if (document.hidden) return;
  const calm = reduced();
  const rows = [...root.querySelectorAll<HTMLElement>("[data-flip]")];
  // Those still moving are let go first: read where the layout has them, not where they are drawn.
  for (const el of rows) for (const a of moving.get(el) ?? []) a.cancel();
  const now = spotsOf(root);
  if (!now) return;
  const ease = motion.ease("out");
  const delay = 0;
  let long = 0;
  const played: number[] = [];
  for (const el of rows) {
    const flipKey = el.dataset.flip!;
    const prevKey = wasFlip(flipKey);
    const was = before.get(flipKey) ?? (prevKey ? before.get(prevKey) : undefined);
    const at = now.get(el.dataset.flip!)!;
    if (!was) {
      // One not seen comes in unseen.
      if (enter && movedFor(el, 0, innerHeight, Infinity).length) el.animate(calm ? [{ opacity: 0 }, { opacity: 1 }] : [{ opacity: 0, transform: "translateY(-4px)" }, { opacity: 1, transform: "none" }], { duration: calm ? motion.dur(1) : motion.dur(2), easing: ease, delay: calm ? 0 : 40, fill: "backwards" });
      continue;
    }
    const dx = was.x - at.x;
    const dy = was.y - at.y;
    if (calm || (Math.abs(dx) < 0.5 && Math.abs(dy) < 0.5)) continue;
    const m = moveOf(dx, dy);
    // On what is seen of it at some moment of the move (seen.ts): a row not seen is not moved, a
    // row taller than the screen twice over is moved by its parts seen.
    const on = movedFor(el, Math.min(0, -dy), innerHeight + Math.max(0, -dy), innerHeight * 2);
    if (!on.length) continue;
    moving.set(el, on.map((x) => x.animate(m.frames, { duration: m.duration, easing: ease, delay, fill: "backwards" })));
    played.push(Math.round(dy));
    long = Math.max(long, m.duration);
  }
  moveLog("moves.play", "reorder", { ms: Math.round(delay + long), n: played.length, dy: played.reduce((m, d) => (Math.abs(d) > Math.abs(m) ? d : m), 0), note: `${root.getAttribute("role") ?? root.tagName.toLowerCase()}${delay ? ` wait ${Math.round(delay)}` : ""}` });
}

/** How long one leaving takes (motion.css g-depart): its fading. */
export const departs = () => motion.fade();

/** items, with those just gone kept a while where they were, marked leaving (drawn .g-depart: they
 *  fade), so that a row that goes does not vanish at once. keep can skip rows recycled off screen. */
export function useLeaving<T>(items: T[], key: (x: T) => string, keep?: (item: T) => boolean): { item: T; leaving: boolean }[] {
  const last = useRef<{ item: T; leaving: boolean }[]>([]);
  const gone = useRef(new Map<string, number>());
  const [, tick] = useState(0);
  const now = new Set(items.map(key));
  const out: { item: T; leaving: boolean }[] = [];
  // In the order they were: those still here as they are now, the gone where they stood.
  const fresh = new Map(items.map((x) => [key(x), x]));
  for (const x of last.current) {
    const k = key(x.item);
    if (now.has(k)) out.push({ item: fresh.get(k)!, leaving: false });
    else if (!keep || keep(x.item)) {
      if (!gone.current.has(k)) (gone.current.set(k, performance.now()), moveLog("leaving", "leave", { note: k.slice(0, 16), ms: Math.round(departs()) }));
      if (performance.now() - gone.current.get(k)! < departs()) out.push({ item: x.item, leaving: true });
    }
  }
  for (const x of items) if (!out.some((o) => !o.leaving && key(o.item) === key(x))) out.push({ item: x, leaving: false });
  for (const k of [...gone.current.keys()]) if (now.has(k) || !out.some((o) => o.leaving && key(o.item) === k)) gone.current.delete(k);
  last.current = out;
  const leaving = out.some((o) => o.leaving);
  useEffect(() => {
    if (!leaving) return;
    const t = setTimeout(() => tick((n) => n + 1), departs() + 20);
    return () => clearTimeout(t);
  });
  return out;
}

/** A list whose items, once gone, fade where they were, then go (useLeaving, .g-depart) rather
 *  than vanish. draw: an item, and whether it is leaving. The same two boxes either way (unseen
 *  by the layout till it leaves): drawn in another kind of box to leave, the item was taken out
 *  and put in again for its own fading out. */
export function Leaving<T>({ items, keyOf, draw }: { items: T[]; keyOf: (x: T) => string; draw: (x: T, leaving: boolean) => ReactNode }) {
  return useLeaving(items, keyOf).map(({ item, leaving }) =>
    createElement("div", { key: keyOf(item), "aria-hidden": leaving || undefined, className: leaving ? "g-depart" : "contents" }, createElement("div", { className: leaving ? undefined : "contents" }, draw(item, leaving))),
  );
}
