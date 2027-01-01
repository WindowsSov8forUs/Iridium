// 成员与 Bot's cards (src/members.tsx): every chip pressed writes the row at once (kumo #897), 全部
// on as well: one pressed then is all but it.
import { Tooltip } from "@base-ui/react/tooltip";
import { notifyManager, QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { api, queryClient } from "../src/api/client";
import type { Login, Me, ServerLink } from "../src/api/types.gen";
import { t } from "../src/i18n";
import { accessQ } from "../src/machineroster";
import { LinkMembers, LocalMembers } from "../src/members";
import { keepQuery, useApps } from "../src/data";
import { setCarried } from "../src/store";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const ME: Me = { id: "home/k1", name: "kumo", app: "home", node: "home", login: "k1", web: true, public: true, admin: true, bash: true, master: true, usedToday: 0 };
const OC: Login = { id: "oc", app: "home", name: "OC", online: true, approvedAt: 1 } as Login;

beforeEach(() => {
  notifyManager.setScheduler(queueMicrotask);
  queryClient.clear();
  queryClient.setQueryData(["me"], ME);
  setCarried("guilds", { guilds: [{ id: 1, name: "proj", path: "/w" }, { id: 2, name: "side", path: "/s" }], folders: [] });
  setCarried("list", [
    { id: "c1", title: "A", agent: "", cwd: "/w", status: "idle", hosted: false, live: false, updatedAt: 1, channel: true, workspace: 1 },
    { id: "c2", title: "B", agent: "", cwd: "/s", status: "idle", hosted: false, live: false, updatedAt: 1, channel: true, workspace: 2 },
  ] as never);
  queryClient.setQueryData(accessQ("host").queryKey, { master: "home/k1", users: [{ who: "home/oc", admin: false, bash: true, all: false, guilds: [1, 2], harness: ["*"] }] });
  vi.stubGlobal("fetch", async () => new Response("{}", { status: 404, headers: { "content-type": "application/json" } }));
});
afterEach(() => {
  notifyManager.setScheduler((cb) => setTimeout(cb, 0));
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});

test("a chip pressed writes the row; with 全部 on, all but it", async () => {
  const set = vi.spyOn(api, "setAccess").mockResolvedValue({ who: "home/oc", admin: false, bash: true });
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  await act(async () =>
    root.render(
      <QueryClientProvider client={queryClient}>
        <Tooltip.Provider>
          <LocalMembers logins={[OC]} />
        </Tooltip.Provider>
      </QueryClientProvider>,
    ),
  );
  const card = host.querySelector<HTMLElement>('[data-member="home/oc"]')!;
  await act(async () => card.querySelector<HTMLElement>('[role="button"]')!.click());
  const chip = (group: string, name: string) => [...card.querySelectorAll<HTMLButtonElement>(`[role="group"][aria-label="${group}"] button`)].find((b) => b.textContent === name)!;
  await act(async () => chip("Harness", "Claude").click());
  expect(set).toHaveBeenLastCalledWith("host", "home/oc", expect.objectContaining({ harness: ["codex", "pi", "dsh", "agy", "opencode"] }));
  const groups = card.querySelectorAll(`[role="group"]`)[1]!.getAttribute("aria-label")!;
  // Each group picked: 全部 lit; unpick one, then 全部 picks every one, and 全部 again clears all.
  expect(chip(groups, t("members.all")).getAttribute("aria-checked")).toBe("true");
  await act(async () => chip(groups, "proj").click());
  expect(set).toHaveBeenLastCalledWith("host", "home/oc", expect.objectContaining({ all: false, guilds: [2] }));
  await act(async () => chip(groups, t("members.all")).click());
  expect(set).toHaveBeenLastCalledWith("host", "home/oc", expect.objectContaining({ all: true, guilds: [] }));
  await act(async () => chip(groups, t("members.all")).click());
  expect(set).toHaveBeenLastCalledWith("host", "home/oc", expect.objectContaining({ all: false, guilds: [] }));
  await act(async () => chip("Harness", t("members.all")).click());
  expect(set).toHaveBeenLastCalledWith("host", "home/oc", expect.objectContaining({ harness: ["*"] }));
  await act(async () => chip("Harness", t("members.all")).click());
  expect(set).toHaveBeenLastCalledWith("host", "home/oc", expect.objectContaining({ harness: [] }));

  // 管理成员 does not force 全部群组 or lock group chips (kumo #930, #935).
  await act(async () => chip(groups, t("members.all")).click());
  await act(async () => chip("Harness", t("members.all")).click());
  const adminCard = host.querySelector<HTMLElement>('[data-member="home/oc"]')!;
  await act(async () => adminCard.querySelector<HTMLButtonElement>(`[role="switch"][aria-label="${t("members.manage")}"]`)!.click());
  expect(set).toHaveBeenLastCalledWith("host", "home/oc", expect.objectContaining({ admin: true, all: true, guilds: [], harness: ["*"] }));
  await act(async () => chip(groups, "proj").click());
  expect(set).toHaveBeenLastCalledWith("host", "home/oc", expect.objectContaining({ admin: true, all: false, guilds: [2] }));

  // Lit as it is pressed, before the server has answered (kumo #950).
  let resolveSlow!: (v: { who: string; admin: boolean; bash: boolean }) => void;
  set.mockImplementationOnce(() => new Promise((r) => (resolveSlow = r)));
  expect(chip(groups, "proj").getAttribute("aria-checked")).toBe("false");
  await act(async () => chip(groups, "proj").click());
  expect(chip(groups, "proj").getAttribute("aria-checked")).toBe("true");
  await act(async () => resolveSlow({ who: "home/oc", admin: true, bash: true }));
  act(() => root.unmount());
});

test("a login that joins shows the rights its invite gave, and none is written before they are read", async () => {
  const set = vi.spyOn(api, "setAccess").mockResolvedValue({ who: "home/oc", admin: false, bash: true });
  vi.spyOn(api, "apps").mockResolvedValue({ apps: [], logins: [OC], invites: [] } as never);
  let read!: (v: unknown) => void;
  vi.spyOn(api, "access").mockImplementation(() => new Promise((r) => (read = r as never)));
  queryClient.setQueryData(accessQ("host").queryKey, { master: "home/k1", users: [] });
  setCarried("terminals", 1);
  const Page = () => (useApps(), (<LocalMembers logins={[OC]} />));
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  await act(async () => root.render(<QueryClientProvider client={queryClient}><Tooltip.Provider><Page /></Tooltip.Provider></QueryClientProvider>));
  const card = () => host.querySelector<HTMLElement>('[data-member="home/oc"]')!;
  await act(async () => card().querySelector<HTMLElement>('[role="button"]')!.click());
  const manage = () => card().querySelector<HTMLButtonElement>(`[role="switch"][aria-label="${t("members.manage")}"]`);

  await act(async () => setCarried("terminals", 2)); // it joined
  expect(api.access).toHaveBeenCalled();
  await act(async () => manage()?.click());
  expect(set).not.toHaveBeenCalled();

  await act(async () => read({ master: "home/k1", users: [{ who: "home/oc", admin: false, bash: true, guilds: [2], harness: ["codex"] }] }));
  expect([...card().querySelectorAll('[role="group"] button[aria-checked="true"]')].map((b) => b.textContent)).toEqual(["Codex", "side"]);
  await act(async () => manage()!.click());
  expect(set).toHaveBeenCalledWith("host", "home/oc", { admin: true, all: false, guilds: [2], harness: ["codex"], shareLink: true });
  act(() => root.unmount());
});

test("this device's copy of a roster is drawn at once, and written only once asked afresh", async () => {
  const set = vi.spyOn(api, "setAccess").mockResolvedValue({ who: "home/oc", admin: false, bash: true });
  let read!: (v: unknown) => void;
  vi.spyOn(api, "access").mockImplementation(() => new Promise((r) => (read = r as never)));
  queryClient.removeQueries({ queryKey: accessQ("host").queryKey });
  keepQuery("access:host", { master: "home/k1", users: [{ who: "home/oc", admin: false, bash: true, guilds: [1], harness: ["claude"] }] });
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  await act(async () => root.render(<QueryClientProvider client={queryClient}><Tooltip.Provider><LocalMembers logins={[OC]} /></Tooltip.Provider></QueryClientProvider>));
  const card = host.querySelector<HTMLElement>('[data-member="home/oc"]')!;
  expect(card.textContent).toContain(t("members.groupCount", { n: 1 }));
  await act(async () => card.querySelector<HTMLElement>('[role="button"]')!.click());
  const on = () => [...card.querySelectorAll('[role="group"] button[aria-checked="true"]')].map((b) => b.textContent);
  const side = () => [...card.querySelectorAll<HTMLButtonElement>('[role="group"] button')].find((b) => b.textContent === "side")!;
  expect(on()).toEqual(["Claude", "proj"]);
  await act(async () => side().click());
  expect(set).not.toHaveBeenCalled();
  await act(async () => read({ master: "home/k1", users: [{ who: "home/oc", admin: false, bash: true, guilds: [1], harness: ["codex"] }] }));
  await act(async () => side().click());
  expect(set).toHaveBeenCalledWith("host", "home/oc", expect.objectContaining({ guilds: [1, 2], harness: ["codex"] }));
  act(() => root.unmount());
});

test("签发链接: the Master's key on another's card, its link shown with a copy key; no other admin's, not on the Master's own", async () => {
  const issue = vi.spyOn(api, "issue").mockResolvedValue({ id: "i1", name: "OC", url: "https://ir.example.com/_ir/join#tok", expiresAt: 1 });
  const own: Login = { id: "k1", app: "home", name: "kumo", online: true, approvedAt: 1, master: true } as Login;
  const draw = async (me: Me) => {
    queryClient.setQueryData(["me"], me);
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    await act(async () =>
      root.render(
        <QueryClientProvider client={queryClient}>
          <Tooltip.Provider>
            <LocalMembers logins={[OC, own]} own={() => <i data-mine />} />
          </Tooltip.Provider>
        </QueryClientProvider>,
      ),
    );
    for (const c of host.querySelectorAll<HTMLElement>("[data-member]")) await act(async () => c.querySelector<HTMLElement>('[role="button"]')!.click());
    const key = (who: string) => [...host.querySelectorAll<HTMLButtonElement>(`[data-member="${who}"] button`)].find((b) => b.textContent === t("devices.issue"));
    return { host, key, root };
  };
  const admin = await draw({ ...ME, id: "home/a1", login: "a1", master: false });
  expect(admin.key("home/oc")).toBeUndefined();
  expect(admin.key("home/k1")).toBeUndefined();
  await act(async () => admin.root.unmount());

  const master = await draw(ME);
  expect(master.key("home/k1")).toBeUndefined();
  expect(master.host.querySelectorAll("[data-mine]")).toHaveLength(1);
  expect(master.host.querySelector('[data-member="home/k1"] [data-mine]')).not.toBeNull();
  expect(master.host.querySelector("[data-secret]")).toBeNull();
  await act(async () => master.key("home/oc")!.click());
  expect(issue).toHaveBeenCalledExactlyOnceWith("oc");
  expect(master.host.querySelector('[data-member="home/oc"] [data-secret]')!.textContent).toBe("https://ir.example.com/_ir/join#tok");
  await act(async () => master.root.unmount());
});

test("LinkMembers keeps accurate group counts (excluding stale guilds) and BoundTag flashes the bound local member", async () => {
  queryClient.setQueryData(["apps"], {
    ownName: "Kumo-2",
    apps: [
      { id: "win", name: "Winsov8-2", type: "iridium", online: true },
      { id: "otae", name: "otae", type: "iridium", online: true },
    ],
    logins: [],
    invites: [],
    links: [],
  });
  setCarried("guilds", {
    guilds: [
      { id: 10, name: "WindowsSov8", path: "" },
      { id: 11, name: "Iridium", path: "/home/kumo/Iridium" },
      { id: 12, name: "dot2ir", path: "" },
    ],
    folders: [],
  });
  setCarried("list", [
    { id: "c10", title: "A", agent: "", cwd: "", status: "idle", hosted: false, live: false, updatedAt: 1, channel: true, workspace: 10 },
    { id: "c11", title: "B", agent: "", cwd: "/home/kumo/Iridium", status: "idle", hosted: false, live: false, updatedAt: 1, channel: true, workspace: 11 },
    { id: "c12", title: "C", agent: "", cwd: "", status: "idle", hosted: false, live: false, updatedAt: 1, channel: true, workspace: 12 },
  ] as never);
  setCarried("binds", {
    binds: [
      { here: "home/k1", hereName: "kumo", there: "otae/k1", thereName: "kumo", peer: "otae", state: "bound" },
      { here: "home/k1", hereName: "kumo", there: "win/k1", thereName: "kumo", peer: "win", state: "bound" },
    ],
  });
  const link: ServerLink = { id: "lk-win", name: "Winsov8-2", app: "win", url: "https://win.example", on: true, connected: true, offered: [] };
  queryClient.setQueryData(accessQ("host").queryKey, { master: "home/k1", users: [{ who: "home/k1", admin: true, bash: true, all: true, harness: ["*"] }] });
  // guild 999 is stale/deleted; only 10 and 11 exist among the 3 groups on Kumo-2.
  queryClient.setQueryData(accessQ("link:lk-win").queryKey, {
    master: "",
    users: [
      { who: "win/k1", admin: false, bash: true, all: false, guilds: [10, 11, 999], harness: ["codex", "dsh"] },
      { who: "win/fx", admin: false, bash: true, all: false, guilds: [10, 11, 12], harness: ["codex"] },
    ],
  });

  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  await act(async () =>
    root.render(
      <QueryClientProvider client={queryClient}>
        <Tooltip.Provider>
          <LocalMembers logins={[{ id: "k1", app: "home", name: "kumo", online: true, approvedAt: 1 } as Login]} />
          <LinkMembers
            l={link}
            peerLogins={[
              { id: "k1", app: "win", name: "kumo", online: true, approvedAt: 1 } as Login,
              { id: "fx", app: "win", name: "StarFreedomX", online: true, approvedAt: 1 } as Login,
            ]}
            manage
          />
        </Tooltip.Provider>
      </QueryClientProvider>,
    ),
  );

  const peerKumo = host.querySelector<HTMLElement>('[data-member="win/k1"]')!;
  const localKumo = host.querySelector<HTMLElement>('[data-member="home/k1"]')!;
  const peerFx = host.querySelector<HTMLElement>('[data-member="win/fx"]')!;
  expect(peerKumo.textContent).toContain(t("members.groupCount", { n: 2 }));
  expect(peerFx.textContent).toContain(t("members.allGroups"));
  const bindBtn = [...peerKumo.querySelectorAll("button")].find((b) => b.textContent?.includes(t("members.bound", { n: 3 })))!;
  expect(bindBtn).toBeDefined();
  localKumo.scrollIntoView = vi.fn();
  await act(async () => bindBtn.click());
  expect(localKumo.classList.contains("member-flash")).toBe(true);

  await act(async () => root.unmount());
  setCarried("guilds", null);
  setCarried("list", null);
  setCarried("binds", null);
});

test("Rights chip strips scroll horizontally on vertical wheel and support multi-select via the right dropdown", async () => {
  const set = vi.spyOn(api, "setAccess").mockResolvedValue({ who: "home/oc", admin: false, bash: true });
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  await act(async () =>
    root.render(
      <QueryClientProvider client={queryClient}>
        <Tooltip.Provider>
          <LocalMembers logins={[OC]} />
        </Tooltip.Provider>
      </QueryClientProvider>,
    ),
  );
  await act(async () => host.querySelector<HTMLElement>('[role="button"]')!.click());

  // Simulate overflowing horizontal strip receiving vertical mouse wheel -> scrolls scrollLeft.
  const strip = host.querySelector<HTMLElement>('[role="group"][aria-label="Harness"]')!;
  Object.defineProperty(strip, "scrollWidth", { value: 600, configurable: true });
  Object.defineProperty(strip, "clientWidth", { value: 200, configurable: true });
  strip.scrollLeft = 10;
  const wheelEv = new WheelEvent("wheel", { deltaY: 60, cancelable: true });
  await act(async () => void strip.dispatchEvent(wheelEv));
  expect(strip.scrollLeft).toBe(70);
  expect(wheelEv.defaultPrevented).toBe(true);

  // Open the right-side multi-select dropdown for Harness and toggle Claude inside it.
  const trigger = host.querySelector<HTMLButtonElement>(`button[aria-label="Harness ${t("top.more")}"]`)!;
  await act(async () => trigger.click());
  const dialog = document.querySelector<HTMLElement>('[role="dialog"][aria-label="Harness"]')!;
  expect(dialog).not.toBeNull();
  const claudeOpt = [...dialog.querySelectorAll<HTMLButtonElement>('[role="checkbox"]')].find((b) => b.textContent?.includes("Claude"))!;
  await act(async () => claudeOpt.click());
  expect(set).toHaveBeenLastCalledWith("host", "home/oc", expect.objectContaining({ harness: expect.not.arrayContaining(["claude"]) }));

  await act(async () => root.unmount());
});
