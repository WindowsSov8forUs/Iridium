// The phone's bottom panels, the sessions' sheet (sheet.tsx) and the large windows (file-window.tsx):
// one account and one engine (docs/动画.md 手机面板).
//
// The account. A panel's box is as tall as the window and never any other size (styles.css .panel). How
// much of it is seen over the window's foot, out, is the one number: the box is put down by the rest,
// what it holds is as tall as what is seen, and the bar at the foot is read off it. Each frame is the
// panel as it would stand there, so let go, nothing is left to put right.
//
// The engine. A finger puts the number (put); all else glides to one (go), on one spring, from where it
// is and as fast as it was going, and may be taken in hand on the way. Brought out or put away, nothing
// in it is laid out: its frames are given ahead and the compositor plays them, whatever the page is
// doing. Sized, what it holds is laid out with each; lists down to its foot are not (hold).
import { moving, whenStill } from "./inhand";
import { motion, reduced } from "./motion";

/** px of it seen, away: under the window's foot, its shadow too (styles.css .phone-sheet). */
export const AWAY = -32;
/** ms between two of the frames given ahead: a fast screen's. */
const FRAME = 1000 / 120;
/** Of its last moves in hand, those this near (ms) say how fast it goes. */
const LATELY = 80;

export type Way = { ms: number; at(t: number): number };
/** From one number to another, begun at v a ms: the conversation's spring (chat/scroll/slide.ts rising),
 *  most of it within --move, never over the end. */
export function spring(from: number, to: number, v = 0): Way {
  const w = 6.2 / motion.move(), a = from - to, side = Math.sign(a);
  const b = side * Math.max(0, side * (v + w * a));
  const off = (t: number) => (a + b * t) * Math.exp(-w * t);
  let ms = 0;
  while (Math.abs(off(ms)) > 0.4) ms += FRAME;
  return { ms, at: (t) => (t >= ms ? to : to + off(Math.max(0, t))) };
}

// What is at the window's foot goes with the sheet, in one place. As the sheet comes up behind what stands
// there while it is away (stands: the composer, the home page's bar), what is there once it is out is drawn
// over that (comes: the dock); then the fade over what the sheet holds comes (veils), then what stood there
// goes, where it is taller than the dock.
type Part = "stands" | "comes" | "veils";
const foot = new Map<HTMLElement, Part>();
/** How tall what stands there is. */
let tall = 1;
/** px over that in which the one comes, then the other goes. */
const STEP = 24;
const share = (x: number) => Math.min(1, Math.max(0, x));
const seen = (part: Part, out: number) => (part === "comes" ? share(out / tall) : part === "veils" ? share((out - tall) / STEP) : 1 - share((out - tall) / STEP - 1));
function dress(el: HTMLElement, part: Part, out: number, still = false) {
  const o = seen(part, out);
  el.style.opacity = part === "stands" && o === 1 ? "" : String(o);
  // At rest and not seen, no finger nor key reaches it: the panel's rows are under it.
  if (part === "stands") el.style.visibility = still && !o ? "hidden" : "";
}
const part = (kind: Part) => (el: HTMLElement | null) => {
  if (!el) return;
  foot.set(el, kind);
  dress(el, kind, Panel.sheet?.heads ? Panel.sheet.rest : AWAY, true);
  return () => void foot.delete(el);
};
/** Refs of each. */
export const stands = part("stands");
export const comes = part("comes");
export const veils = part("veils");

/** On whole pixels of the screen. */
const even = (n: number) => Math.round(n * (devicePixelRatio || 1)) / (devicePixelRatio || 1);
const now = () => performance.now();

/** What puts el down a frame at a time: an animation that stands still, a px a ms, whose time is put. By a
 *  style of its own, each frame had the browser lay all of the page's layers out again (Chromium: 3 of the
 *  6 ms of each on a slow phone, 2027-01-02). */
function slides(el: HTMLElement): Animation {
  const a = el.animate([{ translate: "0 0" }, { translate: "0 9999px" }], 9999);
  a.pause();
  return a;
}

type Run = { at(): number; speed(): number; stop(): void };
/** A list in it, down to its foot (styles.css .sheet-foot), as it began to be sized: top, how far it was scrolled; end,
 *  how far it would go were all of the panel seen; at, how far it is now. */
type List = { el: HTMLElement; top: number; end: number; at: number };

