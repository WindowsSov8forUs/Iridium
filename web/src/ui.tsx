// Shared pieces (from the style sample, web/sample): tooltips that also open on long-press, the
// popover shell, icon keys, agent logos with their status lamp, terminal avatars, switches.
import { seedHue } from "./hues";
import { keepPicBitmap, keptPicAny, KeptBitmap } from "./piccache";
import { PatternFace } from "./pattern";
import { Dialog } from "@base-ui/react/dialog";
import { Menu } from "@base-ui/react/menu";
import { Popover } from "@base-ui/react/popover";
import { Tooltip } from "@base-ui/react/tooltip";
import { Bot, Camera, Check, Copy, LoaderCircle, Monitor, Puzzle, ScrollText, UsersRound, type LucideIcon } from "lucide-react";
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore, type ComponentProps, type ComponentType, type CSSProperties, type ReactElement, type ReactNode } from "react";
import { currentMemberID } from "./api/client";
import { useServer } from "./at";
import { InPopup } from "./api/inpopup";
import type { Agent, ChannelNeed, Status } from "./api/types.gen";
import { writeText } from "./clipboard";
import { t } from "./i18n";
import { breathing } from "./lamp";
import { useCarried } from "./store";
import { failed } from "./toast";
import { oneID } from "./who";
import { AGY_DATA_URI, CLAUDE, DSH, DSH_VIEWBOX, OPENAI, OPENAI_VIEWBOX, OPENCODE, OPENCODE_INSET, PI, PI_VIEWBOX } from "./logos";

export function Spinner({ className }: { className?: string }) {
  return (
    <span role="status" aria-label={t("msg.loading")} className={cn("pointer-events-none grid place-items-center text-ink-3", className)}>
      <LoaderCircle size={18} className="animate-spin" aria-hidden />
    </span>
  );
}

export const cn = (...xs: (string | false | null | undefined)[]) => xs.filter(Boolean).join(" ");

/** A menu's item (every menu, a right click's too: kumo, 2026-11-28, one place to change them
 *  all): highlighted or its submenu open, drawn picked, never grey. */
const MENU_BASE = "cursor-default items-center gap-2.5 rounded-md text-base outline-none select-none data-highlighted:g-picked-in data-popup-open:g-picked-in data-disabled:opacity-40";
export const MENU_ITEM = `flex h-8 px-2.5 ${MENU_BASE} pointer-coarse:h-9`;
/** One that may run to two lines (a hint under its name). */
export const MENU_ROW = `flex min-h-8 px-2.5 py-1 ${MENU_BASE} pointer-coarse:min-h-11`;
/** One picked of several (a radio item), its check at the right end. */
export const MENU_PICK = `flex h-8 pr-2 pl-2.5 ${MENU_BASE} pointer-coarse:h-9`;
export const MENU_PICK_ROW = `flex min-h-8 py-1 pr-2 pl-2.5 ${MENU_BASE} pointer-coarse:min-h-11`;
/** The name over a few items of a menu that go together (a provider's models, the sidebar's view). */
export const MENU_LABEL = "truncate px-2.5 pt-2 pb-0.5 text-xs text-ink-3 select-none first:pt-1";
/** An icon alone (a reaction, more). */
export const MENU_KEY = `grid size-8 place-items-center ${MENU_BASE} pointer-coarse:size-10`;

/** The shell of what floats over a chat's foot and top: the composer, the work bar. SHELL_LINE: as
 *  tall as the composer with one line in it (its keys and their padding). */
export const SHELL = "glass float rounded-[calc(20px*var(--s))]";
export const SHELL_LINE = "min-h-12 pointer-coarse:min-h-14";

export const params = new URLSearchParams(location.search);

/** One list a query, for the whole page: each matchMedia() makes another, and WebKit goes over every
 *  one again each frame till it is collected. A press asked for 600 of them, one a draw of a row. */
const medias = /* @__PURE__ */ new Map<string, MediaQueryList>();
let asked: typeof matchMedia | undefined;
function media(q: string): MediaQueryList {
  // Another matchMedia put in its place (a test's): its answers, not the one's before.
  if (asked !== matchMedia) (medias.clear(), (asked = matchMedia));
  let m = medias.get(q);
  if (!m) medias.set(q, (m = matchMedia(q)));
  return m;
}

export function useMedia(q: string) {
  return useSyncExternalStore(
    (f) => {
      const m = media(q);
      m.addEventListener("change", f);
      return () => m.removeEventListener("change", f);
    },
    () => media(q).matches,
    () => false,
  );
}
/** The phone's layout (the sidebar a sheet from the foot): by the window's shape, not the device
 *  (the user, 2026-11-06). Under 520px wide always; under 768px only held tall, taller than 5:4,
 *  so an unfolded foldable, near square, has the computer's. */
export const PHONE = "(max-width: 519px), (max-width: 767px) and (max-aspect-ratio: 4/5)";
export const isPhone = () => media(PHONE).matches;
export const usePhone = () => useMedia(PHONE);
/** A keyboard and a pointer, not a phone: Enter sends, the caret goes to the composer. Only a
 *  touch screen alone says no (a headless browser has no pointer at all). */
/** How long ago, in words: just now, minutes, hours, days. */
export function ago(ms: number | undefined, now = Date.now(), short = false): string {
  if (!ms) return t("term.never");
  const m = Math.floor((now - ms) / 60_000);
  if (m < 1) return t("ago.now");
  if (m < 60) return t(short ? "ago.minShort" : "ago.min", { n: m });
  const h = Math.floor(m / 60);
  if (h < 48) return t(short ? "ago.hourShort" : "ago.hour", { n: h });
  return t(short ? "ago.dayShort" : "ago.day", { n: Math.floor(h / 24) });
}

/** The time now, again each minute: for what says how long ago. */
let minute = Date.now();
const minuteSubs = /* @__PURE__ */ new Set<() => void>();
export function useMinute(): number {
  return useSyncExternalStore(
    (f) => {
      minuteSubs.add(f);
      if (minuteSubs.size === 1) tick = window.setInterval(() => ((minute = Date.now()), minuteSubs.forEach((g) => g())), 60_000);
      return () => {
        minuteSubs.delete(f);
        if (!minuteSubs.size) clearInterval(tick);
      };
    },
    () => minute,
  );
}
let tick: number | undefined;

export const fine = () => !media("(pointer: coarse)").matches;

export const MAC = /Mac|iPhone|iPad/.test(navigator.platform);

/** Whether an event's target is in the element's own DOM, not in a portal of its children (a
 *  popover's, a menu's): React events bubble out of those too. */
export const own = (e: React.SyntheticEvent) => e.currentTarget.contains(e.target as Node);

/** The focus in an element, said on it (data-in): for what is under it to look otherwise by
 *  (group-data-in), never group-focus-within or group-has-[:focus-visible]: at each move of the focus
 *  WebKit goes over all there is in each element around it for those, the whole page many times. */
