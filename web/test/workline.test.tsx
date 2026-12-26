// An agent's work as one line under its message (src/chat/work.tsx; docs/前端设计规范.md "对话里谁在哪" "在干活"):
// the same one line in every state, running, done, or as an older message says it; pressed, its
// steps open under it from the agent's record, and that is kept in this browser.
import { QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, expect, test, vi } from "vitest";
import { queryClient, knowMe } from "../src/api/client";
import { CAN_NODE } from "../src/who";
import { workIn } from "../src/chat/channel/lib";
import { t } from "../src/i18n";
import { isOpen, WorkLine } from "../src/chat/work";
import { settled } from "../src/prefetch";
import { setCarried } from "../src/store";
import { opened } from "../src/stream";
import { recordChat, readStep } from "../src/chat/recordopen";
import { allStepsOf, readSteps, collectSpans, resetSpans, restoreSpans, seedSpans } from "../src/chat/spans";

/** This machine's own page, logged in as a person (docs/node.md "本机"). */
const LOCAL_ME = { id: "home/o1", name: "kumo", app: "home", node: "home", login: "o1", local: true, public: false, admin: true, bash: true, usedToday: 0 };

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const roots: ReturnType<typeof createRoot>[] = [];
let idleQueue: IdleRequestCallback[] = [];
function draw(node: ReactNode): HTMLDivElement {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  roots.push(root);
  act(() => root.render(<QueryClientProvider client={queryClient}>{node}</QueryClientProvider>));
  return host;
}
/** Under fake timers: what waits runs, one after another, until so is. */
const comes = async (so: () => unknown) => {
  for (let i = 0; i < 1_000 && !so(); i++) await act(async () => void (await vi.advanceTimersToNextTimerAsync()));
  expect(so()).toBeTruthy();
};
beforeAll(async () => {
  vi.stubGlobal("requestIdleCallback", (cb: IdleRequestCallback) => (cb({ didTimeout: false, timeRemaining: () => 50 }), 1));
  await settled();
  vi.unstubAllGlobals();
});
// The host: non-guest, its agents' records read (a guest's line does not open).
beforeEach(() => {
  idleQueue = [];
  vi.stubGlobal("requestIdleCallback", (cb: IdleRequestCallback) => (idleQueue.push(cb), idleQueue.length));
  vi.stubGlobal("cancelIdleCallback", () => {});
  queryClient.setQueryData(["me"], LOCAL_ME);
  queryClient.setQueryData(["apps"], { apps: [], logins: [], invites: [] });
});
afterEach(() => {
  for (const r of roots.splice(0)) act(() => r.unmount());
  vi.unstubAllGlobals();
  queryClient.removeQueries({ queryKey: ["record-block"] });
  act(() => resetSpans());
  document.body.innerHTML = "";
});

test("pressed: the recorded span determines the rows even if the live tool count is too high", async () => {
  knowMe({ id: "home/a", app: "home", login: "a" });
  const asked: unknown[] = [];
  vi.stubGlobal("fetch", async (_: string, init: RequestInit) => {
    asked.push(JSON.parse(String(init.body)));
    const data = [
      { id: "10.0", content: '<iridium:tool name="Bash" id="t1"><iridium:input>{"command":"go test"}</iridium:input><iridium:result at="11.0">ok</iridium:result></iridium:tool>' },
      { id: "12.0", content: '<iridium:tool name="Read" id="t2"><iridium:input>{"file_path":"/a.go"}</iridium:input><iridium:result at="13.0">x</iridium:result></iridium:tool>' },
      { id: "20.0", content: '<iridium:tool name="Edit" id="t3"><iridium:input>{}</iridium:input></iridium:tool>' },
    ];
    return new Response(JSON.stringify({ data, _data: { start: 10, end: 30, more: false } }), { headers: { "content-type": "application/json" } });
  });
  const el = draw(<WorkLine channel="c2" n={5} session="s" work={{ steps: 14, running: false, from: 10, to: 20, ms: 900 }} may />);
  const key = el.querySelector("button")!;
  expect(key.getAttribute("aria-expanded")).toBe("false");
  await act(async () => key.click());
  await act(async () => {});
  expect(key.getAttribute("aria-expanded")).toBe("true");
  expect(isOpen("c2", 5)).toBe(true);
  expect(asked[0]).toMatchObject({ channel_id: "s", next: "10", direction: "after" });
  const rows = [...el.querySelectorAll("[data-step-row]")].map((b) => b.textContent);
  expect(rows).toHaveLength(2); // the call at line 20 is past the work's end
  expect(rows[0]).toContain("go test");
  expect(rows[1]).toContain("Read");
  await act(async () => key.click());
  expect(isOpen("c2", 5)).toBe(false);
});

