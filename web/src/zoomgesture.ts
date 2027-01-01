// Unified semantic zoom gesture hook (kumo #1, #144 Scheme A):
// - Non-passive wheel with ctrlKey && !metaKey (macOS Chrome/Firefox trackpad pinch + Windows/Linux
//   Ctrl+wheel; calling preventDefault yields priority over desktop bridge.go wheelZoom).
// - macOS Safari trackpad pinch via gesturestart / gesturechange / gestureend (matching zoom.tsx).
// - Touchscreen two-finger pinch via touchstart / touchmove / touchend.
// Yields whenever a modal/menu/input is active or open.
import { useEffect, useRef, type RefObject } from "react";

export const WHEEL_ZOOM_THRESHOLD = 45;
export const WHEEL_ZOOM_QUIET_MS = 220;

export type WheelZoomState = {
  acc: number;
  lastAt: number;
  latched: boolean;
};

export function createWheelZoomState(): WheelZoomState {
  return { acc: 0, lastAt: 0, latched: false };
}

/** Pure step function for ctrl+wheel / trackpad pinch zoom events (tested in zoomgesture.test.ts).
 *  Positive dy = pinch-in / zoom-out (enter overview); negative dy = pinch-out / zoom-in (exit). */
export function stepWheelZoom(
  st: WheelZoomState,
  dy: number,
  zoomedOut: boolean,
  now: number,
): "out" | "in" | null {
  if (now - st.lastAt > WHEEL_ZOOM_QUIET_MS) {
    st.acc = 0;
    st.latched = false;
  }
  st.lastAt = now;
  const clamped = Math.min(Math.max(dy, -60), 60);
  if (st.latched) {
    // Allow an intentional opposite reversal within the same burst after crossing back cleanly.
    if ((zoomedOut && clamped < 0) || (!zoomedOut && clamped > 0)) {
      st.acc += clamped;
      if (zoomedOut && st.acc <= -WHEEL_ZOOM_THRESHOLD * 1.4) {
        st.acc = 0;
        return "in";
      }
      if (!zoomedOut && st.acc >= WHEEL_ZOOM_THRESHOLD * 1.4) {
        st.acc = 0;
        return "out";
      }
    }
    return null;
  }
  st.acc += clamped;
  if (!zoomedOut && st.acc >= WHEEL_ZOOM_THRESHOLD) {
    st.acc = 0;
    st.latched = true;
    return "out";
  }
  if (zoomedOut && st.acc <= -WHEEL_ZOOM_THRESHOLD) {
    st.acc = 0;
    st.latched = true;
    return "in";
  }
  // Prevent accumulating runaway delta in the already-active direction.
  if (!zoomedOut && st.acc < -WHEEL_ZOOM_THRESHOLD) st.acc = -WHEEL_ZOOM_THRESHOLD;
  if (zoomedOut && st.acc > WHEEL_ZOOM_THRESHOLD) st.acc = WHEEL_ZOOM_THRESHOLD;
  return null;
}

const IGNORE_SEL = '[role="dialog"], [role="menu"], [role="listbox"], [data-zoom-ignore], input, textarea, select, [contenteditable="true"], [contenteditable=""]';

function shouldYield(target: EventTarget | null): boolean {
  if (target instanceof Element && target.closest(IGNORE_SEL)) return true;
  if (typeof document !== "undefined" && document.querySelector('[role="dialog"]')) return true;
  return false;
}

export type ZoomGestureOpts = {
  zoomedOut: boolean | (() => boolean);
  onZoomOut: () => void;
  onZoomIn: () => void;
  disabled?: boolean;
};

const isZoomedOut = (o: ZoomGestureOpts) => (typeof o.zoomedOut === "function" ? o.zoomedOut() : o.zoomedOut);

