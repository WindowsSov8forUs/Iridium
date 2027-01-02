// What scrolls as a chat does (docs/动画.md 对话的滚动). This file alone writes a conversation's
// scroll place and the heights of its rows.
//
// Heights. A row is two boxes (rows.tsx, lazyrows.tsx): the outer one, whose height is written here
// and nowhere else, and in it what is drawn, as tall as it comes out. What is drawn asks (it is
// observed), the table answers, before the frame is painted. So every change of height is known by
// its row, and nothing else in the conversation has one.
//
// Places. One thing is held at any time, and all the rest follows from it (settle):
//   end   the last words, at the newest. What comes under them raises the goal, and the scroll with
//         it; what comes over them moves the scroll by as much, so they stay.
//   row   the row at the top of what is seen, read further up. Nothing seen moves.
//   fold  the edge that was pressed, while its fold runs.
// The scroll is there at once, and so is every row; what is seen is drawn where it was and goes from
// there (ease, slide.ts), each piece of it by as much as its own place changed: a face, a name, words,
// a line of work, keys (data-parts). Nothing seen changes its place at once but by the reader's own
// scroll, a fold, and more than a pane of it.
// Whether it follows is the reader's alone: up by wheel, finger, key or scrollbar lets go, the end
// reached takes it again.
//
// Room. While an agent works what is seen never goes down: the goal stays and what is missing under
// the last row is empty room (under, scroll.tsx), always worked out from the goal, filled by what
// comes, given up once the turn is over. No more of it than a quarter of the pane.
import { motion, reduced } from "../../motion";
import { moveLog } from "../../motionlog";
import { fingersLeft, fingersUp, WHEEL_PAUSE } from "../../wheelway";
import { onlyABox } from "../../seen";
import { folding, rising, ROUNDED, sending, Slide, type Move, type Spot, type Way } from "./slide";

/** More than the pane's own height left to the end is not a line written: a page come at once (a
 *  tab back in front with all that was said while it was behind, a first screen filled late, a
 *  long message whole). Eased, it ran through all of it, top to bottom (kumo, 2026-11-26: Zen,
 *  back from another tab); it is put at the end at once. */
export const far = (left: number, pane: number) => pane > 0 && left > pane;
/** A person scrolling (a wheel, a finger, a key, the scrollbar) has the scroll to itself this
 *  long after each of its moves: nothing is written meanwhile, so a trackpad's glide and bounce at
 *  the end are not cut each frame (kumo, 2026-11-25). */
const HAND = 160;
/** Following, a wheel that has lately gone less than this, px, either way, is fingers resting on a
 *  trackpad or a mouse that is one: it moves nothing and lets nothing go. Taken for a scroll, all of
 *  it went up and down by 1px for as long as they lay there (kumo, 2026-12-22). */
const RESTING = 4;
/** What gets shorter this soon after a press is the reader's own doing (a picture put away, an ask
 *  answered): it goes down and leaves no room. */
const PRESSED = 500;
/** Its first frame drawn this long, it is no page still settling: what grows is eased, new words at its end
 *  or not (agents writing on further up, the last message done: every line of theirs came at once, for half
 *  a minute; kumo, 2026-12-24). */
const OPENING = 1000;
/** No more than this much of the pane is left empty under the last row for what comes: what gets
 *  shorter by more (a long message changed to a word) brings down what is over it. */
const HOLE = 0.25;
/** The key to go down, from far up: put this short of the end, the rest eased. */
const NEAR = 96;
/** How far above the end before the scroll-to-bottom button appears without new messages. */
const AWAY = 48;
/** How near the top the page before is put in: two screens, at least 600px. */
const nearTop = (el: HTMLElement) => Math.max(600, el.clientHeight * 2);
/** Less than this is no move. */
const PX = 0.5;
/** A bubble, and its ground. */
const BUBBLE = ":has(> [data-bubble-bg])", GROUND = ":scope > :is([data-bubble-bg], .pack-bubble)";
/** A bubble's grounds as words in it fold: each drawn by one in it more px taller, whose foot goes with their edge, cut
 *  at its own top, with its corners there. */
const grounds = (words: HTMLElement, more: number) =>
  [...(words.closest(BUBBLE)?.querySelectorAll<HTMLElement>(GROUND) ?? [])]
    .map((el) => ({ el, h: el.offsetHeight, top: ["borderTopLeftRadius", "borderTopRightRadius"].map((k) => getComputedStyle(el)[k as "borderTopLeftRadius"]).join(" ") }))
    .map(({ el, h, top }) => {
      const drawn = el.cloneNode() as HTMLElement;
      Object.assign(drawn.style, { bottom: "auto", height: h + more + "px" });
      Object.assign(el.style, { background: "none", boxShadow: "none", clipPath: `inset(0 0 -100vh round ${top} 0 0)` });
      el.append(drawn);
      return [el, drawn] as const;
    });
/** How soon at the least what could not be done is looked at again (ms). */
const FRAME = 16;

/** A message on its way from the composer to its place (send.ts): the conversation goes up with it. */
export interface Flight {
  /** The scroll is at its end, what is seen drawn where it stood: off it goes. */
  go(slide: Slide): void;
  /** It goes nowhere: more came than is seen at once. */
  lost(): void;
}

/** What the engine tells the page (scroll.tsx): whether it follows its end, how far off it is. */
export type Told = { follow(on: boolean): void; away(on: boolean): void; back(): void; ahead(): void; held(): boolean };

type Row = { box: HTMLElement; h?: number; told?: (h: number, w: number) => void };
/** What stays where it is in the column, and where that is. seq: found again by its number when drawn anew. */
type Hold = { el: Element; seq?: string; at: number };
/** at: where its edge was as it was pressed; now: where the page has it since; scroll: as it was before the change. */
type Fold = { row: HTMLElement; edge: "top" | "bottom"; at: number; now: number; scroll: number };

/** What is seen or nearly: where each piece is in the page, and what it is in. */
type Places = Map<HTMLElement, { y: number; of: Element | null }>;
/** Words about to fold: where they are in the pane, how much of them is seen from there on, where their foot is laid
 *  out, how tall the key under them is. */
export type Words = { top: number; h: number; foot: number; under: number };
/** An edge of what opens or shuts, those on that side going with it: go, how far (px it was under where it is now).
 *  past: it was, or is, out of sight, and goes only as far as it is seen. */
type Edge = { go: number; past?: boolean };
/** As they fold: how far each of spots goes, px being how far its place has changed, gone the scroll. null: all at once. */
type Folds = { words: HTMLElement; way: Way; go(spots: readonly Spot[], px: readonly number[], before: Places, gone: number): number[] | null };

/** How what is seen goes to a new place: on its way there, by a fold's own frames, at once. */
type How = "on" | "own" | "once";