test("messages sharing a record start each show only the steps through their own end", () => {
  const session = "shared";
  seedSpans([{ session, from: 10, to: 30, brief: true, blocks: [
    { at: "10.0", kind: "tool", id: "a", name: "Read" },
    { at: "15.0", kind: "tool", id: "b", name: "Edit" },
    { at: "20.0", kind: "tool", id: "c", name: "Bash", input: '{"command":"go test"}' },
  ] }]);
  const host = draw(
    <>
      <section><WorkLine channel="shared" n={1} session={session} span={{ from: 10, to: 20 }} may /></section>
      <section><WorkLine channel="shared" n={2} session={session} span={{ from: 10, to: 30 }} may /></section>
    </>,
  );
  const earlier = host.firstElementChild!;
  const later = host.lastElementChild!;
  act(() => earlier.querySelector("button")!.click());
  act(() => later.querySelector("button")!.click());
  expect(earlier.textContent).toContain("Edit");
  expect(earlier.textContent).not.toContain("go test");
  expect(later.textContent).toContain("Edit");
  expect(later.textContent).toContain("go test");
});

test("extending a completed span includes steps clipped from the last page", async () => {
  knowMe({ id: "home/a", app: "home", login: "a" });
  const blocks = [
    { at: "10.0", kind: "tool", id: "a", name: "Read" },
    { at: "20.0", kind: "tool", id: "b", name: "Edit" },
  ];
  vi.stubGlobal("fetch", async (_: string, init: RequestInit) => {
    const start = Number(JSON.parse(String(init.body)).next);
    return Response.json({ data: [], _data: { start, end: 30, brief: true, blocks: blocks.filter((b) => parseInt(b.at) >= start) } });
  });
  await readSteps("extending", 10, 20);
  const longer = await readSteps("extending", 10, 30);
  expect(allStepsOf(longer.blocks, false).map((s) => s.name)).toEqual(["Read", "Edit"]);
});

test("steps kept on this device are drawn after a reload before anything is read", async () => {
  knowMe({ id: "home/a", app: "home", login: "a" });
  vi.stubGlobal("fetch", async () => {
    const data = [
      { id: "10.0", content: '<iridium:tool name="Bash" id="t1"><iridium:input>{"command":"go test"}</iridium:input><iridium:result at="11.0">ok</iridium:result></iridium:tool>' },
      { id: "12.0", content: '<iridium:tool name="Read" id="t2"><iridium:input>{"file_path":"/a.go"}</iridium:input><iridium:result at="13.0">x</iridium:result></iridium:tool>' },
    ];
    return new Response(JSON.stringify({ data, _data: { start: 10, end: 14, more: false } }), { headers: { "content-type": "application/json" } });
  });
  draw(<WorkLine channel="c4" n={1} session="s-cache" work={{ steps: 2, running: false, from: 10, to: 14, ms: 900 }} may />);
  await act(async () => {});
  const kept = collectSpans([{ author: { kind: "agent", session: "s-cache" }, work: { from: 10 } }]);
  expect(kept).toHaveLength(1);
  expect(kept[0]!.brief).toBe(true);
  expect(kept[0]!.blocks).toHaveLength(2);
  // Cached blocks strip heavy tool result text.
  expect(kept[0]!.blocks[0]!.result?.text).toBe("");

  // Simulate reload: clear memory, restore from device cache, render WorkLine, nothing answering.
  vi.stubGlobal("fetch", () => new Promise(() => {}));
  act(() => {
    resetSpans();
    restoreSpans(kept);
  });
  const el = draw(<WorkLine channel="c4" n={1} session="s-cache" work={{ steps: 2, running: false, from: 10, to: 14, ms: 900 }} may />);
  expect(el.textContent).toContain("Read");
});

