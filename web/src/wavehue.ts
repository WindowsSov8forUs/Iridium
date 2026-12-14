// Shared live interface wave hue (--wave-h on :root): turns slowly across soft non-green hues
// everywhere in the app (Home, Chat, mobile dock and pull-up handle), starting from a random
// phase on each page load so chat-direct entries never stall on the static CSS default (blue).
import { useEffect } from "react";

/** The line's soft hues (oklch), ping-ponging across teal, blue, lavender, rose, peach
 *  so no step passes through green (kumo, 2026-12-07: 不要绿). */
const HUES = [200, 238, 285, 335, 410];
const ROUND = [...HUES, ...HUES.slice(1, -1).reverse()];
/** Each hue held this long (s), drifting a little, then over to the next in MOVE (s). */
const HOLD = 16, MOVE = 7;
export const WAVE_CYCLE_SEC = (HOLD + MOVE) * ROUND.length;

/** Random starting phase per page load so initial tint is evenly spread across the palette. */
const START_OFFSET_SEC = Math.random() * WAVE_CYCLE_SEC;

/** The line's hue at time t (s): held a while, drifting slowly (a tenth of the way), then going
 *  over a little quicker to the next, eased in and out. Hues past 360 are turned round by oklch. */
export function waveHue(t: number): number {
  const all = HOLD + MOVE, n = Math.floor(t / all), u = t / all - n, i = ((n % ROUND.length) + ROUND.length) % ROUND.length;
  const a = ROUND[i]!, b = ROUND[(i + 1) % ROUND.length]!;
  const k = Math.max(0, Math.min(1, (u * all - HOLD) / MOVE)), e = k * k * (3 - 2 * k);
  return a + (b - a) * (0.1 * u + 0.9 * e);
}

/** Current live wave hue (degrees) using this page load's random phase offset. */
export const liveWaveHue = (nowMs = Date.now(), offsetSec = START_OFFSET_SEC): number => waveHue(nowMs / 1000 + offsetSec);

/** Syncs :root --wave-h to the live hue right now. */
export function syncWaveHue(nowMs = Date.now()): string {
  const h = liveWaveHue(nowMs).toFixed(2);
  if (typeof document !== "undefined") document.documentElement.style.setProperty("--wave-h", h);
  return h;
}

// Seed :root before first paint so frame 0 already uses the randomized hue instead of static 238.
syncWaveHue();

/** Keeps :root --wave-h gently cycling across every view (Home, Chat, Settings, mobile panels). */
export function useWaveHue() {
  useEffect(() => {
    let raf = 0, last = -1e9;
    const step = (t: number) => {
      if (t - last > 100) ((last = t), syncWaveHue());
      raf = requestAnimationFrame(step);
    };
    const start = () => {
      if (raf || document.hidden) return;
      last = -1e9;
      syncWaveHue();
      raf = requestAnimationFrame(step);
    };
    const stop = () => {
      if (!raf) return;
      cancelAnimationFrame(raf);
      raf = 0;
    };
    const onVis = () => (document.hidden ? stop() : start());
    start();
    document.addEventListener("visibilitychange", onVis);
    return () => {
      document.removeEventListener("visibilitychange", onVis);
      stop();
    };
  }, []);
}
