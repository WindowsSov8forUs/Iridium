// The quota read again as its bars are opened (quota.ts refreshQuota; kumo, 2026-12-04: entered,
// the bars were hours old): pointed at, pressed or opened, the bars ask POST quota/refresh for their
// agent; one out at a time an agent, none again within a minute; the answer goes into the
// ["quota"] query, so the popover, open at once with the last read, takes the new values in
// place. Iridium's quota (AccountsQuota): every account read, each with its read time.
import { QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { queryClient } from "../src/api/client";
import type { AgentInfo, Quota } from "../src/api/types.gen";
import { AccountsQuota, QuotaBars } from "../src/chat/meters";
import { sessionQuotaQ } from "../src/chats";
import { t } from "../src/i18n";
import { forgetRefreshes, quotaAgents, quotaRead, } from "../src/quota";

/** This machine's own page, logged in as a person (docs/node.md "本机"). */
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
const flush = () => act(async () => void (await new Promise((r) => setTimeout(r, 0))));

const HOUR = 3_600_000;
const quota = (pct: number, at: number): Quota => ({
  agents: [
    { agent: "claude", account: "a@example.com", windows: [{ group: "session", percent: pct }, { group: "weekly", percent: 40 }], at, live: false },
    { agent: "dsh", windows: [], balance: [{ currency: "CNY", total: 9.5, granted: 0, toppedUp: 9.5 }], at, live: false },
  ],
});

/** The server: POST quota/refresh answered with next (once wait is let go), every ask kept. */
function serve(next: Quota, wait?: Promise<void>) {
  const asked: { url: string; body?: unknown }[] = [];
  vi.stubGlobal("fetch", async (url: string, init?: RequestInit) => {
    asked.push({ url: String(url), body: init?.body ? JSON.parse(String(init.body)) : undefined });
    if (wait) await wait;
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

test("a guest's bars ask nothing", async () => {
  queryClient.setQueryData(["me"], { ...LOCAL_ME, local: false, admin: false, bash: false, web: true });
  queryClient.setQueryData(sessionQuotaQ("s1").queryKey, quota(10, Date.now()).agents[0]);
  const asked = serve(quota(60, Date.now()));
  draw(<QuotaBars agent="claude" session="s1" usageAt={{}} live={false} using={[]} />);
  await flush();
  expect(refreshes(asked)).toHaveLength(0);
});

test("Iridium's quota: each account read, its agent, account and read time; none, nothing", () => {
  const q = quota(10, Date.now() - 2 * HOUR);
  expect(quotaRead(q).map((a) => a.agent)).toEqual(["claude", "dsh"]);
  // A balance alone comes with windows null (dsh, as the server said it): none, not a crash.
  const bare = { agents: [{ agent: "dsh", windows: null, balance: [{ currency: "CNY", total: 1 }], at: 1, live: false }] } as unknown as typeof q;
  expect(quotaRead(bare).map((a) => a.windows)).toEqual([[]]);
  // Read again: those Iridium's computer has that report a quota, and any read before.
  const infos = [{ agent: "claude", quota: true }, { agent: "pi", quota: false }, { agent: "codex", quota: true }] as AgentInfo[];
  expect(quotaAgents([{ agent: "claude" }, { agent: "pi" }], infos, q)).toEqual(["claude", "dsh"]);
  expect(quotaAgents([], infos, q)).toEqual(["claude", "dsh"]);
  queryClient.setQueryData(["quota"], q);
  const here = draw(<AccountsQuota />);
  expect(here.querySelectorAll("section")).toHaveLength(2);
  expect(here.textContent).toContain("a@example.com");
  expect(here.querySelectorAll('[role="meter"]')).toHaveLength(2);
  expect(here.textContent).toContain(t("quota.read", { ago: t("ago.hour", { n: 2 }) }));
  expect(here.textContent).toContain(t("quota.balance"));
  queryClient.setQueryData(["quota"], { agents: [] });
  expect(draw(<AccountsQuota />).textContent).toBe("");
  // One that ran at another computer (before 2026-12-04): no account's bars are its own.
  queryClient.setQueryData(sessionQuotaQ("s1").queryKey, q.agents[0]);
  expect(draw(<QuotaBars agent="claude" session="s1" usageAt={{}} machine="pc" live={false} using={[]} compact />).textContent).toBe("");
});

test("single-window Codex compact quota renders one bar without an empty placeholder track", () => {
  queryClient.setQueryData(sessionQuotaQ("s1").queryKey, {
    agent: "codex", windows: [{ group: "weekly", percent: 35 }], at: Date.now(), live: true,
  });
  const el = draw(<QuotaBars agent="codex" session="s1" usageAt={{}} live using={[]} compact />);
  expect(el.querySelectorAll(".bg-fill-2")).toHaveLength(1);
});