const engines = new WeakMap<Element, Engine>();
/** The engine of the conversation el is in. */
export const engineOf = (el: Element | null | undefined) => {
  const pane = el?.closest('[role="log"]');
  return pane ? engines.get(pane) : undefined;
};

export class Engine {
  pane!: HTMLElement;
  /** Under the last row: as high as the room. */
  private under!: HTMLElement;
  /** At the newest, the end is followed; else a row is held. */
  following = true;
  private told: Told;
  private rows = new Map<Element, Row>();
  private ro: ResizeObserver | undefined;
  /** Where the scroll was put, to the part of a px; where it is going; the empty room under the last row. */
  private pos = 0;
  private goal = 0;
  private room = 0;
  /** Room a fold opening upward in a short conversation may take (startFold). */
  private spare: { row: HTMLElement; px: number } | null = null;
  private hold: Hold | null = null;
  private fold: Fold | null = null;
  /** Let go by a fold opened, not by the reader: the end reached by itself takes it again. */
  private folded = false;
  /** The room left is to be given up. */
  private giving = false;
  /** What could not be done with the reader's hand on it, looked at again. */
  private later: ReturnType<typeof setTimeout> | undefined;
  /** A message whose row is drawn, on its way at the next toEnd. */
  sent: Flight | null = null;
  /** What is seen on its way to where it is (slide.ts). */
  private slide: Slide | null = null;
  private going() {
    return (this.slide ??= new Slide(this.column as HTMLElement, () => (this.slide = null)));
  }
  /** The pieces seen or nearly, each where it was in the page when last looked at; the scroll then. */
  private was: Places = new Map();
  /** The boxes whose parts were among them. */
  private boxes = new Set<Element>();
  private looked = 0;
  /** What is at its place at once has not been painted yet (now). */
  private fresh = false;
  /** The pane's height and width as last settled. */
  private tall = 0;
  private wide = 0;
  /** What the composer covers of it, as last settled. */
  private pad = 0;
  private busy = false;
  /** New words have come since it was opened: what grows is eased. Before, it is a page still
   *  settling (images, folds), put at its end before it is seen. */
  private live = false;
  /** Its first frame was drawn; and when. */
  private shown = false;
  private opened = Infinity;
  private hand = -Infinity;
  private pressed = -Infinity;
  private drag = false;
  private running = new Set<Animation>();
  private watching = new Set<() => void>();

  constructor(told: Told) {
    this.told = told;
    if (typeof ResizeObserver !== "undefined") this.ro = new ResizeObserver((es) => this.sized(es));
  }

  // ---- rows: the heights

  /** A row: its box, whose height is the table's, and what is drawn in it. told: its height as it
   *  is, for the table that outlives the page (rowheights.ts). */
  row(box: HTMLElement, inner: HTMLElement, told?: Row["told"]): () => void {
    this.rows.set(inner, { box, told });
    this.ro?.observe(inner);
    return () => {
      this.rows.delete(inner);
      this.ro?.unobserve?.(inner);
    };
  }
  private write(r: Row, h: number, w: number) {
    // Taken out of the page (the chat left): no size, nothing learnt.
    if (!h && !w) return;
    if (r.h === undefined || Math.abs(r.h - h) > 0.01) {
      r.h = h;
      r.box.style.height = h + "px";
    }
    r.told?.(h, w);
  }
  private sized(es: readonly ResizeObserverEntry[] | undefined) {
    for (const e of es ?? []) {
      const r = this.rows.get(e.target), box = e.borderBoxSize?.[0];
      if (!r || !box) continue;
      // At high pixel densities the observer can round a height down. The rect has that part of a
      // px, but it is scaled where an ancestor is.
      const real = e.target.getBoundingClientRect().height;
      this.write(r, Math.abs(real - box.blockSize) < 0.02 ? real : box.blockSize, box.inlineSize);
    }
    this.place("");
  }
  /** Every row's box as tall as what is drawn in it, now: before a place is read in the same task
   *  as a change was drawn. */
  measure() {
    const sizes = [...this.rows].map(([inner, r]) => {
      const q = inner.getBoundingClientRect(), h = (inner as HTMLElement).offsetHeight;
      return [r, Math.abs(q.height - h) < 1 ? q.height : h, q.width] as const;
    });
    for (const s of sizes) this.write(...s);
  }
  /** f, each time the rows have their heights. */
  watch(f: () => void): () => void {
    this.watching.add(f);
    return () => void this.watching.delete(f);
  }

  // ---- the page

  private get column() {
    return this.pane.firstElementChild;
  }
  private get max() {
    return this.pane.scrollHeight - this.pane.clientHeight;
  }
  private atEnd() {
    return this.max - this.pane.scrollTop < 2;
  }
  /** Read further up, off the end. */
  get apart() {
    return !this.following && !this.atEnd();
  }
  private hands() {
    return this.drag || performance.now() - this.hand < HAND;
  }
  private put(top: number) {
    this.pos = Math.max(0, top);
    this.pane.scrollTop = this.pos;
    if (!this.following) this.pos = Math.min(this.pos, this.max);
  }
  private setRoom(px: number) {
    const was = this.room;
    this.room = px < PX ? 0 : px;
    if (this.room === was) return;
    this.under.style.height = this.room + "px";
    if (this.room > was + PX) moveLog("scroll.room", "shorter", { dy: 0, note: `${Math.round(this.room)}px under` });
  }
  /** How far down the rows alone go, no room under them. What does not fill the pane tells no
   *  height of its own: less than 0, read with a pane's room under it. */
  private end(need: number) {
    let max = this.max;
    if (max <= 0 && need > 0) {
      this.room += this.pane.clientHeight;
      this.under.style.height = this.room + "px";
      max = this.max;
    }
    return max - this.room;
  }
  /** How much of what is missing under the last row may stay empty. */
  private limit() {
    if (this.shown && this.busy && performance.now() - this.pressed > PRESSED) return Infinity;
    return Math.max(this.room, this.spare?.px ?? 0);
  }
  /** The end has gone up past where the scroll was put: the browser has brought it to the new end, or
   *  will. Read further up, it was the reader's own scroll unless it is at that end: taken for theirs, a long
   *  message shut from its foot near the end went up twice, out of sight (2027-01-02). */
  private cut() {
    return this.pos > this.max + PX && (this.following || this.atEnd());
  }
  /** Where the scroll is: where it was put, unless the reader has moved it, or something else, which
   *  the page was told of (scrolled). Not told: the browser took it to an end that was nearer for a
   *  moment (a row measured shut, then open), or still is. */
  private at() {
    const top = this.pane.scrollTop;
    return Math.abs(top - this.pos) <= 1 || (this.following && !this.hands()) || this.cut() ? this.pos : top;
  }
  /** What is held, from now on. Read with the rows' heights known, never between a row's change and
   *  its height: that would be taken for something come over it. */
  private keep() {
    const col = this.column;
    const el = !col ? null : this.following ? lastWords(col) : topRow(this.pane, col, this.laid);
    this.hold = el && { el, seq: this.following ? undefined : el.dataset.seq, at: this.offIn(el, col!) };
  }
  /** How far what is held has moved in the column. */
  private moved() {
    const col = this.column, h = this.hold;
    if (!col || !h) return 0;
    const el = h.el.isConnected && col.contains(h.el) ? h.el : h.seq ? col.querySelector(`[data-seq="${h.seq}"]`) : null;
    return el ? this.offIn(el, col) - h.at : 0;
  }
  /** Where the page has el, wherever it is drawn on its way there. */
  private laid: Laid = (el) => {
    const { top, bottom, height } = el.getBoundingClientRect(), off = this.slide?.off(el) ?? 0;
    return { top: top - off, bottom: bottom - off, height };
  };
  /** Where that is in the column. */
  private offIn(el: Element, col: Element) {
    return this.laid(el).top - col.getBoundingClientRect().top;
  }