export class Panel {
  /** The sessions' sheet, what the foot goes with. */
  static sheet: Panel | null = null;
  private static all = new WeakMap<HTMLElement, Panel>();
  static of(box: HTMLElement): Panel {
    let p = Panel.all.get(box);
    if (!p) Panel.all.set(box, (p = new Panel(box)));
    return p;
  }

  readonly box: HTMLElement;
  /** It stands out, or is on its way there. */
  heads = true;
  /** As tall as the window, px. */
  whole = 0;
  /** Where it was last put, the last of them where it is; none: it stands, by the page's own styles. */
  private trail: { out: number; t: number }[] = [];
  private run: Run | null = null;
  private slide: Animation | undefined;
  private lists: List[] | undefined;

  private constructor(box: HTMLElement) {
    this.box = box;
  }

  private get column() {
    return this.box.firstElementChild as HTMLElement | null;
  }
  private tall() {
    return this.box.getBoundingClientRect().height || innerHeight;
  }

  /** px of it seen when it stands out: what the styles say, now. */
  get rest(): number {
    const { style } = this.box, pad = style.paddingBottom;
    style.paddingBottom = "";
    const under = Number.parseFloat(getComputedStyle(this.box).paddingBottom) || 0;
    style.paddingBottom = pad;
    return this.tall() - under;
  }
  /** px of it seen, this moment. */
  get out(): number {
    return this.run?.at() ?? this.trail.at(-1)?.out ?? (this.heads ? this.rest : AWAY);
  }
  /** px a ms it goes up, this moment. */
  get speed(): number {
    if (this.run) return this.run.speed();
    const b = this.trail.at(-1), a = this.trail.find((x) => now() - x.t <= LATELY);
    return a && b && b.t > a.t ? (b.out - a.out) / (b.t - a.t) : 0;
  }

  /** A finger on its head, not moved yet: what sizing it begins with is done by then. */
  ready() {
    this.hold();
    if (this.run) return;
    moving();
    whenStill(() => this.trail.length || this.free());
  }
  /** Taken in hand where it is. */
  take(): number {
    const out = this.out;
    this.whole = this.tall();
    if (this === Panel.sheet) for (const [el, kind] of foot) if (kind === "stands" && el.offsetHeight) tall = el.offsetHeight;
    if (this.run) (this.run.stop(), this.draw(out));
    this.trail = [{ out, t: now() }];
    return out;
  }

  /** out px of it seen; sized: what it holds as tall as that. */
  put(out: number, sized = false) {
    const t = now();
    while (this.trail.length > 1 && t - this.trail[0]!.t > LATELY) this.trail.shift();
    this.trail.push({ out, t });
    this.draw(out, sized);
    moving();
  }
  private draw(out: number, sized = false) {
    const under = this.under(out);
    (this.slide ??= slides(this.box)).currentTime = under;
    if (sized) {
      const lists = this.hold();
      this.box.setAttribute("data-sizing", "");
      if (!lists.length) this.box.style.paddingBottom = `${under}px`;
      for (const l of lists) {
        const at = Math.min(l.top, Math.max(0, l.end + under));
        if (at === l.at) continue;
        l.el.scrollTop = l.at = at;
        // WebKit scrolls by whole px, the rest left out: to the nearest, not to shake by it.
        if (at - l.el.scrollTop > 0.5) l.el.scrollTop = Math.ceil(at);
      }
      this.column?.style.setProperty("--under", `${under}px`);
    }
    this.feet(out);
  }
  /** With lists down to its foot, what it holds is as tall as the window while it is sized, the part unseen added to
   *  what each list ends with: put up and down as it is, nothing is laid out or painted. As tall as what is seen, the
   *  whole of a list was painted again at each px of it (2027-01-02). Made taller near its end, a list comes down with
   *  that, and goes back with it. A px more than that, or one at its end is moved by what heights are rounded to. */
  private hold(): List[] {
    if (this.lists) return this.lists;
    const pad = (el: HTMLElement) => Number.parseFloat(getComputedStyle(el).paddingBottom) || 0, under = pad(this.box);
    const all = [...this.box.querySelectorAll<HTMLElement>(".sheet-foot")].filter((el) => el.offsetHeight).map((el) => ({ el, top: el.scrollTop, at: el.scrollTop, end: el.scrollHeight - el.clientHeight - under, pad: pad(el) + under + 1 }));
    for (const { el, pad } of all) el.style.paddingBottom = `${pad}px`;
    if (all.length) this.box.style.paddingBottom = "0px";
    return (this.lists = all);
  }
  private free() {
    for (const { el } of this.lists ?? []) el.style.paddingBottom = "";
    this.lists = undefined;
    this.box.style.paddingBottom = "";
  }
  /** Left there, no more in hand. */
  private leave(out: number, style = `0 ${this.under(out)}px`, still = false) {
    this.slide?.cancel();
    this.slide = undefined;
    this.box.style.translate = style;
    this.feet(out, still);
  }
  private under(out: number) {
    return even(this.whole - out);
  }
  private feet(out: number, still = false) {
    if (this === Panel.sheet) for (const [el, kind] of foot) dress(el, kind, out, still);
  }

