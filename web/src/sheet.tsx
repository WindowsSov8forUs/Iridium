// The sidebar on a phone (the user, 2026-11-06): a sheet from the window's foot, half its height,
// over the composer, which stays where it is, covered (it sinks only if taller than the sheet; the
// user, 2026-11-06). Nothing dims: the chat above is seen and scrolls as ever, and a tap on it puts
// the sheet away, as picking a session does. The home bar's Ir, the home's list key or a ⋯ menu
// brings it out, the Ir pressed again puts it away; Esc does too; a swipe up on a composer or the
// home's foot brings it (PULL), on a computer a mouse dragged up there (in the box only while it is
// empty) or a wheel or a touchpad's two fingers pushed up over it (kumo #149, #151). A chat bar's Ir goes home (irkey.tsx; kumo, 2026-12-08).
// With no chat open it stays out, the whole window. While searching it stands taller, for the
// keyboard. Dragging its grip or the row below it up or down sizes it at
// once, no hold first, from LOW up to the chat's top bar, what it holds scrolling, with no bar; it
// stays so on this device. Let go near its first height, it goes back to that; dragged DISMISS px
// past its floor (not while full-page) and let go, it closes without saving that height.
import { waveTint } from "./wavehue";
import { useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore, type ReactNode, type RefObject } from "react";
import { t } from "./i18n";
import { motion } from "./motion";
import { cn, keep, kept } from "./ui";
import { fingersUp, wheelBegan } from "./wheelway";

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
const DISMISS = 36; // px dragged below its floor where, let go, it goes away
// A long press first is choosing words: not a swipe.
const HOLD = 400;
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

type HeldScroll = { node: HTMLElement; top: number; prevPad: string };
const sizingScrolls = new WeakMap<HTMLElement, HeldScroll[]>();

/** Enters GPU-composited resize mode on any mobile bottom panel (.phone-sheet or .win).
 *  Pads any scrolled descendant by the temporary height expansion so expanding to `most`
 *  never clamps scrollTop upward (jumping the list) before the user moves. */
function beginPhonePanelSizing(el: HTMLElement, most: number, fromH: number, initialH = fromH) {
  const extra = Math.max(0, most - fromH);
  const held: HeldScroll[] = [];
  if (extra > 0) {
    for (const node of el.querySelectorAll<HTMLElement>("*")) {
      if (node.scrollTop <= 0) continue;
      const basePad = Number.parseFloat(getComputedStyle(node).paddingBottom) || 0;
      held.push({ node, top: node.scrollTop, prevPad: node.style.paddingBottom });
      node.style.paddingBottom = `${basePad + extra}px`;
    }
  }
  if (held.length) sizingScrolls.set(el, held);
  else sizingScrolls.delete(el);
  el.setAttribute("data-sizing", "");
  el.style.setProperty("transition", "none", "important");
  el.style.willChange = "transform";
  el.style.height = `${most}px`;
  el.style.maxHeight = `${most}px`;
  el.style.transform = `translate3d(0, ${most - initialH}px, 0)`;
  for (const s of held) s.node.scrollTop = s.top;
}

function restoreSizingScrolls(el: HTMLElement) {
  const held = sizingScrolls.get(el);
  if (!held) return;
  sizingScrolls.delete(el);
  for (const s of held) {
    s.node.style.paddingBottom = s.prevPad;
    s.node.scrollTop = s.top;
  }
}

/** Leaves GPU-composited resize mode cleanly without ever replaying .g-unfold / .g-sheet
 *  bottom slide-up transitions: resets styles while transition:none !important is still active,
 *  forces a synchronous style/layout flush, and only then re-enables transitions. */
function finishPhonePanelSizing(el: HTMLElement, reset: () => void) {
  el.style.setProperty("transition", "none", "important");
  reset();
  restoreSizingScrolls(el);
  el.style.willChange = "";
  void el.offsetHeight;
  getComputedStyle(el).transform;
  el.removeAttribute("data-sizing");
  el.style.removeProperty("transition");
}

