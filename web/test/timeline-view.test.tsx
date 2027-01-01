import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { describe, expect, test, vi } from "vitest";
import { api, ApiError } from "../src/api/client";
import { TimelineView } from "../src/chat/channel/timeline";
import { RANGE, setLayer } from "../src/chat/size";
import { clearTimelineMem, loadTimeline, saveTimeline } from "../src/device/timelines";
import * as store from "../src/device/store";
import { t } from "../src/i18n";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

function mount(node: ReactNode) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  act(() => root.render(<QueryClientProvider client={qc}>{node}</QueryClientProvider>));
  return {
    host,
    rerender: (next: ReactNode) => act(() => root.render(<QueryClientProvider client={qc}>{next}</QueryClientProvider>)),
    unmount: () => {
      act(() => root.unmount());
      host.remove();
      qc.clear();
    },
  };
}

const flush = () => act(async () => { await Promise.resolve(); await Promise.resolve(); await new Promise((r) => setTimeout(r, 0)); });

describe("TimelineView", () => {
  test("renders prefetched timeline with full date+time and jumps to bucket first seq", async () => {
    const ch = "ch-ui-timeline-test";
    const past = new Date(2026, 11, 30, 14, 35, 0).getTime();
    await saveTimeline(ch, {
      channel: ch,
      end: 12,
      total: 12,
      buckets: [
        { first: 1, last: 5, at: past, endAt: past + 60_000, count: 5, preview: "第一段讨论", senders: [] },
        { first: 6, last: 12, at: Date.now() - 60_000, endAt: Date.now(), count: 7, preview: "最新讨论", senders: [] },
      ],
    });
    const onPick = vi.fn();
    const ui = mount(
      <TimelineView
        id={ch}
        logEnd={12}
        anchorSeq={10}
        top={48}
        bottom={64}
        onPick={onPick}
      />,
    );
    const rows = ui.host.querySelectorAll<HTMLButtonElement>("[data-tl-first]");
    expect(rows.length).toBe(2);
    const firstTime = rows[0]!.querySelector("[data-tl-time]")!.textContent ?? "";
    expect(firstTime).toMatch(/2026/);
    expect(firstTime).toMatch(/14:35|02:35 PM/);
    expect(rows[0]!.textContent).toContain("第一段讨论");
    act(() => rows[0]!.click());
    expect(onPick).toHaveBeenCalledWith(1);
    ui.unmount();
  });

  test("shows error with retry instead of empty state when fetch fails, and recovers on retry", async () => {
    clearTimelineMem();
    const ch = "ch-timeline-fail";
    const confSpy = vi.spyOn(store, "getConf").mockResolvedValue({ ...store.DEFAULTS, chats: false });
    const fetchSpy = vi
      .spyOn(api, "channelTimeline")
      .mockRejectedValueOnce(new ApiError(500, "boom"))
      .mockResolvedValueOnce({
        channel: ch,
        end: 3,
        total: 3,
        buckets: [{ first: 1, last: 3, at: Date.now(), endAt: Date.now(), count: 3, preview: "恢复成功", senders: [] }],
      });

    const ui = mount(<TimelineView id={ch} logEnd={3} top={48} bottom={64} onPick={() => {}} />);
    await flush();
    expect(ui.host.querySelector("[data-timeline-error]")).not.toBeNull();
    expect(ui.host.textContent).toContain(t("timeline.failed"));
    expect(ui.host.textContent).not.toContain(t("timeline.empty"));

    const retryBtn = ui.host.querySelector<HTMLButtonElement>("[data-timeline-retry]")!;
    expect(retryBtn).not.toBeNull();
    act(() => retryBtn.click());
    await flush();
    expect(ui.host.querySelector("[data-timeline-error]")).toBeNull();
    expect(ui.host.textContent).toContain("恢复成功");

    ui.unmount();
    fetchSpy.mockRestore();
    confSpy.mockRestore();
  });

  test("refreshes when logEnd advances while open and preserves cached buckets if refresh fails", async () => {
    clearTimelineMem();
    const ch = "ch-timeline-live-refresh";
    const confSpy = vi.spyOn(store, "getConf").mockResolvedValue({ ...store.DEFAULTS, chats: false });
    await saveTimeline(ch, {
      channel: ch,
      end: 26,
      total: 26,
      buckets: [{ first: 1, last: 26, at: Date.now(), endAt: Date.now(), count: 26, preview: "前 26 条", senders: [] }],
    });
    const fetchSpy = vi
      .spyOn(api, "channelTimeline")
      .mockResolvedValueOnce({
        channel: ch,
        end: 31,
        total: 31,
        buckets: [{ first: 1, last: 31, at: Date.now(), endAt: Date.now(), count: 31, preview: "更新到 31 条", senders: [] }],
      })
      .mockRejectedValueOnce(new ApiError(503, "503"));

    const ui = mount(<TimelineView id={ch} logEnd={26} top={48} bottom={64} onPick={() => {}} />);
    await flush();
    expect(fetchSpy).toHaveBeenCalledTimes(0);
    expect(ui.host.textContent).toContain("前 26 条");

    // New messages arrive while open -> refreshes to 31.
    ui.rerender(<TimelineView id={ch} logEnd={31} top={48} bottom={64} onPick={() => {}} />);
    await flush();
    expect(fetchSpy).toHaveBeenCalledTimes(1);
    expect(ui.host.textContent).toContain("更新到 31 条");

    // Refresh failure keeps existing cached buckets visible instead of replacing with error state.
    ui.rerender(<TimelineView id={ch} logEnd={33} top={48} bottom={64} onPick={() => {}} />);
    await flush();
    expect(ui.host.querySelector("[data-timeline-error]")).toBeNull();
    expect(ui.host.textContent).toContain("更新到 31 条");

    ui.unmount();
    fetchSpy.mockRestore();
    confSpy.mockRestore();
  });

  test("skips IndexedDB reads and writes when conf.chats is disabled", async () => {
    const confSpy = vi.spyOn(store, "getConf").mockResolvedValue({ ...store.DEFAULTS, chats: false });
    const dbSpy = vi.spyOn(store, "db");
    clearTimelineMem();
    await saveTimeline("ch-no-persist", { channel: "ch-no-persist", end: 1, total: 1, buckets: [] });
    clearTimelineMem();
    const loaded = await loadTimeline("ch-no-persist");
    expect(loaded).toBeUndefined();
    expect(dbSpy).not.toHaveBeenCalled();
    confSpy.mockRestore();
    dbSpy.mockRestore();
  });

  test("windows large bucket lists to the viewport around activeIdx and loads earlier buckets on scroll", async () => {
    clearTimelineMem();
    const ch = "ch-timeline-large";
    const base = new Date(2026, 9, 1, 10, 0, 0).getTime();
    const buckets = Array.from({ length: 400 }, (_, i) => ({
      first: i * 40 + 1,
      last: (i + 1) * 40,
      at: base + i * 3_600_000,
      endAt: base + i * 3_600_000 + 60_000,
      count: 40,
      preview: `第 ${i + 1} 段消息`,
      senders: [],
    }));
    await saveTimeline(ch, { channel: ch, end: 16_000, total: 16_000, buckets });

    const onPick = vi.fn();
    const ui = mount(<TimelineView id={ch} logEnd={16_000} anchorSeq={15_990} top={48} bottom={64} onPick={onPick} />);
    const initialRows = ui.host.querySelectorAll<HTMLButtonElement>("[data-tl-first]");
    // Must only mount the viewport window around the latest bucket, not all 400 rows.
    expect(initialRows.length).toBeGreaterThan(0);
    expect(initialRows.length).toBeLessThan(60);
    expect(ui.host.querySelector('[data-tl-idx="399"]')).not.toBeNull();
    expect(ui.host.querySelector('[data-tl-idx="0"]')).toBeNull();

    // Scrolling to the top mounts the earliest bucket and allows clicking to jump there.
    const scroller = ui.host.querySelector<HTMLElement>("[data-timeline-view]")!;
    act(() => {
      scroller.scrollTop = 0;
      scroller.dispatchEvent(new Event("scroll"));
    });
    const firstRow = ui.host.querySelector<HTMLButtonElement>('[data-tl-idx="0"]')!;
    expect(firstRow).not.toBeNull();
    expect(firstRow.textContent).toContain("第 1 段消息");
    act(() => firstRow.click());
    expect(onPick).toHaveBeenCalledWith(1);
    ui.unmount();
  });

  test("scales row height and scroll positioning with chat font size", async () => {
    clearTimelineMem();
    const ch = "ch-timeline-font-size";
    const base = new Date(2026, 9, 1, 10, 0, 0).getTime();
    const buckets = Array.from({ length: 200 }, (_, i) => ({
      first: i * 10 + 1,
      last: (i + 1) * 10,
      at: base + i * 3_600_000,
      endAt: base + i * 3_600_000 + 60_000,
      count: 10,
      preview: `段 ${i + 1}`,
      senders: [],
    }));
    await saveTimeline(ch, { channel: ch, end: 2000, total: 2000, buckets });

    try {
      setLayer("chat", 19);
      const ui = mount(<TimelineView id={ch} logEnd={2000} anchorSeq={2000} top={48} bottom={136} onPick={() => {}} />);
      const scroller = ui.host.querySelector<HTMLElement>("[data-timeline-view]")!;
      const lastRow = ui.host.querySelector<HTMLElement>('[data-tl-idx="199"]')!;
      expect(lastRow).not.toBeNull();
      const expectedRowH = Math.round(56 * (19 / 16));
      const expectedGap = Math.max(2, Math.round(2 * (19 / 16)));
      const expectedStride = expectedRowH + expectedGap;
      expect(lastRow.style.height).toBe(`${expectedRowH}px`);
      const viewH = window.innerHeight > 0 ? window.innerHeight : 720;
      const expectedMax = Math.max(0, 48 + (200 * expectedStride - expectedGap) + 136 - viewH);
      expect(scroller.scrollTop).toBe(expectedMax);
      ui.unmount();
    } finally {
      setLayer("chat", RANGE.chat.base);
    }
  });

  test("re-centers onto fresh active bucket after stale cache refresh unless the user scrolled away", async () => {
    clearTimelineMem();
    const ch = "ch-timeline-stale-recenter";
    const confSpy = vi.spyOn(store, "getConf").mockResolvedValue({ ...store.DEFAULTS, chats: false });
    const base = new Date(2026, 9, 1, 10, 0, 0).getTime();
    const allBuckets = Array.from({ length: 120 }, (_, i) => ({
      first: i * 10 + 1,
      last: (i + 1) * 10,
      at: base + i * 3_600_000,
      endAt: base + i * 3_600_000 + 60_000,
      count: 10,
      preview: `段 ${i + 1}`,
      senders: [],
    }));
    // Stale cache is missing the newest 6 buckets (ends at 1140 instead of 1200).
    await saveTimeline(ch, { channel: ch, end: 1140, total: 1140, buckets: allBuckets.slice(0, 114) });

    let resolveFetch!: (tl: { channel: string; end: number; total: number; buckets: typeof allBuckets }) => void;
    const fetchSpy = vi.spyOn(api, "channelTimeline").mockImplementation(
      () => new Promise((r) => { resolveFetch = r; }),
    );

    // Case 1: user has not scrolled -> fresh arrival moves scrollTop & mounts bucket 119.
    const ui1 = mount(<TimelineView id={ch} logEnd={1200} anchorSeq={1200} top={48} bottom={136} onPick={() => {}} />);
    const scroller1 = ui1.host.querySelector<HTMLElement>("[data-timeline-view]")!;
    const staleTop = scroller1.scrollTop;
    expect(ui1.host.querySelector('[data-tl-idx="113"]')).not.toBeNull();
    expect(ui1.host.querySelector('[data-tl-idx="119"]')).toBeNull();

    await act(async () => {
      resolveFetch({ channel: ch, end: 1200, total: 1200, buckets: allBuckets });
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(ui1.host.querySelector('[data-tl-idx="119"]')).not.toBeNull();
    expect(scroller1.scrollTop).toBeGreaterThan(staleTop);
    ui1.unmount();

    // Case 2: user scrolls to top before fresh data arrives -> scrollTop is NOT hijacked.
    clearTimelineMem();
    await saveTimeline(ch, { channel: ch, end: 1140, total: 1140, buckets: allBuckets.slice(0, 114) });
    const ui2 = mount(<TimelineView id={ch} logEnd={1200} anchorSeq={1200} top={48} bottom={136} onPick={() => {}} />);
    const scroller2 = ui2.host.querySelector<HTMLElement>("[data-timeline-view]")!;
    act(() => {
      scroller2.scrollTop = 0;
      scroller2.dispatchEvent(new Event("scroll"));
    });
    expect(ui2.host.querySelector('[data-tl-idx="0"]')).not.toBeNull();

    await act(async () => {
      resolveFetch({ channel: ch, end: 1200, total: 1200, buckets: allBuckets });
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(scroller2.scrollTop).toBe(0);
    expect(ui2.host.querySelector('[data-tl-idx="0"]')).not.toBeNull();
    ui2.unmount();

    fetchSpy.mockRestore();
    confSpy.mockRestore();
  });
});
