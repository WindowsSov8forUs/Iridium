// Zero-layout-shift reservation for WorkLine (collapsed reply spans + remembered-open step lists),
// empty completed span caching, and atomic putFirst ordering (seedSpans before log.take).
import { QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { knowMe, queryClient } from "../src/api/client";
import { channelLog } from "../src/chat/channel/log";
import { collectSpans, resetSpans, restoreSpans, seedSpans, spanBlocks, spanWhole } from "../src/chat/spans";
import { WorkLine } from "../src/chat/work";
import { chatOf, firstPending, firstScreen } from "../src/chats";

const LOCAL_ME = { id: "home/o1", name: "kumo", app: "home", node: "home", login: "o1", local: true, public: false, admin: true, bash: true, usedToday: 0 };

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const roots: ReturnType<typeof createRoot>[] = [];

function draw(node: ReactNode): HTMLDivElement {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  roots.push(root);
  act(() => root.render(<QueryClientProvider client={queryClient}>{node}</QueryClientProvider>));
  return host;
}

/** Counts exact 28px (h-7 / pointer-coarse:h-9) work rows rendered inside host: header row +
 *  step rows + placeholders + collapse row, or a single collapsed reply placeholder. */
function countRowUnits(host: HTMLElement): number {
  const collapsedPlaceholder = host.querySelectorAll("[data-work-placeholder]").length;
  const headerRows = host.querySelectorAll("[data-copy]").length;
  const stepRows = [...host.querySelectorAll("[data-step-row]")].filter((el) => !el.closest("[data-copy]")).length;
  const stepPlaceholders = host.querySelectorAll("[data-step-placeholder]").length;
  const collapseButtons = [...host.querySelectorAll("button")].filter((b) => !b.hasAttribute("data-step-row") && !b.closest("[data-copy]")).length;
  return collapsedPlaceholder + headerRows + stepRows + stepPlaceholders + collapseButtons;
}

beforeEach(() => {
  localStorage.clear();
  queryClient.setQueryData(["me"], LOCAL_ME);
  knowMe({ id: "home/o1", app: "home", login: "o1" });
});

afterEach(() => {
  for (const r of roots.splice(0)) act(() => r.unmount());
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  localStorage.clear();
  queryClient.removeQueries({ queryKey: ["record-block"] });
  act(() => resetSpans());
  document.body.innerHTML = "";
});

test("remembered-open WorkLine reserves exact step rows while block.list is slow (0px height delta)", async () => {
  // Open this WorkLine once so the browser remembers it open, then unmount and clear spans (reload).
  seedSpans([{ session: "s-exp", from: 10, to: 20, brief: true, blocks: [{ at: "10.0", kind: "tool", name: "Read", id: "t0" }] }]);
  const first = draw(<WorkLine channel="c-exp" n={7} session="s-exp" work={{ steps: 4, running: false, from: 10, to: 20, ms: 900 }} may />);
  await act(async () => first.querySelector("button")!.click());
  for (const r of roots.splice(0)) act(() => r.unmount());
  document.body.innerHTML = "";
  act(() => resetSpans());

  let release!: () => void;
  const gate = new Promise<void>((r) => {
    release = r;
  });
  vi.stubGlobal("fetch", async () => {
    await gate;
    const data = [
      { id: "10.0", content: `<iridium:tool name="Read" id="t1"><iridium:input>{"file_path":"/a.go"}</iridium:input><iridium:result at="11.0">ok</iridium:result></iridium:tool>` },
      { id: "12.0", content: `<iridium:tool name="Read" id="t2"><iridium:input>{"file_path":"/b.go"}</iridium:input><iridium:result at="13.0">ok</iridium:result></iridium:tool>` },
      { id: "14.0", content: `<iridium:tool name="Edit" id="t3"><iridium:input>{"file_path":"/c.go"}</iridium:input><iridium:result at="15.0">ok</iridium:result></iridium:tool>` },
      { id: "16.0", content: `<iridium:tool name="Bash" id="t4"><iridium:input>{"command":"go test"}</iridium:input><iridium:result at="17.0">ok</iridium:result></iridium:tool>` },
    ];
    return new Response(JSON.stringify({ data, _data: { start: 10, end: 20, more: false } }), { headers: { "content-type": "application/json" } });
  });

  const host = draw(
    <div data-log-sim="">
      <div data-prev-msg="">earlier message</div>
      <WorkLine channel="c-exp" n={7} session="s-exp" work={{ steps: 4, running: false, from: 10, to: 20, ms: 900 }} may />
    </div>,
  );

  // Frame 1 (block.list still in flight): header (1) + 4 reserved placeholders + collapse row (1) = 6 rows.
  const placeholdersBefore = host.querySelectorAll("[data-step-placeholder]");
  expect(placeholdersBefore).toHaveLength(4);
  for (const p of placeholdersBefore) {
    expect(p.className).toContain("h-7");
    expect(p.className).toContain("pointer-coarse:h-9");
  }
  const rowsBefore = countRowUnits(host);
  expect(rowsBefore).toBe(6);

  // Resolve slow block.list: placeholders swap in-place to 4 real step rows -> exact same 6 rows (0px shift).
  release();
  await act(async () => {});
  await act(async () => {});
  expect(host.querySelectorAll("[data-step-placeholder]")).toHaveLength(0);
  expect(host.querySelectorAll("[data-step-row]")).toHaveLength(4);
  expect(countRowUnits(host)).toBe(rowsBefore);
});

test("live plain-text reply with _data.from..to does not bounce 28px, and a /first-seeded reply span renders on frame 1 with 0 fetches", async () => {
  let release!: () => void;
  const gate = new Promise<void>((r) => {
    release = r;
  });
  let fetches = 0;
  vi.stubGlobal("fetch", async () => {
    fetches++;
    await gate;
    return new Response(JSON.stringify({ data: [], _data: { start: 4, end: 10, more: false } }), { headers: { "content-type": "application/json" } });
  });

  // 1. Live plain-text reply finishing with _data.from..to while block.list is still in flight:
  // must stay 0px (no 28px placeholder bounce down and back up).
  const plainHost = draw(<WorkLine channel="c-plain" n={2} session="s-plain" span={{ from: 4, to: 10 }} may />);
  expect(plainHost.innerHTML).toBe("");
  expect(countRowUnits(plainHost)).toBe(0);
  release();
  await act(async () => {});
  await act(async () => {});
  expect(plainHost.innerHTML).toBe("");
  expect(spanWhole("s-plain", 4)).toBe(true);

  // 2. First screen seeded a reply span with pre-reply tool work before render:
  // draws the real work row synchronously on frame 1 with zero post-mount fetches or height jump.
  const before = fetches;
  seedSpans([
    {
      session: "other/s-far",
      from: 10,
      to: 20,
      brief: true,
      blocks: [{ at: "12.0", kind: "tool", id: "t1", name: "Read", input: `{"file_path":"/x.go"}` }],
    },
  ]);
  const seededHost = draw(<WorkLine channel="c-far" n={3} session="other/s-far" span={{ from: 10, to: 20 }} may />);
  expect(seededHost.querySelector("[data-copy]")).not.toBeNull();
  expect(countRowUnits(seededHost)).toBe(1);
  await act(async () => {});
  expect(fetches).toBe(before);
});

test("empty completed spans survive seedSpans/collectSpans/restoreSpans and render 0px with zero block.list fetches", async () => {
  let fetches = 0;
  vi.stubGlobal("fetch", async () => {
    fetches++;
    return new Response(JSON.stringify({ data: [], _data: { start: 4, end: 8, more: false } }), { headers: { "content-type": "application/json" } });
  });

  seedSpans([{ session: "s-zero", from: 4, to: 8, brief: true, blocks: [] }]);
  expect(spanWhole("s-zero", 4)).toBe(true);
  expect(spanBlocks("s-zero", 4)).toEqual([]);

  const host1 = draw(<WorkLine channel="c-zero" n={1} session="s-zero" span={{ from: 4, to: 8 }} may />);
  await act(async () => {});
  expect(host1.innerHTML).toBe("");
  expect(fetches).toBe(0);
  for (const r of roots.splice(0)) act(() => r.unmount());
  document.body.innerHTML = "";

  // Round-trip through device cache serialization (collectSpans -> resetSpans -> restoreSpans).
  const kept = collectSpans([{ author: { kind: "agent", session: "s-zero" }, src: { session: "s-zero", from: 4 } }]);
  expect(kept).toHaveLength(1);
  expect(kept[0]).toMatchObject({ session: "s-zero", from: 4, to: 8, whole: true, blocks: [] });

  act(() => resetSpans());
  expect(spanWhole("s-zero", 4)).toBe(false);
  expect(restoreSpans(kept)).toBe(true);
  expect(spanWhole("s-zero", 4)).toBe(true);

  const host2 = draw(<WorkLine channel="c-zero" n={1} session="s-zero" span={{ from: 4, to: 8 }} may />);
  await act(async () => {});
  expect(host2.innerHTML).toBe("");
  expect(fetches).toBe(0);
});

test("putFirst seeds work spans BEFORE channelLog.take so messages and spans land in the same frame, while firstPending tracks in-flight /first", async () => {
  const chId = "s-first-order";
  const block = (at: string, kind: string, text: string, time: number) => ({ id: at, content: `<iridium:${kind}>${text}</iridium:${kind}>`, created_at: time });
  let releaseFirst!: () => void;
  const gate = new Promise<void>((r) => {
    releaseFirst = r;
  });

  vi.stubGlobal("fetch", async (url: string) => {
    if (url.endsWith(`/sessions/${chId}/first`)) {
      await gate;
      return new Response(
        JSON.stringify({
          session: { id: chId, agent: "claude", cwd: "/a", status: "idle", asks: [], tasks: [], queue: [], end: 9, proc: 1 },
          members: { channel: chId, multi: false, joined: true, members: [] },
          reads: { channel: chId, end: 2, readers: [] },
          log: {
            data: [{ id: "2", content: "done", created_at: 300, user: { id: "home/agent:s2", name: "b" }, _data: { session: "s2", from: 4, to: 8 } }],
            _data: { start: 1, end: 2, more: false },
          },
          work: [
            { session: "s2", from: 4, to: 8, brief: true, data: [block("5.0", "thinking", "hm", 250)] },
            { session: "s2", from: 0, to: 4, brief: true, data: [] },
          ],
        }),
        { status: 200, headers: { "content-type": "application/json" } },
      );
    }
    throw new Error(`unexpected fetch: ${url}`);
  });

  const chLog = channelLog(chId).log;
  const origTake = chLog.take.bind(chLog);
  let spansAlreadySeededWhenLogTaken = false;
  let emptySpanWholeWhenLogTaken = false;
  vi.spyOn(chLog, "take").mockImplementation((...args) => {
    spansAlreadySeededWhenLogTaken = (spanBlocks("s2", 4)?.length ?? 0) === 1;
    emptySpanWholeWhenLogTaken = spanWhole("s2", 0);
    return origTake(...args);
  });

  const chat = chatOf(chId);
  chat.log.back = false;
  const p = firstScreen(chId, chat);
  // While /first is in flight, firstPending(chId) exposes it so ChannelPage does not race log.newer(true).
  await Promise.resolve();
  expect(firstPending(chId)).toBeDefined();

  releaseFirst();
  await p;
  expect(firstPending(chId)).toBeUndefined();
  expect(spansAlreadySeededWhenLogTaken).toBe(true);
  expect(emptySpanWholeWhenLogTaken).toBe(true);
});