  /** The page changed in this same task: everything back in its place, before the frame is painted. */
  settle(why = "", folds?: Folds) {
    this.measure();
    this.place(why, folds);
  }
  /** As settle, the rows' heights known. */
  private place(why: string, folds?: Folds) {
    const el = this.pane;
    if (!el) return;
    const resized = el.clientHeight !== this.tall || el.clientWidth !== this.wide;
    this.tall = el.clientHeight;
    this.wide = el.clientWidth;
    const pad = parseFloat(el.style.paddingBottom) || 0;
    if (pad !== this.pad) {
      // Typed in: no page still settling. Shorter: the end goes down with it, and leaves no room.
      if (this.shown) this.live = true;
      this.goal -= Math.max(0, this.pad - pad);
      this.pad = pad;
    }
    if (resized || (this.spare && !this.spare.row.isConnected)) this.spare = null;
    if (this.fold && (resized || !this.fold.row.isConnected)) this.fold = null;
    const at = this.at(), from = Math.abs(el.scrollTop - at) <= 1 ? el.scrollTop : at;
    let how: How = "own";
    if (this.fold) this.toEdge(this.fold, this.fold.now);
    else if (this.following) how = this.toGoal(resized, why);
    else how = this.toRow(resized);
    this.ease(from, how, why, folds);
    if (this.following && (this.giving || (!this.fold && this.goal - this.pos > PX))) this.soon();
    for (const f of this.watching) f();
  }

  /** The page laid out anew, and the scroll gone from from to where it is, all in this task: each piece
   *  of what is seen is drawn where it was, and goes to its place. how: at its place now (once), or by
   *  a fold's own frames (own), what was on its way going on. */
  private ease(from: number, how: How, why = "", folds?: Folds) {
    if (how === "once") this.now();
    const once = this.fresh || document.hidden || reduced();
    if (once) this.land();
    const el = this.pane, by: number[] = [], before = this.was, spots = this.look(by, folds?.words), gone = el.scrollTop - from;
    if (once) return;
    const shows = this.seen(), all = by.map((d) => (how === "own" && !folds && !Number.isNaN(d) ? 0 : d + gone)), px = folds ? folds.go(spots, all, before, gone) : all;
    if (!px) return (this.now(), this.land());
    const most = px.reduce((a, b) => (Math.abs(b) > Math.abs(a) ? b : a), 0);
    // What is seen has more than a pane to go, with what it had still: a page come at once (far).
    const tooFar = ({ el: x, y, h }: Spot, p: number) => {
      const all = p + (this.slide?.left(x) ?? 0), at = y - el.scrollTop + all;
      return far(Math.abs(all), this.tall) && at < this.tall && at + h > 0;
    };
    if (spots.some((s, i) => tooFar(s, px[i]!))) return (this.now(), this.land());
    if (!this.slide && Math.abs(most) < PX) return;
    if (Math.abs(most) >= PX) moveLog("scroll.slide", why, { dy: -Math.round(most) });
    this.going().step(spots, px, folds?.way ?? rising(motion.move()), shows);
    this.slide?.aim();
    if (this.slide?.empty) this.land();
  }
  /** Whether a piece px off its place is seen on the way. Where the page is scrolled to read once, before any of them
   *  is told to go: read after each, the page was laid out anew for each (half of a fold's press, 2027-01-02). */
  private seen() {
    const top = this.pane.scrollTop;
    return ({ y, h }: Spot, px: number) => Math.max(0, px) + y - top + h > 0 && Math.min(0, px) + y - top < this.tall;
  }
  /** What changes now is at its place at once, and all that comes with it, till it has been painted (the
   *  composer one line again, a frame after the long message in it was sent). */
  private now() {
    if (this.fresh) return;
    this.fresh = true;
    requestAnimationFrame(() => requestAnimationFrame(() => (this.fresh = false)));
  }
  /** The pieces of what is seen, a pane over and under it too, in order, each where it is in the page,
   *  wherever it is drawn on its way there. by: how far up each is from where it was then (NaN: it was
   *  not there), the scroll aside. key: about to fold, what it is in taken in its parts. */
  private look(by?: number[], key?: HTMLElement) {
    const el = this.pane, col = this.column, b = el.getBoundingClientRect(), top = b.top - this.tall, bottom = b.bottom + this.tall, down = el.scrollTop - b.top;
    const was = this.was, now: Places = (this.was = new Map()), out: Spot[] = [];
    const boxes = this.boxes, inParts = (this.boxes = new Set<Element>());
    let old: Map<unknown, HTMLElement | undefined> | undefined, row: Element;
    // Drawn anew (its run's first message taken back), or in the place of the one thing gone from there
    // (a message for its bubble sent from here, words for 思考中): what was there before it.
    const before = (x: HTMLElement) => {
      if (was.has(x)) return x;
      // There already, in parts: in nobody's place (the words over a line of work that takes another form
      // took what that line had left of its way, and the line itself was at its end before them).
      if (boxes.has(x)) return undefined;
      if (!old) {
        old = new Map();
        for (const [o, { of }] of was) if (!o.isConnected) (old.set(nameOf(o), o), of && old.set(of, old.has(of) ? undefined : o));
      }
      const named = old.size ? old.get(nameOf(x) ?? old) : undefined;
      if (named || !old.size) return named;
      // One thing has one in its place. A line of work gone, one over its words and one under them come: the
      // lower one went through the words from there, and they were not drawn meanwhile (kumo, 2026-12-24).
      const gone = old.get(x.parentElement);
      old.delete(x.parentElement);
      return gone;
    };
    // Taken apart since: its parts were where they were in it, and go on as it did.
    const take = (x: Element, moved?: number, moves?: readonly Move[], deep = 0, box?: Spot["box"]) => {
      if (!(x instanceof HTMLElement)) return;
      const r = x.getBoundingClientRect(), bare = !r.width && !r.height, last = bare ? undefined : was.get(x);
      let off = bare ? 0 : (this.slide?.own(x, r.top) ?? 0);
      // On its way, its rect and its transform are read one after the other, each of its own moment in WebKit: told by the
      // difference, all that went was sent 1 to 3px up and down while agents wrote (2027-01-02).
      if (off && last && Math.abs(r.top + down - off - last.y) < ROUNDED) off = r.top + down - last.y;
      if (!bare && (r.bottom - off < top || r.top - off > bottom)) return;
      const y = r.top + down - off, it = bare ? undefined : before(x);
      if (it) moved = was.get(it)!.y - y;
      if (it && it !== x) moves = this.slide?.take(it) ?? moves;
      // What opens or shuts is one with all it holds, of no height too; what that is in (a bubble), its parts.
      const folds = x === key || !!this.slide?.folding(x), holds = (!!key && x.contains(key)) || !!this.slide?.holds(x);
      if (!folds && x.firstElementChild && (holds || (deep < 12 && (bare || x.hasAttribute("data-parts") || (r.height > this.tall * 2 && onlyABox(x)))))) {
        moves = this.slide?.take(x) ?? moves;
        inParts.add(x);
        for (const c of x.children) take(c, moved, moves, deep + 1, bare ? undefined : { el: x, end: r.bottom + down });
      } else if (!bare && (folds || r.height || x.scrollHeight)) {
        // Of no height, and something is drawn in it: on its way out (g-depart). Nothing: an empty row.
        // In its parts till now: one again, where the first of them was, on its way as that is.
        if (boxes.has(x)) for (const [part, { y }] of was) if (x.contains(part)) {
          const left = this.slide?.take(part);
          if (moved === undefined) (moved = y - part.getBoundingClientRect().top - down), (moves = left);
        }
        if (moves) this.slide?.give(x, moves);
        now.set(x, { y, of: x.parentElement });
        out.push({ el: x, y, h: r.height, row, box });
        by?.push(moved ?? NaN);
      }
    };
    this.looked = el.scrollTop;
    for (let i = col ? firstUnder(col.children, top, this.laid) : 0; i < (col?.children.length ?? 0); i++) {
      row = col!.children[i]!;
      if (this.laid(row).top > bottom) break;
      take(row);
    }
    return out;
  }

