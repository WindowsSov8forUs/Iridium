// What is drawn on its way to where it already is (docs/动画.md 往上走). The page is laid out as it
// ends up at once; each piece of what is seen (engine.ts look) is drawn where it was and goes from
// there to its place, by animations the browser plays itself. Written by script each frame, it stood
// still whenever the page was busy (an answer drawn, an agent starting), and went at 30 frames a
// second on a Mac saving power (kumo, 2026-12-23: 发送消息很卡).
//
// How far off its place a piece is drawn is a sum: each change of its place adds what it moved by,
// going to nothing on its curve from then on. So one that comes midway joins those under way. Each
// piece has its own: words written over the last ones take what is over them up, line after line, and
// leave the last ones where they are (kumo, 2026-12-24). What opens or shuts is uncovered by moves too
// (fold): all that goes at once is played by one clock, the browser's.

const bezier = (x1: number, y1: number, x2: number, y2: number) => (x: number) => {
  if (x <= 0) return 0;
  if (x >= 1) return 1;
  const at = (p: number, q: number, t: number) => 3 * p * t * (1 - t) ** 2 + 3 * q * t * t * (1 - t) + t ** 3;
  let a = 0, b = 1;
  for (let i = 0; i < 24; i++) at(x1, x2, (a + b) / 2) < x ? (a = (a + b) / 2) : (b = (a + b) / 2);
  return at(y1, y2, (a + b) / 2);
};
/** The way up of a message sent, Telegram's: as the browser has it, and here. */
export const DOWN = [0.1992, 0.0106, 0.2792, 0.9103] as const;
/** How a move goes: for how long (ms), and how much of it is behind at each part of that. */
export type Way = { ms: number; at(x: number): number };
const down = bezier(...DOWN);
export const sending = (ms: number): Way => ({ ms, at: down });
const out = bezier(0.25, 0.85, 0.35, 1);
/** The way of a fold opened or shut (--ease-out). */
export const folding = (ms: number): Way => ({ ms, at: out });
/** The way up of words written on: a spring that never swings over, most of it within ms. Many
 *  added up are one spring still, its speed going on into what comes next. */
export const rising = (ms: number): Way => {
  const k = 6.2 * 1.5, end = (1 + k) * Math.exp(-k);
  return { ms: ms * 1.5, at: (x) => (x <= 0 ? 0 : x >= 1 ? 1 : (1 - (1 + k * x) * Math.exp(-k * x)) / (1 - end)) };
};
/** ms between two looks at a sum; and how far from it, px, what is played may be. */
const FRAME = 1000 / 60;
const NEAR = 0.2;
/** How far, px, words may reach into the place of those under them: a line's own room over and under it. */
const LEAD = 3;

/** Where el is laid out, whatever it is drawn off that; to a whole px for each box it is in, which come to
 *  less than ROUNDED. */
const laid = (el: HTMLElement) => {
  let y = 0;
  for (let x: Element | null = el; x instanceof HTMLElement; x = x.offsetParent) y += x.offsetTop + (x.offsetParent?.clientTop ?? 0);
  return y;
};
export const ROUNDED = 3;

/** px off its place, from at (ms on the slide's clock) on less and less. */
export type Move = { px: number; at: number; way: Way };
/** What a sum is at each of at, as the browser plays it: straight from one keyframe to the next, no
 *  more of them than it takes to be NEAR it (WebKit works all of them out anew each time it draws its
 *  layers). Under way (at does not begin at 0), what is behind it is not told again. */