const WIN_DRAG_HEAD = 76; // 28px handle + 48px header
/** The grip of a phone's bottom panel: double-tapped (or a double click), the panel goes as tall
 *  as the window, and back to its height; it stays there as tall, under the status bar (kumo #280). */
export function PhoneDragHandle() {
  const lastTap = useRef<number | null>(null);
  const max = usePhonePanelMaximized();
  const flip = () => setPhonePanelMaximized(!getPhonePanelMaximized());
  return (
    <button
      type="button"
      ref={waveTint}
      data-phone-handle=""
      aria-label={t(max ? "panel.restore" : "panel.expand")}
      onClick={(e) => {
        // Keyboard activation is a single click. Touch browsers may send two
        // separate clicks without a dblclick, even with touch-action disabled.
        if (e.detail === 0) return flip();
        if (lastTap.current !== null && e.timeStamp - lastTap.current <= 350) {
          lastTap.current = null;
          flip();
        } else lastTap.current = e.timeStamp;
      }}
      className="relative flex h-7 w-full shrink-0 cursor-grab items-center justify-center overflow-hidden [touch-action:none] select-none active:cursor-grabbing"
    >
      <span aria-hidden className="g-tint-grad-x h-1.5 w-11 rounded-full opacity-75 transition-[opacity,transform] duration-(--dur-1) group-data-[sizing]/sheet:scale-x-115 group-data-[sizing]/sheet:opacity-100 group-data-[sizing]/win:scale-x-115 group-data-[sizing]/win:opacity-100" />
    </button>
  );
}

let selectingOff = false;
function noSelect(on: boolean) {
  if (selectingOff === on) return;
  selectingOff = on;
  const s = document.documentElement.style;
  s.userSelect = on ? "none" : "";
  s.setProperty("-webkit-user-select", on ? "none" : "");
}
const noClick = (e: MouseEvent) => (e.stopPropagation(), e.preventDefault());
function swallowClick(ms: number) {
  addEventListener("click", noClick, { capture: true, once: true });
  setTimeout(() => removeEventListener("click", noClick, true), ms);
}

type PanelResizeOpts = {
  getEl: () => HTMLElement | null;
  canStart?: () => boolean;
  headPx: () => number;
  ignoreSelector: string;
  firstHeight: () => number;
  initialHeight: (node: HTMLElement, first: number) => number;
  isMaximized: () => boolean;
  bounds: (node: HTMLElement, first: number, fromH: number, maxed: boolean) => { most: number; floor: number };
  maxedHeight?: string;
  restHeight?: (g: number) => string;
  restTransform?: string;
  onCommit: (g: number, wasMaxed: boolean) => void;
  onDismiss?: (x: number, node: HTMLElement | null, topOffset: number) => void;
  canDismiss?: () => boolean;
  resetOnDestroy?: boolean;
};

