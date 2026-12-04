// The usage opened for one computer (openUsage(machine)): its quota at the top, read again.
import { Dialog } from "@base-ui/react/dialog";
import { QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { queryClient } from "../src/api/client";
import type { Quota, Usage, UsageRow } from "../src/api/types.gen";
import { LOCAL_ME } from "../src/data";
import { t } from "../src/i18n";
import { forgetRefreshes } from "../src/quota";
import { setUsageMachine } from "../src/route";
import { UsagePage } from "../src/usage";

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
