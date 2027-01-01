// The phone's bottom panels (src/panel.ts): the one spring they glide on, and what waits while one moves.
import { expect, test, vi } from "vitest";
import { isInHand, moving, whenStill } from "../src/inhand";
import { spring } from "../src/panel";

test("a glide starts where the panel is as fast as it was going, and never goes past its end", () => {
  for (const [from, to] of [[120, 549], [549, -32], [300, 310], [40, 800]] as const)
    for (const v of [0, 0.3, 2, 9, -0.5, -4]) {
      const way = spring(from, to, v), up = to > from ? 1 : -1;
      expect(way.at(0)).toBeCloseTo(from, 6);
      // Thrown at its end faster than it can stop there, it goes slower; thrown the other way, as it was.
      if (v * up < 1) expect(way.at(0.01) - way.at(0)).toBeCloseTo(v * 0.01, 3);
      for (let t = 0; t <= way.ms + 50; t += 4) expect((to - way.at(t)) * up).toBeGreaterThanOrEqual(0);
      expect(way.at(way.ms)).toBe(to);
    }
});

test("what comes meanwhile waits till the panel is still, each in its turn", async () => {
  const did: number[] = [];
  moving();
  for (const n of [1, 2, 3]) whenStill(() => void did.push(n));
  expect([isInHand(), did]).toEqual([true, []]);
  await vi.waitFor(() => expect(did).toEqual([1, 2, 3]), { timeout: 10_000 });
  whenStill(() => void did.push(4));
  expect(did).toEqual([1, 2, 3, 4]);
});
