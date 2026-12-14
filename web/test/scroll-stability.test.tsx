// @vitest-environment happy-dom
// Regression tests for:
// 1. Image dimension caching (picdims) and aspect-ratio box locking (Picture).
// 2. Per-channel row height persistence and exact WorkLine row count reservation + revealDuration.
// 3. Clickable NickLink in join events resolved by member ID even after the agent renames itself.
import { QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { knowMe, queryClient } from "../src/api/client";
import { NickLink, Nicks, type Named } from "../src/chat/channel/nick";
import { boxes } from "../src/chat/channel/lazyrows";
import { persistedRowHeights, rememberRowHeight, rememberedWorkRows, resetRowHeights } from "../src/chat/channel/rowheights";
import { Picture } from "../src/chat/files";
import { knownPicDims, rememberPicDims, resetPicDims } from "../src/chat/picdims";
import { revealDuration, WorkLine } from "../src/chat/work";
import { resetSpans, seedSpans } from "../src/chat/spans";
import type { AgentRow } from "../src/chat/channel/lib";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
const LOCAL_ME = { id: "home/o1", name: "kumo", app: "home", node: "home", login: "o1", local: true, public: false, admin: true, bash: true, usedToday: 0 };

const roots: ReturnType<typeof createRoot>[] = [];
function draw(node: ReactNode): HTMLDivElement {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  roots.push(root);
  act(() => root.render(<QueryClientProvider client={queryClient}>{node}</QueryClientProvider>));
  return host;
}

beforeEach(() => {
  localStorage.clear();
  resetPicDims();
  resetRowHeights();
  queryClient.setQueryData(["me"], LOCAL_ME);
  knowMe({ id: "home/o1", app: "home", login: "o1" });
});

afterEach(() => {
  for (const r of roots.splice(0)) act(() => r.unmount());
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  localStorage.clear();
  resetPicDims();
  resetRowHeights();
  act(() => resetSpans());
  document.body.innerHTML = "";
});

describe("picdims and Picture box reservation", () => {
  test("locks button aspectRatio and HTML width/height when dims are known or cached", () => {
    const url = "/v1/internal/sessions/s1/files/r1?v=123";
    rememberPicDims(url, 1600, 800);
    expect(knownPicDims(url)).toEqual({ w: 1600, h: 800 });

    const host = draw(<Picture src={url} full={url} name="shot.webp" />);
    const btn = host.querySelector<HTMLButtonElement>("button")!;
    const img = host.querySelector<HTMLImageElement>("img")!;
    expect(btn.style.width).toBe("340px");
    expect(btn.style.aspectRatio).toBe("340 / 170");
    expect(img.getAttribute("width")).toBe("340");
    expect(img.getAttribute("height")).toBe("170");
  });

  test("persists measured dimensions to localStorage across memory resets", () => {
    vi.useFakeTimers();
    try {
      const url = "/v1/internal/sessions/s2/files/r2?v=999";
      rememberPicDims(`${url}&try=1.0`, 1000, 500);
      vi.advanceTimersByTime(700);
      resetPicDims();
      expect(knownPicDims(url)).toEqual({ w: 1000, h: 500 });
    } finally {
      vi.useRealTimers();
    }
  });
});

describe("per-channel row heights and WorkLine scaling", () => {
  test("persists per-channel row heights and matches them in boxes() after reload", () => {
    vi.useFakeTimers();
    try {
      const lkey = "1.0000:1.0000";
      const rows = Array.from({ length: 12 }, (_, i) => ({ key: `m${i + 1}`, sig: `sig-${i + 1}` }));
      for (const r of rows) rememberRowHeight("ch-a", lkey, 680, r.key, 320, r.sig);
      vi.advanceTimersByTime(900);
      resetRowHeights();
      const loaded = persistedRowHeights("ch-a", lkey);
      expect(loaded?.w).toBe(680);
      const seen = new Map(Object.entries(loaded!.rows).map(([k, [h, sig]]) => [k, { sig, h, w: loaded!.w }]));
      const out = boxes(rows, seen, () => false, null, 700, 680, 64, 20, (r) => r.sig);
      expect(out).not.toBeNull();
      expect(out!.get("m1")).toBe(320);
      // Changed content signature invalidates that row's cached height.
      const mutated = rows.map((r) => (r.key === "m1" ? { ...r, sig: "changed" } : r));
      const out2 = boxes(mutated, seen, () => false, null, 700, 680, 64, 20, (r) => r.sig);
      expect(out2?.has("m1")).toBe(false);
    } finally {
      vi.useRealTimers();
    }
  });

  test("revealDuration stays at base for short lists and slows proportionally for long lists", () => {
    expect(revealDuration(3, 220)).toBe(220);
    expect(revealDuration(6, 220)).toBe(220);
    expect(revealDuration(20, 220)).toBeGreaterThan(280);
    expect(revealDuration(77, 220)).toBeGreaterThan(480);
    expect(revealDuration(77, 220)).toBeLessThanOrEqual(600);
    expect(revealDuration(500, 220)).toBe(600);
  });

  test("remembered-open WorkLine reserves exact tool+thinking row count before span reloads", async () => {
    // 2 tool calls + 2 thinking blocks = 4 rendered rows (more than work.steps === 2).
    seedSpans([
      {
        session: "s-think",
        from: 10,
        to: 20,
        brief: true,
        blocks: [
          { at: "10.0", kind: "thinking", text: "first thought" },
          { at: "11.0", kind: "tool", name: "Read", id: "t1" },
          { at: "12.0", kind: "thinking", text: "second thought" },
          { at: "13.0", kind: "tool", name: "Bash", id: "t2" },
        ],
      },
    ]);
    const first = draw(<WorkLine channel="c-think" n={5} session="s-think" work={{ steps: 2, running: false, from: 10, to: 20, ms: 500 }} may />);
    await act(async () => first.querySelector("button")!.click());
    expect(rememberedWorkRows("c-think", 5)).toBe(4);
    for (const r of roots.splice(0)) act(() => r.unmount());
    document.body.innerHTML = "";
    act(() => resetSpans());

    vi.stubGlobal("fetch", () => new Promise(() => {}));
    const reopened = draw(<WorkLine channel="c-think" n={5} session="s-think" work={{ steps: 2, running: false, from: 10, to: 20, ms: 500 }} may />);
    // Reserves all 4 rows (2 tools + 2 thinking), not just work.steps (2).
    expect(reopened.querySelectorAll("[data-step-placeholder]")).toHaveLength(4);
    // Long list gets scaled --reveal-dur.
    const reveal = reopened.querySelector<HTMLElement>(".g-reveal");
    expect(reveal).toBeTruthy();
  });
});

describe("NickLink clickable member lookup", () => {
  test("resolves renamed agent by member ID so join event stays clickable", () => {
    const agent: AgentRow = {
      session: "ad7536ae",
      member: "mtpequv7ss2tfzzv/agent:ad7536ae",
      agent: "agy" as AgentRow["agent"],
      nick: "Shion",
      name: "Gemini 4 Neon High",
      status: "idle",
      on: [],
    };
    const named: Named = {
      agents: [agent],
      people: [],
      names: ["Shion"],
      card: () => <div>Shion Card</div>,
    };
    const host = draw(
      <Nicks.Provider value={named}>
        <NickLink nick="gemini-4-neon" member="mtpequv7ss2tfzzv/agent:ad7536ae" />
      </Nicks.Provider>,
    );
    const btn = host.querySelector("button");
    expect(btn).toBeTruthy();
    expect(btn!.textContent).toContain("Shion");
  });
});
