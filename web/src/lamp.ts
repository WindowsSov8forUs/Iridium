// A lamp's breathing, by script and not in CSS: at the end of each round of a CSS animation WebKit
// wakes the page and works out its styles and layers, though the compositor moves it, for an event
// nobody hears. Eight in the list, each in its own time, held 4.6% of a Mac's core with the page at
// rest; one made by script is not woken for: 0.1% (2026-12-23). Few keyframes: WebKit goes through
// all of a transform's at each layout of the page's layers, and sixteen rounds written into one made
// that a third of a core.
import { isInHand, onHand } from "./inhand";

/** How long a breath is, by the lamp's look (ui.tsx LAMP): a row's, a logo's. */
const BREATH: Record<string, readonly [number, number]> = { running: [2000, 1800], compacting: [2000, 1800], starting: [1600, 1400], needs: [1600, 1600] };
const ROW = [{ opacity: 1 }, { opacity: 0.55 }, { opacity: 1 }];
const HALO = [{ opacity: 1, transform: "none" }, { opacity: 0, transform: "scale(0.54)" }, { opacity: 1, transform: "none" }];
const LOGO = [{ opacity: 1, transform: "scale(1)" }, { opacity: 0.35, transform: "scale(0.78)" }, { opacity: 1, transform: "scale(1)" }];

/** Those there are: its breaths, when they began (by time), whether it is seen. One breathes while it is seen and no
 *  panel moves: the compositor moves it, but in each frame the page draws of its own the browser works out the style
 *  of all that run, seen or not. The 31 of a phone's list, under the window's foot, were a third of each frame of its
 *  panel (2027-01-02). */
const lamps = new Map<Element, { on: Animation[]; from: number; seen: boolean }>();
const clock = () => Number(document.timeline?.currentTime ?? 0);
/** ms that panels have moved, and since when one does. */
let stood = 0, since = 0;
/** What they breathe by: it stands still with them. So those begun together stay in step, whichever were seen. */
const time = () => (isInHand() ? since : clock()) - stood;
function set(el: Element, seen: boolean) {
  const l = lamps.get(el);
  if (!l) return;
  l.seen = seen;
  for (const a of l.on) {
    if (seen) a.currentTime = time() - l.from;
    if (seen && !isInHand()) a.play();
    else a.pause();
  }
}
// From a little before it is seen: told of it, it is drawn a frame already.
const NEAR = { rootMargin: "80px", scrollMargin: "80px" };
const eye = typeof IntersectionObserver === "undefined" ? null : new IntersectionObserver((es) => es.forEach((e) => set(e.target, e.isIntersecting)), NEAR);
onHand(() => {
  if (isInHand()) since = clock();
  else stood += clock() - since;
  lamps.forEach((l, el) => l.seen && set(el, true));
});

/** A lamp's ref (a row's, or the dot in a logo's). Its look does not change in it: another look is another lamp
 *  (its key). */
export function breathing(el: HTMLElement | null) {
  const row = el?.classList.contains("row-lamp"), breath = BREATH[(row ? el : el?.parentElement)?.dataset.s ?? ""];
  if (!el?.animate || !breath) return;
  if (el.closest(".mobile-capsule") && matchMedia("(prefers-reduced-motion: reduce)").matches) return;
  const o = { duration: breath[row ? 0 : 1], iterations: Infinity };
  // The easing is each half's, as in a CSS animation, not the round's.
  const soft = (frames: Keyframe[]) => frames.map((f) => ({ ...f, easing: "ease-in-out" }));
  const on = row ? [el.animate(soft(ROW), o), el.animate(soft(HALO), { ...o, pseudoElement: "::after" })] : [el.animate(soft(LOGO), o)];
  // Still screenshots (?still=1).
  if (el.closest("[data-still]")) return on.forEach((a) => (a.pause(), (a.currentTime = 200)));
  lamps.set(el, { on, from: time(), seen: false });
  set(el, !eye);
  eye?.observe(el);
  return () => {
    eye?.unobserve(el);
    lamps.delete(el);
  };
}
