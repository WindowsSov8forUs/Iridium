// The usage by computer (usage.tsx, usagevia.ts byMachine; kumo, 2026-12-04): a third kept choice,
// 来源 / 电脑, of what the list and the colours are by. By computer, a row a computer the turns ran
// at (this one Iridium), pressed in or out of the chart as a source's row is, its accounts' quota
// beside it; opened for one computer (openUsage(machine)), its quota at the top.
import { Dialog } from "@base-ui/react/dialog";
import { QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { queryClient } from "../src/api/client";
import type { Quota, Usage, UsageRow } from "../src/api/types.gen";
import { LOCAL_ME } from "../src/data";
import { t } from "../src/i18n";
import { forgetRefreshes } from "../src/quota";
import { setUsageMachine } from "../src/route";
import { UsagePage } from "../src/usage";
import { byMachine, HERE, machineOfKey } from "../src/usagevia";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const row = (terminal: string, machine: string, input: number, via?: string): UsageRow => ({ day: "2026-12-03", terminal, ...(machine ? { machine } : {}), ...(via ? { via } : {}), agent: "claude", model: "m", turns: 1, input, output: 0, cacheRead: 0, cacheWrite: 0, costUsd: input / 100 });
const usage: Usage = {
  days: ["2026-12-03"],
  rows: [row("kumo", "", 300), row("kumo", "pc", 250), row("otae", "pc", 100, "pc")],
  terminals: {
    kumo: { name: "kumo", app: "ir_web" },
    otae: { name: "otae", app: "ir_web" },
    pc: { name: "Otae-PC", app: "pc" },
  },
};
const quota: Quota = { agents: [{ agent: "claude", machine: "pc", account: "o@example.com", windows: [{ group: "session", percent: 30 }, { group: "weekly", percent: 50 }], at: Date.now(), live: false }] };

describe("by the computer the turns ran at", () => {
  test("each row's source its computer, this one's HERE; nothing came by an app", () => {
    const v = byMachine(usage);
    expect(v.rows.map((r) => r.terminal)).toEqual([HERE, "pc", "pc"]);
    expect(v.rows.every((r) => !r.via)).toBe(true);
    expect(v.terminals.pc?.name).toBe("Otae-PC");
    expect(machineOfKey(HERE)).toBe("");
    expect(machineOfKey("pc")).toBe("pc");
  });
});

const roots: ReturnType<typeof createRoot>[] = [];
function draw(node: ReactNode) {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  roots.push(root);
  act(() =>
    root.render(
      <QueryClientProvider client={queryClient}>
        <Dialog.Root open>
          <Dialog.Portal>
            <Dialog.Popup>{node}</Dialog.Popup>
          </Dialog.Portal>
        </Dialog.Root>
      </QueryClientProvider>,
    ),
  );
}
const flush = () => act(async () => void (await new Promise((r) => setTimeout(r, 0))));

function serve() {
  const asked: string[] = [];
  vi.stubGlobal("fetch", async (url: string, init?: RequestInit) => {
    const u = String(url);
    asked.push(`${init?.method ?? "GET"} ${u}${init?.body ? ` ${String(init.body)}` : ""}`);
    const body = u.includes("/usage") ? usage : u.includes("/quota") ? quota : u.includes("/apps") ? { apps: [{ id: "pc", name: "Otae-PC", online: true, usedToday: 0, computer: { os: "linux", home: "/h", sep: "/", agents: [{ agent: "claude" }] } }], logins: [], invites: [] } : u.includes("/agents") ? [{ agent: "claude", quota: true }] : {};
    return new Response(JSON.stringify(body), { headers: { "content-type": "application/json" } });
  });
  return asked;
}

beforeEach(() => {
  forgetRefreshes();
  queryClient.clear();
  localStorage.clear();
  queryClient.setQueryData(["me"], LOCAL_ME);
  queryClient.setQueryData(["quota"], quota);
});
afterEach(() => {
  for (const r of roots.splice(0)) act(() => r.unmount());
  setUsageMachine("");
  vi.unstubAllGlobals();
  document.body.innerHTML = "";
});

const radio = (name: string) => [...document.querySelectorAll<HTMLButtonElement>('[role="radio"]')].find((b) => b.getAttribute("aria-label") === name)!;
const rows = () => [...document.querySelectorAll<HTMLElement>("[data-row]")].map((r) => r.dataset.row);

test("来源 / 电脑: the list by computer, kept; a row pressed out of the chart as a source's is; its quota beside it", async () => {
  serve();
  draw(<UsagePage />);
  for (let i = 0; i < 4; i++) await flush();
  // By source at first: Iridium's own logins, the computer's own under its group.
  expect(radio(t("usage.sources")).getAttribute("aria-checked")).toBe("true");
  expect(rows()).not.toContain("pc");
  act(() => radio(t("usage.computers")).click());
  await flush();
  expect(rows()).toEqual(["pc", HERE]);
  expect(localStorage.getItem("usage.by")).toBe("machine");
  const pc = document.querySelector<HTMLElement>('[data-row="pc"]')!;
  const here = document.querySelector<HTMLElement>(`[data-row="${HERE}"]`)!;
  expect(pc.textContent).toContain("Otae-PC");
  expect(here.textContent).toContain("Iridium");
  // Its accounts' bars beside its name; this computer read none.
  expect(pc.querySelectorAll(".bg-fill-2").length).toBeGreaterThan(0);
  expect(here.querySelectorAll(".bg-fill-2").length).toBe(0);
  // Pressed: out of the chart (and the total), as a source's row.
  const key = pc.querySelector<HTMLButtonElement>("button[aria-pressed]")!;
  act(() => key.click());
  expect(key.getAttribute("aria-pressed")).toBe("false");
  act(() => key.click());
  expect(key.getAttribute("aria-pressed")).toBe("true");
});

test("opened for one computer: its quota at the top, read again as it opens", async () => {
  const asked = serve();
  setUsageMachine("pc");
  draw(<UsagePage />);
  for (let i = 0; i < 4; i++) await flush();
  const top = document.querySelector<HTMLElement>(`section[aria-label="${t("quota.title")}"]`)!;
  expect(top).toBeTruthy();
  expect(top.textContent).toContain("o@example.com");
  expect(top.querySelectorAll('[role="meter"]')).toHaveLength(2);
  expect(asked.filter((a) => a.includes("/quota/refresh"))).toEqual(['POST /v1/internal/quota/refresh {"agent":"claude","machine":"pc"}']);
});
