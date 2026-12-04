// The quota read again as its bars are opened (quota.ts refreshQuota; kumo, 2026-12-04: entered,
// the bars were hours old): pointed at, pressed or opened, the bars ask POST quota/refresh for their
// agent and computer; one out at a time a place, none again within a minute; the answer goes into
// the ["quota"] query, so the popover, open at once with the last read, takes the new values in
// place. A computer's quota (MachineQuota): every account read there, each with its read time.
import { QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { queryClient } from "../src/api/client";
import type { AgentInfo, Quota } from "../src/api/types.gen";
import { MachineQuota, QuotaBars } from "../src/chat/meters";
import { LOCAL_ME } from "../src/data";
import { t } from "../src/i18n";
import { forgetRefreshes, quotaAgents, quotaAt, refreshQuota, REFRESH_EVERY } from "../src/quota";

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
const flush = () => act(async () => void (await new Promise((r) => setTimeout(r, 0))));

const HOUR = 3_600_000;
const quota = (pct: number, at: number): Quota => ({
  agents: [
    { agent: "claude", account: "a@example.com", windows: [{ group: "session", percent: pct }, { group: "weekly", percent: 40 }], at, live: false },
    { agent: "codex", machine: "pc", windows: [{ group: "session", percent: 70 }], at, live: false },
    { agent: "dsh", windows: [], balance: [{ currency: "CNY", total: 9.5, granted: 0, toppedUp: 9.5 }], at, live: false },
  ],
});

/** The server: POST quota/refresh answered with next (after wait ms), every ask kept. */
function serve(next: Quota, wait = 0) {
  const asked: { url: string; body?: unknown }[] = [];
  vi.stubGlobal("fetch", async (url: string, init?: RequestInit) => {
    asked.push({ url: String(url), body: init?.body ? JSON.parse(String(init.body)) : undefined });
    if (wait) await new Promise((r) => setTimeout(r, wait));
    const body = String(url).includes("/quota") ? next : {};
    return new Response(JSON.stringify(body), { headers: { "content-type": "application/json" } });
  });
  return asked;
}
const refreshes = <T extends { url: string }>(asked: T[]) => asked.filter((a) => a.url.includes("/quota/refresh"));

beforeEach(() => {
  forgetRefreshes();
  queryClient.clear();
  queryClient.setQueryData(["me"], LOCAL_ME);
});
afterEach(() => {
  for (const r of roots.splice(0)) act(() => r.unmount());
  vi.unstubAllGlobals();
  vi.useRealTimers();
  document.body.innerHTML = "";
});

test("one read out at a time a place, none again within a minute; its answer is the quota's", async () => {
  const asked = serve(quota(55, Date.now()));
  const t0 = Date.now();
  refreshQuota("claude", "", t0);
  refreshQuota("claude", "", t0); // out: not again
  refreshQuota("claude", "pc", t0); // another place
  await flush();
  expect(refreshes(asked).map((a) => a.body)).toEqual([{ agent: "claude" }, { agent: "claude", machine: "pc" }]);
  expect(queryClient.getQueryData<Quota>(["quota"])?.agents[0]?.windows[0]?.percent).toBe(55);
  refreshQuota("claude", "", t0 + REFRESH_EVERY - 1); // within the minute
  expect(refreshes(asked)).toHaveLength(2);
  refreshQuota("claude", "", t0 + REFRESH_EVERY);
  await flush();
  expect(refreshes(asked)).toHaveLength(3);
});

test("the bars pointed at read again; the popover opens with the last read, the new one comes in its place", async () => {
  queryClient.setQueryData(["quota"], quota(10, Date.now() - 3 * HOUR));
  const asked = serve(quota(60, Date.now()), 600);
  const host = draw(<QuotaBars agent="claude" live={false} using={[]} />);
  const key = host.querySelector<HTMLButtonElement>("button[aria-label]")!;
  expect(key.getAttribute("aria-label")).toContain("10%");
  act(() => key.dispatchEvent(new PointerEvent("pointerover", { bubbles: true })));
  await flush();
  expect(refreshes(asked).map((a) => a.body)).toEqual([{ agent: "claude" }]);
  act(() => key.click());
  await flush();
  // Whole at once: the windows as last read, and when.
  const pop = () => document.querySelector('[role="meter"]')?.closest("[data-side], [role=dialog]") ?? document.body;
  expect(document.querySelectorAll('[role="meter"]')).toHaveLength(2);
  expect(document.querySelector('[role="meter"]')!.getAttribute("aria-valuenow")).toBe("10");
  // Out a while: said in its read time's place.
  await act(() => new Promise((r) => setTimeout(r, 450)));
  expect(pop().textContent).toContain(t("quota.reading"));
  await act(() => new Promise((r) => setTimeout(r, 300)));
  await flush();
  expect(document.querySelector('[role="meter"]')!.getAttribute("aria-valuenow")).toBe("60");
  expect(pop().textContent).not.toContain(t("quota.reading"));
  // Pressed again within the minute: nothing asked.
  act(() => key.focus());
  expect(refreshes(asked)).toHaveLength(1);
});

test("a guest's bars ask nothing", async () => {
  queryClient.setQueryData(["me"], { ...LOCAL_ME, host: false, guest: true, web: true });
  queryClient.setQueryData(["quota"], quota(10, Date.now()));
  const asked = serve(quota(60, Date.now()));
  draw(<QuotaBars agent="claude" live={false} using={[]} />);
  await flush();
  expect(refreshes(asked)).toHaveLength(0);
});

test("a computer's quota: each account read there, its agent, account and read time; none, nothing", () => {
  const q = quota(10, Date.now() - 2 * HOUR);
  expect(quotaAt(q, "").map((a) => a.agent)).toEqual(["claude", "dsh"]);
  expect(quotaAt(q, "pc").map((a) => a.agent)).toEqual(["codex"]);
  // A balance alone comes with windows null (dsh, as the server said it): none, not a crash.
  const bare = { agents: [{ agent: "dsh", windows: null, balance: [{ currency: "CNY", total: 1 }], at: 1, live: false }] } as unknown as typeof q;
  expect(quotaAt(bare, "").map((a) => a.windows)).toEqual([[]]);
  // Read again at a computer: those on there that report a quota, and any read there before.
  const infos = [{ agent: "claude", quota: true }, { agent: "pi", quota: false }, { agent: "codex", quota: true }] as AgentInfo[];
  expect(quotaAgents([{ agent: "claude" }, { agent: "pi" }, { agent: "codex", off: true }], infos, q, "")).toEqual(["claude", "dsh"]);
  expect(quotaAgents([], infos, q, "pc")).toEqual(["codex"]);
  queryClient.setQueryData(["quota"], q);
  const here = draw(<MachineQuota machine="" />);
  expect(here.querySelectorAll("section")).toHaveLength(2);
  expect(here.textContent).toContain("a@example.com");
  expect(here.querySelectorAll('[role="meter"]')).toHaveLength(2);
  expect(here.textContent).toContain(t("quota.read", { ago: t("ago.hour", { n: 2 }) }));
  expect(here.textContent).toContain(t("quota.balance"));
  const pc = draw(<MachineQuota machine="pc" />);
  expect(pc.querySelectorAll('[role="meter"]')).toHaveLength(1);
  expect(draw(<MachineQuota machine="nowhere" />).textContent).toBe("");
});