export const focusIn = {
  onFocus: (e: React.FocusEvent<HTMLElement>) => void (own(e) && e.currentTarget.setAttribute("data-in", "")),
  onBlur: (e: React.FocusEvent<HTMLElement>) => void (!e.currentTarget.contains(e.relatedTarget) && e.currentTarget.removeAttribute("data-in")),
};
/** The same, only while the focus is one to be shown (:focus-visible): the keyboard's. */
const ringed = (e: React.SyntheticEvent<HTMLElement>) => void (own(e) && e.currentTarget.toggleAttribute("data-in", (e.target as Element).matches(":focus-visible")));
export const focusRing = { onFocus: ringed, onKeyUp: ringed, onBlur: focusIn.onBlur };

/** A short tick of the phone's motor (Android; the web has none on iOS): the effort slider's steps. */
export const buzz = (ms = 8) => void navigator.vibrate?.(ms);
/** Android's browser buzzes for a long press itself, its contextmenu: only that one, not ours too
 *  (the user's Honor buzzed twice, 2026-11-07). */
export const android = typeof navigator !== "undefined" && /Android/i.test(navigator.userAgent);
// The phone app, by its own style (styles.css): before anything is drawn.
if (android && "_wails" in window) document.documentElement.dataset.app = "android";
const buzzHeld = () => android || buzz();

/** Whether on has been true since this was first drawn: what floats out of a row (its menu, its
 *  card) is made as it first opens and kept from then on (it folds away drawn), not made shut
 *  with every row of a conversation, which no one may ever open (a chat of 388 rows spent most of
 *  its first draw making some thousand menus and popovers, shut; measured 2026-11-23). */
export function useEver(on: boolean): boolean {
  const ever = useRef(false);
  if (on) ever.current = true;
  return ever.current;
}

/** A row's menu at a point, one open at a time: a long press on another row never clicks outside
 *  the one open (its click is swallowed), so opening one puts the other away (the user, 2026-11-07). */
let shut: (() => void) | null = null;
export function useMenuAt() {
  const [at, setAt] = useState<{ x: number; y: number } | null>(null);
  const self = useRef(() => setAt(null)).current;
  useEffect(() => () => void (shut === self && (shut = null)), []);
  const set = useCallback((p: { x: number; y: number } | null) => {
    if (p && shut !== self) shut?.();
    shut = p ? self : shut === self ? null : shut;
    setAt(p);
  }, []);
  return [at, set] as const;
}

/** Something else that floats at a point as a row's menu does (the usage panel, app.tsx): opening
 *  it puts away the menu open, and a menu opened later puts it away. Gives its letting go. */
export function holdMenu(close: () => void) {
  if (shut !== close) shut?.();
  shut = close;
  return () => void (shut === close && (shut = null));
}

/** Long-press on touch: fires after 450 ms held still, and swallows the click that follows.
 *  suppressTouchClick: also prevent touchend once it has fired, so a nonmodal menu is not shut by
 *  the synthetic mouse press that comes before click. Not for a press in a portal of its children
 *  (a row's "+" popover): React may hand one pointerdown to a row twice from there, from the
 *  portal's container and from <body>, and the first timer would be lost, never cleared, opening the
 *  row's menu after a plain tap (the user, 2026-11-06). onHeldMove: the finger, held, then moved
 *  (a row dragged, reorder.ts touchDrag); till then the page is not scrolled by it. */
export function useLongPress(onLong: (at: { x: number; y: number }) => void, { suppressTouchClick = false, onHeldMove }: { suppressTouchClick?: boolean; onHeldMove?: (row: HTMLElement, from: { x: number; y: number }, pointerId: number) => void } = {}) {
  const timer = useRef<number | undefined>(undefined);
  const fired = useRef(false);
  const start = useRef({ x: 0, y: 0 });
  const clear = () => window.clearTimeout(timer.current);
  useEffect(() => clear, []);
  return {
    onPointerDown: (e: React.PointerEvent) => {
      fired.current = false;
      if (e.pointerType !== "touch" || !own(e)) return;
      clear();
      start.current = { x: e.clientX, y: e.clientY };
      const row = e.currentTarget as HTMLElement;
      const id = e.pointerId;
      timer.current = window.setTimeout(() => {
        fired.current = true;
        buzzHeld();
        onLong(start.current);
        if (onHeldMove) held(row, start.current, id, onHeldMove);
      }, 450);
    },
    onPointerMove: (e: React.PointerEvent) => {
      if (Math.hypot(e.clientX - start.current.x, e.clientY - start.current.y) > 8) clear();
    },
    onPointerUp: clear,
    onPointerCancel: clear,
    // Once fired, stop the synthetic mouse press that follows a touch from shutting a nonmodal
    // menu before onClickCapture can swallow the click.
    onTouchEnd: suppressTouchClick ? (e: React.TouchEvent) => {
      if (!fired.current || !e.cancelable) return;
      e.preventDefault();
      fired.current = false;
    } : undefined,
    /** true: the finger held has opened the menu already (Android says contextmenu after it):
     *  the caller opens nothing again, at another place. */
    onContextMenu: (e: React.MouseEvent): boolean => {
      if (fired.current) e.preventDefault();
      return fired.current;
    },
    onClickCapture: (e: React.MouseEvent) => {
      if (fired.current) {
        fired.current = false;
        e.preventDefault();
        e.stopPropagation();
      }
    },
  };
}

/** Held (the long press fired), the finger still down: the page not scrolled by it; moved past 8px,
 *  onMove (a row dragged, reorder.ts touchDrag). Let go first: nothing. */
function held(row: HTMLElement, from: { x: number; y: number }, id: number, onMove: (row: HTMLElement, from: { x: number; y: number }, pointerId: number) => void) {
  const still = (e: TouchEvent) => void (e.cancelable && e.preventDefault());
  const off = () => {
    removeEventListener("touchmove", still);
    removeEventListener("pointermove", move);
    removeEventListener("pointerup", up);
    removeEventListener("pointercancel", up);
  };
  const move = (e: PointerEvent) => {
    if (e.pointerId !== id || Math.hypot(e.clientX - from.x, e.clientY - from.y) <= 8) return;
    off();
    onMove(row, from, id);
  };
  const up = (e: PointerEvent) => void (e.pointerId === id && off());
  addEventListener("touchmove", still, { passive: false });
  addEventListener("pointermove", move);
  addEventListener("pointerup", up);
  addEventListener("pointercancel", up);
}

/** Two-step in-place confirmation (docs/前端设计规范.md "确认在原处"): the first press arms for 4 s,
 *  the second runs; blur, a changed resetKey, or disarm resets it. When skip is true (e.g. a
 *  non-destructive restore), the first press runs immediately. */
export function useSure(run: () => void, skip = false, resetKey?: unknown) {
  const [armed, setArmed] = useState(false);
  const [seenKey, setSeenKey] = useState(resetKey);
  if (!Object.is(resetKey, seenKey)) {
    setSeenKey(resetKey);
    if (armed) setArmed(false);
  }
  useEffect(() => {
    if (!armed) return;
    const id = setTimeout(() => setArmed(false), 4000);
    return () => clearTimeout(id);
  }, [armed]);
  const disarm = useCallback(() => setArmed(false), []);
  const press = () => {
    if (skip || armed) {
      setArmed(false);
      run();
    } else {
      setArmed(true);
    }
  };
  return { armed, disarm, press };
}

