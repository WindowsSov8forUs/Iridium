// 选择文字 (kumo, 2026-12-03): on a phone a long press on a message opens its menu, and 复制 there
// copies all of it. 选择文字 picks words of it in place: the word under the press chosen as the
// window's own selection (two draggable handles adjust it a letter at a time). In the composer's
// place, a bar: 复制 · N 行, 全选这条 (the whole message), 取消, and in the send key's place a
// joystick (joystick.tsx) that moves the start or the end a whole line at a time, across messages,
// the conversation scrolled with it. Copied, or a press outside what is chosen, or Esc: over.
//
// A message is a Copyable's box (data-said: its speaker's name); its words are its text but for
// what is marked data-nopick (its sender's name and face, a quote over it, its reactions) and
// keys: the joystick steps over those alone, and 复制 copies those alone (copytext.ts). The
// system's own handles go anywhere, freely (kumo, 2026-12-08: nothing in the conversation made
// unchoosable while picking: iOS's handles stuck at each such part and jumped).
import { Copy } from "lucide-react";
import { useLayoutEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { t } from "../i18n";
import { toast } from "../toast";
import { caretAt, cn, MENU_ITEM, SHELL, SHELL_LINE } from "../ui";
import { Joystick, LAYER, paneOf, type End } from "./joystick";
import { plainText } from "./copytext";
import { joinParts, lineAt, mergeLines, stepLine, type Line, type Piece } from "./picktext-lib";

/** A place in the words: a text node and an offset in it. */
type Pos = { node: Text; offset: number };
type Ends = { s: Pos; e: Pos };

/** What in a message is not its words. */
const SKIP = '[data-nopick], button, [aria-hidden="true"], [inert], .select-none, svg';

const counts = (n: Text) => {
  const el = n.parentElement;
  return !!el && /\S/.test(n.data) && !el.closest(SKIP);
};

/** The messages in a conversation, in order (not one inside another: a forward's). */
const messagesOf = (scroller: Element) => [...scroller.querySelectorAll<HTMLElement>("[data-said]")].filter((el) => !el.parentElement?.closest("[data-said]"));

/** The text nodes of root that are words, in order. */
function textsOf(root: Node): Text[] {
  const out: Text[] = [];
  const w = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
  for (let n = w.nextNode(); n; n = w.nextNode()) if (counts(n as Text)) out.push(n as Text);
  return out;
}

const rectOf = (node: Text, from: number, to: number) => {
  const r = document.createRange();
  r.setStart(node, from);
  r.setEnd(node, to);
  return r;
};

/** A text node as pieces of lines, one per line it is on, each with where it starts and ends:
 *  where each line after the first starts, by its letters' heights (a binary search). */
function piecesOf(node: Text): Piece<Ends>[] {
  const all = rectOf(node, 0, node.length);
  const rects = [...all.getClientRects()].filter((b) => b.width > 0 && b.height > 0);
  const starts = [0];
  // The foot of letter i, or of the next that has a box (a space at a line's end may have none).
  const foot = (i: number) => {
    for (let j = i; j < Math.min(node.length, i + 8); j++) {
      const b = rectOf(node, j, j + 1).getBoundingClientRect();
      if (b.height > 0) return b.bottom;
    }
    return -Infinity;
  };
  for (let k = 1; k < rects.length; k++) {
    const mid = rects[k]!.top + rects[k]!.height / 2;
    let lo = starts[k - 1]! + 1;
    let hi = node.length;
    while (lo < hi) {
      const m = (lo + hi) >> 1;
      if (foot(m) > mid) hi = m;
      else lo = m + 1;
    }
    starts.push(lo);
  }
  return rects.map((b, k) => ({ top: b.top, bottom: b.bottom, left: b.left, right: b.right, at: { s: { node, offset: starts[k]! }, e: { node, offset: starts[k + 1] ?? node.length } } }));
}

/** A message's lines, from top to bottom: where each starts and ends. */
function linesOf(msg: Element): Line<Ends>[] {
  return mergeLines(textsOf(msg).flatMap(piecesOf));
}

/** Where a line starts and ends. */
const startOf = (l: Line<Ends>) => l.first.s;
const endOf = (l: Line<Ends>) => l.last.e;

/** Whether place a is before b. */
function before(a: Pos, b: Pos): boolean {
  const r = document.createRange();
  r.setStart(a.node, a.offset);
  return r.comparePoint(b.node, b.offset) > 0;
}

/** The words' place at or after a boundary (start) or at or before it (end), under root. */
function posAt(c: Node, o: number, end: boolean, root: Node): Pos | null {
  if (c.nodeType === Node.TEXT_NODE) return { node: c as Text, offset: o };
  const w = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
  const child = c.childNodes[end ? o - 1 : o];
  if (child?.nodeType === Node.TEXT_NODE) return { node: child as Text, offset: end ? (child as Text).length : 0 };
  if (!end) {
    let from: Node | null = child ?? null;
    if (!from) {
      // After all of c: the node after it.
      let n: Node | null = c;
      while (n && n !== root && !n.nextSibling) n = n.parentNode;
      if (!n || n === root) return null;
      from = n.nextSibling!;
      if (from.nodeType === Node.TEXT_NODE) return { node: from as Text, offset: 0 };
    }
    w.currentNode = from;
    const t = w.nextNode() as Text | null;
    return t ? { node: t, offset: 0 } : null;
  }
  let from: Node = child ?? c;
  if (child) while (from.lastChild) from = from.lastChild;
  if (from.nodeType === Node.TEXT_NODE) return { node: from as Text, offset: (from as Text).length };
  w.currentNode = from;
  const t = w.previousNode() as Text | null;
  return t ? { node: t, offset: t.length } : null;
}

/** The middle height of the line a place is on: the letter after it (start) or before it (end). */
function heightOf(p: Pos, end: boolean): number | undefined {
  const len = p.node.length;
  const r = end ? (p.offset > 0 ? rectOf(p.node, p.offset - 1, p.offset) : rectOf(p.node, 0, Math.min(1, len))) : p.offset < len ? rectOf(p.node, p.offset, p.offset + 1) : rectOf(p.node, Math.max(0, len - 1), len);
  const b = [...r.getClientRects()].find((x) => x.height > 0) ?? r.getBoundingClientRect();
  return b.height > 0 ? b.top + b.height / 2 : undefined;
}

/** The word at a place (Intl.Segmenter: a Chinese word too), else the letter; none on a space. */
function wordAt(p: Pos): Ends | null {
  const text = p.node.data;
  const seg = typeof Intl.Segmenter === "function" ? new Intl.Segmenter(undefined, { granularity: "word" }) : null;
  for (const i of [p.offset, p.offset - 1]) {
    if (i < 0 || i >= text.length || !/\S/.test(text[i]!)) continue;
    const s = seg?.segment(text).containing(i);
    const from = s ? s.index : i;
    const to = s ? s.index + s.segment.length : i + 1;
    return { s: { node: p.node, offset: from }, e: { node: p.node, offset: to } };
  }
  return null;
}

/** Part of a range that is in el (none: no part). */
function within(r: Range, el: Element): Range | null {
  if (!r.intersectsNode(el)) return null;
  const part = document.createRange();
  part.selectNodeContents(el);
  if (r.compareBoundaryPoints(Range.START_TO_START, part) > 0) part.setStart(r.startContainer, r.startOffset);
  if (r.compareBoundaryPoints(Range.END_TO_END, part) < 0) part.setEnd(r.endContainer, r.endOffset);
  return part.collapsed ? null : part;
}

/** Plain text of a range as copied (copytext.ts): math as its source, what is not words (SKIP)
 *  left out. */
const plainOf = (r: Range) => plainText(r, { skip: SKIP });

/** What 复制 copies of a range in a conversation: each message's part, under its speaker's name
 *  when there are several (picktext-lib.ts joinParts). plain: a part's words (the browser's
 *  copy of them, plainOf). */
export function copyText(r: Range, scroller: Element, plain: (r: Range) => string = plainOf): string {
  const parts = messagesOf(scroller).flatMap((el) => {
    const part = within(r, el);
    return part ? [{ who: el.dataset.said ?? "", text: plain(part) }] : [];
  });
  return joinParts(parts, (who, text) => t("pick.by", { who }) + text);
}

/** How many lines a range is on, its words' lines. */
function linesIn(r: Range, scroller: Element): number {
  const pieces: Piece<null>[] = [];
  for (const el of messagesOf(scroller)) {
    if (!r.intersectsNode(el)) continue;
    for (const n of textsOf(el)) {
      if (!r.intersectsNode(n)) continue;
      const from = n === r.startContainer ? r.startOffset : 0;
      const to = n === r.endContainer ? r.endOffset : n.length;
      if (to <= from) continue;
      for (const b of rectOf(n, from, to).getClientRects()) pieces.push({ top: b.top, bottom: b.bottom, left: b.left, right: b.right, at: null });
    }
  }
  return mergeLines(pieces).length;
}

/** Where the composer of a conversation is, for the bar (the nearest data-pick-slot about its
 *  scroller). */
function slotOf(scroller: Element): HTMLElement | null {
  for (let el = scroller.parentElement; el; el = el.parentElement) {
    const slot = el.querySelector<HTMLElement>("[data-pick-slot]");
    if (slot) return slot;
  }
  return null;
}

type HandlePoint = { x: number; y: number; middle: number };

/** The handle layer is clipped to the visible conversation, including its floating bar. */
function handleLayout(range: Range, scroller: HTMLElement, bar: HTMLElement | null) {
  const box = scroller.getBoundingClientRect();
  const pane = paneOf(scroller, bar);
  const left = Math.max(0, box.left);
  const right = Math.min(innerWidth, box.right);
  const top = Math.max(0, pane.top);
  const bottom = Math.min(innerHeight, pane.bottom);
  const rects = [...range.getClientRects()].filter((r) => r.width > 0 && r.height > 0);
  const point = (rect: DOMRect | undefined, end: End): HandlePoint | undefined => {
    if (!rect) return;
    const x = end === "start" ? rect.left : rect.right;
    if (x < left || x > right || rect.bottom < top || rect.bottom >= bottom) return;
    return { x, y: rect.bottom, middle: rect.top + rect.height / 2 };
  };
  return {
    left, top, width: Math.max(0, right - left), height: Math.max(0, bottom - top),
    start: point(rects[0], "start"),
    end: point(rects.at(-1), "end"),
  };
}

/** One picking at a time: starting another ends this. */
let ending: (() => void) | null = null;
/** Whether words are being picked: a message's long press and menu are not ours then. */
export const pickingText = () => ending !== null;

/** Picking words, from the message msg, the press at caret (its place when it was held), at
 *  (where). done: it is over. */
export function PickText({ msg, caret, at, done }: { msg: HTMLElement; caret: { node: Node; offset: number } | null; at: { x: number; y: number }; done: () => void }) {
  const bar = useRef<HTMLDivElement>(null);
  const range = useRef<Range | null>(null);
  const [version, setVersion] = useState(0);
  const [n, setN] = useState(0);
  const [handles, setHandles] = useState<ReturnType<typeof handleLayout> | null>(null);
  const drag = useRef<{ id: number; fixed: Pos; dx: number; dy: number } | null>(null);
  const layer = useRef<HTMLDivElement>(null);
  const [scroller] = useState(() => msg.closest<HTMLElement>('[role="log"]') ?? (document.scrollingElement as HTMLElement));
  const [slot] = useState(() => slotOf(scroller));
  const doneRef = useRef(done);
  doneRef.current = done;

  const pane = () => paneOf(scroller, bar.current);
  const select = (s: Pos, e: Pos) => {
    getSelection()?.setBaseAndExtent(s.node, s.offset, e.node, e.offset);
    const r = document.createRange();
    r.setStart(s.node, s.offset);
    r.setEnd(e.node, e.offset);
    took(r);
  };
  // Scroll only repositions the handles. Count lines when the selection itself changes.
  const frame = useRef(0);
  const recount = useRef(false);
  const place = () => {
    if (frame.current) return;
    frame.current = requestAnimationFrame(() => {
      frame.current = 0;
      const r = range.current;
      if (!r) return;
      setHandles(handleLayout(r, scroller, bar.current));
      if (recount.current) {
        recount.current = false;
        setVersion((v) => v + 1);
        setN(linesIn(r, scroller));
      }
    });
  };
  const took = (r: Range) => {
    range.current = r;
    recount.current = true;
    place();
  };
  const whole = () => {
    const ls = linesOf(msg);
    if (ls.length) select(startOf(ls[0]!), endOf(ls.at(-1)!));
  };

  useLayoutEffect(() => {
    ending?.();
    const end = () => doneRef.current();
    ending = end;
    const html = document.documentElement;
    html.dataset.picktext = "";
    // The composer gives way to the bar: no caret left in it (its keyboard put away; ↑/↓ the
    // joystick's).
    const typing = document.activeElement?.closest("input, textarea, [contenteditable]");
    if (typing instanceof HTMLElement) typing.blur();
    // The word pressed; on no word, the line nearest the press; on no line, the whole message.
    const first = () => {
      const p = caret && caret.node.nodeType === Node.TEXT_NODE && msg.contains(caret.node) && counts(caret.node as Text) ? wordAt({ node: caret.node as Text, offset: caret.offset }) : null;
      if (p) return select(p.s, p.e);
      const l = lineAt(linesOf(msg), at.y);
      if (l) select(startOf(l), endOf(l));
      else whole();
    };
    first();
    // The menu that was pressed shuts after: the selection said again once it has.
    const again = setTimeout(() => {
      const sel = getSelection();
      if (range.current && (!sel?.rangeCount || sel.isCollapsed)) (sel?.removeAllRanges(), sel?.addRange(range.current));
    }, 0);

    // The system's handles moved it: taken as it is.
    const changed = () => {
      const sel = getSelection();
      if (!sel?.rangeCount || sel.isCollapsed) return;
      const r = sel.getRangeAt(0);
      if (scroller.contains(r.commonAncestorContainer)) took(r.cloneRange());
    };
    // A press on what is chosen keeps it (nothing under it pressed); anywhere else in the
    // conversation stops, pressing nothing; elsewhere (the head) stops and is pressed.
    const click = (e: MouseEvent) => {
      const el = e.target instanceof Element ? e.target : null;
      // The knobs, the bar; the menu 选择文字 was pressed in, as it shuts.
      if (el?.closest(`[${LAYER}], [role="menu"]`)) return;
      const r = range.current;
      const on = !!r && [...r.getClientRects()].some((b) => e.clientX >= b.left - 4 && e.clientX <= b.right + 4 && e.clientY >= b.top - 4 && e.clientY <= b.bottom + 4);
      if (el && scroller.contains(el)) (e.preventDefault(), e.stopPropagation());
      if (on) {
        const sel = getSelection();
        if (r && (!sel?.rangeCount || sel.isCollapsed)) (sel?.removeAllRanges(), sel?.addRange(r));
        return;
      }
      end();
    };
    const esc = (e: KeyboardEvent) => e.key === "Escape" && (e.preventDefault(), end());
    document.addEventListener("scroll", place, true);
    addEventListener("resize", place);
    document.addEventListener("selectionchange", changed);
    document.addEventListener("click", click, true);
    addEventListener("keydown", esc);
    return () => {
      clearTimeout(again);
      cancelAnimationFrame(frame.current);
      frame.current = 0;
      drag.current = null;
      document.removeEventListener("scroll", place, true);
      removeEventListener("resize", place);
      document.removeEventListener("selectionchange", changed);
      document.removeEventListener("click", click, true);
      removeEventListener("keydown", esc);
      if (ending === end) ending = null;
      delete html.dataset.picktext;
      const sel = getSelection();
      if (sel?.rangeCount && scroller.contains(sel.getRangeAt(0).commonAncestorContainer)) sel.removeAllRanges();
    };
  }, []);

  // A step of the joystick (or ↑/↓): an end to the line above or below its own, in its message
  // or the ones about it, the start kept before the end. One that would pass the other moves the
  // other on instead (kumo, 2026-12-03: a word chosen, pushed up, nothing moved): which moved.
  const step = (which: End, by: -1 | 1): End | undefined => {
    const r = range.current;
    if (!r) return;
    const s = posAt(r.startContainer, r.startOffset, false, scroller);
    const e = posAt(r.endContainer, r.endOffset, true, scroller);
    if (!s || !e) return;
    const moveStart = (by: -1 | 1) => {
      const msgs = messagesOf(scroller);
      const i = msgs.findIndex((el) => el.contains(s.node));
      if (i < 0) return false;
      const lines = msgs.slice(Math.max(0, i - 3), i + 4).flatMap(linesOf);
      // Its line: the last that starts at it or before.
      const at = lines.findLastIndex((l) => !before(s, startOf(l)));
      const l = stepLine(lines, at, by, (l) => before(startOf(l), e));
      if (l) select(startOf(l), e);
      return !!l;
    };
    const moveEnd = (by: -1 | 1) => {
      const msgs = messagesOf(scroller);
      const i = msgs.findIndex((el) => el.contains(e.node));
      if (i < 0) return false;
      const lines = msgs.slice(Math.max(0, i - 3), i + 4).flatMap(linesOf);
      // Its line: the first that ends at it or after.
      const at = lines.findIndex((l) => !before(endOf(l), e));
      const l = stepLine(lines, at, by, (l) => before(s, endOf(l)));
      if (l) select(s, endOf(l));
      return !!l;
    };
    if (which === "start") return moveStart(by) ? "start" : by > 0 && moveEnd(by) ? "end" : undefined;
    return moveEnd(by) ? "end" : by < 0 && moveStart(by) ? "start" : undefined;
  };
  const ends = () => {
    const r = range.current;
    if (!r) return {};
    const s = posAt(r.startContainer, r.startOffset, false, scroller);
    const e = posAt(r.endContainer, r.endOffset, true, scroller);
    const sy = s && heightOf(s, false);
    const ey = e && heightOf(e, true);
    return { ...(sy !== undefined && sy !== null ? { start: sy } : {}), ...(ey !== undefined && ey !== null ? { end: ey } : {}) };
  };
  const copy = () => {
    const r = range.current;
    if (!r) return done();
    const text = copyText(r, scroller);
    done();
    void navigator.clipboard.writeText(text).then(() => toast(t("msg.copied")));
  };
  // Pressing a key of the bar neither takes the focus nor changes what is chosen.
  const still = (e: React.SyntheticEvent) => e.preventDefault();

  const hasHandles = handles !== null;
  useLayoutEffect(() => {
    const el = layer.current;
    if (!el) return;
    // A handle has its own drag. Keep the browser from also treating it as a native selection gesture.
    const touch = (event: TouchEvent) => { if (event.cancelable) event.preventDefault(); };
    el.addEventListener("touchstart", touch, { passive: false });
    return () => el.removeEventListener("touchstart", touch);
  }, [hasHandles]);

  const grab = (e: React.PointerEvent, end: End, p: HandlePoint) => {
    const r = range.current;
    if (!r || !layer.current || drag.current || e.button !== 0) return;
    const fixed = end === "start" ? posAt(r.endContainer, r.endOffset, true, scroller) : posAt(r.startContainer, r.startOffset, false, scroller);
    if (!fixed) return;
    e.preventDefault();
    // Keep the letter under the tip even when the finger grabbed the edge of the hit area.
    drag.current = { id: e.pointerId, fixed, dx: p.x - e.clientX, dy: p.middle - e.clientY };
    layer.current.setPointerCapture(e.pointerId);
    layer.current.dataset.held = ""; // let caretAt hit the words underneath either handle
  };
  const move = (e: React.PointerEvent) => {
    const d = drag.current;
    if (!d || d.id !== e.pointerId || !scroller.contains(d.fixed.node)) return;
    const at = caretAt(e.clientX + d.dx, e.clientY + d.dy);
    if (!at || !scroller.contains(at.node)) return;
    const el = at.node instanceof Element ? at.node : at.node.parentElement;
    const message = el?.closest("[data-said]");
    if (!message || el?.closest(SKIP)) return;
    const p = posAt(at.node, at.offset, false, message) ?? posAt(at.node, at.offset, true, message);
    if (!p || !counts(p.node)) return;
    if (p.node === d.fixed.node && p.offset === d.fixed.offset) return;
    if (before(p, d.fixed)) select(p, d.fixed);
    else select(d.fixed, p);
  };
  const release = (e: React.PointerEvent<HTMLDivElement>) => {
    if (drag.current?.id !== e.pointerId) return;
    drag.current = null;
    delete e.currentTarget.dataset.held;
  };

  const keys = (
    <div ref={bar} {...{ [LAYER]: "" }} onPointerDown={still} onMouseDown={still} className={cn(SHELL, SHELL_LINE, "g-fade flex items-center gap-1 p-2 select-none")}>
      <button type="button" onClick={copy} disabled={!n} data-disabled={!n || undefined} className={cn(MENU_ITEM, "w-fit font-medium tabular-nums")}>
        <span className="text-ink-2">
          <Copy size={15} />
        </span>
        {t("pick.copy", { n })}
      </button>
      <button type="button" onClick={whole} className={cn(MENU_ITEM, "w-fit")}>
        {t("pick.whole")}
      </button>
      <button type="button" onClick={done} className={cn(MENU_ITEM, "w-fit")}>
        {t("me.cancel")}
      </button>
      <span className="flex-1" />
      <Joystick scroller={scroller} pane={pane} at={ends} step={step} version={version} />
    </div>
  );
  // In the composer's place (its slot, data-pick-slot); a conversation with none, at the window's foot.
  return (
    <>
      {createPortal(
        slot ? keys : <div className="fixed inset-x-0 bottom-0 z-40 bg-[linear-gradient(to_bottom,transparent,var(--paper)_14px)] px-2.5 pt-4 pb-[max(14px,calc(env(safe-area-inset-bottom)+6px))] sm:px-5"><div className="chat-scope mx-auto max-w-(--chat-w)">{keys}</div></div>,
        slot ?? document.body,
      )}
      {handles && createPortal(
        <div
          ref={layer}
          {...{ [LAYER]: "" }}
          className="group pointer-events-none fixed z-40 overflow-hidden"
          style={{ left: handles.left, top: handles.top, width: handles.width, height: handles.height }}
          onPointerMove={move}
          onPointerUp={release}
          onPointerCancel={release}
          onLostPointerCapture={release}
        >
          {(["start", "end"] as const).map((end) => {
            const p = handles[end];
            if (!p) return null;
            const x = p.x - handles.left;
            const y = p.y - handles.top;
            // Keep the touch target inside the pane at its edges. The visible tip stays on the text.
            const left = Math.max(0, Math.min(handles.width - 36, end === "start" ? x - 36 : x));
            const top = Math.max(0, Math.min(handles.height - 36, y));
            return (
              <span
                key={end}
                data-pick-handle={end}
                aria-hidden="true"
                onPointerDown={(e) => grab(e, end, p)}
                onContextMenu={still}
                className="pointer-events-auto absolute size-[36px] touch-none select-none group-data-held:pointer-events-none [-webkit-touch-callout:none]"
                style={{ left, top }}
              >
                <span
                  className={cn("absolute size-[12px] rounded-full bg-ink", end === "start" ? "rounded-tr-none" : "rounded-tl-none")}
                  style={{ left: Math.max(0, Math.min(24, x - left - (end === "start" ? 12 : 0))), top: Math.min(24, y - top) }}
                />
              </span>
            );
          })}
        </div>,
        document.body,
      )}
    </>
  );
}