test("folded work opens and filters at once; a step's card opens with its whole text", async () => {
  knowMe({ id: "home/a", app: "home", login: "a" });
  let release!: () => void;
  const slow = new Promise<void>((resolve) => { release = resolve; });
  vi.stubGlobal("fetch", async (path: string, init: RequestInit) => {
    const req = JSON.parse(String(init.body));
    if (path.endsWith("block.list")) {
      return Response.json({ data: [], _data: { start: 10, end: 20, brief: true, blocks: [
        { at: "10.0", kind: "thinking", text: "short preview" },
        { at: "12.0", kind: "tool", id: "tool", name: "Bash", input: '{"command":"short"}', result: { at: "13.0", text: "" } },
        { at: "14.0", kind: "thinking", text: "second thought" },
      ] } });
    }
    await slow;
    return Response.json({ id: req.message_id, content: "<iridium:thinking>whole thought</iridium:thinking>" });
  });
  const host = draw(<WorkLine channel="work" n={1} session="s-brief" work={{ steps: 1, running: false, from: 10, to: 20 }} may />);
  await act(async () => {});
  const key = host.querySelector("button")!;
  const press = (button: HTMLButtonElement) => {
    button.dispatchEvent(new PointerEvent("pointerover", { bubbles: true }));
    button.focus();
    button.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true }));
    button.click();
  };
  const rows = () => host.querySelectorAll<HTMLButtonElement>("[data-step-row]");
  act(() => press(key));
  expect(key.getAttribute("aria-expanded")).toBe("true");
  expect(rows()).toHaveLength(3);
  expect(rows()[1]!.textContent).toContain("short");
  const filter = host.querySelector<HTMLButtonElement>("button[aria-pressed]")!;
  act(() => press(filter));
  expect(rows()).toHaveLength(2);
  act(() => press(filter));
  expect(key.getAttribute("aria-expanded")).toBe("false");
  expect(rows()).toHaveLength(0);
  act(() => press(key));
  expect(rows()).toHaveLength(3);
  const row = rows()[0]!;
  act(() => press(row));
  expect(row.getAttribute("aria-expanded")).toBe("false");
  await act(async () => release());
  expect(row.getAttribute("aria-expanded")).toBe("true");
  expect(document.querySelector("[role=dialog]")?.textContent).toContain("whole thought");
  // What is kept on this device stays the short form.
  const kept = collectSpans([{ author: { kind: "agent", session: "s-brief" }, work: { from: 10 } }]);
  expect(kept[0]!.blocks[0]!.text).toBe("short preview");
  expect(kept[0]!.blocks[1]!.result!.text).toBe("");
});

test("a restored linked read shows the result image inline and in its card", async () => {
  knowMe({ id: "home/a", app: "home", login: "a" });
  const session = "east/agent";
  const images = [{ mime: "image/png", w: 2, h: 1, unsent: true }];
  seedSpans([{ session, from: 10, to: 14, brief: true, blocks: [
    { at: "10.0", kind: "thinking", text: "…" },
    { at: "11.0", kind: "tool", name: "Read", id: "r", input: '{"file_path":"tiny.png"}' },
    { at: "12.0", kind: "result", id: "r", images },
  ] }]);
  const kept = collectSpans([{ author: { kind: "agent", node: "east", session: "agent" }, work: { from: 10 } }]);
  resetSpans();
  restoreSpans(kept);
  vi.stubGlobal("fetch", async (_: string, init: RequestInit) => {
    const { message_id } = JSON.parse(String(init.body));
    return Response.json({ id: message_id, content: '<iridium:tool name="Read" id="r"><iridium:input>{"file_path":"tiny.png"}</iridium:input><iridium:result at="12.0"><iridium:image mime="image/png" width="2" height="1" unsent/></iridium:result></iridium:tool>' });
  });
  const host = draw(<WorkLine channel="pics" n={2} session={session} work={{ steps: 1, running: false, from: 10, to: 14 }} may />);
  act(() => host.querySelector("button")!.click());
  expect(host.querySelector("img")).toBeNull();
  const show = host.querySelector<HTMLButtonElement>('button[aria-label="' + t("msg.showPictures") + '"]');
  expect(show).not.toBeNull();
  act(() => show!.click());
  const url = "/v1/internal/sessions/east%2Fagent/image?at=12.0&n=0";
  expect(host.querySelector("img")?.getAttribute("src")).toBe(url);
  expect(host.textContent).toContain(t("msg.unsent"));
  await act(async () => host.querySelectorAll<HTMLButtonElement>("[data-step-row]")[1]!.click());
  expect(document.querySelector("[role=dialog] img")?.getAttribute("src")).toBe(url);
});