/** A key that takes something away for good: pressed once it turns red and its name becomes
 *  sure, only a second press does it (docs/前端设计规范.md "确认在原处"); left alone a moment, or the
 *  focus gone, it is as it was. No × anywhere: its sign is the caller's (a bin). The red is said
 *  over the key's own grey (text-err!): by the sheet's order alone the grey won, and the armed
 *  key was never red. */
export function SureKey({ label, sure, run, className, children }: { label: string; sure: string; run: () => void; className?: string; children: ReactNode }) {
  const { armed, disarm, press } = useSure(run);
  return (
    <IconKey label={armed ? sure : label} onClick={press} onBlur={disarm} className={cn(className, armed && "g-picked text-err! hover:text-err!")}>
      {children}
    </IconKey>
  );
}

/** A block opened under a row (its permissions, a folder to open, a confirmation) is brought into
 *  view: under the last row of a list it opened below the fold, as if nothing had (kumo, 2026-11-19). */
export const intoView = (el: HTMLElement | null) => void el?.scrollIntoView({ block: "nearest", behavior: "smooth" });

/** A menu's anchor at a point of the window. The same one while the point is: a new one each
 *  draw had the menu placed again each time its row was drawn (a stream's tick). */
export function usePointAnchor(at: { x: number; y: number } | null) {
  const x = at?.x;
  const y = at?.y;
  return useMemo(() => (x === undefined || y === undefined ? null : { getBoundingClientRect: () => DOMRect.fromRect({ x, y, width: 0, height: 0 }) }), [x, y]);
}

/** Where a menu at a point opens (a face's, right button or a finger held): below it, as a menu
 *  does; above only when what it holds, measured, does not fit under it (kumo, 2026-12-03: one
 *  near the bottom flew up the window; before, the point's height against the window's middle
 *  chose). Up, it keeps a finger's width off the point: the finger that held it down lets go
 *  there, never on an item (kumo, 2026-11-26: 移出 under it). Spread on a Positioner. */
export const ROOM_SIDE = {
  side: "bottom",
  sideOffset: ({ side }: { side: string }) => (side === "top" ? 14 : 4),
  collisionAvoidance: { side: "flip", align: "shift", fallbackAxisSide: "none" },
} as const;

/** The last pointer pressed was a finger: a phone, or a tablet or an unfolded phone in the
 *  computer's layout. */
let touched = false;
/** Whether the last pointer pressed was a finger. */
export const lastTouched = () => touched;
/** The last thing pressed was a key: only then does the focus coming to a key show its tip. A
 *  card opened with the mouse had the focus put on its first key, and that key's tip came up with
 *  no pointer near it (kumo, 2026-11-22: 换头像 over the card, in the desktop app). */
let keyed = false;
if (typeof window !== "undefined") {
  addEventListener("pointerdown", (e) => ((touched = e.pointerType === "touch"), (keyed = false)), { capture: true, passive: true });
  addEventListener("keydown", () => (keyed = true), { capture: true, passive: true });
  // A finger's long press is ours (a row's menu) or nothing: never the browser's own download,
  // print, share, anywhere on the page (the user's unfolded phone in the computer's layout,
  // 2026-11-08). The browser keeps it only where it is of use: words being typed, words to choose
  // (a long press on them chooses them), a link, a picture.
  addEventListener(
    "contextmenu",
    (e) => {
      const el = e.target instanceof Element ? e.target : null;
      if (!touched || !el) return;
      if (el.closest("input, textarea, [contenteditable], a[href], img, video")) return;
      if (!getSelection()?.isCollapsed) return;
      if (!el.closest("aside, header, [role=treeitem], [role=menu]") && onWords(el, e.clientX, e.clientY)) return;
      e.preventDefault();
    },
    { capture: true },
  );
}

/** The caret a point of the window is at (the standard's caretPositionFromPoint, or WebKit's
 *  caretRangeFromPoint): the node and offset; none off any. */
export function caretAt(x: number, y: number): { node: Node; offset: number } | null {
  const doc = document as Document & { caretPositionFromPoint?: (x: number, y: number) => { offsetNode: Node; offset: number } | null; caretRangeFromPoint?: (x: number, y: number) => Range | null };
  const p = doc.caretPositionFromPoint?.(x, y);
  if (p) return { node: p.offsetNode, offset: p.offset };
  const r = doc.caretRangeFromPoint?.(x, y);
  return r ? { node: r.startContainer, offset: r.startOffset } : null;
}

/** Whether a point is on words that may be chosen: a letter under it, not only near it, in what
 *  does not forbid choosing. */
export function onWords(el: Element, x: number, y: number) {
  if (getComputedStyle(el).userSelect === "none") return false;
  const c = caretAt(x, y);
  const node = c?.node;
  const at = c?.offset ?? 0;
  if (!node || node.nodeType !== Node.TEXT_NODE) return false;
  const text = node.textContent ?? "";
  // The letter before or after the caret, whichever the finger is on.
  for (const i of [at, at - 1]) {
    if (i < 0 || i >= text.length || !/\S/.test(text[i]!)) continue;
    const range = document.createRange();
    range.setStart(node, i);
    range.setEnd(node, i + 1);
    for (const b of range.getClientRects()) if (x >= b.left - 2 && x <= b.right + 2 && y >= b.top - 2 && y <= b.bottom + 2) return true;
  }
  return false;
}

/** The words behind an icon: on hover or keyboard focus; never for a finger, whose long press is a
 *  row's menu: the two came up together (the user, 2026-11-08). */
export function Tip({ label, children, side = "top", align = "center", tap }: { label: ReactNode; children: ReactElement; side?: "top" | "bottom" | "left" | "right"; align?: "start" | "center" | "end"; tap?: boolean }) {
  const [open, setOpen] = useState(false);
  useEffect(() => {
    if (!open) return;
    const close = () => setOpen(false);
    const id = window.setTimeout(() => addEventListener("pointerdown", close, { once: true }), 0);
    return () => (window.clearTimeout(id), removeEventListener("pointerdown", close));
  }, [open]);
  return (
    <Tooltip.Root
      open={open}
      onOpenChange={(o, d) => {
        const how = d as { reason?: string; event?: Event } | undefined;
        const byFocus = String(how?.reason ?? "").includes("focus") || !!how?.event?.type.startsWith("focus");
        setOpen(o && !touched && !(byFocus && !keyed));
      }}
    >
      {/* tap: pressed it shows too, a finger's way to it (the link's signal: no hover on a phone). */}
      <Tooltip.Trigger render={children} onClick={tap ? () => setOpen(true) : undefined} />
      <TooltipPortal>
        <Tooltip.Positioner side={side} align={align} sideOffset={6} collisionPadding={8} className="z-70">
          <Tooltip.Popup className="g-unfold glass thick float w-max max-w-80 rounded-md px-2 py-1 text-xs text-ink">{label}</Tooltip.Popup>
        </Tooltip.Positioner>
      </TooltipPortal>
    </Tooltip.Root>
  );
}