const frames = (at: readonly number[], px: readonly number[], k: "transform" | "clipPath", css: (px: number) => string): Keyframe[] => {
  const end = at.at(-1)!, out: Keyframe[] = [], put = (i: number, offset = at[i]! / end) => out.push({ offset, [k]: css(px[i]!) });
  const near = (a: number, b: number) => {
    for (let i = a + 1; i < b; i++) if (Math.abs(px[a]! + ((px[b]! - px[a]!) * (at[i]! - at[a]!)) / (at[b]! - at[a]!) - px[i]!) > NEAR) return false;
    return true;
  };
  if (at[0]) put(0, 0);
  for (let i = 0; i < at.length; ) {
    put(i);
    let j = i + 1;
    while (j + 1 < at.length && at[j + 1]! > at[j]! && near(i, j + 1)) j++;
    if (at[j] === at[i]) break;
    i = j;
  }
  return out;
};
const moved = (y: number) => (y ? `translateY(${y}px)` : "none");
/** The page's own clock: the last frame's time; WebKit's goes on till the next. */
const time = () => (document.timeline?.currentTime as number | null | undefined) ?? performance.now();
const over = (m: Move) => m.at + m.way.ms;
const sum = (moves: readonly Move[], t: number) => moves.reduce((s, m) => s + m.px * (1 - m.way.at((t - m.at) / m.way.ms)), 0);
/** A piece of the conversation as it is laid out: where its top is (y) and how tall it is. row: the
 *  conversation's row it is of. box: the one it is a part of, and where that one ends. */
export type Spot = { el: HTMLElement; y: number; h: number; row: Element; box?: { el: HTMLElement; end: number } };
/** What goes to a place in the conversation from elsewhere, drawn over it (send.ts). */
export interface Guest {
  /** The top of its place in the page now, itself put across from it; null: it has none any more. */
  place(): number | null;
  /** At its place at once. */
  land(): void;
}
/** play: it goes. What of it reaches under the piece after it, on the way, is not drawn: clip, the box
 *  it is in ends where that one stays; mask, that one is on its way too. */
type Thing = { moves: readonly Move[]; guest?: Guest; y?: number; play?: Animation; mask?: Animation; clip?: HTMLElement };
/** px of something seen, from from to to, its edge at its top (up) or its foot. ground: what it is on, as tall as
 *  it is (a bubble's). */
type Fold = { from: number; to: number; up: boolean; at: number; way: Way; ground: readonly Element[]; plays: Animation[]; clean: () => void; done?: () => void };
/** What folds: win, cut where its edge is, its first child what is seen in it; grounds: each with what is drawn of it
 *  meanwhile. clean: as the page has them again, there or let go midway. */
export type Folding = { win: HTMLElement; from: number; to: number; up?: boolean; grounds?: readonly (readonly [Element, HTMLElement])[]; clean: () => void; done?: () => void };

export class Slide {
  private col: HTMLElement;
  private done: () => void;
  private on = new Map<HTMLElement, Thing>();
  private folds = new Map<HTMLElement, Fold>();
  /** What is seen off (fly): to, px off its place as it is out of sight; move, what of that is behind still. */
  private aways = new Map<HTMLElement, { play: Animation; to: number; move: Move }>();
  private began: number | null = null;
  private due: number | undefined;
  /** A message on its way: how it goes, and till when all that moves goes with it. */
  private sent: { way: Way; until: number } | null = null;

  /** done: all of it is in its place. */
  constructor(col: HTMLElement, done: () => void) {
    this.col = col;
    this.done = done;
    // What is drawn under the last row's place makes the conversation no taller.
    col.style.contain = "layout";
  }

  /** The page's clock as first read since the last frame; the time as first read in this task. */
  private frame: number | undefined;
  private task: number | undefined;
  /** now: ms since it began, 0 till its first frame is drawn. By the page's own clock, the last frame's
   *  time: by the time it is, a piece told late in a long frame was ahead of those that go on. from: the
   *  time it is, when what is told now begins. Begun with the frame, a phone's long one had most of the way
   *  behind it as it was first seen; and turned round in it (a message sent, its composer one line again; a
   *  line of work under words, then over them), a piece went past its place by what nobody saw, and back
   *  (12 to 32px, 2027-01-02). One for all that is told together: read again for each, what shut midway and
   *  the line under it were begun some ms apart, and came apart by 26px. */
  private clock() {
    if (this.began === null) {
      for (const { play } of this.on.values()) if (typeof play?.startTime === "number") this.began ??= play.startTime;
      for (const { plays } of this.folds.values()) if (typeof plays[0]!.startTime === "number") this.began ??= plays[0]!.startTime;
    }
    const { began } = this;
    if (began === null) return { began, now: 0, from: 0 };
    if (this.frame === undefined) (this.frame = time()), requestAnimationFrame(() => (this.frame = undefined));
    if (this.task === undefined) (this.task = performance.now()), queueMicrotask(() => (this.task = undefined));
    const now = Math.max(0, this.frame - began);
    return { began, now, from: Math.max(now, this.task - began) };
  }
  /** A message leaves now: all that moves from here on goes as it does, till it has landed. */
  open(way: Way) {
    this.sent = { way, until: this.clock().from + way.ms };
  }
  /** A message is on its way. */
  get sending() {
    return !!this.sent && this.clock().now < this.sent.until;
  }
  get empty() {
    if (this.folds.size || this.aways.size) return false;
    for (const { play } of this.on.values()) if (play) return false;
    return true;
  }

