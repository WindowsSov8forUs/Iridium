// A row of keys wider than its place, paged (kumo, 2026-12-01: the + panel's computers ran past its
// edge, scrolled sideways only, which a mouse does not find, and a key was cut in half). At an end
// with more past it a small key (‹ ›) over the row's faded edge; pressed, the row moves by about
// what is seen, so the first key whole at the edge it starts from (none cut there). The key picked
// (aria-pressed) is brought into view as the row is first drawn; one pressed later stays where it is
// (kumo, 2026-12-15: "用户手点完的地方别乱动"). The wheel,
// a trackpad and a finger scroll it as before; the row's width is its place's, the keys over it.
// It writes only its own sideways scroll (the browser's smooth scroll; at once with reduced motion).
import { ChevronLeft, ChevronRight } from "lucide-react";
import { useLayoutEffect, useRef, useState, type CSSProperties, type ReactNode } from "react";
import { cn } from "./ui";

/** What a paging key takes of the row's edge: the row's padding, the key, a little air. */
export const KEY_ROOM = 36;

/** A key of the row, where it is along it. */
export type Span = { left: number; right: number };
/** The row's scroll: at, its place; width, what is seen; max, the furthest it goes. */
export type View = { at: number; width: number; max: number };

const clamp = (v: View, x: number) => Math.max(0, Math.min(v.max, Math.round(x)));

/** Which ends have more past them: back (the start), on (the end). Nothing past either when it
 *  fits. */
export function rowEdges(v: View): { back: boolean; on: boolean } {
  return { back: v.at > 1, on: v.at < v.max - 1 };
}

/** Where a paging key (dir 1: on, -1: back) takes the row: on, the first key not whole before the
 *  end's key leads, just past the start's; back, the first not whole after the start's key ends the
 *  page, the one leading it whole. */
export function rowPage(spans: Span[], v: View, dir: 1 | -1, room = KEY_ROOM): number {
  if (dir > 0) {
    const end = v.at + v.width - room;
    const next = spans.find((s) => s.right > end + 0.5);
    if (!next) return v.max;
    const to = next.left - room;
    // One wider than what is seen: on by what is seen, never stuck.
    return clamp(v, to > v.at ? to : v.at + v.width - 2 * room);
  }
  const start = v.at + room;
  const prev = spans.findLast((s) => s.left < start - 0.5);
  if (!prev) return 0;
  const to = prev.right - (v.width - room);
  if (to <= 0) return 0;
  const lead = spans.find((s) => s.left >= to + room - 0.5);
  const at = lead ? lead.left - room : to;
  return clamp(v, at < v.at ? at : v.at - v.width + 2 * room);
}

/** Where the row goes for span to be seen whole, clear of the keys at its ends; null: it is.
 *  spans (the row's keys): going on, a key leads whole past the key back, as on every page (kumo,
 *  2026-12-01: the one before the picked was cut under ‹ as the menu opened). */
export function rowShow(s: Span, v: View, room = KEY_ROOM, spans?: Span[]): number | null {
  const { back, on } = rowEdges(v);
  if (s.left < v.at + (back ? room : 0) - 0.5) return clamp(v, s.left - room);
  if (s.right > v.at + v.width - (on ? room : 0) + 0.5) {
    const to = s.right - v.width + room;
    if (to <= 0) return 0;
    const lead = spans?.find((x) => x.left - room >= to - 0.5 && x.left <= s.left + 0.5);
    return clamp(v, lead ? lead.left - room : to);
  }
  return null;
}

/** How far the row's last page starts (natural: where it would end, its max as it is) so that
 *  one key leads it whole past the key back, like every page before it: the first key's start
 *  (less room) at or past natural; natural itself when it fits or none is. */
export function rowLast(spans: Span[], natural: number, room = KEY_ROOM): number {
  if (natural <= 0) return natural;
  const s = spans.find((x) => x.left - room >= natural - 0.5);
  return s ? s.left - room : natural;
}

const viewOf = (el: HTMLElement): View => ({ at: el.scrollLeft, width: el.clientWidth, max: Math.max(0, el.scrollWidth - el.clientWidth) });
const spanOf = (el: HTMLElement): Span => ({ left: el.offsetLeft, right: el.offsetLeft + el.offsetWidth });

/** The row: children, its keys (each a direct child; the one picked aria-pressed). className: its
 *  place (the wrapper's size and margins); row: the scroller's own (its padding, its gap). picked:
 *  what is picked, brought into view as the row is first drawn (not as it changes). */
