// The script half of the motion system (motion.css has the tokens and the CSS gestures): rows that
// change places (useMoves), order that changes of itself, paced (usePaced), a sent message rising
// in, and the quick swap between two chats. All read
// their timings from the CSS tokens and move only transform and opacity; with reduced motion they
// fall back to a short fade.
import { useEffect, useLayoutEffect, useRef, useState, type RefObject } from "react";
import { flushSync } from "react-dom";
import { ahead, isWhole, peekChat, since, stateAhead } from "./chats";
import { getCarried } from "./store";
import type { Turn } from "./route";
import { moveLog } from "./motionlog";

/** Reduced motion: never. The system's 减弱动态效果 is not followed; everything moves as it is
 *  made to (kumo, 2026-12-07). Kept as a function: the moves ask it. */
export const reduced = () => switching();
/** The desktop app shows this page in place of another (irapp.ts, data-ir-switching): nothing
 *  glides till it has settled (docs/app.md 切换; otae-c #88). */
const switching = () => typeof document !== "undefined" && document.documentElement.dataset.irSwitching !== undefined;

/** The tokens as read, kept: each read of the root's style is a style pass of the whole page,
 *  forced in the middle of whatever is moving (a page turned in the phone's sheet stuttered). */
const tokens = new Map<string, string>();
function token(name: string, fallback: string) {
  let v = tokens.get(name);
  if (v === undefined) {
    v = getComputedStyle(document.documentElement).getPropertyValue(name).trim();
    if (v) tokens.set(name, v);
  }
  return v || fallback;
}
const ms = (v: string) => (v.endsWith("ms") ? parseFloat(v) : parseFloat(v) * 1000);

export const motion = {
  dur: (n: 1 | 2 | 3 | 4) => ms(token(`--dur-${n}`, ["150ms", "220ms", "220ms", "280ms"][n - 1])),
  /** The three times (motion.css): a change of place or height; a coming or going in place; the
   *  part of a move its content fades in over (a reveal). */
  move: () => ms(token("--move", "220ms")),
  fade: () => ms(token("--fade", "150ms")),
  reveal: () => ms(token("--reveal", "110ms")),
  ease: (k: "out" | "in" | "spring") => token(`--ease-${k}`, "ease-out"),
};

// The page's one way to move what changes place (docs/动画.md). Whatever draws
// a list, the sidebar's rows or a conversation's turns, asks here; none animates a move of its own.

/** Rows that change places (reorder, unfold, fold, one put between others): each marked
 *  data-flip="<key>" inside ref glides from where it was drawn to where it now is, those that
 *  swap passing each other, instead of all jumping at once. The returned function is called as
 *  the list is drawn, with what its order is (a string): when that differs from the last drawn,
 *  the rows are read where they are, before the change, and moved from there once it is drawn.
 *  One already moving goes on from where it is. Draws that change no order cost nothing: what
 *  only grows (a draft's next line) is not this one's to move. scope: which list this is, when
 *  one place draws several in turn (a chat, then the next): none moves from where another's rows
 *  were. enter: rows new to the list fade in. Only transform and opacity; with reduced motion
 *  nothing glides. All of it is moves.ts, brought once the page has settled (not in the first
 *  screen, whose size is kept: nothing changes places as it is first drawn). */
let moves: typeof import("./moves") | undefined;
export const movesAhead = () => void import("./moves").then((m) => (moves = m));
export function useMoves(ref: RefObject<HTMLElement | null>, enter = false) {
  const st = useRef({});
  useLayoutEffect(() => moves?.drawn(st.current, ref.current, enter));
  return (order: string, scope?: string) => moves?.draws(st.current, ref.current, order, scope);
}

/** A value whose order changes of itself (the sidebar's rows as sessions work), paced: order is
 *  what its order is, as a string. While that is the same, the value is drawn as it comes (what a
 *  row says is never late). A change of order is drawn at once when none was drawn in the last
 *  beat, else at the beat's end, the latest then (those between are never drawn): a list several
 *  sessions keep reordering moves once a beat, not at each one's every step. What the user did
 *  (a row dragged, a session made) never waits (moves.ts paceWait). */
export function usePaced<T>(value: T, order: string): T {
  const held = useRef({ value, order, at: 0 });
  const [, tick] = useState({});
  const h = held.current;
  let wait = 0;
  if (order === h.order) h.value = value;
  else if (!(wait = moves?.paceWait(h.at) ?? 0)) held.current = { value, order, at: performance.now() };
  useEffect(() => {
    const t = wait && setTimeout(tick, wait, {});
    return () => clearTimeout(t);
  });
  return held.current.value;
}

/** Glide: a row whose keys change width (a key gains an icon, a name grows, a key comes or goes):
 *  the others slide to where they now are instead of jumping, a new one fades in. Watches the row
 *  itself, so it holds whichever component re-rendered. Read after layout, before paint (the
 *  observers' callbacks), so nothing is drawn in the wrong place first. */
export function useGlide(ref: RefObject<HTMLElement | null>) {
  useLayoutEffect(() => {
    const root = ref.current;
    if (!root) return;
    const read = () => new Map([...root.children].map((el) => [el as HTMLElement, (el as HTMLElement).offsetLeft]));
    let last = read();
    const check = () => {
      const now = read();
      const calm = reduced();
      for (const [el, x] of now) {
        const was = last.get(el);
        if (was === undefined) el.animate([{ opacity: 0 }, { opacity: 1 }], { duration: motion.dur(2), easing: motion.ease("out") });
        else if (was !== x && !calm) el.animate([{ transform: `translateX(${was - x}px)` }, { transform: "none" }], { duration: motion.dur(3), easing: motion.ease("out") });
      }
      last = now;
    };
    const ro = new ResizeObserver(check);
    const watch = () => {
      ro.disconnect();
      ro.observe(root);
      for (const el of root.children) ro.observe(el);
    };
    watch();
    const mo = new MutationObserver(() => (watch(), check()));
    mo.observe(root, { childList: true });
    return () => (ro.disconnect(), mo.disconnect());
  }, [ref]);
}

