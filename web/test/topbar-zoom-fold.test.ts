import { describe, expect, test } from "vitest";
import { createWheelSwipeState, stepWheelSwipe } from "../src/chat/zoom-lib";
import { createWheelZoomState, stepWheelZoom } from "../src/zoomgesture";
import { recentTimeBuckets } from "../src/sidebarzoom";
import { plan, usageOf, type Entry } from "../src/device/store";
import type { Session } from "../src/api/types.gen";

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

describe("semantic zoom wheel accumulator", () => {
  test("pinch-in enters overview once and pinch-out exits overview once", () => {
    const st = createWheelZoomState();
    expect(stepWheelZoom(st, 20, false, 100)).toBeNull();
    expect(stepWheelZoom(st, 30, false, 116)).toBe("out");
    expect(stepWheelZoom(st, 40, true, 132)).toBeNull();
    expect(stepWheelZoom(st, -50, true, 500)).toBe("in");
  });
});

describe("sidebar recent time buckets", () => {
  test("groups recent sessions chronologically and preserves firstIndex", () => {
    const now = new Date(2027, 0, 15, 14, 0, 0).getTime();
    const mk = (id: string, updatedAt: number): Session => ({ id, updatedAt, status: "idle", agent: "claude", cwd: "/", name: id } as Session);
    const list = [
      mk("s1", now - 10_000),
      mk("s2", now - 3600_000),
      mk("s3", new Date(2027, 0, 14, 18, 0, 0).getTime()),
      mk("s4", new Date(2027, 0, 10, 12, 0, 0).getTime()),
      mk("s5", new Date(2026, 11, 25, 12, 0, 0).getTime()),
      mk("s6", new Date(2026, 9, 1, 12, 0, 0).getTime()),
    ];
    const buckets = recentTimeBuckets(list, now);
    expect(buckets.map((b) => [b.key, b.firstIndex, b.sessions.length])).toEqual([
      ["today", 0, 2],
      ["yesterday", 2, 1],
      ["week", 3, 1],
      ["month", 4, 1],
      ["earlier", 5, 1],
    ]);
  });
});

describe("timeline device cache accounting", () => {
  test("usageOf and sweep plan account for timeline entries independently", () => {
    const now = 10_000_000_000;
    const es: Entry[] = [
      { key: "chat:c1", cat: "chat", size: 1000, used: now - 1000 },
      { key: "timeline:c1", cat: "timeline", size: 400, used: now - 1000 },
      { key: "timeline:old", cat: "timeline", size: 500, used: now - 10 * 86_400_000 },
    ];
    const u = usageOf(es);
    expect(u.timeline).toEqual({ n: 2, bytes: 900 });
    expect(u.chat).toEqual({ n: 1, bytes: 1000 });
    expect(plan(es, now, { days: 7, capMB: 200, chats: true })).toEqual(["timeline:old"]);
  });
});
