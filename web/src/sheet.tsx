// The sidebar on a phone (the user, 2026-11-06): a sheet from the window's foot, over half its height,
// that comes up from behind the composer and goes down behind it. Nothing dims: the chat above is seen
// and scrolls as ever, and a tap on it puts the sheet away, as picking a session does. The home bar's
// Ir, the home's list key or a ⋯ menu brings it out, the Ir pressed again puts it away; Esc does too; a
// swipe up on a composer or the home's foot brings it (PULL), on a computer a mouse dragged up there (in
// the box only while it is empty) or a wheel or a touchpad's two fingers pushed up over it (kumo #149,
// #151). A chat bar's Ir goes home (irkey.tsx; kumo, 2026-12-08). Dragging its grip or the row below it
// sizes it, from half the window up to the chat's top bar; it stays so on this device, and the large
// windows with it. Let go near its first height, it goes back to that; dragged DISMISS px under its
// least (not while full-page) and let go, it goes away, its height as it was. How it moves: panel.ts.
import { waveTint } from "./wavehue";
import { useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore, type ReactNode, type RefObject } from "react";
import { flushSync } from "react-dom";
import { t } from "./i18n";
import { whenStill } from "./inhand";
import { AWAY, byHand, Panel, veils, type Hold } from "./panel";
import { cn, keep, kept } from "./ui";
import { fingersUp, wheelBegan } from "./wheelway";

/** Where a swipe up brings the sheet: the chat's bottom stack (chat.tsx), the composer in it. */
export const PULL = "data-sheet-pull";
/** What takes a finger's moves itself, never the sheet's: a slider, what draws no scroll
 *  (touch-none), what floats while words or messages are picked (joystick.tsx LAYER). */
const OWN_MOVES = "[role=slider], .touch-none, [data-pick-layer]";

const HEAD = 64; // px from the sheet's top where a drag may begin: the grip and the head
const WIN_HEAD = 76; // a window's: the grip, its own head under it
const SNAP = 28; // px from its first height (or the chat's top bar) where, let go, it goes there
const DISMISS = 36; // px dragged under its least where, let go, it goes away
/** px a ms: let go faster than this, a swipe up goes its own way, wherever the sheet has come to. */
const FLICK = 0.4;
// A long press first is choosing words: not a swipe.
const HOLD = 400;
/** px of a swipe up in which the sheet, from the window's foot, has come up to the finger. */
const CATCH = 48;

// --- as tall as they are left: one height for every panel, on this device ---

const KEPT = "sheetH.phone"; // a share of the window; none: FIRST
const KEPT_MAX = "sheetMax.phone"; // all of the window
const FIRST = 0.65, LEAST = 0.5;
/** A share of the window, px: never under 320 (fit says the same to CSS). */
const px = (share: number, whole: number) => Math.max(320, share * whole);

let share = Number(kept(KEPT)) ? Math.min(1, Math.max(LEAST, Number(kept(KEPT)))) : 0;
let full = kept(KEPT_MAX) === "1";
const boxes = new Set<HTMLElement>();
const subs = new Set<() => void>();
function fit(box: HTMLElement) {
  box.style.setProperty("--phone-panel-h", `max(320px, ${(share || FIRST) * 100}dvh)`);
  box.style.setProperty("--panel-px", `${1 / (devicePixelRatio || 1)}px`);
  box.toggleAttribute("data-maximized", full);
}
/** box is as tall as the phone's panels are left, till let go of. */
export function sizedAsPanel(box: HTMLElement): () => void {
  boxes.add(box);
  fit(box);
  return () => void boxes.delete(box);
}
function leave(to: { share?: number; full: boolean }) {
  share = to.share ?? share;
  full = to.full;
  keep(KEPT, share ? String(share) : null);
  keep(KEPT_MAX, full ? "1" : null);
  boxes.forEach(fit);
  subs.forEach((f) => f());
}
export const getPhonePanelMaximized = () => full;
/** Whether every panel is as tall as the window. */
export const usePhonePanelMaximized = () => useSyncExternalStore((f) => (subs.add(f), () => void subs.delete(f)), getPhonePanelMaximized, () => false);
/** Every panel as tall as the window, or as it was before, at once. */
export const setPhonePanelMaximized = (on: boolean) => void (full === on || leave({ full: on }));
/** As at first (for tests). */
export const resetPhonePanelMaximized = () => leave({ share: 0, full: false });