  /** The page is laid out anew: spots, the pieces of what is seen or nearly, in order. by: how far up
   *  each is from where it was (NaN: it was not there). One that was is drawn where it was, and goes
   *  to its place; one just come goes with the one over it (the edge of what folds), or, first in its
   *  row, with the row.
   *  seen: whether a piece drawn px off its place is seen on the way. */
  step(spots: readonly Spot[], by: number[], way: Way, seen: (s: Spot, px: number) => boolean) {
    const { began, now, from } = this.clock(), w = this.sending ? this.sent!.way : way, went = new Set<HTMLElement>();
    for (const [el, x] of this.on) {
      if (x.guest) continue;
      x.moves = x.moves.filter((m) => over(m) > now);
      if (!el.isConnected || (!x.moves.length && !x.play && !x.mask)) this.drop(el);
    }
    for (const [i, s] of spots.entries()) if (Math.abs(by[i]!) >= 0.5) (this.move(s.el, by[i]!, w, now, from), went.add(s.el));
    for (const [i, s] of spots.entries()) {
      if (!Number.isNaN(by[i])) continue;
      let j = i - 1;
      if (spots[j]?.row !== s.row) for (let k = i + 1; spots[k]?.row === s.row; k++) if (!Number.isNaN(by[k])) (j = k), (k = spots.length);
      const over = spots[j]?.el as HTMLElement, f = this.folds.get(over), edge = f && !f.up ? [{ px: f.from - f.to, at: f.at, way: f.way }] : [];
      const like = { moves: [...(this.on.get(over)?.moves ?? []), ...edge] };
      if (!like.moves.length) continue;
      // It may be on its way still, from when it was last near.
      this.drop(s.el);
      (this.on.set(s.el, { moves: like.moves }), went.add(s.el), j < i && (by[i] = by[j]!));
    }
    if (!went.size && !spots.some((s) => this.on.get(s.el)?.moves.length && !this.on.get(s.el)!.play)) return;
    const { at, offs } = this.grid(now);
    // One drawn anew goes on from the one before it, by no change of its own: it is cut anew too.
    let told = went.size > 0;
    for (const s of spots) {
      const x = this.on.get(s.el);
      if (!x?.moves.length || (x.play && !went.has(s.el))) continue;
      if (seen(s, sum(x.moves, now))) (this.play(s.el, x, offs(x.moves)), (told = true));
      else (x.play?.cancel(), (x.play = undefined));
    }
    if (!told) return;
    // None has begun: they all begin together, those under way without a change too.
    if (began === null) for (const [el, x] of this.on) if (x.play && !went.has(el)) this.play(el, x, offs(x.moves));
    this.masks(spots, at, offs);
    if (began === null) this.together();
  }
  /** They begin with the first of them: what the browser's own thread plays (a way) and what the page's
   *  does (a mask) were begun some frames apart. */
  private together() {
    const all = [...this.on.values()];
    const first = all.find((x) => x.play)?.play ?? [...this.folds.values()][0]?.plays[0] ?? [...this.aways.values()][0]?.play;
    for (const { mask } of all) mask?.pause?.();
    const begin = (at: unknown) => {
      if (typeof at !== "number") return;
      this.began = at;
      for (const { play, mask } of this.on.values()) for (const a of [play, mask]) if (a && a.startTime !== at) a.startTime = at;
      for (const { plays } of this.folds.values()) for (const a of plays) if (a.startTime !== at) a.startTime = at;
      for (const { play } of this.aways.values()) if (play.startTime !== at) play.startTime = at;
    };
    // Cancelled: told anew since, and begun with those.
    first?.ready?.then(() => begin(first.startTime), () => {});
    // Told anew in each frame of a busy page, none would ever begin: what is seen stood still for a second,
    // more and more behind (eight messages at once). No later than the frame after the first one drawn.
    this.due ??= requestAnimationFrame(() => (this.due = requestAnimationFrame(() => this.began === null && begin(time()))));
  }
  /** The times from now to when all is at its place, a frame apart, and how far off it is at each of
   *  them by moves (worked out once for those that go alike). */
  private grid(now: number) {
    const end = Math.max(now, ...[...this.on.values()].flatMap((x) => x.moves.map(over))), at: number[] = [], made = new Map<string, number[]>();
    for (let t = now; t < end; t += FRAME) at.push(t);
    at.push(end);
    const offs = (moves: readonly Move[]) => {
      const key = moves.map((m) => `${m.px} ${m.at} ${m.way.ms}`).join();
      let px = made.get(key);
      if (!px) made.set(key, (px = at.map((t) => sum(moves, t))));
      return px;
    };
    return { at, offs };
  }
  /** el is px higher than it was, all of it at once. The other way than it still has to go: it goes
   *  that much less far, slower by as much, and turns back only past its place. */
  private move(el: HTMLElement, px: number, way: Way, now: number, from: number) {
    const x = this.on.get(el) ?? { moves: [] }, left = sum(x.moves, now);
    if (left * px >= 0) x.moves = [...x.moves, { px, at: from, way }];
    else if (Math.abs(px) < Math.abs(left)) x.moves = x.moves.map((m) => ({ ...m, px: m.px * (1 + px / left) }));
    else x.moves = [{ px: px + left, at: from, way }];
    this.on.set(el, x);
  }
  /** A piece drawn further down than one after it is (words written on over others that stay): cut at
   *  that one's top, and shown as it comes out from under it. What folds is cut by its fold, and cuts none. */
  private masks(spots: readonly Spot[], at: readonly number[], offs: (moves: readonly Move[]) => readonly number[]) {
    const { began } = this.clock(), all = spots.map((s) => offs(this.on.get(s.el)?.moves ?? [])), even = all.every((o) => o === all[0]);
    for (const [i, s] of spots.entries()) {
      let x = this.on.get(s.el);
      if (x) this.uncut(x);
      if (even || this.folding(s.el)) continue;
      // Those after it, not beside it (a face, a name).
      const bottom = s.y + s.h, after = spots.flatMap((n, j) => (j > i && !this.folding(n.el) && n.y >= bottom - ROUNDED && all[j] !== all[i] ? [[n.y - bottom, all[j]!] as const] : []));
      if (!after.length) continue;
      const cut = at.map((_, k) => all[i]![k]! - Math.min(...after.map(([gap, o]) => gap + o[k]!)));
      const till = cut.findLastIndex((px) => px > LEAD) + 1;
      if (!till) continue;
      // Those after it stay where they are: the box it goes in is cut there once. A clip that is played
      // has WebKit work out this piece's way too by itself, frame by frame (twice the CPU of an agent
      // writing on, a Mac, 2026-12-24).
      const { box } = s;
      if (box && x?.play && after.every(([, o]) => !o.some(Boolean)) && !spots.some((n, j) => j > i && box.el.contains(n.el))) {
        x.clip = box.el;
        box.el.style.clipPath = `inset(-100vh -100vw ${box.end - bottom - Math.min(...after.map(([gap]) => gap))}px)`;
        continue;
      }
      if (!x) this.on.set(s.el, (x = { moves: [] }));
      const upTo = at.slice(0, till + 1), mask = (x.mask = s.el.animate(frames(upTo, cut, "clipPath", (px) => `inset(-100vh -100vw ${px}px)`), { duration: upTo.at(-1)!, fill: "backwards" })), own = x;
      if (began !== null) mask.startTime = began;
      mask.addEventListener("finish", () => own.mask === mask && ((own.mask = undefined), !own.play && this.drop(s.el)));
    }
  }
  /** el opens or shuts now (fold), or is what that is on. */
  folding(el: Element) {
    for (const [key, { ground }] of this.folds) if (key === el || ground.includes(el)) return true;
    return false;
  }
  /** Something in el does. */
  holds(el: Element) {
    for (const key of this.folds.keys()) if (key !== el && el.contains(key)) return true;
    return false;
  }
  /** How much of key's fold is seen now, if it is on its way: it is let go there, not told that it is done. */
  cancelFold(key: HTMLElement): number | undefined {
    const f = this.folds.get(key);
    if (!f) return undefined;
    const p = f.way.at((this.clock().now - f.at) / f.way.ms);
    this.letGo(key, f);
    return f.from + (f.to - f.from) * p;
  }
  private letGo(key: HTMLElement, f: Fold) {
    this.folds.delete(key);
    for (const a of f.plays) a.cancel();
    f.clean();
  }
  /** What opens or shuts in key: from px of it seen to to px. win is as tall as the most of them, and cuts what is in
   *  it at the edge they go to. It goes with the pieces there, and what it holds as far the other way, so that stays
   *  where it is. Only moves: played with those pieces, by the browser itself, a busy page or not. A clip-path, which
   *  the page works out, was a frame behind them and more, and the line under what shut lay on its rows as long (kumo,
   *  2027-01-02: 文字叠在一起). */
  fold(key: HTMLElement, way: Way, { win, from, to, up = false, grounds = [], clean, done }: Folding) {
    this.cancelFold(key);
    const most = Math.max(from, to), edge = (px: number) => (up ? most - px : px - most), held = win.firstElementChild as HTMLElement;
    const plays = [win, ...grounds.map(([, drawn]) => drawn)].map((el) => this.along(el, edge(from), edge(to), way));
    plays.push(this.along(held, -edge(from), -edge(to), way));
    const f: Fold = { from, to, up, at: this.clock().from, way, ground: grounds.map(([el]) => el), plays, clean, done };
    this.folds.set(key, f);
    if (this.clock().began === null) this.together();
    plays[0]!.addEventListener("finish", () => {
      if (this.folds.get(key) !== f) return;
      this.letGo(key, f);
      done?.();
      if (this.empty) this.stop();
    });
  }
  /** A piece whose place is out of sight now (past look()'s range), px further than it was: seen off over the edge of
   *  the pane, by px on from where it is drawn. */
  fly(el: HTMLElement, px: number, by: number, way: Way) {
    const { now, from: at } = this.clock(), off = this.aways.get(el), from = px + (off ? off.to + sum([off.move], now) : this.left(el)), to = from + by;
    this.drop(el);
    const play = this.along(el, from, to, way);
    this.aways.set(el, { play, to, move: { px: -by, at, way } });
    if (this.clock().began === null) this.together();
    play.addEventListener("finish", () => {
      if (this.aways.get(el)?.play !== play) return;
      this.aways.delete(el);
      if (this.empty) this.stop();
    });
  }
  /** el drawn from from to to, px off its place, from now on. */
  private along(el: HTMLElement, from: number, to: number, way: Way) {
    const { began, now, from: begin } = this.clock(), end = begin + way.ms, at: number[] = [];
    for (let t = now; t < end; t += FRAME) at.push(t);
    at.push(end);
    const anim = el.animate(frames(at, at.map((t) => from + (to - from) * way.at((t - begin) / way.ms)), "transform", moved), { duration: end, fill: "backwards" });
    if (began !== null) anim.startTime = began;
    return anim;
  }
  /** A guest, drawn at its place, px off it now. */
  put(el: HTMLElement, px: number, guest: Guest) {
    const x: Thing = { moves: [{ px, at: this.clock().from, way: this.sent!.way }], guest, y: parseFloat(el.style.top) };
    this.on.set(el, x);
    this.play(el, x, this.grid(this.clock().now).offs(x.moves));
  }
  drop(el: HTMLElement) {
    const x = this.on.get(el);
    x?.play?.cancel();
    this.back(el);
    if (x) this.uncut(x);
    this.on.delete(el);
  }
  /** It was seen off, and is not any more. */
  private back(el: HTMLElement) {
    this.aways.get(el)?.play.cancel();
    this.aways.delete(el);
  }
  private uncut(x: Thing) {
    x.mask?.cancel();
    if (x.clip) x.clip.style.clipPath = "";
    x.mask = x.clip = undefined;
  }