  /** Read further up: the row at the top stays. */
  private toRow(resized: boolean): How {
    const d = this.moved(), top = (this.cut() ? this.pos : this.pane.scrollTop) + d;
    if (Math.abs(d) >= PX) moveLog("scroll.keep", "over", { dy: 0, note: `${Math.round(d)}px over the top row` });
    if (resized) this.setRoom(0);
    const most = resized ? 0 : this.limit();
    if (most) {
      const miss = top - this.end(top);
      this.setRoom(Math.min(miss > this.tall * HOLE ? Math.max(this.room, this.spare?.px ?? 0) : most, Math.max(0, miss)));
    }
    if (Math.abs(d) >= PX || Math.abs(this.pane.scrollTop - top) > PX) this.put(top);
    // Past the end, it is the browser's own bounce.
    else this.pos = Math.min(this.pane.scrollTop, this.max);
    this.keep();
    if (this.folded && this.atEnd()) this.follow();
    else this.tell();
    return resized ? "once" : this.running.size ? "own" : "on";
  }

  /** At the newest: the goal is the end, no lower than it was while an agent works. */
  private toGoal(resized: boolean, why: string): How {
    // Put at the end at once: opened, back in front. What changed unseen leaves no room.
    const at = why === "open" || why === "shown" ? why : "";
    const over = at ? 0 : this.moved();
    // A height that draws its own change (g-reveal): the end stays where it is each frame, so what is
    // under the change does not move and what is over it does, both ways alike (kumo, 2026-11-24).
    // While a message is on its way it is eased with it instead.
    const hands = this.hands(), sent = !hands && !!this.slide?.sending, own = this.running.size > 0 && !sent, giving = this.giving && !hands && !own;
    // Shorter over the last words: the scroll stays, what is under the change goes up and leaves its
    // room at the end.
    const up = over > (own ? 0.01 : PX) ? over : 0;
    if (up > PX) moveLog("scroll.under", "over the last words", { dy: -Math.round(up) });
    const was = this.goal + up;
    let top = this.at() + up;
    if (resized) this.setRoom(0);
    const end = this.end(was);
    if (!own) this.setRoom(resized || giving || end >= was - PX ? 0 : Math.min(at || was - end > this.tall * HOLE ? this.room : this.limit(), was - end));
    if (!this.room) this.giving = false;
    this.goal = Math.max(0, end + this.room);
    const down = top - this.goal;
    const still = !this.live && performance.now() - this.opened < OPENING && (up || Math.abs(down) > PX);
    const pin = at || (resized ? "pane" : own ? "own" : document.hidden || reduced() ? "reduced" : still && !hands && !giving ? "open" : far(this.goal - top + (sent || !this.hold ? 0 : (this.slide?.off(this.hold.el) ?? 0)), this.tall) && !hands ? "far" : "");
    if (pin) {
      if (-down > PX) moveLog("scroll.pin", pin, { dy: Math.round(down) });
      top = this.goal;
    } else if (down > 0 || (!hands && -down > PX)) top = this.goal;
    // Written only when it is not there: a reader's own glide goes on.
    if (Math.abs(this.pane.scrollTop - top) > (own ? 0.05 : PX)) this.put(top);
    else this.pos = top;
    this.keep();
    return pin === "own" ? "own" : pin ? "once" : "on";
  }

  /** A fold under way: the edge that was pressed stays under the pointer, at to, as far as the page has room. */
  private toEdge(f: Fold, to: number) {
    const d = this.laid(f.row)[f.edge] - to;
    const top = this.pane.scrollTop + d;
    const most = Math.max(this.room, this.spare?.px ?? 0);
    if (most) this.setRoom(Math.min(most, Math.max(0, top - this.end(top))));
    if (Math.abs(d) >= 0.05) this.put(top);
    this.pos = this.pane.scrollTop;
  }

  /** Looked at again once the reader's hand is off it. */
  private soon() {
    this.later ??= setTimeout(() => {
      this.later = undefined;
      if (this.following && this.pane.isConnected) this.settle("hand");
    }, Math.max(FRAME, this.hand + HAND - performance.now()));
  }
  /** What is on its way is at its place, now. */
  private land() {
    this.slide?.stop();
  }

  // ---- following, or not

