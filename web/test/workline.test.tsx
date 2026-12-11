// An agent's work as one line under its message (src/chat/work.tsx; docs/next/ui.md §3 "在干活"):
// the same one line in every state, running, done, or as an older message says it; pressed, its
// steps open under it from the agent's record, and that is kept in this browser.
import { QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { queryClient, knowMe } from "../src/api/client";
import { t } from "../src/i18n";
import { isOpen, WorkLine } from "../src/chat/work";
import { collectSpans, resetSpans, restoreSpans } from "../src/chat/spans";

/** This machine's own page, logged in as a person (docs/node.md "本机"). */
const LOCAL_ME = { id: "home/o1", name: "kumo", app: "home", node: "home", login: "o1", local: true, public: false, usedToday: 0 };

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
// The host: non-guest, its agents' records read (a guest's line does not open).
beforeEach(() => void queryClient.setQueryData(["me"], LOCAL_ME));
afterEach(() => {
  for (const r of roots.splice(0)) act(() => r.unmount());
  vi.unstubAllGlobals();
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
  const rows = [...el.querySelectorAll("[aria-haspopup=dialog]")].map((b) => b.textContent);
  expect(rows).toHaveLength(2); // the call at line 20 is past the work's end
  expect(rows[0]).toContain("go test");
  expect(rows[1]).toContain("Read");
  // No extra height based on the reported count before the collapse button.
  const list = el.querySelector("[data-step-row]")!.parentElement!;
  expect(list.style.getPropertyValue("--rows")).toBe("");
  expect(list.nextElementSibling!.textContent).toBe(t("nav.less"));
  await act(async () => key.click());
  expect(isOpen("c2", 5)).toBe(false);
});

test("step spans persist via collectSpans/restoreSpans and draw without refetching", async () => {
  knowMe({ id: "home/a", app: "home", login: "a" });
  let fetches = 0;
  vi.stubGlobal("fetch", async () => {
    fetches++;
    const data = [
      { id: "10.0", content: '<iridium:tool name="Bash" id="t1"><iridium:input>{"command":"go test"}</iridium:input><iridium:result at="11.0">ok</iridium:result></iridium:tool>' },
      { id: "12.0", content: '<iridium:tool name="Read" id="t2"><iridium:input>{"file_path":"/a.go"}</iridium:input><iridium:result at="13.0">x</iridium:result></iridium:tool>' },
    ];
    return new Response(JSON.stringify({ data, _data: { start: 10, end: 14, more: false } }), { headers: { "content-type": "application/json" } });
  });
  draw(<WorkLine channel="c4" n={1} session="s-cache" work={{ steps: 2, running: false, from: 10, to: 14, ms: 900 }} may />);
  await act(async () => {});
  expect(fetches).toBe(1);
  const kept = collectSpans([{ author: { kind: "agent", session: "s-cache" }, work: { from: 10 } }]);
  expect(kept).toHaveLength(1);
  expect(kept[0]!.brief).toBe(true);
  expect(kept[0]!.blocks).toHaveLength(2);
  // Cached blocks strip heavy tool result text.
  expect(kept[0]!.blocks[0]!.result?.text).toBe("");

  // Simulate reload: clear memory, restore from device cache, render WorkLine — no fetch needed on mount.
  act(() => {
    resetSpans();
    restoreSpans(kept);
  });
  const el = draw(<WorkLine channel="c4" n={1} session="s-cache" work={{ steps: 2, running: false, from: 10, to: 14, ms: 900 }} may />);
  await act(async () => {});
  expect(fetches).toBe(1);
  expect(el.textContent).toContain("Read");
});
