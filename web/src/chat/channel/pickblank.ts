// Blank in a channel's conversation (beside or between messages: not on words, nor a key, a link,
// a picture, code), and a press on it while messages are being picked: the message it is by is
// picked or put back (kumo, 2026-12-03). A drag from blank picks nothing: it chose messages once
// (2026-12-03) and people fell into 多选 without meaning to (kumo, 2026-12-04); it is the
// browser's own again.
import { onWords } from "../../ui";
import { NOT_BESIDE } from "../reply-lib";

/** What marks a message that may be picked, with its number (copyable.tsx). */
export const PICK_SEQ = "data-pick-seq";

/** The message at height y, of those drawn (their numbers and heights, top to bottom): the one
 *  it is in, else the nearest. */
export function seqAt(msgs: readonly { seq: number; top: number; bottom: number }[], y: number): number | undefined {
  let best: number | undefined;
  let far = Infinity;
  for (const m of msgs) {
    const d = y < m.top ? m.top - y : y > m.bottom ? y - m.bottom : 0;
    if (d < far) (best = m.seq), (far = d);
  }
  return best;
}

/** The message a press at height y on blank is by: the one whose words begin just under it (its
 *  head is above them), else the one it is in or nearest. */
export function headAt(msgs: readonly { seq: number; top: number; bottom: number }[], y: number): number | undefined {
  const under = msgs.find((m) => m.top >= y && m.top - y <= 44);
  return under ? under.seq : seqAt(msgs, y);
}

/** Whether a press at (x, y) on target is on blank: not on a key and the like (NOT_BESIDE), nor on
 *  a letter of words that may be chosen (ui.tsx onWords). */
export function onBlank(target: Element, x: number, y: number): boolean {
  return !target.closest(NOT_BESIDE) && !onWords(target, x, y);
}

/** The messages drawn in scroller that may be picked, their numbers and heights. */
const drawn = (scroller: HTMLElement) =>
  [...scroller.querySelectorAll<HTMLElement>(`[${PICK_SEQ}]`)].map((el) => {
    const r = el.getBoundingClientRect();
    return { seq: Number(el.getAttribute(PICK_SEQ)), top: r.top, bottom: r.bottom };
  });

type Opts = {
  /** Whether messages may be picked here now (one of the channel's people). */
  may: () => boolean;
  /** The numbers of those that may be picked, in order. */
  order: () => readonly number[];
  /** What is picked now (none: not picking). */
  picked: () => ReadonlySet<number> | null;
  /** The message pressed by: picked, or put back. */
  toggle: (seq: number) => void;
};

/** While picking, a mouse's press on blank in scroller (no drag: let go within a few px) picks the
 *  message it is by or puts it back. Not in a message's own box, whose press does it
 *  (copyable.tsx: picked twice, it was put back). Gives what stops it listening. */
export function pressPick(scroller: HTMLElement, o: Opts): () => void {
  let press: { id: number; x: number; y: number } | null = null;
  const down = (e: PointerEvent) => {
    const el = e.target instanceof Element ? e.target : null;
    press = null;
    // Not on its scrollbar; a finger's press is the message's own.
    if (!el || !o.may() || !o.picked() || e.button !== 0 || e.pointerType === "touch") return;
    if (e.clientX - scroller.getBoundingClientRect().left >= scroller.clientWidth) return;
    if (el.closest(`[${PICK_SEQ}]`) || !onBlank(el, e.clientX, e.clientY)) return;
    press = { id: e.pointerId, x: e.clientX, y: e.clientY };
  };
  const up = (e: PointerEvent) => {
    const p = press;
    if (p?.id !== e.pointerId) return;
    press = null;
    if (e.type !== "pointerup" || Math.hypot(e.clientX - p.x, e.clientY - p.y) >= 6) return;
    const seq = o.picked() ? headAt(drawn(scroller), p.y) : undefined;
    if (seq !== undefined && o.order().includes(seq)) o.toggle(seq);
  };
  scroller.addEventListener("pointerdown", down);
  addEventListener("pointerup", up);
  addEventListener("pointercancel", up);
  return () => {
    press = null;
    scroller.removeEventListener("pointerdown", down);
    removeEventListener("pointerup", up);
    removeEventListener("pointercancel", up);
  };
}