export function PagedRow({ className, row, picked, labels, whole, tall, children }: {
  className?: string;
  row?: string;
  picked?: string;
  labels: { back: string; on: string };
  whole?: boolean;
  /** Its keys have two lines: the paging keys stand at their middle. */
  tall?: boolean;
  children: ReactNode;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const [edge, setEdge] = useState({ back: false, on: false });
  // Room after the last key (rowLast): the last page, too, starts with one whole.
  const [tail, setTail] = useState(0);
  const keysOf = (el: HTMLElement) => [...el.children].filter((c) => !(c as HTMLElement).dataset.tail) as HTMLElement[];
  const look = () => {
    const el = ref.current;
    if (!el) return;
    const v = viewOf(el);
    const e = rowEdges(v);
    setEdge((x) => (x.back === e.back && x.on === e.on ? x : e));
    const keys = keysOf(el);
    const spans = keys.map(spanOf);
    // Leave partial keys for the next page. Clip their hit area too, keeping the
    // shadow of the last whole key within the gap.
    if (whole) {
      const first = spans.find((s) => s.left >= v.at + (e.back ? KEY_ROOM : 0) - 1);
      const last = spans.findLast((s) => s.right <= v.at + v.width - (e.on ? KEY_ROOM : 0) + 1);
      const left = first && e.back ? first.left - v.at - 2 : 0;
      const right = last && e.on ? v.width + v.at - last.right - 2 : 0;
      el.style.clipPath = first && last && first.left <= last.left ? `inset(0 ${right}px 0 ${left}px)` : "";
    }
    const last = keys.at(-1);
    if (!last) return;
    const end = last.offsetLeft + last.offsetWidth;
    const spacer = el.querySelector<HTMLElement>(":scope > [data-tail]");
    const gap = parseFloat(getComputedStyle(el).columnGap) || 0;
    const pad = el.scrollWidth - (spacer ? spacer.offsetLeft + spacer.offsetWidth : end);
    const natural = end + pad - el.clientWidth;
    const want = Math.max(0, Math.round(rowLast(spans, natural) - natural));
    const w = want > 0 ? want - gap : 0;
    setTail((x) => (Math.abs(x - w) < 1 ? x : Math.max(0, w)));
  };
  const go = (to: number, now?: boolean) => ref.current?.scrollTo({ left: to, behavior: now ? "instant" : "auto" });
  // The one picked into view: at once as the row first has it and its width (a popup's is laid out
  // after its first draw; the computers come after the page); once only. shown: it was.
  const shown = useRef(false);
  const show = () => {
    const el = ref.current;
    if (!el || !el.clientWidth || shown.current) return;
    // Not drawn yet (the computers still to come): when it is.
    const on = el.querySelector<HTMLElement>(":scope > [aria-pressed=true]");
    if (!on) return;
    const to = rowShow(spanOf(on), viewOf(el), KEY_ROOM, keysOf(el).map(spanOf));
    if (to !== null) go(to, true);
    // A menu opening focuses its first key a frame later, which scrolls the row back to it: put
    // again once that is done.
    requestAnimationFrame(() =>
      requestAnimationFrame(() => {
        const again = ref.current && on.isConnected ? rowShow(spanOf(on), viewOf(ref.current), KEY_ROOM, keysOf(ref.current).map(spanOf)) : null;
        if (again !== null) go(again, true);
      }),
    );
    shown.current = true;
  };
  useLayoutEffect(() => (show(), look()), [picked]);
  // Its keys come and go (computers connecting), its width settles: the ends looked at again.
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    const ro = new ResizeObserver(() => (show(), look()));
    ro.observe(el);
    for (const c of el.children) ro.observe(c);
    return () => ro.disconnect();
  });
  const page = (dir: 1 | -1) => {
    const el = ref.current;
    if (el) go(rowPage(keysOf(el).map(spanOf), viewOf(el), dir));
  };
  // The edges with more past them fade under their key.
  const fade = (more: boolean) => (more ? "transparent 24px, #000 36px" : "#000 0px");
  const mask = `linear-gradient(to right, ${fade(edge.back)}, #000 calc(100% - 36px), ${edge.on ? "transparent calc(100% - 24px)" : "#000 100%"})`;
  const style: CSSProperties = whole ? { scrollPaddingLeft: KEY_ROOM } : { maskImage: mask, WebkitMaskImage: mask };
  const key = cn("g-press absolute grid size-7 place-items-center rounded-md text-ink-2 outline-none transition-opacity duration-(--dur-1) hover:g-picked hover:text-ink focus-visible:g-picked pointer-coarse:size-9", tall ? "inset-y-0 my-auto" : "top-1");
  return (
    <div className={cn("relative", className)}>
      <div ref={ref} onScroll={look} style={style} className={cn("no-bar relative flex overflow-x-auto scroll-smooth [[data-ir-switching]_&]:scroll-auto", whole && "snap-x snap-mandatory [&>button]:snap-start", row)}>
        {children}
        {tail > 0 && <span data-tail aria-hidden className="shrink-0" style={{ width: tail }} />}
      </div>
      <button type="button" aria-label={labels.back} tabIndex={edge.back ? 0 : -1} inert={!edge.back || undefined} onClick={() => page(-1)} className={cn(key, "left-1", !edge.back && "opacity-0")}>
        <ChevronLeft size={15} />
      </button>
      <button type="button" aria-label={labels.on} tabIndex={edge.on ? 0 : -1} inert={!edge.on || undefined} onClick={() => page(1)} className={cn(key, "right-1", !edge.on && "opacity-0")}>
        <ChevronRight size={15} />
      </button>
    </div>
  );
}