  private tell() {
    this.told.away(!this.following && this.max - this.pane.scrollTop > AWAY);
  }
  follow() {
    // Short of the newest: its end is no end to follow.
    if (this.told.held()) return;
    if (!this.following) {
      this.pos = Math.min(this.pane.scrollTop, this.max);
      this.goal = Math.max(0, this.max);
    }
    this.folded = false;
    this.following = true;
    this.measure();
    this.keep();
    this.told.away(false);
    this.told.follow(true);
    if (!this.busy) this.give();
  }
  /** The reader goes elsewhere. */
  leave(fold = false) {
    this.fold = null;
    this.folded = fold && (this.following || this.folded);
    if (!this.following) return;
    moveLog("scroll.leave", fold ? "fold" : "reader");
    this.following = this.giving = false;
    // What is on its way goes on to its place: the scroll is there already.
    this.told.follow(false);
    this.measure();
    this.keep();
    this.tell();
  }
  private give() {
    if (!this.room || this.spare) return;
    this.giving = true;
    this.settle("give");
  }
  /** An agent works here, or no longer: what room there is is given up, eased, once. */
  work(on: boolean) {
    this.busy = on;
    if (on) this.giving = false;
    else if (this.following) this.give();
  }
  /** To the end, eased from no farther than NEAR (the key pressed, a message sent). */
  toEnd(why: string) {
    this.measure();
    this.fold = this.spare = null;
    this.hand = -Infinity;
    this.live = true;
    const f = this.sent;
    this.sent = null;
    if (!this.following && this.max - this.pane.scrollTop > NEAR) {
      moveLog("scroll.jump", why, { dy: -Math.round(this.max - NEAR - this.pane.scrollTop) });
      this.put(this.max - NEAR);
    }
    if (f && this.column) this.going().open(sending(motion.send()));
    this.follow();
    this.settle(why);
    if (!f) return;
    if (!this.slide) return f.lost();
    f.go(this.slide);
    if (this.slide?.empty) this.land();
  }
  /** Down by px, as far as it goes, and let go: room over a row for what opens over it. */
  down(by: number) {
    this.leave();
    this.put(this.pane.scrollTop - by);
    this.keep();
    this.tell();
  }

  // ---- folds