test("a live call gets its late result by position", async () => {
  knowMe({ id: "home/a", app: "home", login: "a" });
  vi.stubGlobal("fetch", async (path: string, init: RequestInit) => {
    const req = JSON.parse(String(init.body));
    const start = Number(req.next);
    if (path.endsWith("block.list")) {
      const block = start === 10 ? { at: "10.0", kind: "tool", name: "Read", id: "r" } : { at: "20.0", kind: "result", id: "r", error: true };
      return Response.json({ data: [], _data: { start, end: start + 10, brief: true, blocks: [block] } });
    }
    const content = req.message_id === "10.0" ? '<iridium:tool name="Read" id="r"><iridium:input>{"file_path":"file"}</iridium:input></iridium:tool>'
      : '<iridium:result id="r" error>not found</iridium:result>';
    return Response.json({ id: req.message_id, content });
  });
  const session = "live";
  const live = await readSteps(session, 10, undefined, 1);
  const first = await readStep(session, allStepsOf(live.blocks, true)[0]!, live.brief);
  expect(first.result).toBeUndefined();
  const done = await readSteps(session, 10, 30);
  const step = await readStep(session, allStepsOf(done.blocks, false)[0]!, done.brief);
  expect(step.result).toMatchObject({ at: "20.0", error: true, text: "not found" });
});

test("a clipped result and a cached record share positions only within their own node", async () => {
  knowMe({ id: "home/a", app: "home", login: "a" });
  const session = "east/steps";
  const row = { kind: "tool" as const, at: "4.0", name: "Read", input: "{}", result: { at: "6.0", length: 30, text: "clipped" } };
  recordChat(session).log.take({ start: 4, end: 8, more: false, blocks: [row] });
  vi.stubGlobal("fetch", async (_: string, init: RequestInit) => {
    const { message_id } = JSON.parse(String(init.body));
    const content = message_id === "6.0" ? "<iridium:result>complete result</iridium:result>"
      : '<iridium:tool name="Read"><iridium:input>{}</iridium:input><iridium:result at="6.0">another node</iridium:result></iridium:tool>';
    return Response.json({ id: message_id, content });
  });
  const east = await readStep(session, row, true);
  const west = await readStep("west/steps", row, true);
  expect(east.result?.text).toBe("complete result");
  expect(west.result?.text).toBe("another node");
});

test("a lone image read opens its card directly while multiple text reads open a filtered list", () => {
  knowMe({ id: "home/a", app: "home", login: "a" });
  const session = "img-filter";
  seedSpans([{ session, from: 10, to: 16, brief: false, blocks: [
    { at: "10.0", kind: "tool", name: "read", id: "t1", input: '{"file_path":"/@ir/host@Kumo-2/tmp/AGENTS.md"}', result: { at: "11.0", text: "" } },
    { at: "12.0", kind: "tool", name: "read", id: "t2", input: '{"file_path":"/@ir/host@Kumo-2/tmp/zh.png"}', result: { at: "13.0", text: "", images: [{ mime: "image/png", w: 2, h: 1 }] } },
    { at: "14.0", kind: "tool", name: "read", id: "t3", input: '{"file_path":"/@ir/host@Kumo-2/tmp/README.md"}', result: { at: "15.0", text: "" } },
  ] }]);
  const host = draw(<WorkLine channel="img-kind" n={3} session={session} work={{ steps: 3, running: false, from: 10, to: 16 }} may />);
  const picture = host.querySelector<HTMLButtonElement>("button[aria-haspopup=dialog]")!;
  act(() => picture.click());
  expect(isOpen("img-kind", 3)).toBe(false);
  expect(document.querySelector("[role=dialog] img")?.getAttribute("src")).toContain("at=13.0");
  act(() => picture.click());
  expect(picture.getAttribute("aria-expanded")).toBe("false");
  const files = host.querySelector<HTMLButtonElement>("button[aria-pressed]")!;
  act(() => files.click());
  const textRows = [...host.querySelectorAll("[data-step-row]")].map((el) => el.textContent);
  expect(textRows).toHaveLength(2);
  expect(textRows.join(" ")).not.toContain("zh.png");
});

