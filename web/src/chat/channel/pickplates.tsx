// Messages picked, drawn (kumo, 2026-12-03: a card each was a mess, 一个大板块): not each its own
// card but one plate under each run of them, picked one after another: as wide as the column, from
// the head over the first (its face, name and time with it, where it starts its sender's row) to
// the foot of the last; grey (fill: kumo, 2026-12-03, white on the paper was not seen), a picked
// one's bubble white on it (styles.css [data-picked]), under the messages, behind their
// words, no mark of its own on each (kumo, 2026-12-03: 删掉打钩). Where they are is read from
// the page as drawn, again as the column changes size.
import { useLayoutEffect, useRef, useState } from "react";
import { PICK_SEQ } from "./pickblank";

/** A pickable message as drawn: its number, its own top and foot, and its row's (its sender's
 *  head over it, its face beside it: the top where it is the first of the row, the foot where the
 *  last), in the column's own heights. */
export type Drawn = { seq: number; top: number; bottom: number; rowTop?: number; rowBottom?: number };

/** The air a plate has over and under what it holds, px: over a sender's head more (kumo,
 *  2026-12-03); between two messages of one sender's row, within the gap between them (kumo,
 *  2026-12-03: it went over the words of one not picked). */
export const PLATE_TOP = 16;
export const PLATE_FOOT = 8;
export const PLATE_IN = 3;

/** The plates for messages picked (in order, top to bottom): one for each run of picked ones in a
 *  row of drawn, from the first's head (its row's top, where it opens it) to the last's foot. */
export function plates(drawn: readonly Drawn[], picked: (seq: number) => boolean): { top: number; bottom: number }[] {
  const out: { top: number; bottom: number }[] = [];
  let run: { top: number; bottom: number } | null = null;
  for (const d of drawn) {
    if (!picked(d.seq)) {
      run = null;
      continue;
    }
    const top = d.rowTop !== undefined ? Math.min(d.top, d.rowTop) - PLATE_TOP : d.top - PLATE_IN;
    const bottom = d.rowBottom !== undefined ? Math.max(d.bottom, d.rowBottom) + PLATE_FOOT : d.bottom + PLATE_IN;
    if (run) run.bottom = Math.max(run.bottom, bottom);
    else out.push((run = { top, bottom }));
  }
  return out;
}

/** The pickable messages drawn in column, in order, in its heights: a message's row is its
 *  sender's (data-row), where it is the first or last of those in it. */
export function drawnIn(column: HTMLElement): Drawn[] {
  const base = column.getBoundingClientRect().top;
  const els = [...column.querySelectorAll<HTMLElement>(`[${PICK_SEQ}]`)];
  return els.map((el, i) => {
    const r = el.getBoundingClientRect();
    // What it holds, not the air its own box has round it for the pointer (copyable.tsx: 6px,
    // under the next one's): a plate ending in a row went 3px into the next bubble, one grey
    // with it (kumo, 2026-12-04).
    const cs = getComputedStyle(el);
    const top = r.top + (parseFloat(cs.paddingTop) || 0);
    const bottom = r.bottom - (parseFloat(cs.paddingBottom) || 0);
    // Its sender's row: an agent's (its face and head beside and over its messages), else the
    // conversation's row it is in (a person's run of bubbles).
    const row = el.parentElement?.closest<HTMLElement>("[data-row]") ?? rowOf(el, column);
    const d: Drawn = { seq: Number(el.getAttribute(PICK_SEQ)), top: top - base, bottom: bottom - base };
    if (row) {
      const rr = row.getBoundingClientRect();
      if (!(i > 0 && row.contains(els[i - 1]!))) d.rowTop = rr.top - base;
      if (!(i < els.length - 1 && row.contains(els[i + 1]!))) d.rowBottom = rr.bottom - base;
    }
    return d;
  });
}

/** The child of column el is in (a row of the conversation, lazyrows.tsx): a run of one sender's
 *  messages. */
function rowOf(el: HTMLElement, column: HTMLElement): HTMLElement | null {
  let at: HTMLElement | null = el;
  while (at && at.parentElement !== column) at = at.parentElement;
  return at;
}

/** The plates under what is picked in the column it is in (put in it first: absolutely, behind its
 *  rows, the column isolated); nothing while not picking. */
export function PickPlates({ picked }: { picked: ReadonlySet<number> | null }) {
  const box = useRef<HTMLDivElement>(null);
  const [shown, setShown] = useState<{ top: number; bottom: number }[]>([]);
  useLayoutEffect(() => {
    const column = box.current?.parentElement;
    if (!column || !picked) return setShown([]);
    const measure = () => setShown(plates(drawnIn(column), (n) => picked.has(n)));
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(column);
    return () => ro.disconnect();
  }, [picked]);
  return (
    <div ref={box} aria-hidden className="pointer-events-none absolute inset-x-1 inset-y-0 -z-10 sm:inset-x-3">
      {shown.map((p, i) => (
        <div key={i} className="absolute inset-x-0 rounded-xl bg-fill" style={{ top: p.top, height: p.bottom - p.top }} />
      ))}
    </div>
  );
}