/** As tall as panel p may be made, up to the chat's top bar: what the styles say. */
const most = (p: Panel) => Math.max(px(LEAST, p.whole), Number.parseFloat(getComputedStyle(p.box).getPropertyValue("--panel-most")) || p.whole);

/** Panel p glides to be as tall as to says, then stands so, and the others with it. */
function size(p: Panel, tall: number, to: { share?: number; full: boolean }) {
  p.go(tall, {
    sized: true,
    done() {
      // What React draws of it (the grip's name) in the same frame.
      flushSync(() => leave(to));
      p.stand(true);
    },
  });
}

/** Panel p taken by its head: sized with the finger; away: dragged under its least and let go. */
function sizes(p: Panel, away: () => void): Hold {
  const was = full;
  let from = 0, top = 0, low = 0;
  p.ready();
  return {
    slop: 6,
    quiet: true,
    is: (dx, dy) => Math.abs(dy) >= Math.abs(dx),
    start() {
      from = p.take();
      low = px(LEAST, p.whole);
      top = was ? p.whole : most(p);
    },
    move: (up) => p.put(Math.max(was ? low : 0, Math.min(top, from + up)), true),
    end() {
      const { out, whole } = p, first = px(FIRST, whole), roof = most(p);
      if (out < low - DISMISS) return away();
      if (was && out >= whole - SNAP) return size(p, whole, { full: true });
      const to = Math.abs(out - first) <= SNAP ? first : out >= roof - SNAP ? roof : Math.max(low, out);
      size(p, to, { share: to === first ? 0 : to / whole, full: false });
    },
  };
}

/** Whether y is in the head of a panel: from its grip down (as tall as the window, that is under the
 *  status bar). */
const inHead = (box: HTMLElement, y: number, tall: number) => y - Math.max(box.getBoundingClientRect().top, (box.querySelector("[data-phone-handle]") ?? box).getBoundingClientRect().top) <= tall;

/** The grip of a phone's bottom panel: double-tapped (or a double click), the panel goes as tall
 *  as the window, and back to its height; it stays there as tall, under the status bar (kumo #280). */
export function PhoneDragHandle() {
  const lastTap = useRef<number | null>(null);
  const max = usePhonePanelMaximized();
  const flip = (on: Element) => {
    const p = Panel.of(on.closest<HTMLElement>(".panel")!);
    p.take();
    size(p, full ? Math.min(most(p), px(share || FIRST, p.whole)) : p.whole, { full: !full });
  };
  return (
    <button
      type="button"
      ref={waveTint}
      data-phone-handle=""
      aria-label={t(max ? "panel.restore" : "panel.expand")}
      onClick={(e) => {
        // Keyboard activation is a single click. Touch browsers may send two
        // separate clicks without a dblclick, even with touch-action disabled.
        if (e.detail === 0) return flip(e.currentTarget);
        if (lastTap.current !== null && e.timeStamp - lastTap.current <= 350) {
          lastTap.current = null;
          flip(e.currentTarget);
        } else lastTap.current = e.timeStamp;
      }}
      className="no-ring group/handle relative flex h-7 w-full shrink-0 cursor-grab items-center justify-center overflow-hidden [touch-action:none] select-none active:cursor-grabbing"
    >
      <span aria-hidden className="g-tint-grad-x h-1.5 w-11 rounded-full in-data-crown:bg-(--wave-on,#fff) in-data-crown:bg-none opacity-75 group-focus-visible/handle:ring-2 group-focus-visible/handle:ring-ink/30 group-focus-visible/handle:ring-offset-2 group-focus-visible/handle:ring-offset-paper transition-[opacity,transform] duration-(--dur-1) group-data-[sizing]/sheet:scale-x-115 group-data-[sizing]/sheet:opacity-100 group-data-[sizing]/win:scale-x-115 group-data-[sizing]/win:opacity-100" />
    </button>
  );
}