test("live work polling before the tool block flushes does not poison whole or leave the completed row blank", async () => {
  knowMe({ id: "home/a", app: "home", login: "a" });
  let flushed = false;
  let releaseStale!: () => void;
  const staleGate = new Promise<void>((r) => {
    releaseStale = r;
  });
  let calls = 0;
  vi.stubGlobal("fetch", async (_: string, init: RequestInit) => {
    const req = JSON.parse(String(init.body));
    const after = Number(req.next);
    calls++;
    // 1. Live turn at from=325: user prompt at 603..175253 is on disk, tool block at 175253 is not flushed yet.
    if (!flushed) {
      if (after === 325) {
        return Response.json({
          data: [],
          _data: { start: 325, end: 175253, brief: true, blocks: [{ at: "603.0", kind: "user", text: "" }] },
        });
      }
      // Second poll at 175253 starts before the tool flushes; hold it once to also exercise turn-end arriving mid-flight.
      if (calls === 3) await staleGate;
      return Response.json({ data: [], _data: { start: 175253, end: 175253, brief: true, blocks: [] } });
    }
    return Response.json({
      data: [],
      _data: {
        start: 175253,
        end: 197824,
        brief: true,
        blocks: [{ at: "175253.0", kind: "tool", id: "t1", name: "Bash", input: '{"command":"ir api PATCH internal/self name=Mr_Jun"}', result: { at: "177253.0", text: "" } }],
      },
    });
  });

  const rootHost = document.createElement("div");
  document.body.append(rootHost);
  const root = createRoot(rootHost);
  roots.push(root);

  // Live Satori event arrives with steps=1 before the JSONL record flushed 175253.0.
  act(() => root.render(<QueryClientProvider client={queryClient}><WorkLine channel="c-live" n={4} session="s-mrjun" work={{ steps: 1, tool: "Bash", running: true, from: 325, at: 1000 }} may /></QueryClientProvider>));
  await act(async () => {});

  // Another live tick triggers a poll while the turn finishes mid-flight (to=197824).
  act(() => root.render(<QueryClientProvider client={queryClient}><WorkLine channel="c-live" n={4} session="s-mrjun" work={{ steps: 1, tool: "Bash", running: true, thinking: 1200, from: 325, at: 1000 }} may /></QueryClientProvider>));
  await Promise.resolve();
  flushed = true;
  act(() => root.render(<QueryClientProvider client={queryClient}><WorkLine channel="c-live" n={4} session="s-mrjun" work={{ steps: 1, tool: "Bash", running: false, from: 325, to: 197824, ms: 2712 }} may /></QueryClientProvider>));
  releaseStale();
  await act(async () => {});
  await act(async () => {});

  expect(rootHost.textContent).toContain("ir api PATCH internal/self name=Mr_Jun");
  const kept = collectSpans([{ author: { kind: "agent", session: "s-mrjun" }, work: { from: 325, steps: 1 } }]);
  expect(kept).toHaveLength(1);
  expect(kept[0]!.blocks).toHaveLength(1);
});

test("one step alone, read ahead while the page is idle: a tap opens its card whole", async () => {
  knowMe({ id: "home/a", app: "home", login: "a" });

  seedSpans([
    {
      session: "s-one",
      from: 10,
      to: 20,
      brief: true,
      blocks: [{ at: "12.0", kind: "tool", id: "t1", name: "Bash", input: '{"command":"echo hi"}', result: { at: "13.0", text: "" } }],
    },
  ]);

  vi.stubGlobal("fetch", async (_: string, init: RequestInit) => {
    const req = JSON.parse(String(init.body));
    const resAt = `${parseInt(req.message_id) + 1}.0`;
    return Response.json({
      id: req.message_id,
      content: `<iridium:tool name="Bash" id="t1"><iridium:input>{"command":"echo hi"}</iridium:input><iridium:result at="${resAt}">hello from idle prefetch</iridium:result></iridium:tool>`,
    });
  });

  const drainIdle = async () => {
    await act(async () => {
      await settled();
    });
    while (idleQueue.length) {
      const batch = idleQueue.splice(0);
      await act(async () => {
        for (const cb of batch) cb({ didTimeout: false, timeRemaining: () => 50 });
      });
    }
  };

  const host = draw(<WorkLine channel="c-one" n={4} session="s-one" work={{ steps: 1, tool: "Bash", running: false, from: 10, to: 20, ms: 500 }} may />);
  await drainIdle();

  // A tap: a click with no pointer over it before.
  const btn = host.querySelector("button")!;
  act(() => btn.click());
  expect(document.querySelector("[role=dialog]")?.textContent).toContain("hello from idle prefetch");
});