  /** How far each of spots goes as key opens or shuts (px: how far its place has changed): what is over it with its top
   *  edge, what is under it with its foot. An edge that goes past the pane goes to the end of that or from there: what
   *  comes in comes with it, and what it puts out of sight is seen off with it, from where it is drawn (before: where
   *  it was, what look() has not taken since too; gone: the scroll since). */
  private beside(key: HTMLElement, opening: boolean, over: Edge, under: Edge, way: Way, spots: readonly Spot[], px: readonly number[], before: Places, gone: number) {
    const slide = this.going(), pane = this.pane.getBoundingClientRect(), down = this.pane.scrollTop, off: [HTMLElement, number, number][] = [];
    const edge = (el: Element) => {
      const at = key.compareDocumentPosition(el);
      return !at || at & (Node.DOCUMENT_POSITION_CONTAINS | Node.DOCUMENT_POSITION_CONTAINED_BY) ? undefined : at & Node.DOCUMENT_POSITION_PRECEDING ? over : under;
    };
    if (opening) for (const [el, { y }] of before) {
      const e = el.isConnected && !this.was.has(el) ? edge(el) : undefined;
      if (!e?.past) continue;
      const r = el.getBoundingClientRect(), d = y - down + gone + pane.top + slide.own(el, r.top) - r.top;
      if (r.bottom + d > pane.top && r.top + d < pane.bottom) off.push([el, d, -e.go]);
    }
    const out = spots.map((s, i) => {
      const e = edge(s.el), d = px[i]!;
      if (!e) return d;
      if (!e.past) return Number.isNaN(d) ? e.go : d;
      if (!opening) return e.go - slide.left(s.el);
      const at = s.y - down + d + slide.left(s.el);
      if (at < this.tall && at + s.h > 0) slide.fly(s.el, d, -e.go, way);
      return 0;
    });
    for (const [el, from, by] of off) slide.fly(el, from, by, way);
    return out;
  }
  /** What is about to fold: all that is seen looked at, before the page is laid out anew. words: those that do. */
  beforeFold(words?: HTMLElement): Words | undefined {
    const part = words && this.slide?.cancelFold(words), r = words?.getBoundingClientRect(), { top } = this.pane.getBoundingClientRect();
    this.measure();
    this.keep();
    if (!this.slide || words) this.look(undefined, words);
    return r && { top: r.top - top, h: part ?? r.height, foot: this.laid(words!).bottom - top, under: words!.parentElement!.offsetHeight - r.height };
  }
  /** Long words folded or opened (longwords.tsx), laid out as they end up: what was seen of them (beforeFold) goes to
   *  be what is, by both its edges, what is over them and under them with those. The key that comes with the fold, by
   *  its message's menu, is under them from the first. */
  foldWords(words: HTMLElement, was: Words) {
    const to = words.offsetHeight, key = was.under - (words.parentElement!.offsetHeight - to), from = was.h + key, opening = to > from, duration = motion.fold(opening), way = folding(duration);
    const win = words.firstElementChild as HTMLElement, cut = [win, win.firstElementChild as HTMLElement];
    if (Math.abs(to - from) < PX || !duration) return this.settle("fold");
    this.settle("fold", { words, way, go: (spots, px, before, gone) => {
      const k = spots.findIndex((s) => s.el === words);
      if (k < 0) return [...px];
      const end = this.tall, top = spots[k]!.y - this.pane.scrollTop, up = was.top - top, past = far(Math.abs(up), end);
      // Its top goes over more than a pane: put away from its foot, it comes from the top of that. Opened, what is
      // seen is none of what was.
      if (past && (opening || up > 0)) return null;
      const go = past ? Math.max(was.top, 0) - Math.max(top, 0) : up, feet = [was.top + from, top + to] as const, [a, b] = feet.map((y) => Math.min(y, end)) as [number, number];
      const seen = [Math.max(0, a - top - go), Math.max(0, b - top)] as const, most = Math.max(...seen);
      moveLog("longwords", "fold", { dy: Math.round(seen[1] - seen[0]) });
      const drawn = grounds(words, most - to);
      // Where it is laid out it is as tall as it ends up; what is seen of it, over what comes up under it.
      words.style.height = to + "px";
      for (const el of cut) Object.assign(el.style, { overflow: "clip", height: most + "px", minHeight: most + "px" });
      const clean = () => {
        words.style.removeProperty("height");
        for (const el of cut) for (const k of ["overflow", "height", "min-height"]) el.style.removeProperty(k);
        for (const [el, x] of drawn) (x.remove(), ["background", "box-shadow", "clip-path"].forEach((k) => el.style.removeProperty(k)));
      };
      this.going().fold(words, way, { win, from: seen[0], to: seen[1], grounds: drawn, clean });
      const own = px.map((d, i) => (i === k && past ? go - this.going().left(words) : d));
      return this.beside(words, opening, { go, past }, { go: a - b, past: Math.max(was.foot + key, feet[1]) > end + 1 }, way, spots, own, before, gone);
    } });
  }
  /** Before a fold changes: which edge of the pressed line stays, by the room there is above the
   *  composer (up with the keyboard too), and the same one when it turns back midway. */
  startFold(row: HTMLElement, opening: boolean) {
    const reversing = this.fold?.row === row && row.hasAttribute("data-folding");
    if (!reversing) {
      // On its way: held where it is drawn.
      const off = this.slide?.off(row);
      this.land();
      if (off) this.put(this.pos - off);
      this.beforeFold();
    }
    const el = this.pane, pane = el.getBoundingClientRect(), box = row.getBoundingClientRect(), pad = getComputedStyle(el);
    const above = box.top - pane.top - parseFloat(pad.paddingTop || "0");
    const end = pane.bottom - parseFloat(pad.paddingBottom || "0");
    const below = end - box.bottom;
    let free = 0;
    if (!reversing) {
      if (opening) {
        // Later messages can move down too. Leave room for the smallest
        // multi-step list (two steps and the collapse button) above the composer.
        const line = row.previousElementSibling?.getBoundingClientRect().height ?? 0;
        const up = below < 3 * line && above > below;
        row.toggleAttribute("data-up", up);
        // Only an upward fold in a short chat needs extra scroll space.
        if (up && this.column && el.scrollHeight <= el.clientHeight) free = end - this.column.getBoundingClientRect().bottom;
      } else if (below < -1 && above >= -1) row.removeAttribute("data-up");
      // Put away from its foot, its line out of sight over it: the line comes down to where the key was.
      else if (above < -1 && below >= -1) row.setAttribute("data-up", "");
    }
    const up = row.hasAttribute("data-up");
    if (!up && opening && !reversing) this.leave(true);
    if (up && free > PX && !this.spare) this.spare = { row, px: free };
    const edge = up ? "bottom" : "top";
    if (!reversing || this.fold?.row !== row || this.fold.edge !== edge) this.fold = { row, edge, at: box[edge], now: box[edge], scroll: 0 };
    this.fold.scroll = el.scrollTop;
  }
  /** A line's steps opened or shut (work.tsx), laid out as they end up: the pieces on the side they go to are on
   *  their way there, the steps uncovered or covered at that edge (slide.ts fold). True while what is shut is
   *  seen still, kept till onShut. */
  commitFold(row: HTMLElement, opening: boolean, onShut: () => void): boolean {
    const f = this.fold;
    const wasShown = this.slide?.cancelFold(row);
    const win = row.firstElementChild as HTMLElement | null, held = win?.firstElementChild as HTMLElement | null;
    if (!f || f.row !== row || !win || !held) {
      row.removeAttribute("data-folding");
      return false;
    }
    if (!opening && this.spare?.row === row) this.spare = null;
    const contentH = win.getBoundingClientRect().height, was = f.now;
    this.measure();
    this.toEdge(f, f.at);
    this.goal = this.pos;
    this.keep();
    f.now = this.laid(row)[f.edge];
    const paneRect = this.pane.getBoundingClientRect(), up = f.edge === "bottom";
    // How much of them is seen when open: from the edge to the end of the pane at the most.
    const open = opening ? f.now : was, seen = Math.min(contentH, Math.max(0, up ? open - paneRect.top : paneRect.bottom - open)), more = contentH > seen + 1;
    const startShown = wasShown !== undefined ? Math.min(wasShown, seen) : opening ? 0 : seen, endShown = opening ? seen : 0, most = Math.max(startShown, endShown);
    // The page had no room to keep the edge (shut near its end): the line comes down with what is over it, its
    // steps in one with it, as what is under them goes up.
    const rest = was - f.now + (this.slide?.left(row) ?? 0);
    const duration = motion.fold(opening);
    if (!contentH || !duration || reduced() || document.hidden || Math.max(Math.abs(endShown - startShown), Math.abs(rest)) < PX) {
      row.removeAttribute("data-folding");
      this.finishFoldState(row, !opening);
      return false;
    }
    // All of it read before any of it is written, or told to go.
    const by: number[] = [], before = this.was, spots = this.look(by, row), gone = this.pane.scrollTop - f.scroll, shows = this.seen();
    row.setAttribute("data-folding", "");
    // What moves is no taller than is seen of it: the browser keeps all of it drawn (seen.ts). A step that comes
    // meanwhile waits till it is done.
    const tall: [HTMLElement, number][] = [[win, most], [held, most], [row, opening ? contentH : 0]];
    for (const [el, h] of tall) el.style.height = h + "px";
    const way = folding(duration), slide = this.going();
    const clean = () => {
      row.removeAttribute("data-folding");
      for (const [el] of tall) el.style.removeProperty("height");
    };
    const done = () => {
      this.finishFoldState(row, !opening);
      if (!opening) onShut();
    };
    slide.fold(row, way, { win, from: startShown, to: endShown, up, clean, done });
    const px = spots.map((s, i) => (s.el === row ? was - f.now : by[i]! + gone));
    // Those on the side they open to go as far as their edge does.
    const still = { go: rest }, goes = { go: rest + (up ? endShown - startShown : startShown - endShown), past: more };
    slide.step(spots, this.beside(row, opening, up ? goes : still, up ? still : goes, way, spots, px, before, gone), way, shows);
    return !opening;
  }
  cancelFold(row: HTMLElement) {
    this.slide?.cancelFold(row);
    if (this.fold?.row === row) this.fold = null;
  }
  private finishFoldState(row: HTMLElement, shut: boolean) {
    if (this.fold?.row !== row) return;
    this.fold = null;
    if (shut && this.spare?.row === row) this.spare = null;
    this.goal = this.pos;
    if (this.following && !this.atEnd()) this.leave(true);
    else if (this.folded && shut && this.atEnd()) this.follow();
    else {
      this.keep();
      this.tell();
    }
  }
  /** Where the held lower edge of a list is, layout and scroll at odds or not. */
  edgeOf(row: HTMLElement) {
    return this.fold?.row === row && this.fold.edge === "bottom" ? this.fold.at : undefined;
  }
  /** A height that draws its own change: the end is kept each frame meanwhile (toGoal own). */
  playing(a: Animation) {
    this.running.add(a);
    const done = () => this.running.delete(a);
    void a.finished.then(done, done);
  }

  // ---- drawing

