// The sidebar on a phone (the user, 2026-11-06): a sheet from the window's foot, half its height,
// over the composer, which stays where it is, covered (it sinks only if taller than the sheet; the
// user, 2026-11-06). Nothing dims: the chat above is seen and scrolls as ever, and a tap on it puts
// the sheet away, as picking a session does. The home bar's Ir, the home's list key or a ⋯ menu
// brings it out, the Ir pressed again puts it away; Esc does too; a swipe up on a composer or the
// home's foot brings it (PULL). A chat bar's Ir goes home (irkey.tsx; kumo, 2026-12-08).
// With no chat open it stays out, the whole window. While searching it stands taller, for the
// keyboard. Its head, the row of its keys (no grip drawn, kumo 2026-11-25), dragged up or down sizes it at
// once, no hold first, from LOW up to the chat's top bar, what it holds scrolling, with no bar; it
// stays so on this device. Let go near its first height, it goes back to that.
import { Maximize2, Minimize2 } from "lucide-react";
import { useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore, type ReactNode, type RefObject } from "react";
import { t } from "./i18n";
import { motion } from "./motion";
import { cn, keep, kept } from "./ui";

/** Where a swipe up brings the sheet: the chat's bottom stack (chat.tsx), the composer in it. */
export const PULL = "data-sheet-pull";
/** What takes a finger's moves itself, never the sheet's: a slider, what draws no scroll
 *  (touch-none), what floats while words or messages are picked (joystick.tsx LAYER). */
const OWN_MOVES = "[role=slider], .touch-none, [data-pick-layer]";
/** Its grip's height, px: none (kumo, 2026-11-25: no grip drawn; its head dragged sizes it). */
export const GRIP = 0;
/** How short it may be made, px. */
const LOW = 200;

const HEAD = 64; // px from the sheet's top where a swipe down or a hold may begin: the grip and the head
const KEPT = "sheetH."; // + its name: how tall the user left it, a share of the window
const KEPT_MAX = "sheetMax.phone"; // whether mobile bottom panels are expanded full-page
let phoneMaximized = kept(KEPT_MAX) === "1";
const maxSubs = new Set<() => void>();
const subscribePhoneMax = (f: () => void) => (maxSubs.add(f), () => void maxSubs.delete(f));
export const getPhonePanelMaximized = () => phoneMaximized;
/** Shared full-page expanded state for every mobile bottom panel (Sheet & FileWindow). */
export function usePhonePanelMaximized(): boolean {
  return useSyncExternalStore(subscribePhoneMax, getPhonePanelMaximized, () => false);
}
/** Expands or restores every mobile bottom panel together, persisted on this device. */
export function setPhonePanelMaximized(on: boolean) {
  if (phoneMaximized === on) return;
  phoneMaximized = on;
  keep(KEPT_MAX, on ? "1" : null);
  maxSubs.forEach((f) => f());
}
/** Reset module-level maximized state (for tests). */
export function resetPhonePanelMaximized() {
  phoneMaximized = false;
  keep(KEPT_MAX, null);
  maxSubs.forEach((f) => f());
}
// The sheets sized as one, by name: the sessions' and the 终端 panel share a height (the user,
// 2026-11-07). Each told as one of them is let go.
const told = new Map<string, Set<(g: number) => void>>();
const SNAP = 28; // px from its first height (or the window's top) where, let go, it goes there
// From the conversation: the finger goes DEAD px up before the sheet moves, then the sheet follows
// at RESIST of its pace; let go, it comes out once OPEN of it is out (and the finger went MIN px past
// DEAD at least), or FLICK of it on a quick flick up. A long press first is choosing words: not a swipe.
const LOG = { DEAD: 32, RESIST: 0.7, OPEN: 0.4, FLICK: 0.22, MIN: 160, SPEED: 0.8, HOLD: 400 };
const SETTLED = 120; // ms its height is still before the chat is told it
/** Its first height, but the one as tall as what it holds. Unified with --phone-panel-h so
 *  Sheet (Sessions/Inbox/Search) and PHONE FileWindow (Usage/Terminal/Files) keep one steady top edge. */