/** Shared 1:1 GPU-composited vertical grip resize lifecycle for Sheet and phone FileWindow. */
function attachPanelResize(opts: PanelResizeOpts): { active: () => boolean; destroy: () => void } {
  let from: { x: number; y: number; h: number } | null = null;
  let mine = false;
  let tall = 0;
  let sunk = 0; // px dragged below floor (non-maximized, dismiss-capable panels)
  let prevHeight = "";
  let most = 0;
  let floor = 0;
  let first = 0;
  let maxed = false; // as tall as the window as it was taken (kumo #280): let go near the top, it stays so
  let pressed = false;
  let raf = 0;

  const canDismiss = () => !!opts.onDismiss && (opts.canDismiss ? opts.canDismiss() : true);
  const restTransform = opts.restTransform ?? "";

  const paint = () => {
    raf = 0;
    const node = opts.getEl();
    if (node && mine) node.style.transform = `translate3d(0, ${most - tall + sunk}px, 0)`;
  };

  const begin = (x: number, y: number, el: Element | null) => {
    const node = opts.getEl();
    if (!node || node.hidden || node.hasAttribute("data-closed") || node.hasAttribute("data-ending-style")) return;
    if (opts.canStart && !opts.canStart()) return;
    if (!el?.closest || !node.contains(el)) return;
    // From its grip down (as tall as the window, the grip is under the status bar).
    const box = node.getBoundingClientRect();
    const top = Math.max(box.top, (node.querySelector("[data-phone-handle]") ?? node).getBoundingClientRect().top);
    if (y - top > opts.headPx()) return;
    if (el.closest(opts.ignoreSelector)) return;
    first = opts.firstHeight();
    maxed = opts.isMaximized();
    from = { x, y, h: opts.initialHeight(node, first) };
    mine = false;
    sunk = 0;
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
      const node = opts.getEl();
      if (!node) return false;
      mine = true;
      prevHeight = node.style.height;
      ({ most, floor } = opts.bounds(node, first, from.h, maxed));
      const raw = from.h - dy;
      tall = Math.max(floor, Math.min(most, raw));
      sunk = !maxed && canDismiss() ? Math.max(0, floor - raw) : 0;
      noSelect(true);
      getSelection()?.removeAllRanges();
      beginPhonePanelSizing(node, most, from.h, tall - sunk);
      return true;
    }
    const raw = from.h - dy;
    tall = Math.max(floor, Math.min(most, raw));
    sunk = !maxed && canDismiss() ? Math.max(0, floor - raw) : 0;
    if (!raf) raf = requestAnimationFrame(paint);
    return true;
  };

  const end = () => {
    if (raf) {
      cancelAnimationFrame(raf);
      raf = 0;
    }
    if (from && mine) {
      // Let go near its first height it goes back to it, near the window's top up to it; else
      // it stays as tall as it was made, on this device.
      const node = opts.getEl();
      const settled = tall >= most - SNAP ? most : tall;
      const keepTop = (el: HTMLElement) => el.offsetHeight - floor + sunk;
      if (maxed && settled >= most) {
        if (node) {
          finishPhonePanelSizing(node, () => {
            node.style.maxHeight = "";
            node.style.height = opts.maxedHeight ?? "";
            node.style.transform = restTransform;
          });
        }
      } else if (!maxed && canDismiss() && sunk >= DISMISS) {
        let topOffset = 0;
        if (node) {
          finishPhonePanelSizing(node, () => {
            node.style.maxHeight = "";
            node.style.height = prevHeight;
            topOffset = keepTop(node);
            node.style.transform = `translateY(${topOffset}px)`;
          });
        }
        opts.onDismiss!(from.x, node, topOffset);
      } else {
        const g = Math.abs(settled - first) <= SNAP ? 0 : settled / innerHeight;
        opts.onCommit(g, maxed);
        if (node) {
          finishPhonePanelSizing(node, () => {
            if (maxed) node.removeAttribute("data-maximized");
            node.style.maxHeight = "";
            node.style.height = opts.restHeight ? opts.restHeight(g) : "";
            node.style.transform = sunk > 0 ? `translateY(${keepTop(node)}px)` : restTransform;
          });
          if (sunk > 0) node.style.transform = restTransform;
        }
      }
      noSelect(false);
      // No tap where it was held and moved; held on a key and let go where it was, the key's.
      swallowClick(500);
    }
    from = null;
    mine = false;
    sunk = 0;
    prevHeight = "";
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
    if (step(e.clientX, e.clientY)) e.preventDefault();
    else if (!from) pressed = false;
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
  return {
    active: () => !!from,
    destroy: () => {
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
      const node = opts.getEl();
      if (node) {
        restoreSizingScrolls(node);
        if (opts.resetOnDestroy) {
          node.removeAttribute("data-sizing");
          node.style.height = "";
          node.style.maxHeight = "";
          node.style.transform = "";
          node.style.willChange = "";
          node.style.removeProperty("transition");
        }
      }
      noSelect(false);
    },
  };
}