  /** As the page is drawn first, or a server's snapshot takes the kept one's place: at its newest,
   *  or, for a record left further up, where it was. */
  open(place?: number | null) {
    this.tall = this.pane.clientHeight;
    this.wide = this.pane.clientWidth;
    this.pad = parseFloat(this.pane.style.paddingBottom) || 0;
    if (place != null && !this.following) {
      this.measure();
      this.put(place);
      this.keep();
      this.look();
      this.tell();
      return;
    }
    if (!this.following || this.fold) return;
    this.live = this.shown = false;
    this.opened = Infinity;
    this.settle("open");
    // Told in the frame after the one it is drawn in: a first layout that comes out shorter leaves
    // no room for what was never seen (kumo, 2026-12-23: 一进来底下一大片空白). From then on it is as
    // pressed: its rows go on settling to their heights a moment more, and leave none either (a chat
    // an agent works in, opened by a reload, was empty to its top: 1118px of it).
    requestAnimationFrame(() => requestAnimationFrame(() => void ((this.shown = true), (this.opened = this.pressed = performance.now()))));
  }
  /** New words at the end. Says whether they come under what the reader is at. */
  came(): boolean {
    if (this.fold?.row.isConnected) return false;
    this.live = true;
    if (this.following) return false;
    // At the end still, but by a wheel up that has not moved it yet: let go.
    if (!this.atEnd() || this.hands()) return true;
    this.follow();
    return false;
  }
  /** What is held, or seen, may be gone for one as tall (正在邀请 for 已加入, words for 思考中): no change
   *  of height is told, and what comes over the new one next would push it down. Read only then, not at
   *  each draw. Once for all that is drawn in a task. */
  drawn() {
    if (this.spare && !this.spare.row.isConnected) this.spare = null;
    const gone = (this.following && !!this.hold && !this.hold.el.isConnected) || [...this.was.keys()].some((x) => !x.isConnected);
    if (this.drew || !(gone || this.slide)) return;
    this.drew = true;
    queueMicrotask(() => (this.drew = false));
    // One for another midway goes on as that did.
    this.after(() => this.settle("drawn"));
  }
  private drew = false;
  /** f once all of a draw is done, before it is painted. In the draw itself a row may be measured shut,
   *  and is opened by the draw its measure asks for (longwords.tsx): its height was taken as that. */
  after(f: () => void) {
    // A message sent in it: toEnd comes, and settles it all.
    queueMicrotask(() => this.pane.isConnected && !this.sent && f());
  }
  /** Pages put in before or after what is held, while it is near: draw draws them. */
  private paging = new Set<string>();
  async pages(way: "back" | "ahead", more: () => Promise<boolean>, draw: () => void) {
    if (!this.pane || this.paging.has(way)) return;
    this.paging.add(way);
    const el = this.pane;
    const close = () => (way === "back" ? el.scrollTop : this.max - el.scrollTop) < nearTop(el);
    try {
      while (el.isConnected && close() && (await more())) {
        draw();
        this.settle("page");
      }
    } finally {
      this.paging.delete(way);
    }
  }

  // ---- the reader

  /** The page scrolled: by this, by the reader, or by the browser as the end went up. */
  scrolled = () => {
    this.slide?.aim(true);
    if (this.fold) {
      if (this.fold.row.isConnected) return;
      this.fold = null;
    }
    const el = this.pane, top = el.scrollTop, was = this.pos;
    this.measure();
    // Cut short before its change of height is told: kept where it was, not taken for the reader.
    if (this.following && this.busy && this.cut() && !this.running.size) this.place("");
    else if (!this.following) {
      const from = this.cut() ? was : top, how = this.toRow(false);
      if (this.slide || el.scrollTop !== top || Math.abs(top - this.looked) > this.tall / 2) this.ease(from, how);
    }
    // Gone down by hand while it follows: that is where it is kept. Not where it was before its rows were
    // measured: one shorter since had it gone down again by as much, and back (441px; kumo, 2026-12-24).
    if (this.following && el.scrollTop > this.pos + 1) this.pos = el.scrollTop;
    // A preview's wheel stays in its document. Only when scrolling chains
    // out of it does the log move. Treat that move like a scrollbar drag,
    // before the opening correction can pull the reader back to the end.
    const up = this.following && el.scrollTop < this.pos - 1;
    if (up && (this.drag || (el.scrollTop < this.max - 1 && el.querySelector("iframe:hover")))) this.leave();
    // On a revisit, replacing a placeholder can briefly shorten the column and
    // clamp scrollTop. If its height recovers within the same frame there is no
    // resize to pin it again. Restore only the end placed on opening.
    else if (up && !this.live && !this.slide && !this.hands() && Math.abs(this.pos - this.max) < 1 && document.getSelection()?.isCollapsed !== false) this.put(this.max);
    else {
      // By something else (a word searched for). Of another height than it was settled at, by the browser: one line
      // gone and one come before this was told, all that is seen jumped by the first (45px at each message taken back).
      if (up && !this.cut() && Math.abs(this.max - this.goal) < 1) this.pos = el.scrollTop;
      // Let go by a wheel that has not moved it yet: told of the last line's own scroll to the end, it
      // followed again, and took the reader back down.
      if (!this.following && this.atEnd() && !(this.hands() && top <= was)) this.follow();
      else this.tell();
    }
    // Following, it is at its end (gone up, it lets go first): nothing read for the page before.
    if (!this.following) this.told.back();
    this.told.ahead();
  };