  /** Glides till to px of it are seen, as fast as it is going; then done. */
  go(to: number, { sized, done }: { sized?: boolean; done?(): void } = {}) {
    const v = this.speed, way = spring(this.take(), to, v);
    this.heads = to !== AWAY;
    const land = () => {
      this.run?.stop();
      this.trail = [{ out: to, t: now() }];
      if (sized) this.draw(to, true);
      else this.leave(to);
      done?.();
    };
    if (!way.ms || document.hidden || reduced()) return land();
    moving(way.ms + FRAME * 4);
    this.run = sized ? this.stepped(way, land) : this.played(way, to, land);
  }

  /** The glide as frames given ahead: the compositor's. */
  private played(way: Way, to: number, land: () => void): Run {
    const n = Math.ceil(way.ms / FRAME), outs = Array.from({ length: n + 1 }, (_, i) => way.at((i / n) * way.ms));
    const play = (el: HTMLElement, frames: Keyframe[]) => el.animate(frames, { duration: way.ms });
    const anims = [play(this.box, outs.map((o) => ({ translate: `0 ${this.under(o)}px` })))];
    if (this === Panel.sheet)
      for (const [el, kind] of foot) {
        const o = outs.map((x) => seen(kind, x));
        if (o.some((x) => x !== o[0])) anims.push(play(el, o.map((opacity) => ({ opacity }))));
      }
    // Under them it is there already.
    this.leave(to);
    // Its end is heard once the page has time for it; behind another tab, by the clock.
    const late = setTimeout(land, way.ms + 400);
    anims[0]!.onfinish = land;
    return this.runs(way, () => Number(anims[0]!.currentTime ?? 0), () => {
      clearTimeout(late);
      anims[0]!.onfinish = null;
      for (const a of anims) a.cancel();
    });
  }

  /** The glide a frame at a time, what it holds laid out with each. */
  private stepped(way: Way, land: () => void): Run {
    const began = now();
    const step = () => {
      const t = now() - began;
      if (t >= way.ms) return land();
      this.draw(way.at(t), true);
      raf = requestAnimationFrame(step);
    };
    let raf = requestAnimationFrame(step);
    return this.runs(way, () => now() - began, () => cancelAnimationFrame(raf));
  }
  private runs(way: Way, t: () => number, stop: () => void): Run {
    return { at: () => way.at(t()), speed: () => (way.at(t() + 1) - way.at(t())), stop: () => ((this.run = null), stop()) };
  }

  /** It stands, out or away, by the page's own styles. */
  stand(out: boolean) {
    this.run?.stop();
    this.trail = [];
    this.heads = out;
    const { box } = this;
    this.free();
    this.column?.style.removeProperty("--under");
    box.removeAttribute("data-sizing");
    box.toggleAttribute("data-out", out);
    this.leave(out ? this.rest : AWAY, "", true);
  }
}

// --- by hand ---

/** What a finger, or a mouse's button, that went down on a panel (or where one is pulled up from) is for. */
export type Hold = {
  /** px it goes before it is that. */
  slop: number;
  /** Gone so far, ms after it went down: whether it is. Else it is let be. */
  is(dx: number, dy: number, ms: number): boolean;
  /** Held still, the page's own menu does not open. */
  quiet?: boolean;
  start(): void;
  /** px up from where it went down. */
  move(up: number): void;
  /** Let go, that far up. */
  end(up: number): void;
};
type Take = (x: number, y: number, on: Element, mouse: boolean) => Hold | null;

let hold: Hold | null = null;
/** It is the hold's: then each of its events is its own (no scroll, no words chosen). */
let mine = false;
let mouse = false;
let at = { x: 0, y: 0, t: 0 };
let up = 0;
let raf = 0;
const takes = new Set<Take>();

