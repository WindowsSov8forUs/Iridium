// WebKit lets go of no animation a script has had in hand, nor of the element it moves with all that
// is in it, for two reasons, both taken away here, on the prototypes, as Base UI has them too at
// each menu and window that closes:
//
// - It counts as at work for as long as it has a timeline, ended or cancelled or not: one made by
//   animate(), and a CSS one a script got by getAnimations(). Each chat turned to left the one before
//   whole in memory: 24 000 elements of a page of 2 500 after 17 minutes (macOS 27.2, 2026-12-23).
//   So its timeline is taken as it is done with, and what it did with it: in Chromium one that ended
//   and has no timeline runs for ever, and whatever moves that element next is drawn by the page, a
//   frame behind what the browser moves by itself and still while the page is busy (2027-01-02).
// - Its `finished`, once fulfilled, holds its animation and the animation its promise. The same
//   promise is made from its events instead.

/** What scripts have had and may still be at work: whether it was done with as last looked at. */
const had = new Map<Animation, boolean>();
let looking: ReturnType<typeof setTimeout> | undefined;
/** How long after one is had they are looked over: those had by then have mostly ended. */
export const LOOK = 2_000;

/** Whether a is done with: its element is out of the page, or it is a script's own, ended, with
 *  nothing left of it to be seen. A CSS one is its element's as long as that is there. */
function over(a: Animation) {
  const e = a.effect as KeyframeEffect | null;
  if (!e?.target?.isConnected) return true;
  if ("animationName" in a || "transitionProperty" in a || (a.playState !== "finished" && a.playState !== "idle")) return false;
  return !/forwards|both/.test(e.getTiming().fill ?? "");
}

/** Let go of once seen done with twice: it is so a frame before its events are sent, and with no
 *  timeline they never are (a menu whose way out was waited for stayed in the page, unseen). Those
 *  left, still running or holding what they ended at, are looked at again as the next is had. */
function look() {
  looking = undefined;
  // Behind another tab no frame comes, nor an event with it.
  if (document.hidden) return;
  for (const [a, was] of had) {
    const now = over(a);
    if (was && now) {
      a.timeline = a.effect = null;
      had.delete(a);
    } else {
      had.set(a, now);
      if (now) looking ??= setTimeout(look, LOOK);
    }
  }
}

export function keep<A extends Animation>(a: A): A {
  if (!had.has(a)) had.set(a, false);
  looking ??= setTimeout(look, LOOK);
  return a;
}

export function finishedOf(a: Animation): Promise<Animation> {
  const p = new Promise<Animation>((ok, no) => {
    if (a.playState === "finished") return ok(a);
    a.addEventListener("finish", () => ok(a), { once: true });
    a.addEventListener("cancel", () => no(new DOMException("The animation was cancelled", "AbortError")), { once: true });
  });
  // As the browser's own: one cancelled that nobody waits for is no error.
  p.catch(() => {});
  return p;
}

if (typeof Animation !== "undefined") {
  Object.defineProperty(Animation.prototype, "finished", {
    configurable: true,
    enumerable: true,
    get(this: Animation) {
      return finishedOf(this);
    },
  });
  const { animate, getAnimations } = Element.prototype;
  Element.prototype.animate = function (...x) {
    return keep(animate.apply(this, x));
  };
  Element.prototype.getAnimations = function (...x) {
    return getAnimations.apply(this, x).map(keep);
  };
}