/** A square key with only an icon; its name is the tooltip and the aria-label. */
export function IconKey({ label, className, children, tipSide, ...rest }: ComponentProps<"button"> & { label: string; tipSide?: "top" | "bottom" | "left" | "right" }) {
  return (
    <Tip label={label} side={tipSide}>
      <button
        type="button"
        aria-label={label}
        className={cn("g-press grid size-8 shrink-0 place-items-center rounded-md text-ink-2 hover:g-picked hover:text-ink disabled:opacity-40 pointer-coarse:size-10", className)}
        {...rest}
      >
        {children}
      </button>
    </Tip>
  );
}

/** Copies text; a check for a moment after (a command's, over it: docs/前端设计规范.md "命令"). */
export function CopyKey({ text }: { text: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <IconKey
      label={copied ? t("msg.copied") : t("msg.copy")}
      onClick={() => void writeText(text).then(() => (setCopied(true), setTimeout(() => setCopied(false), 1500)), failed)}
      className="-my-2 size-6 pointer-coarse:size-8"
    >
      {copied ? <Check size={13} /> : <Copy size={13} />}
    </IconKey>
  );
}

/** A Base UI portal that says what is in it is a popup's (api/query.ts InPopup: what it draws is
 *  fetched before it opens). Every popup goes through one of these, not Base UI's own
 *  (web/test/popdata.test.ts). */
export function popupPortal<P extends { children?: ReactNode }>(Portal: ComponentType<P>) {
  return function PopupPortal(p: P) {
    return (
      <Portal {...p}>
        <InPopup value>{p.children}</InPopup>
      </Portal>
    );
  };
}
export const MenuPortal = popupPortal(Menu.Portal);
export const PopoverPortal = popupPortal(Popover.Portal);
export const DialogPortal = popupPortal(Dialog.Portal);
export const TooltipPortal = popupPortal(Tooltip.Portal);

/** A popup of the page's own, not Base UI's (the composer's lists): kept drawn while it goes, with
 *  Base UI's data-ending-style, so the same CSS transitions (g-unfold: in from @starting-style)
 *  open and shut it, turned back midway by the next change. Gives whether to draw it (false once
 *  gone) and what to put on its surface. */
export function usePresence(open: boolean): { shown: boolean; attrs: Record<string, "" | undefined>; ref: (el: HTMLElement | null) => void } {
  const [shown, setShown] = useState(open);
  if (open && !shown) setShown(true);
  const ending = shown && !open;
  const el = useRef<HTMLElement | null>(null);
  // Ending: gone once its transitions are over; opened again first, it stays.
  useEffect(() => {
    if (!ending) return;
    const node = el.current;
    let off = false;
    const done = () => !off && setShown(false);
    const f = requestAnimationFrame(() => {
      const runs = node?.getAnimations?.().filter((a) => a.effect?.getTiming().iterations !== Infinity) ?? [];
      if (!runs.length) return done();
      void Promise.allSettled(runs.map((a) => a.finished)).then(done);
    });
    return () => ((off = true), cancelAnimationFrame(f));
  }, [ending]);
  const ref = useCallback((n: HTMLElement | null) => void (el.current = n), []);
  return { shown, attrs: { "data-ending-style": ending ? "" : undefined }, ref };
}

/** A popup of the page's own (the composer's lists over its box), as a menu is: frosted, unfolding
 *  out of from (its corner, the @ or / it grew from), folding away with what it showed last;
 *  nothing in it to press while it goes. */
export function OwnPopup({ open, from = "left bottom", className, style, children, ...rest }: { open: boolean; from?: string } & ComponentProps<"div">) {
  const p = usePresence(open);
  const last = useRef(children);
  if (open) last.current = children;
  if (!p.shown) return null;
  return (
    <div ref={p.ref} {...p.attrs} {...rest} inert={!open || undefined} style={{ "--transform-origin": from, ...style } as CSSProperties} className={cn("g-unfold glass thick float", className)}>
      <InPopup value>{last.current}</InPopup>
    </div>
  );
}

/** A popover's surface: frosted, unfolding out of its anchor. */
export function PopSurface({
  children,
  submenu,
  className,
  positionerClassName,
  side,
  align = "start",
  sideOffset = 8,
  initialFocus,
  finalFocus,
  anchor,
  still,
  fit,
  style,
}: {
  children: ReactNode;
  className?: string;
  positionerClassName?: string;
  /** Keep a nested surface in its parent menu's dismissal and focus tree. */
  submenu?: boolean;
  side?: "top" | "bottom" | "left" | "right";
  align?: "start" | "center" | "end";
  sideOffset?: number;
  initialFocus?: ComponentProps<typeof Popover.Popup>["initialFocus"];
  finalFocus?: ComponentProps<typeof Popover.Popup>["finalFocus"];
  /** What it unfolds out of, when not its trigger (a row it was opened from). */
  anchor?: Element | { getBoundingClientRect: () => DOMRect } | null;
  /** Out of something in a conversation (a face, a name): it stays where it opened while the
   *  conversation moves under it (a turn being written, the wheel). Following its anchor it came
   *  a frame behind each push, and flipped over the face as that neared an edge (kumo,
   *  2026-11-17). Needs anchor. */
  still?: boolean;
  /** A still card, whole as it opens: its side by its height then (cardSide). */
  fit?: boolean;
  style?: CSSProperties;
}) {
  const surface = cn("g-unfold glass thick float rounded-lg text-ink outline-none", still && "no-bar overscroll-contain", className);
  if (submenu) return (
    <MenuPortal>
      <Menu.Positioner side={side ?? "bottom"} align={align} sideOffset={sideOffset} collisionPadding={8} className={cn("z-50", positionerClassName)}>
        <Menu.Popup className={surface} style={style}>{children}</Menu.Popup>
      </Menu.Positioner>
    </MenuPortal>
  );
  return (
    <PopoverPortal>
      <Placed side={side} align={align} sideOffset={sideOffset} anchor={anchor} still={still} fit={fit} className={positionerClassName}>
        {/* A still one never turns over: taller than its side's room, it scrolls inside the window
            rather than going off it (kumo, 2026-12-02: cut off under a face at the phone's bottom). */}
        {(measure) => (
          <Popover.Popup ref={measure} initialFocus={initialFocus ?? ((type) => type === "keyboard")} finalFocus={finalFocus} style={still ? { maxHeight: "var(--available-height)", overflowY: "auto", ...style } : style} className={surface}>
            {children}
          </Popover.Popup>
        )}
      </Placed>
    </PopoverPortal>
  );
}

/** Where a card h tall opens by what is at box: below where it fits, above where it fits only
 *  there, else toward the larger room (kumo, 2026-12-30). 8: the positioner's collisionPadding. */
function cardSide(h: number, box: DOMRect, gap: number): "top" | "bottom" {
  const below = window.innerHeight - box.bottom - gap - 8;
  const above = box.top - gap - 8;
  return h <= below || (h > above && below >= above) ? "bottom" : "top";
}

