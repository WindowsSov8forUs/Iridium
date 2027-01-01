// Personal computers live under Link (no top-bar server switcher), and each has its own member roster.
import { Dialog } from "@base-ui/react/dialog";
import { Tooltip } from "@base-ui/react/tooltip";
import { QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { queryClient } from "../src/api/client";
import type { App, Apps, Login, Me, Settings } from "../src/api/types.gen";
import { setLang } from "../src/i18n";
import { SettingsWindow } from "../src/manage";
import { MachineMembers } from "../src/machineroster";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

/** Waits for what f says, the page's own timers and promises let through meanwhile. */
const until = (f: () => void) =>
  vi.waitFor(async () => {
    await act(async () => new Promise((r) => setTimeout(r)));
    f();
  }, 10_000);

const HERE = "mtpequv7ss2tfzzv";
const FAR = "qcucng4ctbuimkpy";
const ME: Me = { id: `${HERE}/kumo`, name: "kumo", app: HERE, node: HERE, login: "kumo", web: true, admin: true, bash: true, public: true, usedToday: 0 };
const login = (app: string, id: string, name = id): Login => ({ app, id, name, online: true, approvedAt: 1, usedToday: 0 }) as Login;
const mac = (more: Partial<App> = {}): App => ({ id: "neo", name: "Neo", type: "computer", online: true, usedToday: 0, owner: { id: "kumo", name: "kumo" }, computer: { os: "darwin", arch: "arm64", home: "/Users/kumo", sep: "/", agents: [], shell: true, grant: true }, ...more }) as App;
const node = (more: Partial<App> = {}): App => ({ id: FAR, name: "otae", type: "iridium", online: true, usedToday: 0, ...more }) as App;
const LOGINS = [login(HERE, "kumo"), login(HERE, "win", "WindowsSov8"), login(HERE, "oc", "OC"), login(FAR, "otae")];

const sent: string[] = [];
let roster: { master: string; users: object[]; nodes?: object[] };
const give = (apps: App[]) => queryClient.setQueryData(["apps"], { apps, logins: LOGINS, invites: [], links: [], ownName: "Kumo-2" } as unknown as Apps);
const roots: ReturnType<typeof createRoot>[] = [];
async function draw(el: ReactNode) {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  roots.push(root);
  await act(async () => root.render(<QueryClientProvider client={queryClient}><Tooltip.Provider>{el}</Tooltip.Provider></QueryClientProvider>));
  return host;
}
const row = (el: HTMLElement, who: string) => el.querySelector<HTMLElement>(`[data-flip="item:roster:neo:${who}"]`);
const press = (el: Element | null | undefined) => act(async () => (el as HTMLElement).click());
const item = (role: string, words: string) => [...document.querySelectorAll<HTMLElement>(`[role="${role}"]`)].find((x) => x.textContent!.includes(words));

beforeEach(() => {
  setLang("zh");
  queryClient.clear();
  queryClient.setDefaultOptions({ queries: { staleTime: Infinity, retry: false } });
  queryClient.setQueryData(["me"], ME);
  queryClient.setQueryData(["settings"], { linkOrder: [] } as unknown as Settings);
  sent.length = 0;
  roster = { master: `${HERE}/kumo`, users: [{ who: `${HERE}/win`, admin: false, bash: true, icu: true }, { who: `${FAR}/*`, admin: false, bash: true, icu: true }] };
  vi.stubGlobal("matchMedia", (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} }));
  vi.stubGlobal("fetch", async (url: string, init?: RequestInit) => {
    if (init?.method && init.method !== "GET") sent.push(`${init.method} ${decodeURIComponent(url)}`);
    if (url.endsWith("/machines/neo/access")) return new Response(JSON.stringify(roster), { status: 200 });
    if (url.endsWith("/logins")) return new Response(JSON.stringify([login(FAR, "otae"), login(FAR, "dream", "DreamPrism")]), { status: 200 });
    return new Response("{}", { status: 404, headers: { "content-type": "application/json" } });
  });
});
afterEach(() => {
  for (const r of roots.splice(0)) act(() => r.unmount());
  vi.unstubAllGlobals();
  document.body.innerHTML = "";
});

test("personal computer opens from Link page without a top-bar server switcher", async () => {
  give([mac()]);
  const el = await draw(<Dialog.Root open><SettingsWindow tab="computers" theme="auto" setTheme={() => {}} /></Dialog.Root>);
  expect(el.querySelector("[data-server-pick]")).toBeNull();
  expect(el.querySelector('[data-flip="settings:computers"]')).not.toBeNull();
  await press(el.querySelector('[data-flip="item:computer:neo"]'));
  await until(() => expect(row(el, `${HERE}/win`)).toBeTruthy());
  expect(el.textContent).toContain("删除连接");
});

test("its members: every login with its tier, by Iridium; another's everyone may only be taken off", async () => {
  give([node(), mac()]);
  const el = await draw(<MachineMembers machine="neo" manage />);
  await until(() => expect(row(el, `${HERE}/win`)?.textContent).toContain("Computer Use"));
  expect(el.textContent).toContain("来自 Kumo-2 的成员");
  expect(el.textContent).toContain("来自 otae 的成员");
  expect(row(el, `${HERE}/kumo`)!.textContent).toContain("Master");
  expect(row(el, `${HERE}/oc`)!.textContent).toContain("无权限");
  await until(() => expect(row(el, `${FAR}/dream`)?.textContent).toContain("无权限"));
  const all = row(el, `${FAR}/*`)!;
  expect(all.textContent).toContain("otae 全体成员");
  await press([...all.querySelectorAll("button")].at(-1));
  expect(item("menuitemradio", "终端与文件")).toBeUndefined();
  await press(item("menuitem", "移出名单"));
  await until(() => expect(sent).toEqual([`DELETE /v1/internal/machines/neo/access/${FAR}/*`]));
  // One with nothing yet is given it in a press.
  await press([...row(el, `${HERE}/oc`)!.querySelectorAll("button")].at(-1));
  await press(item("menuitemradio", "终端与文件"));
  await until(() => expect(sent.at(-1)).toBe(`PUT /v1/internal/machines/neo/access/${HERE}/oc`));
});

test("one who does not manage it sees the rows it is shown, and changes none", async () => {
  roster = { master: "", users: [{ who: `${HERE}/win`, admin: false, bash: true, icu: true }] };
  give([node(), mac()]);
  const el = await draw(<MachineMembers machine="neo" manage={false} />);
  await until(() => expect(row(el, `${HERE}/win`)).toBeTruthy());
  expect(row(el, `${HERE}/oc`)).toBeNull();
  expect(el.textContent).not.toContain("otae");
  expect(el.querySelectorAll('button:not([disabled])')).toHaveLength(0);
});
