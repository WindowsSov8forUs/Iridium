// A row of keys wider than its place pages (kumo, 2026-12-01: the + panel's computers): keys at
// the ends with more past them, a press moving it by about what is seen with no key cut at the
// edge it starts from, and the one picked brought into view.
import { describe, expect, test } from "vitest";
import { KEY_ROOM, rowEdges, rowLast, rowPage, rowShow, type Span, type View } from "../src/pagedrow";

// Ten keys 80 wide, 4 apart, the row padded 4: 4–84, 88–168, …; seen 300 of it.
const spans: Span[] = Array.from({ length: 10 }, (_, i) => ({ left: 4 + 84 * i, right: 84 + 84 * i }));
const width = 300;
const max = spans.at(-1)!.right + 4 - width;
const at = (x: number): View => ({ at: x, width, max });
/** The keys seen whole at x, clear of the paging keys. */
const whole = (x: number) => {
  const { back, on } = rowEdges(at(x));
  return spans.filter((s) => s.left >= x + (back ? KEY_ROOM : 0) && s.right <= x + width - (on ? KEY_ROOM : 0)).map((s) => spans.indexOf(s));
};

describe("a paged row", () => {
  test("it fits: no keys", () => {
    expect(rowEdges({ at: 0, width: 300, max: 0 })).toEqual({ back: false, on: false });
  });
  test("at its start the key on alone, in the middle both, at its end back alone", () => {
    expect(rowEdges(at(0))).toEqual({ back: false, on: true });
    expect(rowEdges(at(200))).toEqual({ back: true, on: true });
    expect(rowEdges(at(max))).toEqual({ back: true, on: false });
  });
  test("on: the first not whole leads the next page, whole past the key back; back the same way", () => {
    expect(whole(0)).toEqual([0, 1, 2]);
    const second = rowPage(spans, at(0), 1);
    expect(second).toBe(spans[3]!.left - KEY_ROOM);
    expect(whole(second)[0]).toBe(3);
    const third = rowPage(spans, at(second), 1);
    expect(whole(third)[0]).toBe(whole(second).at(-1)! + 1);
    // On to the end, never past it; back again to the start, the one leading each page whole.
    let x = third;
    for (let i = 0; i < 10 && x < max; i++) x = rowPage(spans, at(x), 1);
    expect(x).toBe(max);
    expect(whole(max).at(-1)).toBe(9);
    const back = rowPage(spans, at(second), -1);
    expect(back).toBe(0);
    const before = rowPage(spans, at(third), -1);
    expect(whole(before).at(-1)).toBe(whole(third)[0]! - 1);
    expect(spans.some((s) => s.left < before + KEY_ROOM && s.right > before + KEY_ROOM && before > 0)).toBe(false);
  });
  test("the last page starts with one whole too: room after the last key", () => {
    const last = rowLast(spans, max);
    expect(last).toBeGreaterThanOrEqual(max);
    const lead = spans.find((s) => s.left - KEY_ROOM === last)!;
    expect(lead).toBeDefined();
    expect(rowLast(spans, 0)).toBe(0);
    expect(rowLast(spans, -20)).toBe(-20);
  });
  test("the one picked brought into view, clear of the keys; one seen left where it is", () => {
    expect(rowShow(spans[1]!, at(0))).toBeNull();
    const to = rowShow(spans[6]!, at(0))!;
    expect(whole(to)).toContain(6);
    const first = rowShow(spans[0]!, at(to));
    expect(first).toBe(0);
    expect(rowShow(spans[9]!, at(0))).toBe(max);
  });
  test("brought into view going on, a key leads whole past the key back (none cut under it)", () => {
    for (const i of [4, 5, 6, 7, 8]) {
      const to = rowShow(spans[i]!, at(0), KEY_ROOM, spans);
      // At the row's very end the room after the last key does it (rowLast).
      if (to === null || to === 0 || to === max) continue;
      expect(whole(to)).toContain(i);
      expect(spans.some((s) => s.left < to + KEY_ROOM && s.right > to + KEY_ROOM)).toBe(false);
    }
  });
});