/** PopSurface's place; drawn only while it is open, so a still one's anchor is where it was as
 *  it opened: its box then, not the element, which moves. */
function Placed({ children, side, align, sideOffset, anchor, still, fit, className }: { children: (measure?: (el: HTMLElement | null) => void) => ReactNode; side?: "top" | "bottom" | "left" | "right"; align: "start" | "center" | "end"; sideOffset: number; anchor?: Element | { getBoundingClientRect: () => DOMRect } | null; still?: boolean; fit?: boolean; className?: string }) {
  const [box] = useState(() => (still && anchor ? anchor.getBoundingClientRect() : null));
  const at = useMemo(() => (box ? { getBoundingClientRect: () => box } : undefined), [box]);
  // A still one's side is chosen once, as it opens: honoring an explicit side (e.g. phone step
  // cards measured against the top bar and composer), or else toward the side with more room, its
  // anchor's middle against the window's (kumo, 2026-11-27). Not turned over after: what it holds
  // grows and shrinks as it is read (a step's card), and it went under, over, under (kumo, 2026-11-25).
  const [sure, setSure] = useState<"top" | "bottom" | "left" | "right">(() => {
    if (side) return side;
    if (!box || typeof window === "undefined") return "bottom";
    return box.top + box.height / 2 > window.innerHeight / 2 ? "top" : "bottom";
  });
  // A fit one's: by its height, as it is first in the page, before it is painted; one with nothing
  // in it yet keeps the side above.
  const measure = useCallback(
    (el: HTMLElement | null) => {
      const h = el?.scrollHeight;
      if (h && box) setSure(cardSide(h, box, sideOffset));
    },
    [box, sideOffset],
  );
  return (
    <Popover.Positioner side={box ? sure : (side ?? "bottom")} align={align} sideOffset={sideOffset} collisionPadding={8} collisionAvoidance={box ? { side: "none", align: "shift" } : undefined} anchor={at ?? anchor ?? undefined} className={cn("z-50", className)}>
      {children(fit && !side ? measure : undefined)}
    </Popover.Positioner>
  );
}

/** A list that scrolls inside a popup: its edges fade where there is more to see; opened, the
 *  checked item is brought into view. */
/** bar: its scrollbar seen, thin (the phone's layout: what may be scrolled said so, kumo
 *  2026-11-25); "soft": fainter, inset from the popup's edge and corners, its room always kept so
 *  nothing moves as it comes (otae, 2026-12-22). It takes 7px of the right padding. */
export function Scrolled({ className, bar, children }: { className?: string; bar?: boolean | "soft"; children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);
  const inner = useRef<HTMLDivElement>(null);
  const [edge, setEdge] = useState({ top: false, bottom: false });
  const look = () => {
    const el = ref.current;
    if (!el) return;
    const top = el.scrollTop > 1;
    const bottom = el.scrollTop + el.clientHeight < el.scrollHeight - 1;
    setEdge((e) => (e.top === top && e.bottom === bottom ? e : { top, bottom }));
  };
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    const on = el.querySelector<HTMLElement>("[data-checked]");
    if (on) el.scrollTop = Math.max(0, on.offsetTop - (el.clientHeight - on.offsetHeight) / 2);
    look();
    const ro = new ResizeObserver(look);
    ro.observe(el);
    // Rows come and go in a box already at its full height: only what it holds changes size.
    if (inner.current) ro.observe(inner.current);
    return () => ro.disconnect();
  }, []);
  const mask = `linear-gradient(to bottom, ${edge.top ? "transparent" : "#000"}, #000 24px, #000 calc(100% - 24px), ${edge.bottom ? "transparent" : "#000"})`;
  return (
    <div ref={ref} onScroll={look} className={cn("relative overscroll-contain", bar === "soft" ? "soft-bar" : cn("overflow-y-auto", bar ? "thin-bar" : "no-bar"), className)} style={{ maskImage: mask, WebkitMaskImage: mask }}>
      <div ref={inner}>{children}</div>
    </div>
  );
}

/** A switch: role switch, ink when on. */
export function Switch({ on, onChange, label, disabled, className }: { on: boolean; onChange: (on: boolean) => void; label: string; disabled?: boolean; className?: string }) {
  return <button type="button" role="switch" aria-checked={on} aria-label={label} disabled={disabled} onClick={() => onChange(!on)} className={cn("switch g-press", className)} />;
}

const AGENT_NAME: Record<Agent, string> = { claude: "Claude", codex: "Codex", pi: "pi", dsh: "DeepSeek Harness", agy: "Antigravity", opencode: "OpenCode" };
/** A token count, short: 980, 12.3k, 4.5M. */
export const tokens = (n: number) => (n >= 1e9 ? `${(n / 1e9).toFixed(2)}B` : n >= 1_000_000 ? `${(n / 1_000_000).toFixed(1)}M` : n >= 1000 ? `${Math.round(n / 100) / 10}k` : `${n}`);
export const agentName = (a: Agent) => AGENT_NAME[a] ?? ((a as string) === "link" ? "Iridium" : a);
export const AGENTS: Agent[] = ["claude", "codex", "pi", "dsh", "agy", "opencode"];

/** Three bars: the key to the sessions' list on a phone (kumo, 2026-12-08), a little bolder than
 *  a line icon, its ends round. */
export function Bars({ size = 16, className }: { size?: number; className?: string }) {
  return (
    <svg viewBox="0 0 24 24" width={size} height={size} fill="none" stroke="currentColor" strokeWidth={2.2} strokeLinecap="round" className={cn("shrink-0", className)} aria-hidden>
      <path d="M4.5 6.5h15M4.5 12h15M4.5 17.5h15" />
    </svg>
  );
}

/** Unified terminal mark: a soft-cornered landscape terminal frame with a centered ">_" prompt,
 *  shared everywhere a terminal or shell is shown (kumo, 2026-12-15). */
export function TerminalIcon({ size = 16, strokeWidth = 2, className, style }: { size?: number; strokeWidth?: number; className?: string; style?: CSSProperties; "aria-hidden"?: boolean | "true" | "false" }) {
  return (
    <svg viewBox="0 0 24 24" width={size} height={size} fill="none" stroke="currentColor" strokeWidth={strokeWidth} strokeLinecap="round" strokeLinejoin="round" className={cn("shrink-0", className)} style={style} aria-hidden>
      <rect x="3" y="4.5" width="18" height="15" rx="3" />
      <path d="M7 9.25L9.75 12L7 14.75M12.75 14.75H17" />
    </svg>
  );
}

/** Monitor silhouette with centered </> code mark inside the screen (kumo #128): unifies
 *  interactive web pages with the Monitor icon used for ICU live screens. */
