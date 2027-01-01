// finished.ts: the promise as the browser's own, made from the animation's events; an animation a
// script has had loses its timeline, and what it did, once it is done with, and only then.
import { expect, test, vi } from "vitest";
import { finishedOf, keep } from "../src/finished";

const animation = (playState: AnimationPlayState) => Object.assign(new EventTarget(), { playState }) as unknown as Animation;

test("resolves with the animation as it finishes, at once when it has", async () => {
  const a = animation("running");
  const p = finishedOf(a);
  a.dispatchEvent(new Event("finish"));
  expect(await p).toBe(a);
  const over = animation("finished");
  expect(await finishedOf(over)).toBe(over);
});

test("rejects as it is cancelled; unheard, that is no error", async () => {
  const a = animation("running");
  finishedOf(a);
  const p = finishedOf(a);
  a.dispatchEvent(new Event("cancel"));
  await expect(p).rejects.toMatchObject({ name: "AbortError" });
});

test("lets go of what is done with, once its events have been sent; never of what is not", () => {
  vi.useFakeTimers();
  try {
    const one = (playState: AnimationPlayState, fill = "none", isConnected = true, more = {}) =>
      keep({ playState, timeline: {}, effect: { target: { isConnected }, getTiming: () => ({ fill }) }, ...more } as unknown as Animation);
    const css = { transitionProperty: "opacity" };
    const done = [one("finished"), one("idle"), one("running", "none", false), one("finished", "both", false), one("idle", "none", false, css)];
    const kept = [one("running"), one("finished", "forwards"), one("finished", "none", true, css), one("finished", "none", true, { animationName: "a" })];
    // First seen done with, its events may be to come.
    vi.runOnlyPendingTimers();
    expect(done.every((a) => a.timeline)).toBe(true);
    vi.runAllTimers();
    // With no timeline alone, Chromium has an ended one running for ever.
    expect(done.map((a) => [a.timeline, a.effect])).toEqual(done.map(() => [null, null]));
    expect(kept.every((a) => a.timeline && a.effect)).toBe(true);
    // The next one had: those left are looked at again.
    (kept[0] as { playState: string }).playState = "finished";
    for (const a of kept.slice(1)) (a.effect as unknown as { target: { isConnected: boolean } }).target.isConnected = false;
    one("running");
    vi.runAllTimers();
    expect(kept.map((a) => a.timeline)).toEqual(kept.map(() => null));
  } finally {
    vi.useRealTimers();
  }
});
