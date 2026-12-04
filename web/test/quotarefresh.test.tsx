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
import { LOCAL_ME } from "../src/data";
import { t } from "../src/i18n";
import { forgetRefreshes, quotaAgents, quotaRead, refreshQuota, REFRESH_EVERY } from "../src/quota";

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

test("one read out at a time an agent, none again within a minute; its answer is the quota's", async () => {
  const asked = serve(quota(55, Date.now()));
  const t0 = Date.now();
  refreshQuota("claude", t0);
  refreshQuota("claude", t0); // out: not again
  refreshQuota("codex", t0); // another agent
  await flush();
  expect(refreshes(asked).map((a) => a.body)).toEqual([{ agent: "claude" }, { agent: "codex" }]);
  expect(queryClient.getQueryData<Quota>(["quota"])?.agents[0]?.windows[0]?.percent).toBe(55);
  refreshQuota("claude", t0 + REFRESH_EVERY - 1); // within the minute
  expect(refreshes(asked)).toHaveLength(2);
  refreshQuota("claude", t0 + REFRESH_EVERY);
  await flush();
  expect(refreshes(asked)).toHaveLength(3);
});

test("the bars pointed at read again; the popover opens with the last read, the new one comes in its place", async () => {
  queryClient.setQueryData(["quota"], quota(10, Date.now() - 3 * HOUR));
  // Answered when the test says, not after a time: a busy machine is then no part of it.
  let answer!: () => void;
  const asked = serve(quota(60, Date.now()), new Promise<void>((r) => (answer = r)));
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
  answer();
  await flush();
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
  queryClient.setQueryData(["quota"], q);
  expect(draw(<QuotaBars agent="claude" machine="pc" live={false} using={[]} compact />).textContent).toBe("");
});