export function MonitorCodeIcon({ size = 16, strokeWidth = 2, className, style }: { size?: number; strokeWidth?: number; className?: string; style?: CSSProperties; "aria-hidden"?: boolean | "true" | "false" }) {
  return (
    <svg viewBox="0 0 24 24" width={size} height={size} fill="none" stroke="currentColor" strokeWidth={strokeWidth} strokeLinecap="round" strokeLinejoin="round" className={cn("shrink-0", className)} style={style} aria-hidden>
      <rect width="20" height="14" x="2" y="3" rx="2" />
      <line x1="8" x2="16" y1="21" y2="21" />
      <line x1="12" x2="12" y1="17" y2="21" />
      <path d="m9.2 8.2-2 1.8 2 1.8" strokeWidth={Math.max(1.6, strokeWidth - 0.25)} />
      <path d="m14.8 8.2 2 1.8-2 1.8" strokeWidth={Math.max(1.6, strokeWidth - 0.25)} />
      <path d="m12.8 7.6-1.6 4.8" strokeWidth={Math.max(1.6, strokeWidth - 0.25)} />
    </svg>
  );
}

/** An agent's mark, the only coloured thing in a row. */
export function Logo({ agent, size = 16, className }: { agent: Agent; size?: number; className?: string }) {
  const style: CSSProperties = { width: size, height: size };
  // No agent: a channel (Session.channel), people talking (kumo, 2026-11-16: not #).
  if (!agent) return <UsersRound aria-hidden className={cn("shrink-0 text-ink-2", className)} style={style} strokeWidth={2} />;
  // Another Iridium's agent (docs/link.md): that it is an Iridium's, the square mark.
  if ((agent as string) === "link") return <IrMark size={size} className={cn("text-ink", className)} />;
  if (agent === "codex")
    return (
      <svg role="img" aria-label="Codex" viewBox={OPENAI_VIEWBOX} className={cn("shrink-0 text-ink", className)} style={style}>
        <path fill="currentColor" d={OPENAI} />
      </svg>
    );
  if (agent === "claude")
    return (
      <svg role="img" aria-label="Claude" viewBox="0 0 24 24" className={cn("shrink-0", className)} style={style}>
        <path fill="#D97757" d={CLAUDE} />
      </svg>
    );
  if (agent === "pi")
    return (
      <svg role="img" aria-label="pi" viewBox={PI_VIEWBOX} className={cn("shrink-0", className)} style={style}>
        {PI.map(([f, d]) => (
          <path key={f} fill={f} d={d} />
        ))}
      </svg>
    );
  if (agent === "opencode") return (
    <svg role="img" aria-label="OpenCode" className={cn("shrink-0 text-ink", className)} style={style} viewBox="0 0 16 16" fill="currentColor">
      <path fillRule="evenodd" d={OPENCODE} />
      <path opacity=".45" d={OPENCODE_INSET} />
    </svg>
  );
  if (agent === "agy") return <AgyMark className={className} style={style} />;
  // dsh: its own mark, the black whale of its web app's favicon (dsh-web-frontend), in the text colour
  // like Codex's: black on light, white on dark, as dsh draws it.
  return (
    <svg role="img" aria-label="DeepSeek Harness" viewBox={DSH_VIEWBOX} className={cn("shrink-0 text-ink", className)} style={style}>
      <path fill="currentColor" d={DSH} />
    </svg>
  );
}

/** Antigravity's mark as one cached image: shared across all rows instead of ten inline SVG blur
 *  filters per instance (which leaked graphics memory in WebKit). */
function AgyMark({ className, style }: { className?: string; style: CSSProperties }) {
  return <img src={AGY_DATA_URI} alt="Antigravity" draggable={false} className={cn("shrink-0 select-none", className)} style={style} />;
}

const STATUS_KEY = {
  running: "status.running",
  compacting: "status.compacting",
  waiting: "status.needs",
  error: "status.error",
  starting: "status.starting",
  elsewhere: "status.elsewhere",
  idle: "status.idle",
} as const;
export const statusText = (s: Status) => t(STATUS_KEY[s] ?? "status.idle");
type NeedRows = { needs?: string; needsFor?: string[]; needsNames?: string[]; needsMore?: ChannelNeed[] };
/** The need-user mark a viewer sees of a row (api.go Session.NeedOf): of a channel's marks (one per agent), the newest
 *  that targets it (me), else the newest. */
export const needOf = (s: NeedRows, member = currentMemberID()): { need: ChannelNeed; me: boolean } => {
  const first: ChannelNeed = { needs: s.needs ?? "", needsFor: s.needsFor, needsNames: s.needsNames };
  if (!s.needs) return { need: first, me: false };
  // A bound pair's two logins are one (docs/link.md "账号绑定").
  const mine = [first, ...(s.needsMore ?? [])].find((n) => !n.needsFor?.length || (!!member && n.needsFor.some((x) => oneID(x) === oneID(member))));
  return mine ? { need: mine, me: true } : { need: first, me: false };
};
/** Whether one of a channel's need-user marks targets the current viewer (true when one is unscoped). */
export const needForMe = (s: { channel?: boolean } & NeedRows, member = currentMemberID()): boolean => !!s.channel && needOf(s, member).me;
/** Whether a session at rest has its work going on past its turn (<iridium:working/>; api.Session.Background). */
const goesOn = (s: { status: Status; background?: boolean }) => s.status === "idle" && !!s.background;
/** The lamp a session shows: a session elsewhere waiting on you, or a channel whose need targets you, is amber; one
 *  whose work goes on in the background is green as one at work (api.go Session.Lamp). */
export const lampOf = (s: { status: Status; needs?: string; needsFor?: string[]; channel?: boolean; background?: boolean }, member?: string): Status =>
  (s.status === "elsewhere" && s.needs) || needForMe(s, member) ? "waiting" : goesOn(s) ? "running" : s.status;
/** What a session's lamp says: elsewhere and waiting, that it waits on you there; a channel needing you, that it needs you. */
export const sessionStatusText = (s: { status: Status; needs?: string; needsFor?: string[]; channel?: boolean; background?: boolean }, member?: string) =>
  s.status === "elsewhere" && s.needs ? t("status.needsElsewhere") : needForMe(s, member) ? t("status.needs") : goesOn(s) ? t("reply.working") : statusText(s.status);
/** The lamp's look: waiting shows as needs (amber). */
const LAMP: Record<Status, string> = { running: "running", compacting: "compacting", waiting: "needs", error: "error", starting: "starting", elsewhere: "elsewhere", idle: "idle" };

/** A session row's status lamp, at the row's top right (the user, 2026-11-06): green, breathing, as
 *  it works; idle has none. still: skip the mount pop (used inside persistent top-bar controls). */
export function Lamp({ status, still }: { status: Status; still?: boolean }) {
  if (status === "idle") return null;
  return <span key={status} ref={breathing} className={cn("row-lamp", !still && "g-pop")} data-s={LAMP[status]} role="img" aria-label={statusText(status)} />;
}

