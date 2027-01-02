// The conversation at its end and the tab behind another (chat/scroll): nothing is drawn there,
// so what came meanwhile was followed by nothing and eased through, top to bottom, as the tab came
// back (kumo, 2026-11-26: Zen). Back in front it is at its end at once; so is more than a pane's
// height come in one frame; what a line written pushes up is still seen on its way.
import { act, Fragment, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { engineOf, expandDown, toEnd } from "../src/chat/scroll/engine";
import { Row, Scroll } from "../src/chat/scroll/scroll";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const PANE = 600;
let high = 0; // the conversation's height
let hidden = false;
let resized: (() => void)[] = [];
let frames: FrameRequestCallback[] = [];
let root: Root | null = null;

beforeEach(() => {
  high = 2000;
  hidden = false;
  resized = [];
  frames = [];
  vi.stubGlobal("ResizeObserver", class { constructor(f: () => void) { resized.push(f); } observe() {} disconnect() {} });
  // One asked for is let go by its own number, as a browser does; the others are drawn.
  let n = 0;
  const asked = new Map<number, FrameRequestCallback>();
  vi.stubGlobal("requestAnimationFrame", (f: FrameRequestCallback) => (asked.set(++n, f), frames.push(f), n));
  vi.stubGlobal("cancelAnimationFrame", (id: number) => void (frames = frames.filter((f) => f !== asked.get(id))));
  Object.defineProperty(document, "hidden", { configurable: true, get: () => hidden });
  Object.defineProperty(document, "visibilityState", { configurable: true, get: () => (hidden ? "hidden" : "visible") });
});
afterEach(() => {
  act(() => root?.unmount());
  root = null;
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

/** What was drawn is on the screen. */
const painted = () => { for (let i = 0; i < 2; i++) act(() => frames.splice(0).forEach((f) => f(performance.now()))); };

function open(rows: ReactNode, tail = 1) {
  const host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  const draw = (rows: ReactNode, tail: number, snapshot = 0) =>
    act(() => root!.render(<Scroll tail={tail} older={async () => false} draw={() => {}} snapshot={snapshot} bottom={0}><div data-column>{rows}</div></Scroll>));
  // The pane laid out before the first draw reads it: the log's own sizes, as a browser has them.
  const proto = HTMLElement.prototype;
  const sizes = { scrollHeight: () => high, clientHeight: () => PANE };
  for (const [k, f] of Object.entries(sizes)) Object.defineProperty(proto, k, { configurable: true, get(this: HTMLElement) { return this.getAttribute("role") === "log" ? f() : 0; } });
  draw(rows, tail);
  const el = host.querySelector<HTMLElement>('[role="log"]')!;
  painted();
  return { el, draw, max: () => high - PANE };
}
const grew = (by: number) => act(() => ((high += by), resized.forEach((f) => f())));
/** el scrolled to top, from now on as a browser has it: never past the end. */
const held = (el: HTMLElement, top: number) => {
  const in_ = (to: number) => Math.max(0, Math.min(to, el.scrollHeight - PANE));
  Object.defineProperty(el, "scrollTop", { configurable: true, get: () => (top = in_(top)), set: (to: number) => void (top = in_(to)) });
};

describe("a chat at its end", () => {
  test("opens at its end", () => {
    const c = open(<p>one</p>);
    expect(c.el.scrollTop).toBe(c.max());
  });

  test("a temporary scroll clamp while replacing cached rows preserves the end until the reader scrolls", () => {
    const c = open(<p>cached</p>);
    // The column is back to its measured height before ResizeObserver runs.
    const clamp = () => {
      c.el.scrollTop = c.max() - 40;
      act(() => { c.el.dispatchEvent(new Event("scroll")); });
    };
    clamp();
    expect(c.el.scrollTop).toBe(c.max());

    act(() => void c.el.dispatchEvent(new WheelEvent("wheel", { deltaY: -40 })));
    clamp();
    expect(c.el.scrollTop).toBe(c.max() - 40);
  });

  test("scrolling out of a preview releases the chat only when the chat itself moves", () => {
    const c = open(<p>preview</p>);
    const frame = document.createElement("iframe");
    // happy-dom has no hover state. The frame's wheel never bubbles to the log.
    const query = c.el.querySelector.bind(c.el);
    vi.spyOn(c.el, "querySelector").mockImplementation((selector) => selector === "iframe:hover" ? frame : query(selector));
    const scroll = (top: number) => {
      c.el.scrollTop = top;
      act(() => { c.el.dispatchEvent(new Event("scroll")); });
    };
    grew(60);
    expect(c.el.scrollTop).toBe(c.max());
    const read = c.max() - 1.5;
    scroll(read);
    grew(200);
    expect(c.el.scrollTop).toBe(read);
    scroll(c.max());
    const again = c.max() - 20;
    scroll(again);
    grew(80);
    expect(c.el.scrollTop).toBe(again);
    scroll(c.max());
    grew(60);
    expect(c.el.scrollTop).toBe(c.max());
  });

  test("a wheel up as a line is written: neither its scroll to the end, told after the wheel, nor what is said next takes the reader back", () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "performance"] });
    try {
      const c = open(<p>one</p>), scrolled = () => act(() => void c.el.dispatchEvent(new Event("scroll")));
      vi.advanceTimersByTime(1000);
      grew(23);
      act(() => void c.el.dispatchEvent(new WheelEvent("wheel", { deltaY: -200 })));
      scrolled();
      // More is said before the wheel has moved it.
      c.draw(<p>one, two</p>, 2);
      c.el.scrollTop -= 200;
      scrolled();
      const at = c.el.scrollTop;
      act(() => void vi.advanceTimersByTime(400));
      grew(23);
      expect(c.el.scrollTop).toBe(at);
      // Down to the end again: it follows.
      c.el.scrollTop = c.max();
      scrolled();
      grew(23);
      expect(c.el.scrollTop).toBe(c.max());
    } finally {
      vi.useRealTimers();
    }
  });

  test("a server snapshot opens at the bottom unless the reader has moved away", () => {
    const c = open(<p>cached</p>);
    high += 200;
    c.draw(<p>updated</p>, 2, 1);
    expect(c.el.scrollTop).toBe(c.max());
    expect(c.el.parentElement!.querySelector("button")).toBeNull();

    act(() => void c.el.dispatchEvent(new WheelEvent("wheel", { deltaY: -50 })));
    c.el.scrollTop = 300;
    high += 150;
    c.draw(<p>more</p>, 3, 2);
    expect(c.el.scrollTop).toBe(300);
    expect(c.el.parentElement!.querySelector("button")).not.toBeNull();
  });

  test("back in front after what was said behind another tab: at the end at once", () => {
    const c = open(<p>one</p>);
    hidden = true;
    document.dispatchEvent(new Event("visibilitychange"));
    high += 300; // no change of height is told, no frame runs, behind
    hidden = false;
    document.dispatchEvent(new Event("visibilitychange"));
    expect(c.el.scrollTop).toBe(c.max());
  });

  test("scrolled up, coming back in front moves nothing", () => {
    const c = open(<p>one</p>);
    act(() => void c.el.dispatchEvent(new WheelEvent("wheel", { deltaY: -50 })));
    c.el.scrollTop = 300;
    high += 300;
    document.dispatchEvent(new Event("visibilitychange"));
    grew(5000);
    expect(c.el.scrollTop).toBe(300);
  });

  test("what grows late in the last row, nothing new said, is followed", () => {
    const c = open(<p>one</p>, 1);
    // Late image or tool row growth in the last row while tail has NOT changed.
    grew(240);
    expect(c.el.scrollTop).toBe(c.max());
  });

  test("expandDown keeps header stationary on open and resumes following when collapsed back", () => {
    const c = open(<p>one</p>, 1);
    const before = c.el.scrollTop;
    act(() => expandDown(c.el));
    // Expanding a huge tool list grows downward; scrollTop does NOT jump to the new bottom.
    grew(1800);
    expect(c.el.scrollTop).toBe(before);
    // Collapsing back to the original height returns to foot and resumes following.
    grew(-1800);
    expect(c.el.scrollTop).toBe(c.max());
    // Subsequent new message follows again.
    c.draw(<p>two</p>, 2);
    grew(80);
    expect(c.el.scrollTop).toBe(c.max());
  });

  // Where the last words begin in the column, set by the test (no layout here).
  const run = <div data-row><div data-seq="1"><div data-said="a">before</div></div><div data-seq="2"><p>line</p><div data-said="a">last</div></div></div>;
  const last = (el: HTMLElement) => {
    const at = { top: 0 };
    [...el.querySelectorAll<HTMLElement>("[data-said]")].at(-1)!.getBoundingClientRect = () => ({ top: at.top }) as DOMRect;
    return at;
  };

  test("a line come late over the last words leaves them where they are, at once", () => {
    const c = open(run);
    const words = last(c.el);
    c.draw(run, 2);
    const from = c.el.scrollTop;
    words.top += 20;
    grew(20);
    expect(c.el.scrollTop).toBe(from + 20);
  });

  test("the last row gone for one as tall: what comes over the new one next leaves it where it is", () => {
    const c = open(<p key="inviting">inviting</p>);
    c.draw(<p key="joined">joined</p>, 2);
    let top = 0;
    c.el.querySelector("p")!.getBoundingClientRect = () => ({ top }) as DOMRect;
    const from = c.el.scrollTop;
    top = 33;
    grew(33);
    expect(c.el.scrollTop).toBe(from + 33);
  });

  test("fingers resting at the end move nothing and let nothing go; a real scroll does", () => {
    const c = open(<p>one</p>);
    let now = 1000;
    const wheel = (deltaY: number, deltaX = 0, after = 16) => {
      const e = new WheelEvent("wheel", { deltaY, deltaX, bubbles: true, cancelable: true });
      Object.defineProperty(e, "timeStamp", { value: (now += after) });
      act(() => void c.el.dispatchEvent(e));
      return e.defaultPrevented;
    };
    for (const d of [-1, 1, -1, -1, 1, 2, -1]) expect(wheel(d)).toBe(true);
    // Sideways first, slanting, and drifting one way for long: resting still.
    expect(wheel(0, 1, 400)).toBe(true);
    expect(wheel(-1, 1)).toBe(true);
    for (let i = 0; i < 12; i++) expect(wheel(-1, 0, 100)).toBe(true);
    // Followed still.
    grew(60);
    expect(c.el.scrollTop).toBe(c.max());
    // One gesture of small steps gone far enough is a scroll.
    expect([-1, -1, -1, -1, -1].map((d) => wheel(d))).toContain(false);
    c.el.scrollTop = c.max() - 40;
    const read = c.el.scrollTop;
    grew(60);
    expect(c.el.scrollTop).toBe(read);
  });

  describe("while an agent works", () => {
    // A browser's own: the room under the last row is height too, and a place past the end is brought back to it.
    const rest = (el: HTMLElement) => parseFloat(el.querySelector<HTMLElement>("[data-room]")!.style.height) || 0;
    // shown: its first frame drawn; settled: long ago. The clock stands still between.
    const busy = (shown = true, settled = true) => {
      const host = document.createElement("div");
      document.body.append(host);
      root = createRoot(host);
      const proto = HTMLElement.prototype;
      Object.defineProperty(proto, "scrollHeight", { configurable: true, get(this: HTMLElement) { return this.getAttribute("role") === "log" ? Math.max(PANE, high + rest(this)) : 0; } });
      Object.defineProperty(proto, "clientHeight", { configurable: true, get(this: HTMLElement) { return this.getAttribute("role") === "log" ? PANE : 0; } });
      const draw = (on: boolean, tail = 1) => act(() => root!.render(<Scroll tail={tail} busy={on} older={async () => false} draw={() => {}} bottom={0}><div data-column><p>one</p></div></Scroll>));
      const opened = performance.now(), clock = vi.spyOn(performance, "now").mockReturnValue(opened);
      draw(true);
      const el = host.querySelector<HTMLElement>('[role="log"]')!;
      if (shown) painted();
      if (settled) clock.mockReturnValue(opened + 3_600_000);
      const by = (px: number, told = true) => {
        high += px;
        el.scrollTop = Math.min(el.scrollTop, el.scrollHeight - PANE);
        if (told) act(() => resized.forEach((f) => f()));
      };
      return { el, draw, by };
    };

    test("a line gone at the end moves nothing; what comes fills its room first", () => {
      const c = busy(), at = c.el.scrollTop;
      c.by(-29);
      expect(c.el.scrollTop).toBe(at);
      c.by(20);
      expect(c.el.scrollTop).toBe(at);
      c.by(-20);
      c.by(60);
      expect(c.el.scrollTop).toBe(at + 31);
    });

    test("cut short before its change of height is told: kept, and still following", () => {
      const c = busy(), at = c.el.scrollTop;
      c.by(-29, false);
      act(() => void c.el.dispatchEvent(new Event("scroll")));
      expect(c.el.scrollTop).toBe(at);
      c.by(40);
      expect(c.el.scrollTop).toBe(at + 11);
    });

    test("shorter than the pane: what was seen stays too", () => {
      high = PANE + 20;
      const c = busy();
      expect(c.el.scrollTop).toBe(20);
      c.by(-50);
      expect(c.el.scrollTop).toBe(20);
    });

    test("opened: shorter than its first layout before its first frame, at its end", () => {
      const c = busy(false), at = c.el.scrollTop;
      c.by(-338);
      expect(c.el.scrollTop).toBe(at - 338);
    });

    test("the reader's own press, and no agent at work: down at once", () => {
      const c = busy(), at = c.el.scrollTop;
      act(() => void c.el.dispatchEvent(new MouseEvent("click", { bubbles: true })));
      c.by(-200);
      expect(c.el.scrollTop).toBe(at - 200);
      act(() => root!.unmount());
      root = null;
      const d = open(<p>one</p>);
      grew(-30);
      expect(d.el.scrollTop).toBe(d.max());
    });

    test("just opened: its rows settling shorter leave no room under them", () => {
      const c = busy(true, false), at = c.el.scrollTop;
      c.by(-200);
      expect(c.el.scrollTop).toBe(at - 200);
    });

    test("read a little over the end: what gets shorter under it moves nothing either, by more than a quarter of the pane it does", () => {
      const c = busy(), at = c.el.scrollTop - 20;
      act(() => void c.el.dispatchEvent(new WheelEvent("wheel", { deltaY: -20 })));
      held(c.el, at);
      act(() => void c.el.dispatchEvent(new Event("scroll")));
      c.by(-100);
      expect(c.el.scrollTop).toBe(at);
      c.by(-300);
      expect(c.el.scrollTop).toBe(at - 300);
    });

    test("the turn over, the room is given up", async () => {
      const c = busy(), at = c.el.scrollTop;
      c.by(-39);
      expect(c.el.scrollTop).toBe(at);
      c.draw(false);
      await vi.waitFor(() => expect(c.el.scrollTop).toBe(at - 39), { timeout: 10_000 });
    });
  });

  test("a row nothing is drawn in is not the last words", () => {
    const c = open(<><Row><p>said</p></Row><Row>{null}</Row></>);
    let top = 0;
    c.el.querySelector("p")!.closest<HTMLElement>("[data-box]")!.getBoundingClientRect = () => ({ top }) as DOMRect;
    c.draw(<><Row><p>said</p></Row><Row>{null}</Row></>, 2);
    grew(0);
    const from = c.el.scrollTop;
    top = 33;
    grew(33);
    expect(c.el.scrollTop).toBe(from + 33);
  });

  test("the reader's hand on it: nothing moves till it is off", async () => {
    const c = open(<p>one</p>), from = c.el.scrollTop, now = performance.now();
    const clock = vi.spyOn(performance, "now").mockReturnValue(now);
    c.draw(<p>one, and</p>, 2);
    act(() => void c.el.dispatchEvent(new WheelEvent("wheel", { deltaY: 80 })));
    grew(23);
    expect(c.el.scrollTop).toBe(from);
    clock.mockReturnValue(now + 3_600_000);
    await vi.waitFor(() => expect(c.el.scrollTop).toBe(c.max()), { timeout: 10_000 });
  });

  test("a message sent from further up goes to the end, and what comes next is followed", async () => {
    const c = open(<p>one</p>);
    act(() => void c.el.dispatchEvent(new WheelEvent("wheel", { deltaY: -50 })));
    c.el.scrollTop = 300;
    high += 100;
    await act(async () => toEnd(c.el));
    expect(c.el.scrollTop).toBe(c.max());
    grew(60);
    expect(c.el.scrollTop).toBe(c.max());
  });

  // What is seen goes to its place by animations of the browser's (docs/动画.md "走到位"): each is
  // kept here as it was made, on a clock of its own, and read as the browser would draw it.
  describe("on the way to its place", () => {
    type Play = { el: Element; frames: { offset: number; transform?: string; clipPath?: string }[]; ms: number; startTime: number | null; over: boolean; end?: () => void };
    let plays: Play[] = [], ready: (() => void)[] = [];
    const px = (t: string) => (t === "none" ? 0 : parseFloat(t.slice("translateY(".length)));
    /** When the last frame was drawn, in a long one: what is on its way is where it was then. */
    let frame: number | undefined;
    const drawnAt = () => frame ?? performance.now();
    /** px el's k is off by now, as the animation under way of it has it; undefined: there is none. */
    const played = (el: Element, k: "transform" | "clipPath", px: (css: string) => number) => {
      const a = plays.findLast((a) => a.el === el && !a.over && a.frames[0]![k] && (a.startTime === null || drawnAt() - a.startTime < a.ms));
      if (!a) return undefined;
      const at = a.startTime === null ? 0 : (drawnAt() - a.startTime) / a.ms, j = Math.max(1, a.frames.findIndex((f) => f.offset >= at));
      const [f, g] = [a.frames[j - 1]!, a.frames[j]!], [from, to] = [px(f[k]!), px(g[k]!)];
      return from + ((to - from) * (at - f.offset)) / (g.offset - f.offset || 1);
    };
    /** What a rect says of that instead: another moment's. */
    let stale: number | undefined;
    /** How far off its place el is drawn now. */
    const off = (el: Element) => played(el, "transform", px) ?? 0;
    /** How far down el is drawn: to its end, or to where it, or one it is in, is cut. */
    const drawnTo = (el: HTMLElement) => {
      const inset = (css: string) => parseFloat(css.split(" ")[2]!);
      let to = Infinity;
      for (let x = el; x.getAttribute("role") !== "log"; x = x.parentElement!) {
        const cut = played(x, "clipPath", inset) ?? (x.style.clipPath ? inset(x.style.clipPath) : x === el ? 0 : -Infinity);
        to = Math.min(to, x.getBoundingClientRect().bottom - (x === el ? Math.max(0, cut) : cut));
      }
      return to;
    };
    /** ms on, the first frame drawn, and one at the end of them. */
    const on = (ms: number) => {
      for (const a of plays) a.startTime ??= performance.now();
      ready.splice(0).forEach((f) => f());
      vi.advanceTimersByTime(ms);
      act(() => frames.splice(0).forEach((f) => f(performance.now())));
      for (const a of plays) if (!a.over && performance.now() - a.startTime! >= a.ms) act(() => a.end?.());
    };
    const proto = HTMLElement.prototype, rect = proto.getBoundingClientRect;
    beforeEach(() => {
      plays = [];
      ready = [];
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "performance"] });
      Object.defineProperty(document, "timeline", { configurable: true, value: { get currentTime() { return drawnAt(); } } });
      vi.stubGlobal("DOMMatrixReadOnly", class { m42: number; constructor(t: string) { this.m42 = px(t); } });
      const styles = getComputedStyle;
      vi.stubGlobal("getComputedStyle", (el: Element) => new Proxy(styles(el), { get: (s, k) => (k === "transform" ? `translateY(${off(el)}px)` : Reflect.get(s, k)) }));
      // Where a row, or a piece of one (data-at), is in the page: drawn there but for its way.
      proto.getBoundingClientRect = function () {
        const log = this.closest('[role="log"]')!, at = this.dataset.at ? this.dataset.at.split(" ").map(Number) : this.matches("[data-box]") ? [1900, 40] : undefined;
        if (this === log) return { top: 0, bottom: PANE, width: 300, height: PANE } as DOMRect;
        const top = (at?.[0] ?? 0) - log.scrollTop + (at && off(this) ? (stale ?? off(this)) : 0), height = at?.[1] ?? 0;
        return { top, bottom: top + height, width: at ? 300 : 0, height } as DOMRect;
      };
      Object.defineProperty(proto, "offsetTop", { configurable: true, get(this: HTMLElement) { return this.dataset.at ? parseFloat(this.dataset.at) : this.matches("[data-box]") ? 1900 : 0; } });
      Object.defineProperty(proto, "offsetParent", { configurable: true, get: () => null });
      proto.animate = function (frames: Keyframe[], o: KeyframeAnimationOptions) {
        const a: Play = { el: this, frames: frames as Play["frames"], ms: o.duration as number, startTime: null, over: false };
        plays.push(a);
        return Object.assign(a, { cancel: () => void (a.over = true), addEventListener: (_: string, f: () => void) => void (a.end = f), ready: { then: (f: () => void) => void ready.push(() => a.over || f()) } }) as unknown as Animation;
      };
    });
    afterEach(() => {
      vi.useRealTimers();
      proto.getBoundingClientRect = rect;
      for (const k of ["animate", "offsetTop", "offsetParent", "offsetHeight"]) delete (proto as unknown as Record<string, unknown>)[k];
      delete (document as { timeline?: unknown }).timeline;
      stale = frame = undefined;
    });

    /** The chat at its end, its row followed on the screen: seen() is where it is, from where it stood. */
    const watched = () => {
      const c = open(<Row><p>one</p></Row>), from = c.el.scrollTop, row = c.el.querySelector("[data-box]")!;
      const seen = () => off(row) - (c.el.scrollTop - from);
      /** Drawn on, a frame each 16 ms, till nothing is on its way: where it was seen in each. */
      const drawn = (frames = 1_000) => {
        const at = [seen()];
        for (let i = 0; i < frames && plays.some((a) => !a.over); i++) (on(16), at.push(seen()));
        return at;
      };
      return { ...c, row, seen, drawn };
    };
    const onlyUp = (at: number[]) => expect(at).toEqual([...at].sort((a, b) => b - a));

    test("lines written: up from where it stood, one come midway joining with no jump", () => {
      const c = watched();
      c.draw(<Row><p>one, and</p></Row>, 2);
      grew(23);
      expect([c.el.scrollTop, c.seen()]).toEqual([c.max(), 0]);
      const at = c.drawn(5), was = c.seen();
      expect(was).toBeLessThan(0);
      grew(23);
      expect(c.el.scrollTop).toBe(c.max());
      expect(c.seen()).toBeCloseTo(was, 0);
      at.push(...c.drawn());
      onlyUp(at);
      expect(at.at(-1)).toBe(-46);
    });

    test("opened a while ago, another message than the last written on: it goes up, not at once", () => {
      const c = watched();
      grew(23);
      expect(c.seen()).toBe(-23);
      painted();
      on(1100);
      grew(23);
      expect([c.el.scrollTop, c.seen()]).toEqual([c.max(), -23]);
      expect(c.drawn().at(-1)).toBe(-46);
    });

    test("more in each frame of a busy page, before any of it has begun: it goes up all the same", () => {
      const c = watched(), at: number[] = [];
      c.draw(<Row><p>one, and</p></Row>, 2);
      for (let i = 0; i < 6; i++) {
        grew(23);
        act(() => frames.splice(0).forEach((f) => f(performance.now())));
        vi.advanceTimersByTime(100);
        at.push(c.seen());
      }
      expect(at[0]).toBe(0);
      expect(at.at(-1)).toBeLessThan(-80);
    });

    test("a line gone and one come before the browser's scroll to the nearer end is told: no jump by the first", () => {
      const c = watched();
      c.draw(<Row><p>one</p></Row>, 2);
      held(c.el, c.el.scrollTop);
      high -= 45;
      expect(c.el.scrollTop).toBe(c.max());
      high += 48;
      act(() => void c.el.dispatchEvent(new Event("scroll")));
      grew(0);
      expect([c.el.scrollTop, c.seen()]).toEqual([c.max(), 0]);
      onlyUp(c.drawn());
    });

    test("shorter midway: it goes less far, never back down", () => {
      const c = watched();
      c.draw(<Row><p>one, and</p></Row>, 2);
      grew(60);
      const at = c.drawn(2), was = c.seen();
      grew(-20);
      expect(c.seen()).toBeCloseTo(was, 0);
      at.push(...c.drawn().slice(1));
      onlyUp(at);
      expect(at.at(-1)).toBe(-40);
    });

    // A phone at work: begun with the frame before, the way was behind it as it was first drawn, and the composer a line
    // again took all of it past its place by that, and back (32px, 2027-01-02).
    test("told in a long frame, and turned round before that is drawn: from where it stood, never past its place", () => {
      const c = watched();
      c.draw(<Row><p>one, and</p></Row>, 2);
      grew(23);
      on(16);
      const was = c.seen();
      frame = performance.now();
      vi.advanceTimersByTime(200);
      grew(100);
      painted();
      frame += 190;
      vi.advanceTimersByTime(20);
      grew(-60);
      frame = undefined;
      // The first 23px nearly all, a few of the 40 told since.
      expect(was - c.seen()).toBeLessThan(30);
      const at = c.drawn();
      onlyUp(at);
      expect(at.at(-1)).toBe(-63);
    });

    test("a message sent: up from where it stood, the composer a line again on the way joining with no jump", async () => {
      const c = watched();
      // What the draw left for after it is done.
      await act(async () => {});
      high += 100;
      await act(async () => toEnd(c.el));
      expect([c.el.scrollTop, c.seen()]).toEqual([c.max(), 0]);
      const at = c.drawn(3), was = c.seen();
      grew(-60);
      expect(c.seen()).toBeCloseTo(was, 0);
      at.push(...c.drawn().slice(1));
      onlyUp(at);
      expect(at.at(-1)).toBe(-40);
    });

    describe("each piece by as much as its own place changed", () => {
      /** Words being written over others said meanwhile: a head, the words, its line of work; then the
       *  last ones. grown: px the words are longer by; more: what has come over the last ones, 40px. */
      const two = (grown = 0, more?: ReactNode, last = (more ? 1700 : 1660) + grown, work: ReactNode = <div data-at={`${1626 + grown} 28`} id="work" />) => (
        <div data-box="" data-parts="">
          <div data-parts="">
            <div data-at="1500 16" id="head" />
            <div data-parts="" data-seq="1">
              <div data-parts="" data-said="a" data-at={`1520 ${100 + grown}`} id="box">
                <div data-at={`1520 ${100 + grown}`} id="words" />
              </div>
              {work}
            </div>
            {more}
            <div data-seq="2" data-at={`${last} 40`} id="last"><div data-said="b" data-at={`${last} 40`}>last</div></div>
          </div>
        </div>
      );
      const at = (c: { el: HTMLElement }) => (id: string) => c.el.querySelector("#" + id)!.getBoundingClientRect().top;
      const begin = () => {
        const c = open(two());
        c.draw(two(), 2);
        grew(0);
        return { ...c, y: at(c) };
      };

      test("longer over the last words: they stay, what is over the change goes up from where it was", () => {
        const c = begin(), was = ["head", "words", "work", "last"].map(c.y);
        c.draw(two(23), 2);
        grew(23);
        expect(["head", "words", "work", "last"].map(c.y)).toEqual(was);
        const words = [c.y("words")], still = new Set<number>();
        for (let i = 0; i < 24; i++) (on(16), words.push(c.y("words")), still.add(c.y("work")).add(c.y("last")));
        expect([...words].sort((a, b) => b - a)).toEqual(words);
        expect([words.at(-1), c.y("head")]).toEqual([was[1]! - 23, was[0]! - 23]);
        expect([...still].sort()).toEqual([was[2], was[3]].sort());
      });

      test.each([["stays", 0], ["goes up too", 40]])("words longer over a line that %s: what of them is under it is not drawn, till they are over it", (_, more) => {
        const c = begin(), words = c.el.querySelector<HTMLElement>("#words")!, end = () => words.getBoundingClientRect().bottom;
        c.draw(two(23, undefined, 1683 + more), 2);
        grew(23 + more);
        expect(end()).toBeGreaterThan(c.y("work") + 10);
        // They may reach into a line's own room, 3px.
        for (let i = 0; i < 40; i++) (expect(drawnTo(words)).toBeLessThanOrEqual(c.y("work") + 3), on(16));
        expect(drawnTo(words)).toBe(end());
      });

      test("one come between others goes with what is over it", () => {
        const c = begin(), was = c.y("last");
        c.draw(two(0, <div data-at="1660 34" id="new" />), 2);
        grew(40);
        expect(["new", "work", "last"].map((id) => off(c.el.querySelector("#" + id)!))).toEqual([40, 40, 0]);
        expect(c.y("last")).toBe(was);
      });

      // WebKit, a way begun midway and no frame drawn since: 80px down and up again (kumo, 2026-12-24); only read
      // one after the other, 1 to 3px of it (2027-01-02).
      test.each([11, 2])("a rect told as of another moment than the transform, %ipx apart: nothing has moved by the difference", (px) => {
        const c = begin();
        c.draw(two(23), 2);
        grew(23);
        on(64);
        const was = c.y("words"), ways = plays.length;
        stale = off(c.el.querySelector("#words")!) + px;
        grew(0);
        stale = undefined;
        grew(0);
        expect([c.y("words"), plays.length]).toEqual([was, ways]);
      });

      test("the line of work in another form midway: it goes on, not the words over it in its place", () => {
        const c = begin();
        c.draw(two(0, undefined, 1660, <div data-at="1626 28" id="work" key="other" />), 2);
        grew(0);
        plays = [];
        c.draw(two(0, <div data-at="1660 34" id="new" />, 1700, <div data-at="1626 28" id="work" key="other" />), 2);
        grew(40);
        on(48);
        const was = c.y("work");
        expect(off(c.el.querySelector("#work")!)).toBeGreaterThan(3);
        c.draw(two(0, <div data-at="1660 34" id="new" />, 1700, <div data-at="1626 28" id="work" key="third" />), 2);
        grew(0);
        expect(c.y("work")).toBeCloseTo(was, 0);
      });

      test("two lines of work for the one gone: the first in its place, the other goes with what is over it", () => {
        const c = begin();
        c.draw(two(0, undefined, 1688, [<div key="b" data-at="1626 28" id="work" />, <div key="c" data-at="1654 28" id="lower" />]), 2);
        grew(28);
        expect(["words", "work", "lower"].map((id) => off(c.el.querySelector("#" + id)!))).toEqual([28, 28, 28]);
      });

      test("drawn anew under another key midway: it goes on as it did", async () => {
        const c = begin(), old = two(23);
        c.draw(old, 2);
        grew(23);
        on(64);
        const was = c.y("words");
        expect(off(c.el.querySelector("#words")!)).toBeGreaterThan(3);
        c.draw(<Fragment key="again">{old}</Fragment>, 2);
        await Promise.resolve();
        expect(c.y("words")).toBeCloseTo(was, 0);
      });

      // Nothing else changes with it: it went on, and lay on the words under it (23px of it, 2027-01-02).
      test("a line in another form midway is cut where it was", () => {
        const c = begin(), line = (key: string) => two(0, <div key={key} data-at="1660 34" id="new" />), el = () => c.el.querySelector<HTMLElement>("#new")!;
        c.draw(line("a"), 2);
        grew(40);
        on(32);
        const was = c.y("new");
        expect(off(el())).toBeGreaterThan(12);
        c.draw(line("b"), 2);
        grew(0);
        expect(c.y("new")).toBeCloseTo(was, 0);
        for (let i = 0; i < 40; i++) (expect(drawnTo(el())).toBeLessThanOrEqual(c.y("last") + 3), on(16));
      });

      describe("a line of work come over words", () => {
        /** The third message in its lines, before the last one; grown: px the first is longer by. */
        const third = (lines: ReactNode, last: number, grown = 0) => two(grown, <div data-parts="" data-seq="3">{lines}</div>, last);
        const words = (top: number) => <div key="words" data-parts="" data-said="a"><div data-at={`${top} 23`} id="said" /></div>;
        const work = (key: string, top: number) => <div key={key} data-parts=""><div data-at={`${top} 28`} /></div>;
        const said = async (first: ReactNode) => {
          const c = open(third(first, 1689));
          // What a draw left for after it is done.
          await act(async () => {});
          return { ...c, y: () => at(c)("said"), off: () => off(c.el.querySelector("#said")!) };
        };

        // No height changed by it, nobody looked: taken for just come, they were 28px further down at once and came up
        // again (2027-01-02).
        test("they have just taken the place of a line as tall: up from where they were", async () => {
          const c = await said(<div key="thinks" data-parts=""><div data-at="1660 23" /></div>);
          c.draw(third(words(1660), 1689), 2);
          await act(async () => {});
          const was = c.y();
          c.draw(third([work("over", 1660), words(1688), work("under", 1711)], 1745), 2);
          grew(56);
          expect([c.y(), c.off()]).toEqual([was, 28]);
        });

        // WebKit's clock goes on between two frames: by the second they had gone half the way of the first, and went
        // that far past their place and back (2027-01-02).
        test("it was under them a moment before, and no frame drawn since: they have not moved", async () => {
          const c = await said(words(1660)), was = c.y();
          c.draw(third(words(1683), 1712, 23), 2);
          grew(23);
          on(32);
          c.draw(third([words(1683), work("under", 1706)], 1740, 23), 2);
          grew(28);
          expect([c.y(), c.off()]).toEqual([was, 28]);
          vi.advanceTimersByTime(57);
          c.draw(third([work("over", 1683), words(1711)], 1740, 23), 2);
          grew(0);
          expect([c.y(), c.off()].map(Math.round)).toEqual([was, 0]);
        });
      });

      // kumo, 2027-01-02: what opens and shuts was cut by a clip-path, frames behind the lines beside it, which lay
      // on each other as long. What is seen of it ends where they go, in every frame, turned back midway too.
      describe("what opens and shuts", () => {
        /** A line of work, its steps (tall px of them) open to h, between what is said over it and under it. */
        const page = (top: number, tall: number, h: number) => (
          <>
            <div data-box="" data-at={`${top - 36} 36`} id="over">over</div>
            <div data-box="" data-parts="" data-at={`${top} ${28 + h}`}>
              <div data-at={`${top} 28`} id="line" />
              <div data-at={`${top + 28} ${h}`} data-open={h ? "" : undefined} id="steps">
                <div data-at={`${top + 28} ${tall}`}>
                  <div>steps</div>
                </div>
              </div>
            </div>
            <div data-box="" data-at={`${top + 28 + h} 36`} id="under">under</div>
            <div data-box="" data-at={`${1964 + h} 36`}>last</div>
          </>
        );
        const read = (el: HTMLElement) => act(() => void el.dispatchEvent(new WheelEvent("wheel", { deltaY: -10 })));
        /** Its steps pressed, on a page slow to be read (a ms at each look at the time): look, as they are laid out and
         *  in each of frames after. */
        const press = (c: ReturnType<typeof open>, top: number, tall: number, look: () => void) => {
          const steps = c.el.querySelector<HTMLElement>("#steps")!, engine = engineOf(steps)!;
          return (opening: boolean, frames: number) => {
            engine.startFold(steps, opening);
            high += opening ? tall : -tall;
            c.draw(page(top, tall, opening ? tall : 0), 2);
            const at = (frame = performance.now()), slow = vi.spyOn(performance, "now").mockImplementation(() => at + late++);
            let late = 0;
            engine.commitFold(steps, opening, () => {});
            slow.mockRestore();
            look();
            frame = undefined;
            for (vi.advanceTimersByTime(late); frames--; look()) on(16);
          };
        };

        test.each([["down", 84], ["up", 84], ["down", 3000], ["up", 3000]])("steps opened and shut %s, %ipx of them: laid out once, cut where the lines on that side go, the others still", (side, tall) => {
          const up = side === "up", top = up ? 1904 : 1400, c = open(page(top, tall, 0)), at = (id: string) => c.el.querySelector("#" + id)!.getBoundingClientRect();
          if (!up) read(c.el);
          c.draw(page(top, tall, 0), 2);
          grew(0);
          const steps = c.el.querySelector<HTMLElement>("#steps")!, win = steps.firstElementChild as HTMLElement;
          const line = at("line").bottom, path: number[] = [];
          /** How far apart the lines on both sides of the steps are: one of them has not moved, and the steps are
           *  seen from it to the other. */
          const fold = press(c, top, tall, () => {
            const most = parseFloat(win.style.height) || tall, row = at("steps"), [over, under] = [at("line").bottom, at("under").top];
            expect(up ? under : over).toBe(line);
            expect(at("over").bottom).toBeCloseTo(at("line").top, 3);
            if (steps.hasAttribute("data-folding")) expect(up ? row.bottom - most + off(win) : row.top + most + off(win)).toBeCloseTo(up ? over : under, 1);
            expect(off(win) + off(win.firstElementChild!)).toBe(0);
            path.push(under - over);
          });
          // Turned back midway, and again: on from where they are.
          const paths = [[true, 4], [false, 3], [true, 4], [false, 16]].map(([opening, frames]) => (fold(opening as boolean, frames as number), path.splice(0)));
          expect(steps.hasAttribute("data-up")).toBe(up);
          for (const [i, p] of paths.entries()) {
            expect(p).toEqual([...p].sort((a, b) => (i % 2 ? b - a : a - b)));
            // Between two frames a browser goes straight.
            expect(Math.abs(p[0]! - (paths[i - 1]?.at(-1) ?? 0))).toBeLessThan(3);
          }
          expect(paths[3]!.at(-1)).toBe(0);
          expect(plays.some(({ frames }) => frames[0]!.clipPath)).toBe(false);
        });

        test.each([[84, 1444], [3000, 1600]])("%ipx shut near the end, no room left to keep its line where it is: it comes down, its steps with it, as what is under goes up", (tall, from) => {
          const c = open(page(1700, tall, tall)), { el } = c, at = (id: string) => c.el.querySelector("#" + id)!.getBoundingClientRect();
          high = 2000 + tall;
          held(el, from);
          read(el);
          act(() => void el.dispatchEvent(new Event("scroll")));
          const was = at("line").top, foot = Math.min(PANE, at("under").top), line: number[] = [], under: number[] = [];
          const steps = c.el.querySelector<HTMLElement>("#steps")!, win = steps.firstElementChild as HTMLElement;
          press(c, 1700, tall, () => {
            (line.push(at("line").top), under.push(at("under").top));
            expect(at("over").bottom).toBeCloseTo(at("line").top, 3);
            if (!steps.hasAttribute("data-folding")) return;
            expect(at("steps").top).toBeCloseTo(at("line").bottom, 3);
            expect(at("steps").top + parseFloat(win.style.height) + off(win)).toBeCloseTo(at("under").top, 0);
          })(false, 16);
          expect([line[0], under[0]]).toEqual([was, foot]);
          expect(line).toEqual([...line].sort((a, b) => a - b));
          expect(under).toEqual([...under].sort((a, b) => b - a));
          expect([line.at(-1), under.at(-1)]).toEqual([300, 328]);
        });

        test.each([
          ["shut", 400, [[100, 24]], 1400],
          ["opened, more than a pane of them", 100, [[3000, 24]], 1400],
          ["shut from the foot, more than a pane of them", 3000, [[100, 24]], 4100],
          ...[400, 900, 3000].map((h) => [`opened to ${h}px and turned back midway again and again`, 100, [[h, 4], [100, 3], [h, 4], [100, 24]], 1400] as const),
        ] as const)("long words in a bubble, %s: its ground, the key and what is under it go with their foot, what is over it with their top", (_, first, turns, scroll) => {
          /** Long words of h px, the key under them, in their bubble; what is said before and next. */
          const said = (h: number) => (
            <>
              <div data-box="" data-at="1350 36" id="over">over</div>
              <div data-box="" data-parts="" data-at={`1400 ${h + 50}`}>
                <div data-at={`1400 ${h + 50}`}>
                  <span data-bubble-bg="" data-at={`1400 ${h + 50}`} id="ground" />
                  <div data-at={`1410 ${h + 30}`} data-parts="">
                    <div data-at={`1410 ${h}`} id="words">
                      <div>
                        <div>words</div>
                      </div>
                    </div>
                    <div data-at={`${1410 + h} 30`} id="key">less</div>
                  </div>
                </div>
              </div>
              <div data-box="" data-at={`${1470 + h} 600`} id="under">under</div>
            </>
          );
          Object.defineProperty(proto, "offsetHeight", { configurable: true, get(this: HTMLElement) { return this.getBoundingClientRect().height; } });
          const c = open(said(first)), at = (id: string) => c.el.querySelector<HTMLElement>("#" + id)!.getBoundingClientRect();
          high = 2070 + first;
          read(c.el);
          held(c.el, scroll);
          act(() => void c.el.dispatchEvent(new Event("scroll")));
          const words = c.el.querySelector<HTMLElement>("#words")!, engine = engineOf(words)!, win = words.firstElementChild as HTMLElement, ground = c.el.querySelector("#ground")!;
          const foot = () => {
            const drawn = ground.firstElementChild as HTMLElement | null;
            return at("ground").top + (drawn ? parseFloat(drawn.style.height) + off(drawn) : at("ground").height);
          };
          let was: number = first;
          for (const [h, frames] of turns) {
            const from = foot(), seen = engine.beforeFold(words)!, path: number[] = [], top: number[] = [];
            high += h - was;
            c.draw(said(h), 2);
            act(() => engine.foldWords(words, seen));
            for (let i = 0; i < frames; i++, on(16)) {
              (path.push(Math.round(foot() * 10) / 10), top.push(Math.round(at("ground").top)));
              // Out of sight, they are where the pane ends.
              if (h > was && foot() > PANE) break;
              expect([at("key").top, at("under").top].map((y) => Math.round(y - foot()))).toEqual([-40, 20]);
              expect(Math.round(at("over").bottom - at("ground").top)).toBe(-14);
              if (win.style.minHeight) expect(at("words").top + parseFloat(win.style.minHeight) + off(win)).toBeCloseTo(at("key").top, 0);
            }
            // On from where it is, its top from the pane's own if that was farther up.
            expect(Math.abs(path[0]! - from)).toBeLessThan(3);
            expect(top[0]).toBe(scroll > 1400 ? -10 : 0);
            expect(path).toEqual([...path].sort((a, b) => (h > was ? a - b : b - a)));
            expect(top).toEqual([...top].sort((a, b) => a - b));
            was = h;
          }
        });
      });
    });
  });
});