  /** Guests at the places the page has for them now: on their way there from where they are drawn, or,
   *  the page scrolled by the reader, with it (by). */
  aim(by = false) {
    const { now, from } = this.clock();
    for (const [el, x] of [...this.on]) {
      if (!x.guest) continue;
      const y = x.guest.place();
      if (y === null) {
        this.gone(el);
        x.guest.land();
        continue;
      }
      const px = x.y! - y;
      x.y = y;
      el.style.top = y + "px";
      if (by || Math.abs(px) < 0.5) continue;
      this.move(el, px, this.sent!.way, now, from);
      this.play(el, x, this.grid(now).offs(x.moves));
    }
  }
  /** px el is drawn off its place, being in what goes, or is seen off. */
  off(el: Element) {
    for (let x = el as HTMLElement | null; x && x !== this.col; x = x.parentElement) if (this.on.has(x) || this.aways.has(x)) return this.own(x);
    return 0;
  }
  /** px a piece still has to go. */
  left(el: HTMLElement) {
    return sum(this.on.get(el)?.moves ?? [], this.clock().now);
  }
  /** px a piece is drawn off its place, as its rect has it. By its transform, unless that is another
   *  moment's: before the first frame of a way begun midway WebKit tells it as of now, and the rect as of
   *  its beginning. On a busy page all that is seen was taken to have moved by the difference, and back
   *  again at the next look (80px, twenty agents writing at once; kumo, 2026-12-24). */
  own(el: HTMLElement, top = el.getBoundingClientRect().top) {
    if (!this.on.get(el)?.play && !this.aways.has(el)) return 0;
    const told = new DOMMatrixReadOnly(getComputedStyle(el).transform).m42, { col } = this;
    const real = top - col.getBoundingClientRect().top - laid(el) + laid(col);
    return Math.abs(real - told) < ROUNDED ? told : real;
  }
  /** A piece taken in parts from here on: what it still has to go, for each of them (give), before the
   *  next step. */
  take(el: HTMLElement) {
    const x = this.on.get(el);
    this.drop(el);
    return x?.moves;
  }
  give(el: HTMLElement, moves: readonly Move[]) {
    if (!this.on.has(el)) this.on.set(el, { moves });
  }