// --- a large window (file-window.tsx) ---

const going = (box: HTMLElement) => box.hidden || box.hasAttribute("data-closed") || box.hasAttribute("data-ending-style");
/** A window let go on its way down: it goes on under the foot as it is shut. */
export function throwDown(box: HTMLElement, shut: () => void) {
  box.setAttribute("data-thrown", "");
  Panel.of(box).go(AWAY);
  shut();
}
/** A window let go of so, now open or gone: where the styles have it. */
export function standing(box: HTMLElement) {
  if (!box.hasAttribute("data-thrown")) return;
  box.removeAttribute("data-thrown");
  Panel.of(box).stand(true);
}

/** A phone's large window sized by its head, as the sheet is; dragged under its least and let go, onClose. */
export function usePhonePanelDrag(popup: RefObject<HTMLDivElement | null>, enabled: boolean, onClose: () => void) {
  const close = useRef(onClose);
  close.current = onClose;
  useEffect(() => {
    if (!enabled) return;
    return byHand((_x, y, on) => {
      const box = popup.current;
      if (!box || going(box) || !box.contains(on) || !inHead(box, y, WIN_HEAD) || on.closest(`${OWN_MOVES}, input, textarea`)) return null;
      return sizes(Panel.of(box), () => throwDown(box, () => close.current()));
    });
  }, [popup, enabled]);
}

// --- the sheet ---

/** f once the frame under way has been painted. */
const painted = (f: () => void) => requestAnimationFrame(() => setTimeout(f, 0));
/** Whether the page has the sheet out. */
let pageHas: (() => boolean) | null = null;
/** The sheet brought out or put away: it glides at once, and the page is told once the first frame of that
 *  is drawn: what it draws again for it (the chat opened from it) holds none of it up (kumo, 2026-12-22).
 *  Told, and the page has it otherwise (a chat opened in the same draw put it away): it goes where the
 *  page has it. */
export function glideSheet(out: boolean, tell: () => void) {
  const p = Panel.sheet;
  if (!p) return tell();
  // One panel put in another's place by the dock: there at once (file-window.tsx beginDockSwap).
  if (document.documentElement.hasAttribute("data-dock-swap")) return p.stand(out), tell();
  p.go(out ? p.rest : AWAY, { done: () => p.stand(out) });
  painted(() => {
    tell();
    painted(() => painted(() => p === Panel.sheet && p.heads === out && pageHas?.() === !out && glideSheet(!out, () => {})));
  });
}

/** from: where across the window a swipe up may begin to bring it, told to setOpen as it comes out.
 *  head: px from its top that are its head, where a drag may begin, if not HEAD (its grip and the
 *  servers' row). */