  attach(pane: HTMLElement, under: HTMLElement, following: boolean): () => void {
    this.pane = pane;
    this.under = under;
    this.following = following;
    engines.set(pane, this);
    this.ro?.observe(pane);
    const el = pane;
    // The reader's way up, seen before the scroll comes; down at the very end, where none comes.
    // How far the fingers went lately, px: what is older than WHEEL_PAUSE counts for nothing, so
    // fingers that lie there for long never add up to a scroll. Both ways and from the first step: a
    // gesture whose first step is let through, sideways too, can no longer be held back on a Mac.
    let went = { x: 0, y: 0, at: -Infinity };
    const wheel = (e: WheelEvent) => {
      if (this.following && !e.ctrlKey) {
        const left = Math.max(0, 1 - (e.timeStamp - went.at) / WHEEL_PAUSE);
        went = { x: went.x * left + fingersLeft(e), y: went.y * left + fingersUp(e), at: e.timeStamp };
        if (Math.hypot(went.x, went.y) < RESTING) return void (e.cancelable && e.preventDefault());
      }
      if (Math.abs(e.deltaY) <= Math.abs(e.deltaX)) return;
      this.fold = null;
      this.hand = performance.now();
      this.folded = false;
      if (this.following && e.deltaY < 0 && el.scrollTop > 0 && !inner(e.target, el)) this.leave();
      else if (e.deltaY > 0 && !this.following && this.atEnd()) this.follow();
    };
    let y = 0;
    const touch = (e: TouchEvent) => {
      const p = e.touches[0];
      if (!p) return;
      const moved = e.type === "touchmove", by = p.clientY - y;
      if (moved) this.fold = null;
      this.hand = performance.now();
      if (moved && Math.abs(by) > 2) this.folded = false;
      if (this.following && moved && by > 2 && el.scrollTop > 0 && !inner(e.target, el)) this.leave();
      else if (moved && by < -2 && !this.following && this.atEnd()) this.follow();
      y = p.clientY;
    };
    const key = (e: KeyboardEvent) => {
      this.fold = null;
      if (!(e.target as Element).closest?.("textarea, input") && (["PageUp", "ArrowUp", "Home"].includes(e.key) || (e.key === " " && e.shiftKey))) this.leave();
    };
    // The scrollbar: pressed on the list itself, not on what is in it.
    const press = (e: Event) => void ((this.drag = e.target === el), e.target === el && ((this.fold = null), (this.folded = false)));
    const lift = () => void (this.drag = false);
    const pressed = (e: Event) => {
      this.pressed = performance.now();
      // What a press changes in it is no page still settling.
      if (this.shown && el.contains(e.target as Node)) this.live = true;
    };
    // Behind another tab nothing is drawn: no frame, no change of height told, so what was said
    // meanwhile was followed by nothing, and all of it eased through as the tab came back. In front
    // again (or taken out of the browser's keep of pages left), following: at the end before the
    // first frame.
    const shown = () => {
      if (!document.hidden && this.following && !this.fold) this.settle("shown");
    };
    const played = (e: TransitionEvent) => {
      const row = e.target;
      if (e.propertyName !== "grid-template-rows" || !(row instanceof HTMLElement)) return;
      for (const a of row.getAnimations()) if ((a as CSSTransition).transitionProperty === e.propertyName) this.playing(a);
    };
    const on: [EventTarget, string, (e: never) => void][] = [
      [el, "wheel", wheel], [el, "touchstart", touch], [el, "touchmove", touch], [el, "keydown", key], [el, "pointerdown", press], [el, "transitionrun", played],
      [window, "pointerup", lift], [window, "pointercancel", lift], [window, "click", pressed], [window, "pageshow", shown], [document, "visibilitychange", shown],
    ];
    // The wheel alone may be held back (RESTING).
    for (const [at, k, f] of on) at.addEventListener(k, f as EventListener, { passive: k !== "wheel", capture: at === window });
    return () => {
      for (const [at, k, f] of on) at.removeEventListener(k, f as EventListener, { capture: at === window });
      clearTimeout(this.later);
      this.land();
      this.ro?.disconnect();
      engines.delete(el);
    };
  }
  /** Where a record is left: null at its newest. */
  left() {
    return this.following || this.atEnd() ? null : this.pane.scrollTop;
  }
}

/** Whether a box between target and the list scrolls up itself (a long output): the list does not. */
const inner = (target: EventTarget | null, list: HTMLElement) => {
  for (let n = target instanceof Element ? target : null; n && n !== list; n = n.parentElement)
    if (n.scrollTop > 0 && n.scrollHeight > n.clientHeight && /auto|scroll/.test(getComputedStyle(n).overflowY)) return true;
  return false;
};

/** What a piece drawn anew is known by: the message it is of, and where in it. */
function nameOf(el: HTMLElement) {
  const line = el.closest<HTMLElement>("[data-seq]");
  let at = "";
  for (let x: Element = el; line && x !== line; x = x.parentElement!) at += "/" + [...x.parentElement!.children].indexOf(x);
  return line ? line.dataset.seq + at : undefined;
}

/** Where the page has el (the viewport's px): what goes over more than a pane is drawn far off that. */
type Laid = (el: Element) => { top: number; bottom: number; height: number };

/** The first of rows, one under another, that reaches under y. */
function firstUnder(rows: HTMLCollection, y: number, laid: Laid) {
  let lo = 0, hi = rows.length;
  while (lo < hi) {
    const mid = (lo + hi) >>> 1;
    if (laid(rows[mid]!).bottom <= y) lo = mid + 1;
    else hi = mid;
  }
  return lo;
}

/** The row at the top of what is seen: the first message row (the column's own rows where there
 *  are none) that begins in view, else the one across its top (not that one first: its own head
 *  goes as the page before joins its group). */
function topRow(el: HTMLElement, col: Element, laid: Laid): HTMLElement | null {
  const { top, bottom } = el.getBoundingClientRect();
  // Only in the column's rows that reach under the pane's top: every message over it was measured
  // for nothing, and one in a row far off (lazyrows.tsx: not laid out) was laid out to be.
  const under = function* (): Generator<HTMLElement> {
    if (!col.querySelector("[data-seq]")) return yield* col.children as HTMLCollectionOf<HTMLElement>;
    const rows = col.children;
    for (let i = firstUnder(rows, top, laid); i < rows.length; i++) {
      const c = rows[i]!;
      yield* c.matches("[data-seq]") ? [c as HTMLElement] : c.querySelectorAll<HTMLElement>("[data-seq]");
    }
  };
  let pick: HTMLElement | null = null;
  for (const r of under()) {
    const b = laid(r);
    if (!b.height || b.bottom <= top) continue;
    if (b.top < top - PX) pick = r;
    else {
      if (b.top < bottom || !pick) pick = r;
      break;
    }
  }
  return pick;
}

/** The conversation's last words (its last message's, copyable.tsx's box; the message, or the
 *  column's last row, where there are none). The words, not their run or their message: a line read
 *  late over them (its first thought), or steps under the message before in the same run, pushed
 *  them down and the follow brought them back up. */
function lastWords(col: Element): HTMLElement | null {
  let row = col.lastElementChild as HTMLElement | null;
  while (row?.matches("[data-box]") && !row.firstElementChild?.firstChild) row = row.previousElementSibling as HTMLElement | null;
  if (!row) return null;
  const line = [...row.querySelectorAll<HTMLElement>("[data-seq]")].at(-1) ?? row;
  return line.querySelector<HTMLElement>("[data-said]") ?? line;
}

// ---- what the rest of the page may ask of a conversation

/** A message sent from here is drawn: the chat follows again, to its end, before it is painted. */
export const toEnd = (el: HTMLElement | null) => queueMicrotask(() => engineOf(el)?.toEnd("send"));
/** The chat is taken up by the reader's doing elsewhere (a quote pressed, gone to). */
export const letGo = (el: HTMLElement | null) => engineOf(el)?.leave();
/** The conversation moved down by px, as far as it goes, and let go: room over a row for what opens
 *  over it (a step's card on a phone, work.tsx). */
export const moveDown = (el: HTMLElement | null, by: number) => engineOf(el)?.down(by);
/** A list opened from its header: it goes down in place, the header under the pointer; shut again
 *  back to the foot without scrolling away, the end is followed again. */
export const expandDown = (el: HTMLElement | null) => engineOf(el)?.leave(true);