const FIRST = { half: "max(320px, 65dvh)", tall: "85dvh", full: "100dvh" } as const;
const firstPx = { half: () => Math.max(320, innerHeight * 0.65), tall: () => innerHeight * 0.85, full: () => innerHeight };
const minPhonePx = () => Math.max(320, innerHeight * 0.5);

/** Syncs a committed phone panel height ratio (0 = default 65dvh) across Sheet and --phone-panel-h. */
export function commitPhonePanelHeight(ratio: number) {
  told.get("phone")?.forEach((f) => f(ratio));
  keep(KEPT + "phone", ratio ? String(ratio) : null);
  if (typeof document !== "undefined") {
    const val = ratio ? `max(50dvh, ${ratio * 100}dvh)` : FIRST.half;
    document.documentElement.style.setProperty("--phone-panel-h", val);
  }
}

/** Shared top ceiling (px) for every draggable mobile bottom panel (.phone-sheet and .win). */
function phonePanelRoof(el?: HTMLElement | null): number {
  const bar = document.querySelector("main header")?.getBoundingClientRect().bottom ?? 0;
  let cap = innerHeight - bar;
  if (el) {
    const cssMax = Number.parseFloat(getComputedStyle(el).maxHeight);
    if (Number.isFinite(cssMax) && cssMax > 0) cap = Math.min(cap, cssMax);
  }
  return Math.max(minPhonePx(), cap);
}

/** Enters GPU-composited resize mode on any mobile bottom panel (.phone-sheet or .win). */
function beginPhonePanelSizing(el: HTMLElement, most: number, fromH: number) {
  el.setAttribute("data-sizing", "");
  el.style.setProperty("transition", "none", "important");
  el.style.willChange = "transform";
  el.style.height = `${most}px`;
  el.style.maxHeight = `${most}px`;
  el.style.transform = `translate3d(0, ${most - fromH}px, 0)`;
}

/** Leaves GPU-composited resize mode cleanly without ever replaying .g-unfold / .g-sheet
 *  bottom slide-up transitions: resets styles while transition:none !important is still active,
 *  forces a synchronous style/layout flush, and only then re-enables transitions. */
function finishPhonePanelSizing(el: HTMLElement, reset: () => void) {
  el.style.setProperty("transition", "none", "important");
  reset();
  el.style.willChange = "";
  void el.offsetHeight;
  getComputedStyle(el).transform;
  el.removeAttribute("data-sizing");
  el.style.removeProperty("transition");
}

const WIN_DRAG_HEAD = 76; // top drag-resize zone on PHONE FileWindow (28px handle + 48px header)

/** Centered pill drag handle along the top of every mobile bottom panel (Sheet & FileWindow).
 *  Uses inline [touch-action:none] (not .touch-none) so vertical drag works smoothly without
 *  triggering browser pull-to-refresh or OWN_MOVES exclusion. Optional onExpand puts a compact
 *  expand button at the right end of the handle strip. */
export function PhoneDragHandle({ onExpand }: { onExpand?: () => void }) {
  return (
    <div
      data-phone-handle=""
      className="relative flex h-7 shrink-0 cursor-grab items-center justify-center [touch-action:none] select-none active:cursor-grabbing"
    >
      <span aria-hidden className="h-1.5 w-11 rounded-full bg-[linear-gradient(90deg,var(--wave-a),var(--wave-deep))] opacity-75 transition-[opacity,transform] duration-(--dur-1) group-data-[sizing]/sheet:scale-x-115 group-data-[sizing]/sheet:opacity-100 group-data-[sizing]/win:scale-x-115 group-data-[sizing]/win:opacity-100" />
      {onExpand && (
        <button
          type="button"
          data-phone-max="expand"
          aria-label={t("panel.expand")}
          onClick={(e) => {
            e.stopPropagation();
            onExpand();
          }}
          className="g-press absolute top-1/2 right-1.5 grid size-7 -translate-y-1/2 cursor-pointer place-items-center rounded-md text-ink-3 hover:g-picked hover:text-ink"
        >
          <Maximize2 size={14} strokeWidth={2} aria-hidden />
        </button>
      )}
    </div>
  );
}

