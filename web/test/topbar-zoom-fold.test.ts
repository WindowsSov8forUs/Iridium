import { describe, expect, test } from "vitest";
import { createWheelSwipeState, stepWheelSwipe } from "../src/chat/zoom-lib";

describe("gallery macOS trackpad horizontal swipe", () => {
  test("single flick with decaying inertia flips strictly once", () => {
    const st = createWheelSwipeState();
    let t = 1000;
    expect(stepWheelSwipe(st, 22, 1, (t += 16))).toBe(0);
    expect(stepWheelSwipe(st, 24, 2, (t += 16))).toBe(0);
    expect(stepWheelSwipe(st, 20, 1, (t += 16))).toBe(1);
    for (const dx of [35, 30, 24, 18, 14, 10, 7, 5, 3, 2, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1]) {
      expect(stepWheelSwipe(st, dx, 0, (t += 20))).toBe(0);
    }
    t += 250;
    expect(stepWheelSwipe(st, 35, 0, (t += 16))).toBe(0);
    expect(stepWheelSwipe(st, 35, 0, (t += 16))).toBe(1);
  });

  test("opposite direction unlocks promptly and vertical scroll is ignored", () => {
    const st = createWheelSwipeState();
    expect(stepWheelSwipe(st, 10, 30, 100)).toBe(0);
    expect(stepWheelSwipe(st, 65, 0, 120)).toBe(1);
    expect(stepWheelSwipe(st, -35, 0, 160)).toBe(0);
    expect(stepWheelSwipe(st, -35, 0, 176)).toBe(-1);
  });
});
