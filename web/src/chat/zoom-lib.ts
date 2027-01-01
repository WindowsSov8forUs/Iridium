// A picture opened over the page, to look closer (otae-c, 2026-11-22: as the Codex app's viewer,
// its ZoomableStage): the picture fit to the window is scale 1; zoomed, it is moved by an offset
// from the middle, its middle the transform's origin. Kept apart from zoom.tsx to be tested.

export type Pt = { x: number; y: number };
export const ORIGIN: Pt = { x: 0, y: 0 };

/** How far past its fit the picture goes: at least 5 times, and at least twice its own pixels. */
export const maxScale = (fitRatio: number) => Math.max(5, fitRatio > 0 ? 2 / fitRatio : 5);

export const clamp = (v: number, lo: number, hi: number) => Math.min(Math.max(v, lo), hi);

/** offset kept so the picture, w×h fit at scale, shows no more than 24px of the window (vw×vh)
 *  past its edge; one smaller than the window stays in its middle. */
export function bound(offset: Pt, scale: number, w: number, h: number, vw: number, vh: number): Pt {
  const room = (size: number, view: number) => (size > view ? (size - view) / 2 + 24 : 0);
  const mx = room(w * scale, vw);
  const my = room(h * scale, vh);
  return { x: clamp(offset.x, -mx, mx), y: clamp(offset.y, -my, my) };
}

/** The offset that keeps the point at (screen, its distance from the window's middle) where it is
 *  as the scale goes from `from` to `to`. */
export function zoomAt(offset: Pt, from: number, to: number, at: Pt): Pt {
  const k = to / from;
  return { x: at.x - (at.x - offset.x) * k, y: at.y - (at.y - offset.y) * k };
}

export const SWIPE_THRESHOLD = 60;
export const SWIPE_QUIET_MS = 180;
export const SWIPE_COOLDOWN_MS = 380;

export type WheelSwipeState = {
  acc: number;
  lastAt: number;
  locked: boolean;
  lockedDir: -1 | 0 | 1;
  firedAt: number;
  tail: number;
};

export function createWheelSwipeState(): WheelSwipeState {
  return { acc: 0, lastAt: 0, locked: false, lockedDir: 0, firedAt: 0, tail: Infinity };
}

/** Handles horizontal wheel events (macOS trackpad two-finger swipe) at scale <= 1.
 *  Returns -1 (previous image), 1 (next image), or 0 (no step). Stays latched through
 *  macOS inertia decay so a single flick switches strictly one image even when Viewer remounts. */
export function stepWheelSwipe(st: WheelSwipeState, dx: number, dy: number, now: number): -1 | 0 | 1 {
  const ax = Math.abs(dx);
  const ay = Math.abs(dy);
  if (ax === 0 || ax <= ay * 1.25) return 0;

  if (now - st.lastAt > SWIPE_QUIET_MS) {
    st.acc = 0;
    st.locked = false;
    st.lockedDir = 0;
    st.tail = Infinity;
  }
  st.lastAt = now;

  const dir: -1 | 1 = dx > 0 ? 1 : -1;
  if (st.locked) {
    const reversed = dir !== st.lockedDir && ax >= 14;
    const freshBurst = now - st.firedAt >= SWIPE_COOLDOWN_MS && ax > st.tail * 2 + 8;
    if (!reversed && !freshBurst) {
      if (ax < st.tail) st.tail = ax;
      return 0;
    }
    st.locked = false;
    st.lockedDir = 0;
    st.acc = 0;
    st.tail = Infinity;
  }

  // If direction flips mid-accumulation before firing, start fresh in the new direction.
  if (st.acc !== 0 && Math.sign(st.acc) !== dir) st.acc = 0;
  st.acc += dx;
  if (Math.abs(st.acc) >= SWIPE_THRESHOLD) {
    st.acc = 0;
    st.locked = true;
    st.lockedDir = dir;
    st.firedAt = now;
    st.tail = ax;
    return dir;
  }
  return 0;
}