  private play(el: HTMLElement, x: Thing, px: readonly number[]) {
    const { began, now } = this.clock(), end = Math.max(...x.moves.map(over)), at = px.map((_, k) => Math.min(end, now + k * FRAME));
    this.back(el);
    const was = x.play, play = (x.play = el.animate(frames(at, px, "transform", moved), { duration: end, fill: "backwards" }));
    if (began !== null) play.startTime = began;
    was?.cancel();
    play.addEventListener("finish", () => {
      // A guest is gone when it has landed all the way (send.ts), not only up.
      if (x.play === play && !x.guest) this.gone(el);
    });
  }
  /** It is at its place; the last one: all is. */
  gone(el: HTMLElement) {
    this.drop(el);
    if (this.empty) this.stop();
  }

  /** Everything in its place, now. */
  stop() {
    const all = [...this.on], folds = [...this.folds.values()], aways = [...this.aways.values()];
    if (this.due !== undefined) cancelAnimationFrame(this.due);
    this.due = undefined;
    this.on.clear();
    this.folds.clear();
    this.aways.clear();
    this.col.style.contain = "";
    for (const [, x] of all) (x.play?.cancel(), this.uncut(x), x.guest?.land());
    for (const f of folds) (f.plays.forEach((a) => a.cancel()), f.clean(), f.done?.());
    for (const { play } of aways) play.cancel();
    this.done();
  }
}