test("a step whose text is long in coming opens its card all the same, filled as it comes", async () => {
  vi.useFakeTimers();
  try {
    knowMe({ id: "home/a", app: "home", login: "a" });
    seedSpans([
      {
        session: "s-slow",
        from: 10,
        to: 20,
        brief: true,
        blocks: [{ at: "12.0", kind: "tool", id: "t-slow", name: "Bash", input: '{"command":"sleep 2"}', result: { at: "13.0", text: "" } }],
      },
    ]);
    let resolveFetch!: (r: Response) => void;
    vi.stubGlobal(
      "fetch",
      () =>
        new Promise<Response>((r) => {
          resolveFetch = r;
        }),
    );

    const host = draw(<WorkLine channel="c-slow" n={7} session="s-slow" work={{ steps: 1, tool: "Bash", running: false, from: 10, to: 20, ms: 500 }} may />);
    act(() => host.querySelector("button")!.click());
    await comes(() => document.querySelector("[role=dialog]"));

    await act(async () => {
      resolveFetch(
        Response.json({
          id: "12.0",
          content: '<iridium:tool name="Bash" id="t-slow"><iridium:input>{"command":"sleep 2"}</iridium:input><iridium:result at="13.0">stalled output arrived</iridium:result></iridium:tool>',
        }),
      );
    });
    expect(document.querySelector("[role=dialog]")?.textContent).toContain("stalled output arrived");
  } finally {
    vi.useRealTimers();
  }
});

test("pressing outside a stalled StepCard closes it and a late response does not reopen it", async () => {
  vi.useFakeTimers();
  try {
    knowMe({ id: "home/a", app: "home", login: "a" });
    seedSpans([
      {
        session: "s-dismissed",
        from: 10,
        to: 20,
        brief: true,
        blocks: [{ at: "12.0", kind: "tool", id: "t-late", name: "Bash", input: '{"command":"sleep 3"}', result: { at: "13.0", text: "" } }],
      },
    ]);
    let resolveFetch!: (r: Response) => void;
    vi.stubGlobal(
      "fetch",
      () =>
        new Promise<Response>((r) => {
          resolveFetch = r;
        }),
    );

    const host = draw(<WorkLine channel="c-dismissed" n={8} session="s-dismissed" work={{ steps: 1, tool: "Bash", running: false, from: 10, to: 20, ms: 500 }} may />);
    const btn = host.querySelector("button")!;
    act(() => btn.click());

    await comes(() => document.querySelector("[role=dialog][data-open]"));
    expect(btn.getAttribute("aria-expanded")).toBe("true");

    // User presses outside to dismiss the card before the late answer returns.
    act(() => {
      document.body.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true }));
    });
    expect(btn.getAttribute("aria-expanded")).toBe("false");
    expect(document.querySelector("[role=dialog][data-open]")).toBeNull();

    // Late answer arrives: must NOT reopen the closed card!
    await act(async () => {
      resolveFetch(
        Response.json({
          id: "12.0",
          content: '<iridium:tool name="Bash" id="t-late"><iridium:input>{"command":"sleep 3"}</iridium:input><iridium:result at="13.0">late text</iridium:result></iridium:tool>',
        }),
      );
    });
    expect(btn.getAttribute("aria-expanded")).toBe("false");
    expect(document.querySelector("[role=dialog][data-open]")).toBeNull();
  } finally {
    vi.useRealTimers();
  }
});

test("an agent's edit through Ir names the file from the channel's folder, with its lines added and gone", () => {
  knowMe({ id: "home/a", app: "home", login: "a" });
  setCarried("list", [{ id: "c-remote", cwd: "/home/iridium/kumo/Iridium", channel: true }]);
  seedSpans([
    {
      session: "s-codex",
      from: 10,
      to: 20,
      blocks: [
        {
          at: "12.0",
          kind: "tool",
          id: "e1",
          name: "edit",
          input: JSON.stringify({
            file_path: "/@ir/host@Kumo-2/home/iridium/kumo/Iridium/web/src/chat/fold.ts",
            old_string: "old line",
            new_string: "new line 1\nnew line 2",
          }),
          result: { at: "13.0", text: "Saved" },
        },
      ],
    },
  ]);

  const host = draw(<WorkLine channel="c-remote" n={6} session="s-codex" work={{ steps: 1, tool: "edit", running: false, from: 10, to: 20, ms: 400 }} may />);
  expect(host.textContent).toContain("edit");
  expect(host.textContent).toContain("web/src/chat/fold.ts");
  expect(host.textContent).not.toContain("/@ir/");
  expect(host.textContent).not.toContain("mcp");
  expect(host.textContent).toContain("+2");
  expect(host.textContent).toContain("−1");
});

