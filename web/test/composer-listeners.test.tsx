// Empty composer visual listener hint (`→ [avatar] Name, ...`): shown only while the box is empty
// and never sent as part of the message text.
import { Tooltip } from "@base-ui/react/tooltip";
import { QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { queryClient } from "../src/api/client";
import type { SessionState } from "../src/api/types.gen";
import type { AgentRow } from "../src/chat/channel/lib";
import { Composer } from "../src/chat/composer";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const SESSION: SessionState = {
  id: "ch-hint",
  title: "Test",
  agent: "claude",
  cwd: "/w",
  status: "idle",
  hosted: false,
  live: false,
  updatedAt: 1,
  channel: true,
  asks: [],
  tasks: [],
  queue: [],
  end: 0,
  proc: -1,
};

const LISTENERS: AgentRow[] = [
  { session: "s1", member: "self/agent:s1", agent: "claude", nick: "Yoru", name: "Claude", status: "idle", on: [{ message: { from: ["*"] } }] },
  { session: "s2", member: "self/agent:s2", agent: "codex", nick: "Mina", name: "Codex", status: "idle", on: [{ message: { from: ["self/kumo"] } }] },
];

const roots: Root[] = [];
function draw(listeners?: AgentRow[]) {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  roots.push(root);
  act(() => {
    root.render(
      <QueryClientProvider client={queryClient}>
        <Tooltip.Provider>
          <Composer
            s={SESSION}
            turn={false}
            listeners={listeners}
            onSent={() => {}}
            onSentDone={() => {}}
            cycleMode={() => {}}
            openModel={() => {}}
            openMode={() => {}}
            openUsage={() => {}}
            openContext={() => false}
          />
        </Tooltip.Provider>
      </QueryClientProvider>,
    );
  });
  return host;
}

beforeEach(() => {
  queryClient.clear();
  localStorage.clear();
  vi.stubGlobal("fetch", async () => new Response("{}", { status: 404, headers: { "content-type": "application/json" } }));
});

afterEach(() => {
  for (const r of roots.splice(0)) act(() => r.unmount());
  vi.unstubAllGlobals();
  document.body.innerHTML = "";
});

describe("Composer empty listener hint", () => {
  test("renders `→ Yoru, Mina` while empty and hides immediately once the user types", () => {
    const el = draw(LISTENERS);
    const hint = el.querySelector<HTMLElement>("[data-composer-listeners]")!;
    expect(hint).not.toBeNull();
    expect(hint.textContent).toBe("→Yoru,Mina");

    const box = el.querySelector<HTMLTextAreaElement>("textarea")!;
    expect(box.value).toBe("");
    act(() => {
      const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
      setter.call(box, "hello");
      box.dispatchEvent(new Event("input", { bubbles: true }));
    });
    expect(el.querySelector("[data-composer-listeners]")).toBeNull();
  });

  test("renders nothing when no agents are configured to wake on plain messages", () => {
    const el = draw([]);
    expect(el.querySelector("[data-composer-listeners]")).toBeNull();
  });
});