/** Send: the new bubble fades in as the conversation is pushed up by it (the chat's follow,
 *  chat/stick.tsx, its scroll place followed quickly), begun together. */
export function pushIn(bubble: HTMLElement, from?: number): number {
  moveLog("pushIn", "send", { ms: Math.round(motion.move()) });
  const a = reduced()
    ? bubble.animate([{ opacity: 0 }, { opacity: 1 }], { duration: motion.fade() })
    : bubble.animate([{ opacity: 0, transform: "translateY(6px) scale(0.98)" }, { opacity: 1, transform: "none" }], { duration: motion.move(), easing: motion.ease("out"), fill: "backwards" });
  // Begun at from (the timeline's time): the message's own row, come from the record in the
  // middle of its bubble's coming in, goes on from where that was, not drawn whole at once.
  const now = (document.timeline.currentTime as number | null) ?? performance.now();
  try {
    a.startTime = from ?? now;
  } catch {
    // No timeline time (a page not shown).
  }
  return from ?? now;
}
/** el fades in (motion.css --fade) as from it began (the timeline's time): drawn anew in the middle
 *  of it, it goes on from where it was; after it, nothing. */
export function fadeIn(el: HTMLElement, from: number) {
  const now = (document.timeline.currentTime as number | null) ?? performance.now();
  if (now - from >= motion.fade()) return;
  const a = el.animate([{ opacity: 0 }, { opacity: 1 }], { duration: motion.fade(), easing: motion.ease("out"), fill: "backwards" });
  try {
    a.startTime = from;
  } catch {
    // No timeline time (a page not shown).
  }
}
/** Whether a send begun at from (pushIn's time) is still coming in. */
export const pushing = (from: number) => ((document.timeline.currentTime as number | null) ?? performance.now()) - from < motion.move();

/** How long a move to an uncached chat waits for its first screen before drawing anyway. */
const WAIT_FOR_PAGE = 60;

/** Moves to a chat. Chat to chat, or from nothing open, on a computer: swaps synchronously into
 *  the persistent top-bar shell and glides only the incoming viewport-capped [role="log"] with
 *  WAAPI (no document.startViewTransition), keeping live backdrop-filter glass continuous across
 *  every frame, avoiding full-page style recalculations and WebKit GPU memory leaks, and giving
 *  identical non-blocking speed on both single and rapid back-and-forth switches. */
export function pageTurn(order: () => string[], on: () => boolean): Turn {
  let seq = 0;
  let turning: Animation | null = null;
  return (from, to, draw) => {
    const mine = ++seq;
    // Out of the settings: the chat under them is drawn already.
    if (to.name !== "chat" || (from.name !== "chat" && from.name !== "home") || (from.name === "chat" && from.id === to.id) || document.hidden) return draw();
    const still = !!document.querySelector("[data-still]");
    const turns = on() && !still;
    const ids = order();
    const a = from.name === "chat" ? ids.indexOf(from.id) : -1;
    const b = ids.indexOf(to.id);
    const dir = a < 0 || b < 0 || b > a ? "next" : "prev";
    const chat = peekChat(to.id);
    // One whose log is already held draws immediately on the click while anything new is fetched
    // in the background; only an uncached chat waits briefly for its first screen.
    const whole = isWhole(to.id);
    if (!chat) ahead(to.id, true);
    else since(chat, true);
    const coming = whole ? undefined : peekChat(to.id)?.coming;
    const held = !!getCarried(`session:${to.id}`);
    const state = stateAhead(to.id, held || whole);
    const wait = whole ? [] : held ? [coming] : [coming, state];
    const start = () => {
      if (mine !== seq) return; // a later move draws instead
      turning?.cancel();
      turning = null;
      // What still moves in the chat being left is put where it goes.
      for (const a of document.querySelector('[role="log"]')?.getAnimations({ subtree: true }) ?? [])
        if (a.effect?.getTiming().iterations !== Infinity) a.finish();
      if (!turns || reduced()) return draw();
      flushSync(draw);
      const log = document.querySelector<HTMLElement>('.g-turn [role="log"]');
      if (!log?.animate) return;
      const dist = parseFloat(token("--turn-in", "5px")) || 0;
      const dy = dir === "next" ? dist : -dist;
      const dur = ms(token("--turn-dur", "110ms"));
      // Start at partial opacity (never 0) so content stays behind the live frosted top bar and
      // composer from frame 0 — zero blank flash and zero backdrop-filter drop.
      const anim = log.animate(
        dy ? [{ opacity: 0.6, transform: `translateY(${dy}px)` }, { opacity: 1, transform: "none" }] : [{ opacity: 0.6 }, { opacity: 1 }],
        { duration: dur, easing: motion.ease("spring") },
      );
      turning = anim;
      void anim.finished
        .finally(() => {
          if (turning === anim) turning = null;
        })
        .catch(() => {});
    };
    if (still || !wait.some(Boolean)) return start();
    void Promise.race([Promise.all(wait), new Promise((r) => setTimeout(r, WAIT_FOR_PAGE))]).then(start);
  };
}