test("a shared channel without record access shows announced steps even if the record was previously cached", async () => {
  const session = "east/mika";
  seedSpans([{ session, from: 10, to: 50, blocks: [{ at: "15.0", kind: "tool", name: "Bash", input: '{"command":"private command"}' }] }]);
  const fetch = vi.fn();
  vi.stubGlobal("fetch", fetch);
  const work = workIn('<iridium:work steps="11" tool="bash" tools="read bash" from="10" to="50"/>');
  const el = draw(<WorkLine channel="east/ch" n={4} session={session} work={work} can={{ ...CAN_NODE, open: false }} may />);
  await act(async () => el.querySelector("button")!.click());
  expect(el.textContent).toContain("10read");
  expect(el.textContent).toContain("11bash");
  expect(el.textContent).not.toContain("private command");
  expect(fetch).not.toHaveBeenCalled();
});

/** A line of a done turn, pressed open, its record's answers in order (a status: that refusal; else its blocks). */
function lineRead(answers: (number | "steps")[], session = "s-again") {
  let asked = 0;
  vi.stubGlobal("fetch", async () => {
    const a = answers[Math.min(asked++, answers.length - 1)]!;
    if (a !== "steps") return Response.json({ code: a === 403 ? "no_permission" : "unavailable", message: "no" }, { status: a });
    return Response.json({ data: [{ id: "10.0", content: '<iridium:tool name="Bash" id="t1"><iridium:input>{"command":"go test"}</iridium:input></iridium:tool>' }, { id: "11.0", content: '<iridium:tool name="Read" id="t2"><iridium:input>{"file_path":"/a/b.go"}</iridium:input></iridium:tool>' }], _data: { start: 10, end: 12, more: false } });
  });
  const work = workIn('<iridium:work steps="2" tool="read" tools="bash read" from="10" to="12"/>');
  const el = draw(<WorkLine channel={`ch ${session}`} n={7} session={session} work={work} may />);
  act(() => el.querySelector("button")!.click());
  return el;
}
/** What was asked for is answered; nothing that waits for its time runs. */
const answered = () => act(async () => void (await vi.advanceTimersByTimeAsync(0)));

test("a record that did not come is read again by itself, and said to have failed only when the next read did too", async () => {
  vi.useFakeTimers();
  try {
    const el = lineRead([503, 503, "steps"], "again-1");
    await answered();
    expect(el.textContent).not.toContain(t("work.retryRecord"));
    await comes(() => el.textContent!.includes(t("work.retryRecord")));
    await comes(() => el.textContent!.includes("go test"));
    expect(el.textContent).not.toContain(t("work.retryRecord"));
  } finally { vi.useRealTimers(); }
});

test("the stream open again, a record that did not come is read at once; another node's is not waited on", async () => {
  vi.useFakeTimers();
  try {
    const here = lineRead([503, "steps"]);
    await answered();
    act(() => opened.forEach((f) => f("west")));
    await answered();
    expect(here.textContent).not.toContain("go test");
    act(() => opened.forEach((f) => f()));
    await answered();
    expect(here.textContent).toContain("go test");
    const far = lineRead([503, "steps"], "east/again");
    await answered();
    expect(far.textContent).not.toContain("go test");
    act(() => opened.forEach((f) => f("east")));
    await answered();
    expect(far.textContent).toContain("go test");
  } finally { vi.useRealTimers(); }
});

test("a record refused is not read again", async () => {
  vi.useFakeTimers();
  try {
    // It would be given now: read again, it would show.
    const el = lineRead([403, "steps"], "again-2");
    await answered();
    act(() => opened.forEach((f) => f()));
    await act(async () => void (await vi.runOnlyPendingTimersAsync()));
    expect(el.textContent).toContain(t("work.refusedRecord"));
    expect(el.textContent).not.toContain("go test");
  } finally { vi.useRealTimers(); }
});