/** Iridium's own mark: "Ir" on a rounded square, in ink (or the colour given). */
export function IrMark({ size = 16, className, ground = "currentColor", round }: { size?: number; className?: string; ground?: string; round?: boolean }) {
  return (
    <svg viewBox="0 0 64 64" width={size} height={size} className={cn("shrink-0", className)} aria-hidden>
      <rect width="64" height="64" rx={round ? 32 : 14} fill={ground} />
      <path d="M20 18h6v28h-6zM32 28h5.6v3.2c1.4-2.4 3.6-3.6 6.4-3.6v5.8c-3.8 0-6.2 1.6-6.2 6V46H32z" fill="var(--paper)" />
    </svg>
  );
}

/** This Iridium's own face (GET /v1/internal/face; docs/app.md "服务器头像"), as it stands among
 *  others (the desktop app's list, the login page): round. None set: Iridium's mark in the circle.
 *  One set: the face, Iridium's mark small at its bottom right, a rounded square (kumo,
 *  2026-11-23). */
/** Whether the host's face at an address loaded: known for the page's life, so a face drawn again
 *  (a window resized, a pane mounted anew) starts as it was, not as an empty circle till the
 *  answer comes back (kumo, 2026-11-27). */
const serverFaces = /* @__PURE__ */ new Map<string, boolean>();

/** here: this Iridium's, in a linked one's settings (at.ts) too, where it is that one's. */
export function ServerFace({ size = 32, over, script, badge, here }: { size?: number; over?: ReactNode; script?: boolean; badge?: boolean; here?: boolean }) {
  const v = useCarried<number>("avatars", true) ?? 0;
  const server = useServer();
  const src = server && !here ? `/v1/internal/nodes/${server}/avatar?src=${encodeURIComponent("/v1/internal/face")}` : `/v1/internal/face?v=${v}`;
  const [, seen] = useState(0);
  const known = serverFaces.get(src);
  const mark = Math.max(12, Math.round(size * 0.4));
  const showBadge = badge ?? size >= 24;
  // Not known yet: Iridium's mark, the picture loading unseen over it, shown once it has come.
  const tell = (ok: boolean) => (serverFaces.set(src, ok), seen((n) => n + 1));
  return (
    <span className="relative inline-block shrink-0" style={{ width: size, height: size }}>
      {known !== true && <IrMark size={size} round className="text-ink" />}
      {known !== false && (
        <img src={src} alt="" draggable={false} onLoad={() => known || tell(true)} onError={() => tell(false)} className={cn("size-full rounded-full object-cover", known ? "" : "absolute inset-0 opacity-0")} style={{ boxShadow: "inset 0 0 0 0.5px var(--edge)" }} />
      )}
      {over}
      {script ? (
        <Badge icon={ScrollText} size={Math.max(12, Math.round(size * 0.45))} label={t("apps.type.script")} />
      ) : (
        showBadge && known === true && (
          <span className="absolute -right-0.5 -bottom-0.5 grid rounded-[30%] bg-paper p-px">
            <IrMark size={mark} className="text-ink" />
          </span>
        )
      )}
    </span>
  );
}

/** A logo with its status lamp on the bottom-right corner; idle has none; compacting, the whole of
 *  it dancing (g-wine). ir: Iridium's mark in
 *  the agent's place (the phone's key to the session list). */
export function LogoLamp({ agent, status, size = 16, ir, mark, still }: { agent: Agent; status: Status; size?: number; ir?: boolean; mark?: ReactNode; still?: boolean }) {
  return (
    <span className={cn("relative inline-grid shrink-0 place-items-center", status === "compacting" && "g-wine")} style={mark ? { minWidth: size, height: size } : { width: size, height: size }}>
      {mark ?? (ir ? <IrMark size={size} className="text-ink" /> : <Logo agent={agent} size={size} />)}
      {status !== "idle" && (
        <span key={status} className={cn("lamp", !still && "g-pop")} data-s={LAMP[status]} role="img" aria-label={statusText(status)}>
          <i ref={breathing} />
        </span>
      )}
    </span>
  );
}

/** The mark an app's type puts on its avatar's corner, and the type's name; none for a type not
 *  known (types are display only). */
const TYPE_MARKS: Record<string, [LucideIcon, Parameters<typeof t>[0]]> = {
  computer: [Monitor, "apps.type.computer"],
  bot: [Bot, "apps.type.bot"],
  plugin: [Puzzle, "apps.type.plugin"],
  script: [ScrollText, "apps.type.script"],
};
export const typeMark = (type?: string) => (type ? TYPE_MARKS[type] : undefined);

/** What is drawn round a person's face (packs.tsx PackFrame), set by the page as it starts: the desktop
 *  app's own windows, which use this file, have no packs and none of the page's data. */
export const around: { Face?: ComponentType<{ who?: string; size: number }> } = {};

/** An app's or login's avatar (host: Iridium's mark), or its initial (or fallback icon) on a disc
 *  (tinted, when given a colour); an app carries its type's mark on the corner (type), or another
 *  mark (badge: a device, Monitor, Smartphone). */
export function Avatar({ src, name, size = 20, type, badge, badgeSize, badgeLabel, tint, over, className, host, pattern, icon: Fallback }: { src?: string; name?: string; size?: number; type?: string; badge?: LucideIcon; badgeSize?: number; badgeLabel?: string; tint?: string; over?: ReactNode; className?: string; host?: boolean; pattern?: string; icon?: LucideIcon }) {
  const [broken, setBroken] = useState<string | null>(null);
  const [loaded, setLoaded] = useState<string>();
  const [brokenBmp, setBrokenBmp] = useState<ImageBitmap | null>(null);
  if ((!src || broken === src) && loaded !== undefined) setLoaded(undefined);
  const typed = badge ? undefined : typeMark(type);
  const isBotMark = !badge && typed?.[0] === Bot;
  // Small avatars (16–20px) and stacked topbar avatars omit the robot corner badge;
  // ≥ 28px avatars use a compact solid badge with a crisp 1px cut ring (no outer grey disc).
  const mark = isBotMark && size < 28 ? undefined : (badge ?? typed?.[0]);
  const label = badgeLabel ?? (typed && t(typed[1]));
  return (
    <span className={cn("face-box relative inline-block shrink-0", className)} style={{ width: size, height: size }}>
      {host ? (
        // The host is Iridium itself: its mark, never a letter (the owner, 2026-11-15).
        <IrMark size={size} className="text-ink" />
      ) : src && broken !== src ? (
        (() => {
          const raw = loaded === src ? undefined : keptPicAny(src, size);
          const cached = raw && raw !== brokenBmp ? raw : undefined;
          return (
            <>
              {cached && (
                <KeptBitmap
                  b={cached}
                  onBroken={() => setBrokenBmp(cached)}
                  className="[box-shadow:inset_0_0_0_0.5px_var(--edge)]"
                />
              )}
              <img
                src={src}
                alt=""
                draggable={false}
                onLoad={(e) => {
                  keepPicBitmap(e.currentTarget, src, size);
                  setLoaded(src);
                }}
                onError={() => setBroken(src)}
                className={cn("size-full rounded-face object-cover", cached && "opacity-0")}
                style={{ boxShadow: "inset 0 0 0 0.5px var(--edge)" }}
              />
            </>
          );
        })()
      ) : pattern ? (
        // None of its own: a face made from the seed, not a letter (kumo, 2026-11-27).
        <PatternFace seed={pattern} size={size} />
      ) : (
        <span
          className={cn("grid size-full place-items-center rounded-face font-medium select-none", !tint && "g-disc")}
          style={{ fontSize: Math.round(size * 0.45), background: tint ? `color-mix(in srgb, ${tint} 14%, var(--paper))` : undefined, color: tint ?? "var(--ink-2)" }}
        >
          {Fallback ? <Fallback size={Math.round(size * 0.5)} strokeWidth={1.9} aria-hidden /> : [...(name ?? "?")][0]?.toUpperCase()}
        </span>
      )}
      {around.Face && <around.Face who={pattern} size={size} />}
      {over}
      {mark && (
        <Badge
          icon={mark}
          size={badgeSize ?? (isBotMark ? Math.max(11, Math.round(size * 0.36)) : Math.max(10, Math.round(size * 0.5)))}
          label={label}
          solid={isBotMark}
        />
      )}
    </span>
  );
}

