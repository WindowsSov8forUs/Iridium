// The time over a run of messages says its date where it is not today or yesterday, never a
// weekday alone (otae, 2026-11-30: "周六 13:28").
import { afterEach, describe, expect, test, vi } from "vitest";
import { dayOf, markDay } from "../src/chat/said";
import { setLang } from "../src/i18n";

afterEach(() => vi.useRealTimers());

describe("the day over messages", () => {
  test("today, yesterday, else the date", () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date(2026, 10, 30, 15, 0));
    setLang("zh");
    expect(markDay(new Date(2026, 10, 30, 9, 0).getTime())).toBe("今天");
    expect(markDay(new Date(2026, 10, 29, 23, 0).getTime())).toBe("昨天");
    const sat = new Date(2026, 10, 28, 13, 28).getTime();
    expect(markDay(sat)).toBe(dayOf(sat));
    expect(markDay(sat)).toMatch(/28/);
    expect(markDay(new Date(2025, 0, 2).getTime())).toMatch(/2025/);
  });
});