/** Attaches 1:1 GPU-composited vertical drag-resizing along the top handle/bar of any PHONE
 *  FileWindow (.win). During the drag, height is expanded once to the max roof and only GPU
 *  `translate3d` updates per animation frame (zero layout reflow, zero :root style recalc, zero
 *  React re-renders); final height is committed once on release to sync every panel. When onClose
 *  is given, dragging DISMISS px past the floor (not while maximized) dismisses the window down
 *  via --unfold-from without overwriting the saved height. */
export function usePhonePanelDrag(popupRef: RefObject<HTMLDivElement | null>, enabled: boolean, onClose?: () => void) {
  const closeRef = useRef(onClose);
  closeRef.current = onClose;
  useEffect(() => {
    if (!enabled) return;
    const resize = attachPanelResize({
      getEl: () => popupRef.current,
      headPx: () => WIN_DRAG_HEAD,
      ignoreSelector: `${OWN_MOVES}, input, textarea, [data-window-close]`,
      firstHeight: () => firstPx.half(),
      initialHeight: (node, first) => node.offsetHeight || first,
      isMaximized: getPhonePanelMaximized,
      bounds: (node, _first, fromH, maxed) => {
        let most = phonePanelRoof(node);
        if (maxed) most = Math.max(most, fromH);
        return { most, floor: Math.min(most, minPhonePx()) };
      },
      onCommit: (g, wasMaxed) => {
        if (wasMaxed) setPhonePanelMaximized(false);
        commitPhonePanelHeight(g);
      },
      canDismiss: () => !!closeRef.current,
      onDismiss: (_x, node, topOffset) => {
        if (node) {
          const drop = topOffset >= node.offsetHeight ? `translateY(${topOffset + 20}px)` : "translateY(calc(100% + 20px))";
          node.style.setProperty("--unfold-from", drop);
          node.style.transform = "";
        }
        closeRef.current?.();
        if (node) {
          // Defer until after React commits data-closed (e.g. batched inside act or transitions).
          queueMicrotask(() => {
            if (!node.hasAttribute("data-closed") && !node.hasAttribute("data-ending-style")) {
              node.style.removeProperty("--unfold-from");
            }
          });
        }
      },
      resetOnDestroy: true,
    });
    return resize.destroy;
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
      if (g !== now.current.grown) skipGlide.current = true;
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
  // When it last came out (a wheel event's clock): a wheel gesture begun before it does not put it away.
  const openedAt = useRef(-Infinity);
  useEffect(() => {
    if (open) openedAt.current = performance.now();
  }, [open]);
  const now = useRef({ open, setOpen, zone, size, name, head, onPull, maximized, grown });
  now.current = { open, setOpen, zone, size, name, head, onPull, maximized, grown };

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

  // A vertical swipe up from the composer while shut (its box too while it has nothing to scroll).
  // While out, the grip resize gesture is handled by the shared attachPanelResize helper.
  useEffect(() => {
    const height = () => panel.current?.offsetHeight || innerHeight / 2;
    // How tall it may be made: up to the chat's top bar's lower edge (none: the window's top).
    const roof = () => innerHeight - (document.querySelector("main header")?.getBoundingClientRect().bottom ?? 0);
    // As tall as what it holds: its grip, its foot and what is in its body.
    const fits = () => {
      const el = panel.current;
      const b = body.current;
      return el && b ? el.offsetHeight - b.clientHeight + ((b.firstElementChild as HTMLElement | null)?.offsetHeight ?? 0) : 0;
    };
    const resize = attachPanelResize({
      getEl: () => panel.current,
      canStart: () => now.current.open && now.current.size !== "full",
      headPx: () => now.current.head || HEAD,
      ignoreSelector: `${OWN_MOVES}, input, textarea`,
      firstHeight: () => (now.current.size === "fit" ? fits() : firstPx[now.current.size]()),
      initialHeight: (node) => node.offsetHeight || innerHeight / 2,
      isMaximized: () => now.current.maximized,
      bounds: (node, first, fromH, maxed) => {
        let most = now.current.name === "phone" ? phonePanelRoof(node) : Math.max(LOW, roof());
        // As tall as the window, it is taken from there (kumo #280: its grip stays, and sizes it).
        if (maxed) most = Math.max(most, fromH);
        const floor = now.current.name === "phone" ? Math.min(most, minPhonePx()) : Math.min(LOW, first);
        return { most, floor };
      },
      maxedHeight: FIRST.full,
      restHeight: (g) => (g ? `max(50dvh, ${g * 100}dvh)` : now.current.size === "fit" ? "" : FIRST[now.current.size]),
      restTransform: "translateY(calc(0% + 0px))",
      onCommit: (g, wasMaxed) => {
        if (wasMaxed || g !== now.current.grown) skipGlide.current = true;
        if (wasMaxed) setPhonePanelMaximized(false);
        if (now.current.name === "phone") {
          commitPhonePanelHeight(g);
        } else {
          told.get(now.current.name)?.forEach((f) => f(g));
          keep(KEPT + now.current.name, g ? String(g) : null);
        }
      },
      onDismiss: (x) => now.current.setOpen(false, x),
    });

    let from: { x: number; y: number; t: number; h: number; box: boolean } | null = null;
    let mine = false;
    let at = 0;
    let last = { y: 0, t: 0, v: 0 };
    // A finger, or a mouse (a computer's window as narrow as a phone's): the mouse brings it from
    // the composer's stack, its box too while the box is empty; with words in it, a drag there
    // chooses them (kumo #149: 上滑 on a computer too). The box is most of the composer: refused
    // there, the drag worked from its rim alone. A wheel or a touchpad's two fingers over the
    // stack bring it (wheel below).
    const begin = (x: number, y: number, t: number, el: Element | null, mouse: boolean) => {
      if (!el?.closest || now.current.open) return;
      // None while a card waits for an answer: the composer is away, the cards scroll (chat.tsx).
      if (document.querySelector(`[${PULL}][data-asking]`)) return;
      // The composer's box too, while it has nothing to scroll: all of it, as it first is (the
      // user, 2026-11-07); grown past its height, it scrolls its words.
      const box = el.closest("textarea");
      // Nor from what takes a finger's moves itself (a slider, 选择文字's joystick: kumo,
      // 2026-12-08, pushed up it brought the sheet), nor from the bar it is in.
      if ((mouse && box?.value) || (box && box.scrollHeight > box.clientHeight + 1) || el.closest(`input, [role=listbox], [role=dialog], [role=menu], ${OWN_MOVES}`) || !now.current.zone(x)) return;
      // From the composer's stack (and the empty pane's box) alone: not from the conversation,
      // where a finger moving up is reading on (kumo, 2026-11-25: it came up from anywhere).
      if (!el.closest(`[${PULL}]`)) return;
      from = { x, y, t, h: height(), box: !!box };
      mine = false;
      last = { y, t, v: 0 };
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
      if (!mine) {
        const dx = Math.abs(x - from.x);
        if (from.box && t - from.t > HOLD) {
          from = null;
          return false;
        }
        if (Math.max(Math.abs(dy), dx) < 8) return false;
        if (Math.abs(dy) < dx * 1.2 || dy > 0) {
          from = null;
          return false;
        }
        mine = true;
        // Coming out: what it will show, told before it is seen.
        now.current.onPull?.(from.x);
      }
      at = Math.min(1, Math.max(0, -dy / from.h));
      last = { y, t, v: (y - last.y) / Math.max(1, t - last.t) };
      setDrag(at);
      return true;
    };
    const move = (e: TouchEvent) => {
      const p = e.touches[0];
      if (p && step(p.clientX, p.clientY, e.timeStamp) && e.cancelable) e.preventDefault();
    };
    const end = () => {
      if (from && mine) {
        // A flick decides by its way; a slow drag by where it was let go: out once half of it is up.
        const out = Math.abs(last.v) > 0.4 ? last.v < 0 : at > 0.5;
        now.current.setOpen(out, from.x);
        setDrag(null);
      }
      from = null;
      mine = false;
    };
    // Held on its head: no menu of the page's own; it is the hold if the timer has not been yet.
    const menu = (e: Event) => {
      if (resize.active()) e.preventDefault();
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
        noSelect(true);
      } else if (!from) pressed = false;
    };
    const mup = () => {
      if (!pressed) return;
      pressed = false;
      if (mine) swallowClick(0);
      noSelect(false);
      end();
    };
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
    // window, they bring it back to its height first, as a finger's pull down there does
    // (usePhonePanelPull). Not the gesture that brought it out, still going by its momentum.
    let pulled = { began: -1, down: 0 };
    const headWheel = (e: WheelEvent) => {
      const el = e.target as Element | null;
      const p = panel.current;
      if (!p || !el || !p.contains(el) || e.ctrlKey || wheelBegan() <= openedAt.current) return;
      if (e.clientY - p.getBoundingClientRect().top > (now.current.head || HEAD) || el.closest(OWN_MOVES)) return;
      if (pulled.began !== wheelBegan()) pulled = { began: wheelBegan(), down: 0 };
      if (pulled.down < 0) return; // done, this gesture
      pulled.down = Math.max(0, pulled.down - fingersUp(e));
      if (pulled.down < 40) return;
      pulled.down = -1;
      if (now.current.maximized) setPhonePanelMaximized(false);
      else if (now.current.size !== "full") now.current.setOpen(false, e.clientX);
    };
    const wheel = (e: WheelEvent) => {
      if (now.current.open && !resize.active()) return headWheel(e);
      if (now.current.open || from || e.ctrlKey || !e.deltaY || e.timeStamp < calmTill) return;
      const el = e.target as Element | null;
      if (!el?.closest?.(`[${PULL}]`) || document.querySelector(`[${PULL}][data-asking]`) || !now.current.zone(e.clientX)) return;
      const box = el.closest("textarea");
      if (box && box.scrollTop + box.clientHeight < box.scrollHeight - 1) return;
      if (e.timeStamp - spunAt > 400) spun = 0;
      spunAt = e.timeStamp;
      spun += Math.abs(e.deltaY) * (e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? innerHeight : 1);
      if (spun < 40) return;
      spun = 0;
      calmTill = e.timeStamp + 700;
      now.current.setOpen(true, e.clientX);
    };
    addEventListener("touchstart", start, { passive: true });
    addEventListener("touchmove", move, { passive: false });
    addEventListener("touchend", end);
    addEventListener("touchcancel", end);
    addEventListener("contextmenu", menu);
    addEventListener("wheel", wheel, { passive: true });
    addEventListener("pointerdown", mdown);
    addEventListener("pointermove", mmove);
    addEventListener("pointerup", mup);
    addEventListener("pointercancel", mup);
    return () => {
      resize.destroy();
      removeEventListener("touchstart", start);
      removeEventListener("touchmove", move);
      removeEventListener("touchend", end);
      removeEventListener("touchcancel", end);
      removeEventListener("contextmenu", menu);
      removeEventListener("wheel", wheel);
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
      {name === "phone" && size !== "full" && <PhoneDragHandle />}
      {/* What it holds scrolls, with no bar; as tall as it, the one sized to fit. */}
      <div ref={body} className={cn("relative min-h-0", fixed && "flex-1", size === "fit" ? "no-bar overflow-y-auto overscroll-contain" : "overflow-hidden")}>
        {children}
      </div>
    </div>
  );
}