/** The press a browser makes where a drag is let go; one a script makes is meant. */
const noClick = (e: MouseEvent) => void (e.isTrusted && (e.stopPropagation(), e.preventDefault()));
/** A mouse's drag alone chooses words; a finger's does not, once its moves are taken. */
function noSelect(on: boolean) {
  const s = document.documentElement.style;
  s.userSelect = on ? "none" : "";
  s.setProperty("-webkit-user-select", on ? "none" : "");
}
function down(x: number, y: number, t: number, on: EventTarget | null, m: boolean) {
  if (mine || !(on instanceof Element)) return;
  hold = null;
  for (const take of takes) if ((hold = take(x, y, on, m))) break;
  mouse = m;
  at = { x, y, t };
}
function moved(x: number, y: number, t: number) {
  if (!hold) return false;
  const dx = x - at.x, dy = y - at.y;
  if (!mine) {
    if (Math.max(Math.abs(dx), Math.abs(dy)) < hold.slop) return false;
    if (!hold.is(dx, dy, t - at.t)) return (hold = null), false;
    mine = true;
    if (mouse) noSelect(true);
    getSelection()?.removeAllRanges();
    hold.start();
  }
  up = -dy;
  raf ||= requestAnimationFrame(() => ((raf = 0), mine && hold?.move(up)));
  return true;
}
function over() {
  const h = hold;
  hold = null;
  if (!h || !mine) return;
  mine = false;
  cancelAnimationFrame(raf);
  raf = 0;
  if (mouse) noSelect(false);
  addEventListener("click", noClick, true);
  setTimeout(() => removeEventListener("click", noClick, true), mouse ? 0 : 80);
  h.move(up);
  h.end(up);
}

const ON: [keyof WindowEventMap, (e: never) => void, AddEventListenerOptions?][] = [
  ["touchstart", (e: TouchEvent) => {
    const p = e.touches[0];
    if (e.touches.length !== 1 || !p) return;
    down(p.clientX, p.clientY, e.timeStamp, e.target, false);
    if (hold) stayWith(e);
  }, { passive: true }],
  ["touchmove", touchmove, { passive: false }],
  ["touchend", over],
  ["touchcancel", over],
  ["pointerdown", (e: PointerEvent) => void (e.pointerType === "mouse" && e.button === 0 && down(e.clientX, e.clientY, e.timeStamp, e.target, true))],
  ["pointermove", (e: PointerEvent) => void (mouse && e.pointerType === "mouse" && moved(e.clientX, e.clientY, e.timeStamp) && e.preventDefault())],
  ["pointerup", (e: PointerEvent) => void (mouse && e.pointerType === "mouse" && over())],
  ["pointercancel", (e: PointerEvent) => void (mouse && e.pointerType === "mouse" && over())],
  ["contextmenu", (e: Event) => void (hold?.quiet && e.preventDefault())],
];
function touchmove(e: TouchEvent) {
  const p = e.touches[0];
  if (p && moved(p.clientX, p.clientY, e.timeStamp) && e.cancelable) e.preventDefault();
}
/** A finger's moves and its end go to what it went down on. That taken from the page meanwhile (a row
 *  of the composer's stack answered, the chat turned), they no longer reach the window: heard there,
 *  or the sheet stood half out for good. */
function stayWith({ target: el }: TouchEvent) {
  if (!(el instanceof Node)) return;
  const gone = (e: Event) => void (el.isConnected || touchmove(e as TouchEvent));
  const last = () => {
    el.removeEventListener("touchmove", gone);
    el.removeEventListener("touchend", last);
    el.removeEventListener("touchcancel", last);
    if (!el.isConnected) over();
  };
  el.addEventListener("touchmove", gone, { passive: false });
  el.addEventListener("touchend", last);
  el.addEventListener("touchcancel", last);
}

/** Drags by a finger or a mouse, one at a time: take says what one that goes down is for (null: not
 *  take's). */
export function byHand(take: Take): () => void {
  if (!takes.size) for (const [type, f, how] of ON) addEventListener(type, f as EventListener, how);
  takes.add(take);
  return () => {
    takes.delete(take);
    if (takes.size) return;
    hold = null;
    if (mine && mouse) noSelect(false);
    mine = false;
    for (const [type, f] of ON) removeEventListener(type, f as EventListener);
  };
}