/** Compact restore button tucked into the top-right corner of a maximized mobile panel so the
 *  panel sits flush against the top edge without a drag handle bar. */
export function PhoneRestoreKey({ onRestore, className }: { onRestore: () => void; className?: string }) {
  return (
    <button
      type="button"
      data-phone-max="restore"
      aria-label={t("panel.restore")}
      onClick={(e) => {
        e.stopPropagation();
        onRestore();
      }}
      className={cn(
        "g-press grid size-7 shrink-0 cursor-pointer place-items-center rounded-md text-ink-3 hover:g-picked hover:text-ink",
        className,
      )}
    >
      <Minimize2 size={14} strokeWidth={2} aria-hidden />
    </button>
  );
}

/** Attaches 1:1 GPU-composited vertical drag-resizing along the top handle/bar of any PHONE
 *  FileWindow (.win). During the drag, height is expanded once to the max roof and only GPU
 *  `translate3d` updates per animation frame (zero layout reflow, zero :root style recalc, zero
 *  React re-renders); final height is committed once on release to sync every panel. */
export function usePhonePanelDrag(popupRef: RefObject<HTMLDivElement | null>, enabled: boolean) {
  useEffect(() => {
    if (!enabled) return;
    let from: { x: number; y: number; h: number } | null = null;
    let mine = false;
    let tall = 0;
    let most = 0;
    let floor = 0;
    let first = 0;
    let pressed = false;
    let raf = 0;

    const roof = (el?: HTMLElement | null) => phonePanelRoof(el);
    const noSelect = (on: boolean) => {
      const s = document.documentElement.style;
      s.userSelect = on ? "none" : "";
      s.setProperty("-webkit-user-select", on ? "none" : "");
    };
    const noClick = (e: MouseEvent) => (e.stopPropagation(), e.preventDefault());
    const swallowClick = (ms: number) => {
      addEventListener("click", noClick, { capture: true, once: true });
      setTimeout(() => removeEventListener("click", noClick, true), ms);
    };

    const paint = () => {
      raf = 0;
      const popup = popupRef.current;
      if (popup && mine) popup.style.transform = `translate3d(0, ${most - tall}px, 0)`;
    };

    const begin = (x: number, y: number, el: Element | null) => {
      const popup = popupRef.current;
      if (!popup || popup.hidden || popup.hasAttribute("data-closed") || popup.hasAttribute("data-ending-style")) return;
      if (!el?.closest || !popup.contains(el)) return;
      const box = popup.getBoundingClientRect();
      if (y - box.top > WIN_DRAG_HEAD) return;
      if (el.closest(`${OWN_MOVES}, input, textarea, [data-window-close], [data-phone-max]`)) return;
      from = { x, y, h: popup.offsetHeight || firstPx.half() };
      mine = false;
      first = firstPx.half();
    };

    const step = (x: number, y: number) => {
      if (!from) return false;
      const dy = y - from.y;
      if (!mine) {
        const dx = Math.abs(x - from.x);
        if (Math.max(Math.abs(dy), dx) < 6) return false;
        if (dx > Math.abs(dy)) {
          from = null;
          return false;
        }
        const popup = popupRef.current;
        if (!popup) return false;
        mine = true;
        most = roof(popup);
        floor = Math.min(most, minPhonePx());
        noSelect(true);
        getSelection()?.removeAllRanges();
        beginPhonePanelSizing(popup, most, from.h);
      }
      tall = Math.max(floor, Math.min(most, from.h - dy));
      if (tall >= most - SNAP) tall = most;
      if (!raf) raf = requestAnimationFrame(paint);
      return true;
    };

    const end = () => {
      if (raf) {
        cancelAnimationFrame(raf);
        raf = 0;
      }
      if (from && mine) {
        const popup = popupRef.current;
        const g = Math.abs(tall - first) <= SNAP ? 0 : tall / innerHeight;
        commitPhonePanelHeight(g);
        if (popup) {
          finishPhonePanelSizing(popup, () => {
            popup.style.height = "";
            popup.style.maxHeight = "";
            popup.style.transform = "";
          });
        }
        noSelect(false);
        swallowClick(500);
      }
      from = null;
      mine = false;
    };

    const start = (e: TouchEvent) => {
      const p = e.touches[0];
      if (e.touches.length !== 1 || !p) return;
      begin(p.clientX, p.clientY, e.target as Element | null);
    };
    const move = (e: TouchEvent) => {
      const p = e.touches[0];
      if (p && step(p.clientX, p.clientY) && e.cancelable) e.preventDefault();
    };
    const mdown = (e: PointerEvent) => {
      if (e.pointerType !== "mouse" || e.button !== 0) return;
      begin(e.clientX, e.clientY, e.target as Element | null);
      pressed = !!from;
    };
    const mmove = (e: PointerEvent) => {
      if (!pressed) return;
      if (step(e.clientX, e.clientY)) {
        e.preventDefault();
        getSelection()?.removeAllRanges();
        noSelect(true);
      } else if (!from) pressed = false;
    };
    const mup = () => {
      if (!pressed) return;
      pressed = false;
      noSelect(false);
      end();
    };

    addEventListener("touchstart", start, { passive: true });
    addEventListener("touchmove", move, { passive: false });
    addEventListener("touchend", end);
    addEventListener("touchcancel", end);
    addEventListener("pointerdown", mdown);
    addEventListener("pointermove", mmove);
    addEventListener("pointerup", mup);
    addEventListener("pointercancel", mup);
    return () => {
      if (raf) cancelAnimationFrame(raf);
      removeEventListener("touchstart", start);
      removeEventListener("touchmove", move);
      removeEventListener("touchend", end);
      removeEventListener("touchcancel", end);
      removeEventListener("pointerdown", mdown);
      removeEventListener("pointermove", mmove);
      removeEventListener("pointerup", mup);
      removeEventListener("pointercancel", mup);
      removeEventListener("click", noClick, true);
      const popup = popupRef.current;
      if (popup) {
        popup.removeAttribute("data-sizing");
        popup.style.height = "";
        popup.style.maxHeight = "";
        popup.style.transform = "";
        popup.style.willChange = "";
        popup.style.removeProperty("transition");
      }
      noSelect(false);
    };
  }, [popupRef, enabled]);
}