export function Sheet({ open, setOpen, head = HEAD, crown, from: zone, label, children }: { open: boolean; setOpen: (o: boolean, x?: number) => void; head?: number; crown?: ReactNode; from: (x: number) => boolean; label: string; children: ReactNode }) {
  const box = useRef<HTMLDivElement>(null);
  const now = useRef({ open, setOpen, zone, head });
  now.current = { open, setOpen, zone, head };

  useLayoutEffect(() => {
    const el = box.current!, off = sizedAsPanel(el), p = (Panel.sheet = Panel.of(el));
    pageHas = () => now.current.open;
    p.stand(now.current.open);
    return () => {
      off();
      p.take();
      if (Panel.sheet === p) Panel.sheet = pageHas = null;
    };
  }, []);
  // The page has it out or away by itself (a chat opened, a group made): it goes there.
  useLayoutEffect(() => {
    if (Panel.of(box.current!).heads !== open) glideSheet(open, () => {});
  }, [open]);

  // Away, no Tab goes into it. Made so only once one is pressed: inert has the style of all it holds worked
  // out again, each time it comes and goes (1600 elements; kumo, 2027-01-02 卡).
  const [tabs, setTabs] = useState(false);
  useEffect(() => {
    const tab = (e: KeyboardEvent) => e.key === "Tab" && setTabs(true);
    addEventListener("keydown", tab, true);
    return () => removeEventListener("keydown", tab, true);
  }, []);

  // When it last came out (a wheel event's clock): a wheel gesture begun before it does not put it away.
  const openedAt = useRef(-Infinity);
  // What is typed in goes with the place it is in, and the keyboard with it: the composer's as the sheet
  // comes out, its own or the dock's search as it goes.
  useEffect(
    () =>
      whenStill(() => {
        const on = document.activeElement as HTMLElement | null;
        if (!!on?.closest(".phone-sheet, [data-mobile-capsule]") !== now.current.open) on?.blur();
      }),
    [open],
  );
  useEffect(() => {
    if (!open) return;
    openedAt.current = performance.now();
    const key = (e: KeyboardEvent) => e.key === "Escape" && !e.defaultPrevented && !document.querySelector("[role=dialog][data-open], [role=menu][data-open]") && now.current.setOpen(false);
    addEventListener("keydown", key);
    return () => removeEventListener("keydown", key);
  }, [open]);

  useEffect(() => {
    const sheet = Panel.of(box.current!);
    /** A swipe up from the composer's stack while it is away. A finger, or a mouse (a computer's window as
     *  narrow as a phone's): the mouse brings it from the stack, its box too while that is empty; with words
     *  in it, a drag there chooses them (kumo #149: 上滑 on a computer too). */
    const pulled = (x: number, on: Element, mouse: boolean): Hold | null => {
      // None while a card waits for an answer: the composer is away, the cards scroll (chat.tsx).
      if (document.querySelector(`[${PULL}][data-asking]`)) return null;
      // The composer's box too, while it has nothing to scroll: all of it, as it first is (the
      // user, 2026-11-07); grown past its height, it scrolls its words.
      const words = on.closest("textarea");
      // Nor from what takes a finger's moves itself (a slider, 选择文字's joystick: kumo,
      // 2026-12-08, pushed up it brought the sheet), nor from the bar it is in: one in the foot, below;
      // the home page round its foot takes its own too, and a swipe up on the foot is still the sheet's.
      if ((mouse && words?.value) || (words && words.scrollHeight > words.clientHeight + 1) || on.closest("input, [role=listbox], [role=dialog], [role=menu]") || !now.current.zone(x)) return null;
      // From the composer's stack (and the empty pane's box) alone: not from the conversation,
      // where a finger moving up is reading on (kumo, 2026-11-25: it came up from anywhere).
      const foot = on.closest<HTMLElement>(`[${PULL}]`);
      if (!foot || foot.contains(on.closest(OWN_MOVES))) return null;
      let from = 0, rest = 0, lead = 0;
      return {
        slop: 8,
        is: (dx, dy, ms) => dy < 0 && -dy >= Math.abs(dx) * 1.2 && !(words && ms > HOLD),
        start() {
          from = Math.max(0, sheet.take());
          rest = sheet.rest;
          // Its top goes to the finger, which is as high up as what stands at the foot.
          lead = Math.max(0, foot.offsetHeight - from);
        },
        move(up) {
          const near = 1 - Math.min(1, Math.max(0, up) / CATCH);
          sheet.put(Math.max(0, Math.min(rest, from + up + lead * (1 - near * near))));
        },
        end() {
          // A flick decides by its way; a slow drag by where it was let go: out once half of it is up.
          const v = sheet.speed, out = Math.abs(v) > FLICK ? v > 0 : sheet.out > rest / 2;
          glideSheet(out, () => out && now.current.setOpen(true, x));
        },
      };
    };
    const off = byHand((x, y, on, mouse) => {
      if (!sheet.heads) return pulled(x, on, mouse);
      if (!sheet.box.contains(on) || !inHead(sheet.box, y, now.current.head) || on.closest(`${OWN_MOVES}, input, textarea`)) return null;
      return sizes(sheet, () => now.current.setOpen(false, x));
    });
    // A wheel turned, or a touchpad's two fingers pushed, over the composer's stack: once it has
    // gone a little way in one go, the sheet comes out, as a finger's swipe up brings it. Either
    // way counts (a Mac with natural scrolling off sends a push up as a wheel turned back;
    // nothing else scrolls there). A box with words to scroll keeps them; a pause starts the
    // count again; after it comes out, a wheel still turning by its own momentum does nothing for
    // a while.
    let spun = 0;
    let spunAt = 0;
    let calmTill = 0;
    // Out, two fingers pulled down (or a wheel turned back) over its grip and head put it away, as
    // a finger's swipe down on the dock does (mobilecapsule.tsx; kumo #277); made as tall as the
    // window, they bring it back to its height first. Not the gesture that brought it out, still going
    // by its momentum.
    let turned = { began: -1, down: 0 };
    const headWheel = (e: WheelEvent) => {
      const el = e.target as Element | null;
      if (!el || !sheet.box.contains(el) || e.ctrlKey || wheelBegan() <= openedAt.current) return;
      if (e.clientY - sheet.box.getBoundingClientRect().top > now.current.head || el.closest(OWN_MOVES)) return;
      if (turned.began !== wheelBegan()) turned = { began: wheelBegan(), down: 0 };
      if (turned.down < 0) return; // done, this gesture
      turned.down = Math.max(0, turned.down - fingersUp(e));
      if (turned.down < 40) return;
      turned.down = -1;
      if (full) setPhonePanelMaximized(false);
      else now.current.setOpen(false, e.clientX);
    };
    const wheel = (e: WheelEvent) => {
      if (now.current.open) return headWheel(e);
      if (sheet.heads || e.ctrlKey || !e.deltaY || e.timeStamp < calmTill) return;
      const el = e.target as Element | null;
      if (!el?.closest?.(`[${PULL}]`) || document.querySelector(`[${PULL}][data-asking]`) || !now.current.zone(e.clientX)) return;
      const words = el.closest("textarea");
      if (words && words.scrollTop + words.clientHeight < words.scrollHeight - 1) return;
      if (e.timeStamp - spunAt > 400) spun = 0;
      spunAt = e.timeStamp;
      spun += Math.abs(e.deltaY) * (e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? innerHeight : 1);
      if (spun < 40) return;
      spun = 0;
      calmTill = e.timeStamp + 700;
      now.current.setOpen(true, e.clientX);
    };
    addEventListener("wheel", wheel, { passive: true });
    return () => {
      off();
      removeEventListener("wheel", wheel);
    };
  }, []);

  return (
    <>
      <div ref={box} role="region" aria-label={label} aria-hidden={!open || undefined} inert={tabs && !open} className="panel phone-sheet group/sheet z-40 [-webkit-touch-callout:none]">
        <div className="panel-in relative flex min-h-0 flex-1 flex-col overflow-hidden bg-paper">
          {/* The crown (serverrail.tsx): its ground goes up behind the grip to the sheet's own
              corners, and what the sheet holds lies over its foot as a page of its own. */}
          {crown ? (
            <div ref={waveTint} data-tint-surface="" data-crown="" className="relative shrink-0 pb-4 [background:linear-gradient(90deg,var(--wave-a),var(--wave-deep))]">
              <PhoneDragHandle />
              {crown}
            </div>
          ) : (
            <PhoneDragHandle />
          )}
          <div className={cn("relative min-h-0 flex-1 overflow-hidden", !!crown && "-mt-4 rounded-t-xl bg-paper pt-2")}>{children}</div>
        </div>
      </div>
      {/* What it holds goes on under the dock, fading out over it (kumo, 2026-12-22: it was cut off
          in a line at the dock's top); its scrollers end above it (sheet-foot). */}
      <span ref={veils} aria-hidden className="sheet-veil z-40" />
    </>
  );
}
