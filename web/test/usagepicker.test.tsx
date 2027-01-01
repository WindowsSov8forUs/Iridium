// The usage window's node switcher & local scope Pills (usage.tsx): absent with no linked nodes;
// with one or more, top-left Choose switches only between this node and linked nodes (peer=),
// those whose usage is not read left out, offline nodes disabled unless currently open; 本机使用 |
// 本机 Agent renders as matching Pills, at a linked node too where all of its usage is read; missing nodes render as dimmed rows in the 节点 list (never above the chart).
import { Dialog } from "@base-ui/react/dialog";
import { QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import type { Apps, Usage } from "../src/api/types.gen";
import { api, apiAt, queryClient } from "../src/api/client";
import { setLang, t } from "../src/i18n";
import { NODE_TYPE } from "../src/node";
import { setUsageAt } from "../src/route";
import { UsagePage } from "../src/usage";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const emptyUsage = (model: string, missing?: string[]): Usage => ({
  days: ["2026-12-15", "2026-12-16", "2026-12-17", "2026-12-18", "2026-12-19", "2026-12-20", "2026-12-21"],
  rows: [{ day: "2026-12-21", terminal: "kumo", agent: "claude", model, turns: 1, input: 100, output: 20, cacheRead: 0, cacheWrite: 0, costUsd: 1 }],
  terminals: { kumo: { name: "Kumo", app: "local" }, "node-off": { name: "Winsov8-2", app: "node-off", type: NODE_TYPE } },
  ...(missing ? { missing } : {}),
});

const linkedApps: Apps = {
  ownName: "Kumo-2",
  apps: [
    { id: "host", name: "Iridium", host: true, online: true },
    { id: "node-on", name: "otae", type: NODE_TYPE, online: true, usage: "all" },
    { id: "node-off", name: "Winsov8-2", type: NODE_TYPE, online: false, usage: "own" },
    { id: "node-none", name: "DESKTOP-5UQ", type: NODE_TYPE, online: true },
  ],
  logins: [],
} as unknown as Apps;

const localOnlyApps: Apps = {
  ownName: "Kumo-2",
  apps: [{ id: "host", name: "Iridium", host: true, online: true }],
  logins: [],
} as unknown as Apps;

const roots: ReturnType<typeof createRoot>[] = [];
let usageSpy: ReturnType<typeof vi.spyOn>;
let farSpy: ReturnType<typeof vi.spyOn>;

beforeEach(() => {
  setLang("zh");
  localStorage.clear();
  queryClient.clear();
  setUsageAt({});
  vi.stubGlobal("ResizeObserver", class {
    observe() {}
    unobserve() {}
    disconnect() {}
  });
  usageSpy = vi.spyOn(api, "usage").mockImplementation(async (_days, _term, _by, _node, session, scope, peer) => {
    if (peer) return emptyUsage(`peer:${peer}`);
    if (session) return emptyUsage(`session:${session}`);
    return emptyUsage(`scope:${scope}`, scope === "used" ? ["node-off"] : undefined);
  });
  farSpy = vi.spyOn(apiAt("node-on"), "usage").mockImplementation(async (_days, _term, _by, _node, _session, scope) => emptyUsage(`far:${scope}`));
  vi.spyOn(api, "quota").mockResolvedValue({ agents: [] });
  vi.spyOn(api, "me").mockResolvedValue({ id: "kumo", name: "Kumo", host: false, trusted: true } as never);
});

afterEach(() => {
  act(() => roots.splice(0).forEach((r) => r.unmount()));
  document.body.innerHTML = "";
  queryClient.clear();
  setUsageAt({});
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

async function flush() {
  for (let i = 0; i < 4; i++) {
    await act(async () => {
      await new Promise((r) => setTimeout(r, 0));
    });
  }
}

function mount(apps: Apps) {
  queryClient.setQueryData(["apps"], apps);
  queryClient.setQueryData(["me"], { id: "kumo", name: "Kumo", host: false, trusted: true });
  queryClient.setQueryData(["quota"], { agents: [] });
  queryClient.setQueryData(["quota", "used"], { agents: [] });
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  roots.push(root);
  act(() => {
    root.render(
      <QueryClientProvider client={queryClient}>
        <Dialog.Root open>
          <Dialog.Portal>
            <Dialog.Popup>
              <UsagePage />
            </Dialog.Popup>
          </Dialog.Portal>
        </Dialog.Root>
      </QueryClientProvider>,
    );
  });
}

test("hides node switcher and scope pills when there are no linked nodes", async () => {
  mount(localOnlyApps);
  await flush();
  expect(document.querySelector(`[aria-label="${t("usage.nodes")}"]`)).toBeNull();
  expect(document.querySelector(`[aria-label="${t("usage.scope")}"]`)).toBeNull();
});

test("node dropdown switches only nodes; scope Pills sit separately on local views; missing row lives in 节点 list", async () => {
  mount(linkedApps);
  await flush();
  const trigger = document.querySelector<HTMLButtonElement>(`[aria-label="${t("usage.nodes")}"]`);
  expect(trigger).not.toBeNull();
  expect(trigger!.textContent).toContain("Kumo-2");

  const scopeGroup = document.querySelector(`[aria-label="${t("usage.scope")}"]`);
  expect(scopeGroup).not.toBeNull();
  const [usedBtn, agentsBtn] = [...scopeGroup!.querySelectorAll<HTMLButtonElement>('[role="radio"]')];
  expect(usedBtn!.getAttribute("aria-checked")).toBe("true");

  // Missing node renders in the 节点 section, not inside figures or chart header.
  const nodeList = document.querySelector(`section[aria-label="${t("usage.nodes")}"]`);
  expect(nodeList).not.toBeNull();
  expect(nodeList!.textContent).toContain("Winsov8-2");
  expect(nodeList!.textContent).toContain(t("status.offline"));
  expect(nodeList!.textContent).toContain(t("usage.notIncluded"));

  // Switch local scope to 本机 Agent.
  act(() => agentsBtn!.click());
  await flush();
  expect(usageSpy).toHaveBeenCalledWith(7, undefined, undefined, undefined, undefined, "agents", undefined);
  expect(agentsBtn!.getAttribute("aria-checked")).toBe("true");

  // Open node dropdown: only this node + linked nodes.
  act(() => trigger!.click());
  await flush();
  const options = [...document.querySelectorAll<HTMLElement>('[role="option"]')];
  expect(options).toHaveLength(3);
  for (const [i, name] of ["Kumo-2", "otae", "Winsov8-2"].entries()) expect(options[i]!.textContent).toContain(name);
  expect(options[2]!.getAttribute("aria-disabled")).toBe("true");

  // Select a peer all of whose usage is read: its own page, both scopes there too.
  act(() => options[1]!.click());
  await flush();
  expect(farSpy).toHaveBeenCalledWith(7, undefined, undefined, undefined, undefined, "agents");
  expect(trigger!.textContent).toContain("otae");
  expect(document.querySelector(`[aria-label="${t("usage.scope")}"]`)).not.toBeNull();

  // Switch back to local node: restores local scope Pills.
  act(() => trigger!.click());
  await flush();
  const localOpt = [...document.querySelectorAll<HTMLElement>('[role="option"]')][0]!;
  act(() => localOpt.click());
  await flush();
  expect(trigger!.textContent).toContain("Kumo-2");
  expect(document.querySelector(`[aria-label="${t("usage.scope")}"]`)).not.toBeNull();
});

test("keeps an opened offline linked node selectable and lets the user return to local", async () => {
  setUsageAt({ session: "node-off/s1" });
  mount(linkedApps);
  await flush();
  const trigger = document.querySelector<HTMLButtonElement>(`[aria-label="${t("usage.nodes")}"]`);
  expect(trigger).not.toBeNull();
  expect(trigger!.textContent).toContain("Winsov8-2");
  expect(document.querySelector(`[aria-label="${t("usage.scope")}"]`)).toBeNull();

  act(() => trigger!.click());
  await flush();
  const options = [...document.querySelectorAll<HTMLElement>('[role="option"]')];
  expect(options[2]!.getAttribute("aria-disabled")).not.toBe("true");

  act(() => options[0]!.click());
  await flush();
  expect(usageSpy).toHaveBeenCalledWith(7, undefined, undefined, undefined, undefined, "used", undefined);
  expect(trigger!.textContent).toContain("Kumo-2");
  expect(document.querySelector(`[aria-label="${t("usage.scope")}"]`)).not.toBeNull();
});

test("supports 按频道 dimension, 净增 vs 缓存读取 metric toggle, and tap-to-open model breakdown, a model with no price a dash", async () => {
  usageSpy.mockImplementation(async (_days?: number, _term?: string, by?: string) => {
    if (by === "channel") {
      return {
        days: [],
        rows: [
          { day: "115", terminal: "", agent: "agy", model: "Orchestrator (Neon)", turns: 3, input: 4000, output: 1000, cacheRead: 25000, cacheWrite: 0, costUsd: 0.45 },
          { day: "", terminal: "", agent: "codex", model: "custom-local-model", turns: 1, input: 500, output: 200, cacheRead: 0, cacheWrite: 0, costUsd: 0 },
        ],
        terminals: {},
        channels: { "115": "总指挥大厅" },
      };
    }
    return {
      days: ["2026-12-15", "2026-12-16", "2026-12-17", "2026-12-18", "2026-12-19", "2026-12-20", "2026-12-21"],
      rows: [
        { day: "2026-12-21", terminal: "kumo", agent: "agy", model: "Orchestrator (Neon)", turns: 3, input: 4000, output: 1000, cacheRead: 25000, cacheWrite: 0, costUsd: 0.45 },
        { day: "2026-12-21", terminal: "kumo", agent: "codex", model: "custom-local-model", turns: 1, input: 500, output: 200, cacheRead: 0, cacheWrite: 0, costUsd: 0 },
      ],
      terminals: { kumo: { name: "Kumo", app: "local" } },
    };
  });

  mount(localOnlyApps);
  await flush();

  // Net vs cache breakdown renders under Cost metric.
  expect(document.body.textContent).toContain("5.7k"); // net tokens: 4000+1000+500+200
  expect(document.body.textContent).toContain("25k"); // cacheRead: 25000

  // Switch metric to 净增 (Net tokens).
  const netRadio = document.querySelector<HTMLButtonElement>(`[aria-label="${t("usage.metric")}"] [aria-label="${t("usage.netMetric")}"]`);
  expect(netRadio).not.toBeNull();
  act(() => netRadio!.click());
  await flush();
  expect(netRadio!.getAttribute("aria-checked")).toBe("true");

  // Tap/click avatar button opens model breakdown popover without toggling the row out.
  const modelsBtn = document.querySelector<HTMLButtonElement>(`button[aria-label="${t("usage.modelsOf", { name: "Kumo" })}"]`);
  expect(modelsBtn).not.toBeNull();
  act(() => modelsBtn!.click());
  await flush();
  expect(document.body.textContent).toContain("Orchestrator");
  const unpriced = document.querySelector('[title="custom-local-model"]');
  expect(unpriced?.parentElement?.textContent).toContain("—");

  // Switch dimension to 按频道 (by=channel).
  const chRadio = document.querySelector<HTMLButtonElement>(`[aria-label="${t("usage.dimension")}"] [aria-label="${t("usage.byChannel")}"]`);
  expect(chRadio).not.toBeNull();
  act(() => chRadio!.click());
  await flush();
  expect(usageSpy).toHaveBeenCalledWith(7, undefined, "channel", undefined, undefined, "agents", undefined);
  const chSection = document.querySelector(`section[aria-label="${t("usage.channels")}"]`);
  expect(chSection).not.toBeNull();
  expect(chSection!.textContent).toContain("总指挥大厅");
  expect(chSection!.textContent).toContain(t("usage.noChannel"));
});

test("hundreds of channels: how many there are is told, and with all of them in the figure is the days'", async () => {
  const day = "2026-12-21";
  const row = { terminal: "kumo", agent: "claude" as const, model: "claude-opus-5-5", turns: 1, input: 100, output: 20, cacheRead: 0, cacheWrite: 0, costUsd: 1 };
  usageSpy.mockImplementation(async (_days: number, _term: unknown, by: unknown) =>
    by === "channel"
      ? { ...emptyUsage(""), rows: [...Array.from({ length: 300 }, (_, i) => ({ ...row, day: `c${i}` })), { ...row, day: "free", model: "unknown-model", costUsd: 0 }], channels: { c0: "First", free: "Free" } }
      : { ...emptyUsage(""), rows: [{ ...row, day, turns: 300, input: 30_000, output: 6000, costUsd: 300 }] },
  );
  mount(localOnlyApps);
  await flush();
  act(() => document.querySelector<HTMLButtonElement>(`[aria-label="${t("usage.dimension")}"] [aria-label="${t("usage.byChannel")}"]`)!.click());
  await flush();
  expect(document.querySelector('[role="listitem"]')!.getAttribute("aria-setsize")).toBe("301");
  expect(document.querySelector('[aria-live="polite"]')!.textContent).toBe("$300");
});