/** Another Iridium's face (a node's): the one it gave; none given, its name's first letter on a
 *  disc of the colour its id hashes to (kumo, 2026-12-08: never Iridium's mark, which every node
 *  is and so tells none apart). Round whatever shape people's faces take (an Iridium is not a
 *  person). id: its app's ID here; name: its name here. */
export function PeerFace({ src, size, id, name }: { src?: string; size: number; id: string; name: string }) {
  const tint = `oklch(0.62 0.14 ${seedHue(id)})`;
  if (src) return <Avatar src={src} name={name} size={size} tint={tint} className="face-o" />;
  return (
    <span aria-hidden className="grid shrink-0 place-items-center rounded-full font-medium text-[oklch(1_0_0)] select-none" style={{ width: size, height: size, ["--peer" as string]: tint, background: "var(--peer)", fontSize: Math.max(6, Math.round(size * 0.55)), lineHeight: 1 }}>
      {[...(name.trim() || id)][0]?.toUpperCase()}
    </span>
  );
}

/** A portrait inside a card. The card owns selection, so opening the picker never depends on focus. */
export function CardAvatar({ children, className, onClick, ...props }: ComponentProps<"button">) {
  return (
    <button
      {...props}
      type="button"
      className={cn("group", className)}
      onClick={(e) => {
        e.stopPropagation();
        onClick?.(e);
      }}
    >
      {children}
      <FaceChangeOver />
    </button>
  );
}

/** An avatar that a press changes: under a pointer a shade over the face, the circle exactly, and a
 *  camera on it; the type's mark stays on top (the user, 2026-11-12). */
export function AvatarKey({ label, onClick, ...face }: { label: string; onClick: () => void } & Omit<ComponentProps<typeof Avatar>, "over" | "className">) {
  const size = face.size ?? 20;
  return (
    <Tip label={label}>
      <button type="button" aria-label={label} onClick={onClick} className="group g-press grid shrink-0 rounded-face">
        <Avatar {...face} over={<FaceChangeOver size={size} />} />
      </button>
    </Tip>
  );
}

/** What a face that changes the face shows over itself under a pointer: a camera on a dark veil
 *  (AvatarKey's; a channel's or an agent's face in 编辑资料 the same, docs/前端设计规范.md "点头像
 *  就是换头像"). Its parent is a .group, positioned and round. */
export function FaceChangeOver({ size }: { size?: number }) {
  return (
    <span className="absolute inset-0 grid place-items-center rounded-face bg-[oklch(0_0_0/0.45)] text-[oklch(1_0_0)] opacity-0 transition-opacity duration-(--dur-2) group-hover:opacity-100 group-focus-visible:opacity-100" aria-hidden>
      <Camera size={size ? Math.round(size * 0.4) : "40%"} strokeWidth={2} />
    </span>
  );
}

/** A small mark on a face's bottom-right corner (a plug, a device, an agent), ringed in the colour
 *  under it so it reads apart from the face. Its parent is positioned. */
export function Badge({ icon: Icon, size, label, solid }: { icon: LucideIcon; size: number; label?: string; solid?: boolean }) {
  return (
    <span
      role={label ? "img" : undefined}
      aria-label={label}
      aria-hidden={label ? undefined : true}
      className={cn("absolute grid place-items-center rounded-full", solid ? "bg-ink text-paper" : "bg-disc text-ink-2")}
      style={{
        width: size,
        height: size,
        right: solid ? -2 : -3,
        bottom: solid ? -2 : -3,
        boxShadow: solid ? "0 0 0 1px var(--row-bg, var(--paper))" : "inset 0 0 0 0.5px var(--disc-edge), 0 0 0 1.5px var(--row-bg, var(--paper))",
      }}
    >
      <Icon aria-hidden="true" strokeWidth={solid ? 2.2 : 2.5} style={{ width: size * 0.66, height: size * 0.66 }} />
    </span>
  );
}

/** What storage keeps under key, or null; storage that cannot be used keeps none. */
export function kept(key: string, storage: () => Storage = () => localStorage): string | null {
  try {
    return storage().getItem(key);
  } catch {
    return null;
  }
}
/** Keeps value under key; null, none. Skips redundant writes so WebKit's localStorage WAL does not grow on no-ops. */
export function keep(key: string, value: string | null, storage: () => Storage = () => localStorage) {
  try {
    const s = storage();
    if (value === null) {
      if (s.getItem(key) !== null) s.removeItem(key);
    } else if (s.getItem(key) !== value) {
      s.setItem(key, value);
    }
  } catch {}
}

/** The name a session shows: the one the user or its agent gave, else its first message's opening,
 *  else 新会话 (drawn faint: untitled). */
export const titleOf = (s: { name?: string; title?: string }) => s.name || s.title || t("session.new");
/** Nothing said in it yet, nor a name given: titleOf is only 新会话. */
export const untitled = (s: { name?: string; title?: string }) => !s.name && !s.title;

/** The home directory as a path shows it: /home/<user>, /Users/<user> or /root. */
export const homeOf = (p: string) => /^(\/home\/[^/]+|\/Users\/[^/]+|\/root)(?=\/|$)/.exec(p)?.[1];

/** The home folder as the daemon resolves ~ (src/data.ts useHome), once known. */
let knownHome: string | undefined;
export const setHome = (h: string) => (knownHome = h);

/** ~ for the home directory at a path's start. */
export function tilde(p: string, home = knownHome ?? homeOf(p)) {
  return home && (p === home || p.startsWith(home + "/")) ? "~" + p.slice(home.length) : p;
}

/** A row that rises in as it comes (.g-arrive), decided once, as it is first drawn: a class that
 *  came and went with what else is on the page (the row alone or not) played its coming again on
 *  a row long there. on: whether it rises in at all; off: no longer (it is leaving). */
export function Arrive({ on, off, as = "g-arrive", className, children }: { on: boolean; off?: boolean; as?: "g-arrive" | "g-fade"; className?: string; children: ReactNode }) {
  const first = useRef(on);
  return <div className={cn(first.current && !off && as, className)}>{children}</div>;
}