/** Whether a swipe up from x brings the foot's sheet: it began in the window's left quarter. */
export const atLeft = (x: number) => x < innerWidth / 4;

/** size: half the window, most of it, all of it (no chat open: not to be sized), or as tall as what
 *  it holds; made taller or shorter, as the user left it, kept by name. raised: at least most of
 *  the window (searching, for the keyboard). from: where across the window a swipe up may begin to
 *  bring it, told to setOpen as it comes out; onPull: told as a swipe up begins to bring it, where. head: px from its top that are its head, where a swipe
 *  down or a hold may begin, if not HEAD (its grip and the tabs' line, pager.tsx). */
export function Sheet({ open, setOpen, size: want, raised, name, head = 0, from: zone, onPull, label, onHeight, children }: { open: boolean; setOpen: (o: boolean, x?: number) => void; onPull?: (x: number) => void; size: "half" | "tall" | "full" | "fit"; raised?: boolean; name: string; head?: number; from: (x: number) => boolean; label: string; onHeight: (h: number) => void; children: ReactNode }) {
  const panel = useRef<HTMLDivElement>(null);
  const body = useRef<HTMLDivElement>(null);
  // Going down, it keeps its size till it is down: a chat picked from the whole window's sheet put
  // it away shrinking to half as it went, a second motion over the first (the user, 2026-11-08).
  const [size, setSize] = useState(want);
  if (open && size !== want) setSize(want);
  useEffect(() => {
    if (open || size === want) return;
    const t = setTimeout(() => setSize(want), motion.dur(3) + 40);
    return () => clearTimeout(t);
  }, [open, want, size]);
  // While a finger drags it: how far it is out, 0..1; null when it is not dragged.
  const [drag, setDrag] = useState<number | null>(null);
  // As tall as it was left, a share of the window (0: its first height), and its px while sized.
  const [grown, setGrown] = useState(() => Math.min(1, Number(kept(KEPT + name)) || 0));
  const skipGlide = useRef(false);
  useEffect(() => {
    const onSync = (g: number) => {
      skipGlide.current = true;
      setGrown(g);
    };
    const all = told.get(name) ?? new Set();
    told.set(name, all);
    all.add(onSync);
    return () => void all.delete(onSync);
  }, [name]);
  // Left taller than the chat's top bar allows (up to the window's top, before 2026-11-25): as
  // tall as it may be, as it comes out.
  useEffect(() => {
    if (!open || !grown) return;
    const bar = document.querySelector("main header")?.getBoundingClientRect().bottom ?? 0;
    const most = (innerHeight - bar) / innerHeight;
    if (grown > most + 0.001) setGrown(most);
  }, [open, grown]);
  const phoneMax = usePhonePanelMaximized();
  const maximized = name === "phone" && size !== "full" && phoneMax;
  const now = useRef({ open, setOpen, zone, size, name, head, onPull, maximized });
  now.current = { open, setOpen, zone, size, name, head, onPull, maximized };

  // Its height, for the chat to keep its newest above it: once it is still, not each frame of it
  // growing or of the keyboard moving the window's foot, each a redraw of the whole page.
  useEffect(() => {
    const el = panel.current;
    if (!el) return;
    let timer = 0;
    const ro = new ResizeObserver(() => {
      if (el.hasAttribute("data-sizing")) return;
      clearTimeout(timer);
      timer = window.setTimeout(() => onHeight(el.offsetHeight), SETTLED);
    });
    ro.observe(el);
    onHeight(el.offsetHeight);
    return () => (ro.disconnect(), clearTimeout(timer));
  }, []);

  // Made another size out (searching, let go taller), its top glides there by a move alone, not by
  // its height (docs/动画.md: a popup's box is not animated): taller, it is that tall at once, put
  // down by the difference and slid up; shorter, it slides down as tall as it was, and is made
  // shorter once it is there, out of sight under the window's foot. Not as the keyboard changes
  // what dvh is: that would start it again each frame.
  const sizeIs = `${size} ${name === "phone" ? false : !!raised} ${grown} ${maximized}`;
  const [sized, setSized] = useState(sizeIs);
  const glideFrom = useRef<number | null>(null);
  if (sizeIs !== sized) {
    setSized(sizeIs);
    if (skipGlide.current) {
      skipGlide.current = false;
      glideFrom.current = null;
    } else {
      // Where its top is seen now, as px above the window's foot (a glide under way, from there).
      const box = open ? panel.current?.getBoundingClientRect() : undefined;
      glideFrom.current = box ? innerHeight - box.top : null;
    }
  }
  useLayoutEffect(() => {
    const el = panel.current;
    const from = glideFrom.current;
    glideFrom.current = null;
    if (!el || from === null) return;
    // Kept as tall as it was by min-height, not its height, which is React's (style prop).
    const settle = () => {
      el.style.transition = "none";
      el.style.minHeight = "";
      el.style.translate = "";
      void el.offsetHeight;
      el.style.transition = "";
    };
    settle();
    const d = el.offsetHeight - from;
    if (Math.abs(d) < 1) return;
    el.style.transition = "none";
    if (d < 0) el.style.minHeight = `${from}px`;
    el.style.translate = `0 ${Math.max(0, d)}px`;
    void el.offsetHeight;
    el.style.transition = "";
    el.style.translate = `0 ${Math.max(0, -d)}px`;
    const done = (e: TransitionEvent) => e.target === el && e.propertyName === "translate" && settle();
    el.addEventListener("transitionend", done);
    return () => (el.removeEventListener("transitionend", done), settle());
  }, [sized]);

  useEffect(() => {
    if (!open) return;
    // Out, the keyboard goes: the composer it was for is put away.
    if (document.activeElement instanceof HTMLElement && !panel.current?.contains(document.activeElement)) document.activeElement.blur();
    const key = (e: KeyboardEvent) => e.key === "Escape" && !e.defaultPrevented && !document.querySelector("[role=dialog][data-open], [role=menu][data-open]") && setOpen(false);
    addEventListener("keydown", key);
    return () => removeEventListener("keydown", key);
  }, [open]);

  // A vertical swipe: up from the composer while shut (its box too while it has nothing to scroll), or
  // from the conversation resting at its newest; down from the grip or the head while out. Undecided
  // till it has moved 8px; then it is the sheet's only if it went more down or up than across, and a
  // way it may go. Held still there first, the finger sizes it instead, up or down.
  useEffect(() => {
    let from: { x: number; y: number; t: number; open: boolean; h: number; log: boolean; box: boolean } | null = null;
    let mine = false;
    let held = false; // the finger sizes it
    let at = 0;
    let tall = 0; // its height as sized, px
    let most = 0;
    let floor = 0;
    let first = 0; // its first height, px: let go near it, it goes back to it
    let travel = 0; // from the conversation: px the finger went up past LOG.DEAD
    let last = { y: 0, t: 0, v: 0 };
    let raf = 0;
    const paintSize = () => {
      raf = 0;
      const el = panel.current;
      if (el && held && mine) el.style.transform = `translate3d(0, ${most - tall}px, 0)`;
    };
    const height = () => panel.current?.offsetHeight || innerHeight / 2;
    // How tall it may be made: up to the chat's top bar's lower edge (none: the window's top).
    const roof = () => innerHeight - (document.querySelector("main header")?.getBoundingClientRect().bottom ?? 0);
    // As tall as what it holds: its grip, its foot and what is in its body.
    const fits = () => {
      const el = panel.current;
      const b = body.current;
      return el && b ? el.offsetHeight - b.clientHeight + ((b.firstElementChild as HTMLElement | null)?.offsetHeight ?? 0) : 0;
    };
    const noSelect = (on: boolean) => {
      const s = document.documentElement.style;
      s.userSelect = on ? "none" : "";
      s.setProperty("-webkit-user-select", on ? "none" : "");
    };
    const noClick = (e: MouseEvent) => (e.stopPropagation(), e.preventDefault());
    const swallowClick = (ms: number) => {
      addEventListener("click", noClick, { capture: true, once: true });
      setTimeout(() => removeEventListener("click", noClick, true), ms);
    };
    // A finger, or a mouse (a computer's window as narrow as a phone's): the mouse only drags the
    // head of a sheet that is out, not a swipe up to bring one.
    const begin = (x: number, y: number, t: number, el: Element | null, mouse: boolean) => {
      if (!el?.closest) return;
      // Shut, a swipe up brings it (the composer, its box, the conversation at rest at its newest);
      // out, its head dragged up or down sizes it at once, no hold first; put away by a press
      // outside it or the Ir again (kumo, 2026-11-25: 取消上滑 was how it goes away, not no swipe).
      const { open } = now.current;
      if (!open) {
        // None while a card waits for an answer: the composer is away, the cards scroll (chat.tsx).
        if (document.querySelector(`[${PULL}][data-asking]`)) return;
        // The composer's box too, while it has nothing to scroll: all of it, as it first is (the
        // user, 2026-11-07); grown past its height, it scrolls its words.
        const box = el.closest("textarea");
        // Nor from what takes a finger's moves itself (a slider, 选择文字's joystick: kumo,
        // 2026-12-08, pushed up it brought the sheet), nor from the bar it is in.
        if (mouse || (box && box.scrollHeight > box.clientHeight + 1) || el.closest(`input, [role=listbox], [role=dialog], [role=menu], ${OWN_MOVES}`) || !now.current.zone(x)) return;
        // From the composer's stack (and the empty pane's box) alone: not from the conversation,
        // where a finger moving up is reading on (kumo, 2026-11-25: it came up from anywhere).
        if (!el.closest(`[${PULL}]`)) return;
        from = { x, y, t, open, h: height(), log: false, box: !!box };
        mine = false;
        held = false;
        last = { y, t, v: 0 };
        return;
      }
      const box = panel.current?.getBoundingClientRect();
      if (!box || !panel.current!.contains(el) || y - box.top > (now.current.head || HEAD) || el.closest(`${OWN_MOVES}, input, textarea, [data-phone-max]`)) return;
      if (now.current.size === "full" || now.current.maximized) return;
      from = { x, y, t, open, h: height(), log: false, box: false };
      mine = false;
      held = true;
      last = { y, t, v: 0 };
      const { size } = now.current;
      first = size === "fit" ? fits() : firstPx[size]();
    };
    const start = (e: TouchEvent) => {
      const p = e.touches[0];
      if (e.touches.length !== 1 || !p) return;
      begin(p.clientX, p.clientY, e.timeStamp, e.target as Element | null, false);
    };
    // Whether it went the sheet's way: then the event is its own (no scroll, no words chosen).
    const step = (x: number, y: number, t: number) => {
      if (!from) return false;
      const dy = y - from.y;
      if (held) {
        // Up or down: GPU-only translate3d sizing (zero layout reflow or React re-renders per frame).
        if (!mine) {
          const dx = Math.abs(x - from.x);
          if (Math.max(Math.abs(dy), dx) < 6) return false;
          if (dx > Math.abs(dy)) {
            from = null;
            return false;
          }
          const el = panel.current;
          if (!el) return false;
          mine = true;
          most = now.current.name === "phone" ? phonePanelRoof(el) : Math.max(LOW, roof());
          floor = now.current.name === "phone" ? Math.min(most, minPhonePx()) : Math.min(LOW, first);
          noSelect(true);
          getSelection()?.removeAllRanges();
          beginPhonePanelSizing(el, most, from.h);
        }
        tall = Math.max(floor, Math.min(most, from.h - dy));
        if (tall >= most - SNAP) tall = most;
        if (!raf) raf = requestAnimationFrame(paintSize);
        return true;
      }
      if (!mine) {
        const dx = Math.abs(x - from.x);
        if ((from.log || from.box) && t - from.t > LOG.HOLD) {
          from = null;
          return false;
        }
        if (Math.max(Math.abs(dy), dx) < 8) return false;
          if (Math.abs(dy) < dx * (from.log ? 1.5 : 1.2) || (from.open ? dy < 0 : dy > 0)) {
          from = null;
          return false;
        }
        mine = true;
        // Coming out: what it will show, told before it is seen.
        if (!from.open) now.current.onPull?.(from.x);
      }
      if (from.log) {
        travel = Math.max(0, -dy - LOG.DEAD);
        at = Math.min(1, (travel * LOG.RESIST) / from.h);
      } else at = Math.min(1, Math.max(0, (from.open ? from.h - dy : -dy) / from.h));
      last = { y, t, v: (y - last.y) / Math.max(1, t - last.t) };
      setDrag(at);
      return true;
    };
    const move = (e: TouchEvent) => {
      const p = e.touches[0];
      if (p && step(p.clientX, p.clientY, e.timeStamp) && e.cancelable) e.preventDefault();
    };
    const end = () => {
      if (raf) {
        cancelAnimationFrame(raf);
        raf = 0;
      }
      if (from && held) {
        // Let go near its first height it goes back to it, near the window's top up to it; else
        // it stays as tall as it was made, on this device.
        const el = panel.current;
        if (mine) {
          const g = Math.abs(tall - first) <= SNAP ? 0 : tall / innerHeight;
          skipGlide.current = true;
          if (now.current.name === "phone") {
            commitPhonePanelHeight(g);
          } else {
            told.get(now.current.name)?.forEach((f) => f(g));
            keep(KEPT + now.current.name, g ? String(g) : null);
          }
          if (el) {
            finishPhonePanelSizing(el, () => {
              el.style.maxHeight = "";
              el.style.height = g ? `max(50dvh, ${g * 100}dvh)` : now.current.size === "fit" ? "" : FIRST[now.current.size];
              el.style.transform = "translateY(calc(0% + 0px))";
            });
          }
        }
        noSelect(false);
        // No tap where it was held and moved; held on a key and let go where it was, the key's.
        if (mine) swallowClick(500);
      } else if (from && mine) {
        // A flick decides by its way; a slow drag by where it was let go: put away once a quarter of
        // it went down.
        const out = from.log
          ? travel >= LOG.MIN && (at >= LOG.OPEN || (at >= LOG.FLICK && last.v < -LOG.SPEED))
          : Math.abs(last.v) > 0.4
            ? last.v < 0
            : at > (from.open ? 0.75 : 0.5);
        now.current.setOpen(out, from.x);
        setDrag(null);
      }
      from = null;
      mine = false;
      held = false;
    };
    // Held on its head: no menu of the page's own; it is the hold if the timer has not been yet.
    const menu = (e: Event) => {
      if (from?.open) e.preventDefault();
    };
    // The mouse: no words chosen while it drags, and no click where it is let go.
    let pressed = false;
    const mdown = (e: PointerEvent) => {
      if (e.pointerType !== "mouse" || e.button !== 0) return;
      begin(e.clientX, e.clientY, e.timeStamp, e.target as Element | null, true);
      pressed = !!from;
    };
    const mmove = (e: PointerEvent) => {
      if (!pressed) return;
      if (step(e.clientX, e.clientY, e.timeStamp)) {
        e.preventDefault();
        getSelection()?.removeAllRanges();
        noSelect(true);
      } else if (!from) pressed = false;
    };
    const mup = () => {
      if (!pressed) return;
      pressed = false;
      if (mine && !held) swallowClick(0);
      noSelect(false);
      end();
    };
    addEventListener("touchstart", start, { passive: true });
    addEventListener("touchmove", move, { passive: false });
    addEventListener("touchend", end);
    addEventListener("touchcancel", end);
    addEventListener("contextmenu", menu);
    addEventListener("pointerdown", mdown);
    addEventListener("pointermove", mmove);
    addEventListener("pointerup", mup);
    addEventListener("pointercancel", mup);
    return () => {
      if (raf) cancelAnimationFrame(raf);
      removeEventListener("touchstart", start);
      removeEventListener("touchmove", move);
      removeEventListener("touchend", end);
      removeEventListener("touchcancel", end);
      removeEventListener("contextmenu", menu);
      removeEventListener("pointerdown", mdown);
      removeEventListener("pointermove", mmove);
      removeEventListener("pointerup", mup);
      removeEventListener("pointercancel", mup);
      removeEventListener("click", noClick, true);
      noSelect(false);
    };
  }, []);

  const out = drag ?? (open ? 1 : 0);
  // As tall as it was left (at least half-screen on the main phone sheet), else its first height;
  // keep one steady height across Sessions / Inbox / Search / Settings / Usage / Terminal / Files.
  const left = grown ? `max(50dvh, ${grown * 100}dvh)` : size === "fit" ? undefined : FIRST[size];
  const height = size === "full" || maximized ? FIRST.full : name === "phone" ? left : raised ? `max(${FIRST.tall}, ${left ?? "0px"})` : left;
  useLayoutEffect(() => {
    if (name !== "phone" || typeof document === "undefined") return;
    document.documentElement.style.setProperty("--phone-panel-h", left ?? FIRST.half);
  }, [name, left]);
  const fixed = size !== "fit" || grown > 0 || maximized;
  return (
    <div
      ref={panel}
      role="region"
      aria-label={label}
      data-maximized={maximized || undefined}
      inert={!open && drag === null}
      className={cn(
        "phone-sheet g-sheet group/sheet fixed z-40 flex flex-col overflow-hidden bg-paper pb-(--phone-stage-foot) [-webkit-touch-callout:none]",
        // Up to the window's top: under the status bar, its corners square and top hairline dropped.
        (size === "full" || maximized || grown >= 0.99) && "rounded-t-none border-t-0 pt-[env(safe-area-inset-top)]",
        drag !== null && "[transition:none]",
      )}
      // Shut, past its own height.
      style={{ transform: `translateY(calc(${(1 - out) * 100}% + ${(1 - out) * 20}px))`, height }}
    >
      {name === "phone" && size !== "full" && !maximized && <PhoneDragHandle onExpand={() => setPhonePanelMaximized(true)} />}
      {/* What it holds scrolls, with no bar; as tall as it, the one sized to fit. */}
      <div ref={body} className={cn("relative min-h-0", fixed && "flex-1", size === "fit" && "no-bar overflow-y-auto overscroll-contain")}>
        {children}
        {maximized && (
          <PhoneRestoreKey
            onRestore={() => setPhonePanelMaximized(false)}
            className="absolute top-1.5 right-2 z-20 bg-paper/85 backdrop-blur-sm"
          />
        )}
      </div>
    </div>
  );
}