export function useZoomGesture(target: HTMLElement | null | RefObject<HTMLElement | null>, opts: ZoomGestureOpts) {
  const latest = useRef(opts);
  latest.current = opts;
  const el = target && "current" in target ? target.current : target;

  useEffect(() => {
    const node = target && "current" in target ? target.current : target;
    if (!node) return;
    const el = node;
    const wheelState = createWheelZoomState();

    const onWheel = (e: WheelEvent) => {
      const o = latest.current;
      if (o.disabled || !e.ctrlKey || e.metaKey || shouldYield(e.target)) return;
      e.preventDefault();
      const unit = e.deltaMode === WheelEvent.DOM_DELTA_LINE ? 16 : e.deltaMode === WheelEvent.DOM_DELTA_PAGE ? 400 : 1;
      const act = stepWheelZoom(wheelState, e.deltaY * unit, isZoomedOut(o), e.timeStamp || Date.now());
      if (act === "out") o.onZoomOut();
      else if (act === "in") o.onZoomIn();
    };

    // macOS Safari trackpad pinch emits gesturestart / gesturechange / gestureend instead of ctrl+wheel.
    let safariActive = false;
    let safariFired = false;
    const onGestureStart = (e: Event) => {
      const o = latest.current;
      if (o.disabled || shouldYield(e.target)) return;
      e.preventDefault();
      safariActive = true;
      safariFired = false;
    };
    const onGestureChange = (e: Event) => {
      if (!safariActive) return;
      const o = latest.current;
      if (o.disabled) {
        safariActive = false;
        return;
      }
      e.preventDefault();
      if (safariFired) return;
      const scale = (e as Event & { scale?: number }).scale ?? 1;
      const out = isZoomedOut(o);
      if (!out && scale < 0.84) {
        safariFired = true;
        o.onZoomOut();
      } else if (out && scale > 1.16) {
        safariFired = true;
        o.onZoomIn();
      }
    };
    const onGestureEnd = (e: Event) => {
      if (!safariActive) return;
      e.preventDefault();
      safariActive = false;
      safariFired = false;
    };

    // Touchscreen two-finger pinch.
    let touchStartDist = 0;
    let touchFired = false;
    const touchDist = (t: TouchList) => {
      const a = t[0]!;
      const b = t[1]!;
      return Math.hypot(a.clientX - b.clientX, a.clientY - b.clientY);
    };
    const onTouchStart = (e: TouchEvent) => {
      const o = latest.current;
      if (o.disabled || e.touches.length !== 2 || shouldYield(e.target)) {
        touchStartDist = 0;
        return;
      }
      const d = touchDist(e.touches);
      if (d >= 24) {
        touchStartDist = d;
        touchFired = false;
      }
    };
    const onTouchMove = (e: TouchEvent) => {
      if (!touchStartDist || e.touches.length !== 2) return;
      const o = latest.current;
      if (o.disabled) {
        touchStartDist = 0;
        return;
      }
      const ratio = touchDist(e.touches) / touchStartDist;
      if (Math.abs(ratio - 1) > 0.08 && e.cancelable) e.preventDefault();
      if (touchFired) return;
      const out = isZoomedOut(o);
      if (!out && ratio < 0.82) {
        touchFired = true;
        o.onZoomOut();
      } else if (out && ratio > 1.18) {
        touchFired = true;
        o.onZoomIn();
      }
    };
    const onTouchEnd = (e: TouchEvent) => {
      if (e.touches.length < 2) {
        touchStartDist = 0;
        touchFired = false;
      }
    };

    el.addEventListener("wheel", onWheel, { passive: false });
    el.addEventListener("gesturestart", onGestureStart);
    el.addEventListener("gesturechange", onGestureChange);
    el.addEventListener("gestureend", onGestureEnd);
    el.addEventListener("touchstart", onTouchStart, { passive: true });
    el.addEventListener("touchmove", onTouchMove, { passive: false });
    el.addEventListener("touchend", onTouchEnd);
    el.addEventListener("touchcancel", onTouchEnd);
    return () => {
      el.removeEventListener("wheel", onWheel);
      el.removeEventListener("gesturestart", onGestureStart);
      el.removeEventListener("gesturechange", onGestureChange);
      el.removeEventListener("gestureend", onGestureEnd);
      el.removeEventListener("touchstart", onTouchStart);
      el.removeEventListener("touchmove", onTouchMove);
      el.removeEventListener("touchend", onTouchEnd);
      el.removeEventListener("touchcancel", onTouchEnd);
    };
  }, [target, el]);
}
