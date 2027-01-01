import { useEffect, type RefObject } from "react";

/** Axis-locked wheel handler so macOS trackpad horizontal, vertical, and slightly-diagonal
 *  two-finger swipes (even with 1-5px start-of-gesture opposite-axis jitter) and mouse wheels
 *  all scroll el horizontally without locking onto the wrong axis or oscillating. */
export function useHorizontalWheel(ref: RefObject<HTMLElement | null>, active = true, onMove?: () => void) {
  useEffect(() => {
    const el = ref.current;
    if (!el || !active) return;
    let axis: "x" | "y" | null = null;
    let accX = 0;
    let accY = 0;
    let sumX = 0;
    let sumY = 0;
    let lastAt = 0;
    const onWheel = (e: WheelEvent) => {
      if (e.ctrlKey) return;
      const scale = e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? Math.max(el.clientWidth, 1) : 1;
      const dx = e.deltaX * scale;
      const dy = e.deltaY * scale;
      if (dx === 0 && dy === 0) return;
      const now = performance.now();
      if (now - lastAt > 140) {
        axis = null;
        accX = 0;
        accY = 0;
        sumX = 0;
        sumY = 0;
      }
      lastAt = now;

      let delta = 0;
      if (axis === null) {
        accX += Math.abs(dx);
        accY += Math.abs(dy);
        sumX += dx;
        sumY += dy;
        if (Math.max(accX, accY) < 6) {
          if (el.scrollWidth > el.clientWidth || Math.abs(dx) >= Math.abs(dy)) e.preventDefault();
          return;
        }
        axis = accX >= accY ? "x" : "y";
        delta = axis === "x" ? sumX : sumY;
      } else {
        delta = axis === "x" ? dx : dy;
      }

      const max = el.scrollWidth - el.clientWidth;
      if (max <= 0) {
        if (axis === "x") e.preventDefault();
        return;
      }
      e.preventDefault();
      if (delta === 0) return;
      const next = Math.max(0, Math.min(max, el.scrollLeft + delta));
      if (next !== el.scrollLeft) {
        el.scrollLeft = next;
        onMove?.();
      }
    };
    el.addEventListener("wheel", onWheel, { passive: false });
    return () => el.removeEventListener("wheel", onWheel);
  }, [ref, active, onMove]);
}
