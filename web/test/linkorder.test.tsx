// Link ordering across settings & invite/role lists,
// and channel member removal forcing archive when an agent belongs to only one active channel.
import { Dialog } from "@base-ui/react/dialog";
import { Tooltip } from "@base-ui/react/tooltip";
import { QueryClientProvider } from "@tanstack/react-query";
import { act, useRef, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { api, queryClient } from "../src/api/client";
import type { App, Apps, Login, Me, ServerLink, Session, Settings } from "../src/api/types.gen";
import { RemoveAsk } from "../src/chat/channel/members";
import { setLang, t } from "../src/i18n";
import { orderByLink, placeLink, reorderAppsData, saveLinkOrder } from "../src/linkorder";
import { SettingsWindow } from "../src/manage";
import { setCarried } from "../src/store";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const ME: Me = {
  id: "home/k1",
  name: "kumo",
  app: "home",
  node: "home",
  login: "k1",
  local: true,
  web: true,
  public: true,
  admin: true,
  bash: true,
  master: true,
  usedToday: 0,
};

const HOST: App = { id: "host", name: "Host", type: "host", host: true, online: true, usedToday: 0 } as App;
const BOT: App = { id: "bot:b1", name: "HelperBot", type: "bot", online: true, usedToday: 0 } as App;
const PEER_A: App = { id: "node_a", name: "Alpha", type: "iridium", far: true, online: true, shares: ["claude"], usedToday: 0 } as App;
const PEER_B: App = { id: "node_b", name: "Beta", type: "iridium", far: true, online: true, shares: ["codex"], usedToday: 0 } as App;
const PEER_C: App = { id: "node_c", name: "Gamma", type: "iridium", far: true, online: true, shares: ["pi"], usedToday: 0 } as App;
const LINK_A: ServerLink = { id: "lk_a", name: "Alpha", url: "https://a.example", app: "node_a", on: true, connected: true, offered: [] };
const LINK_B: ServerLink = { id: "lk_b", name: "Beta", url: "https://b.example", app: "node_b", on: true, connected: true, offered: [] };
const LINK_C: ServerLink = { id: "lk_c", name: "Gamma", url: "https://c.example", app: "node_c", on: true, connected: true, offered: [] };
const LOGINS: Login[] = [
  { id: "k1", name: "kumo", app: "home", web: true, online: true, master: true, admin: true, bash: true, approvedAt: 1, createdAt: 1, lastSeenAt: 1, usedToday: 0 } as Login,
];

const roots: Root[] = [];
async function draw(node: ReactNode): Promise<HTMLDivElement> {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  roots.push(root);
  await act(async () => {
    root.render(
      <QueryClientProvider client={queryClient}>
        <Tooltip.Provider>{node}</Tooltip.Provider>
      </QueryClientProvider>,
    );
  });
  return host;
}

beforeEach(() => {
  setLang("zh");
  queryClient.clear();
  localStorage.clear();
  vi.stubGlobal("matchMedia", (q: string) => ({
    matches: q.includes("min-width"),
    media: q,
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
    dispatchEvent: () => false,
  }));
});

afterEach(() => {
  vi.restoreAllMocks();
  for (const r of roots.splice(0)) act(() => r.unmount());
  vi.unstubAllGlobals();
  setCarried("list", null);
  document.body.innerHTML = "";
});

describe("linkorder helpers", () => {
  test("orderByLink sorts known IDs first and preserves unlisted relative order", () => {
    const items = [{ id: "a" }, { id: "b" }, { id: "c" }, { id: "d" }];
    expect(orderByLink(items, ["c", "a"], (x) => x.id).map((x) => x.id)).toEqual(["c", "a", "b", "d"]);
    expect(orderByLink(items, [], (x) => x.id).map((x) => x.id)).toEqual(["a", "b", "c", "d"]);
  });

  test("placeLink moves an item before/after target while preserving hidden stored IDs", () => {
    expect(placeLink(["hidden", "a", "b", "c"], ["a", "b", "c"], "c", "a", "top")).toEqual(["hidden", "c", "a", "b"]);
    expect(placeLink(["a", "b", "c"], ["a", "b", "c"], "a", "b", "bottom")).toEqual(["b", "a", "c"]);
  });

  test("reorderAppsData reorders only iridium apps in place and reorders links", () => {
    const data: Apps = { apps: [HOST, PEER_A, BOT, PEER_B, PEER_C], logins: LOGINS, invites: [], links: [LINK_A, LINK_B, LINK_C], full: true };
    const next = reorderAppsData(data, ["node_c", "node_a", "node_b"]);
    expect(next.apps.map((a) => a.id)).toEqual(["host", "node_c", "bot:b1", "node_a", "node_b"]);
    expect(next.links?.map((l) => l.app)).toEqual(["node_c", "node_a", "node_b"]);
  });

  test("saveLinkOrder updates caches optimistically and rolls back on failure", async () => {
    const settings: Settings = { idleReap: "30m", modes: {}, lang: "zh", beta: false, apply: false, sync: [], linkOrder: ["node_a", "node_b"], linkDirect: { on: false, nets: [] } };
    const apps: Apps = { apps: [HOST, PEER_A, PEER_B], logins: LOGINS, invites: [], links: [LINK_A, LINK_B], full: true };
    queryClient.setQueryData(["settings"], settings);
    queryClient.setQueryData(["apps"], apps);
    vi.spyOn(api, "putSettings").mockRejectedValueOnce(new Error("boom"));

    await saveLinkOrder(queryClient, ["node_b", "node_a"]);
    expect(queryClient.getQueryData<Settings>(["settings"])?.linkOrder).toEqual(["node_a", "node_b"]);
    expect(queryClient.getQueryData<Apps>(["apps"])?.links?.map((l) => l.app)).toEqual(["node_a", "node_b"]);
  });
});

describe("SettingsWindow with Link drag-to-reorder", () => {
  test("syncs Link order across Link, Members, and Roles sections on drag", async () => {
    const settings: Settings = { idleReap: "30m", modes: {}, lang: "zh", beta: false, apply: false, sync: [], linkOrder: ["node_c", "node_a", "node_b"], linkDirect: { on: false, nets: [] } };
    const apps: Apps = { apps: [HOST, PEER_A, PEER_B, PEER_C], logins: LOGINS, invites: [], links: [LINK_A, LINK_B, LINK_C], full: true };
    queryClient.setQueryData(["me"], ME);
    queryClient.setQueryData(["settings"], settings);
    queryClient.setQueryData(["apps"], apps);
    queryClient.setQueryData(["agents"], []);

    const putSpy = vi.spyOn(api, "putSettings").mockImplementation(async (patch) => ({ ...settings, linkOrder: patch.linkOrder ?? [] }));
    vi.spyOn(api, "apps").mockImplementation(async () => queryClient.getQueryData<Apps>(["apps"]) ?? apps);

    const host = await draw(
      <Dialog.Root open>
        <SettingsWindow tab="links" theme="auto" setTheme={() => {}} />
      </Dialog.Root>,
    );

    const labels = (sel: string) => [...host.querySelectorAll<HTMLElement>(sel)].map((el) => el.getAttribute("aria-label"));
    const names = (sel: string) => [...host.querySelectorAll<HTMLElement>(sel)].map((el) => /Alpha|Beta|Gamma/.exec(el.textContent!)?.[0]);
    expect(labels('section[aria-label="Link"] [data-flip^="settings:k:"]')).toEqual(["Gamma", "Alpha", "Beta"]);

    // Drag Beta above Gamma on the single-page Link list.
    const betaRow = host.querySelector<HTMLElement>('section[aria-label="Link"] [data-flip="settings:k:lk_b"]')!;
    const gammaRow = host.querySelector<HTMLElement>('section[aria-label="Link"] [data-flip="settings:k:lk_c"]')!;
    vi.spyOn(gammaRow, "getBoundingClientRect").mockReturnValue({ top: 100, bottom: 130, height: 30, left: 0, right: 200, width: 200, x: 0, y: 100, toJSON() {} });

    const dt = { effectAllowed: "move", dropEffect: "move", setData() {} };
    await act(async () => {
      const start = new Event("dragstart", { bubbles: true, cancelable: true });
      Object.defineProperty(start, "dataTransfer", { value: dt });
      betaRow.dispatchEvent(start);
    });
    await act(async () => {
      const over = new MouseEvent("dragover", { bubbles: true, cancelable: true, clientY: 105 });
      Object.defineProperty(over, "dataTransfer", { value: dt });
      gammaRow.dispatchEvent(over);
    });
    await act(async () => {
      const drop = new Event("drop", { bubbles: true, cancelable: true });
      Object.defineProperty(drop, "dataTransfer", { value: dt });
      gammaRow.dispatchEvent(drop);
    });

    expect(putSpy).toHaveBeenCalledWith({ linkOrder: ["node_b", "node_c", "node_a"] });
    expect(labels('section[aria-label="Link"] [data-flip^="settings:k:"]')).toEqual(["Beta", "Gamma", "Alpha"]);

    // Switch to Members and Roles overview pages and confirm the same peer order applies there too.
    await act(async () => host.querySelector<HTMLElement>('[data-flip="settings:members"]')!.click());
    expect(names('[data-flip^="item:m:lk_"]')).toEqual(["Beta", "Gamma", "Alpha"]);
    await act(async () => host.querySelector<HTMLElement>('[data-flip="settings:roles"]')!.click());
    expect(names('[data-flip^="item:r:node_"]')).toEqual(["Beta", "Gamma", "Alpha"]);
  });
});

describe("RemoveAsk single-channel archive enforcement", () => {
  function Harness({ channel, member, ownership }: { channel: string; member: string; ownership: import("../src/api/types.gen").Ownership }) {
    const anchor = useRef<HTMLButtonElement>(null);
    return (
      <>
        <button ref={anchor} type="button">anchor</button>
        <RemoveAsk channel={channel} a={{ session: "ag1", member, agent: "claude", nick: "Mika", name: "", status: "idle", on: [], ownership }} anchor={anchor} open onOpenChange={() => {}} />
      </>
    );
  }

  test("hides 仅移出 when server says mustArchive (including archived other channels)", async () => {
    const list: Session[] = [
      { id: "ch1", agent: "claude", status: "idle", channel: true, cwd: "/w", createdAt: 1, updatedAt: 2 } as Session,
      { id: "ag1", agent: "claude", status: "idle", cwd: "/w", createdAt: 1, updatedAt: 2, in: ["ch1"] } as Session,
      { id: "kid1", agent: "claude", status: "idle", cwd: "/w", createdAt: 1, updatedAt: 2, launcher: "ag1" } as Session,
    ];
    setCarried("list", list);
    await draw(<Harness channel="ch1" member="home/agent:ag1" ownership={{ forChannel: true, home: "home/ch1", canArchive: true, mustArchive: true, runsIn: [{ channel: "peer/ch2", name: "PeerTwo", archived: true }] }} />);
    const buttons = [...document.querySelectorAll<HTMLButtonElement>('[role="alertdialog"] button')].map((b) => b.textContent?.trim());
    expect(buttons).toContain(t("channel.removeArchive"));
    expect(buttons).not.toContain(t("channel.removeOnly"));
    const text = document.querySelector('[role="alertdialog"]')?.textContent ?? "";
    expect(text).toContain("PeerTwo");
    expect(text).toContain(t("channel.removeArchiveHungSuffix", { n: 1 }));
  });

  test("keeps 仅移出 when channel-owned agent is also in another unarchived channel", async () => {
    const list: Session[] = [
      { id: "ch1", agent: "claude", status: "idle", channel: true, cwd: "/w", createdAt: 1, updatedAt: 2 } as Session,
      { id: "ch2", agent: "claude", status: "idle", channel: true, cwd: "/w", createdAt: 1, updatedAt: 2 } as Session,
      { id: "ag1", agent: "claude", status: "idle", cwd: "/w", createdAt: 1, updatedAt: 2, in: ["ch1", "ch2"] } as Session,
    ];
    setCarried("list", list);
    await draw(<Harness channel="ch1" member="home/agent:ag1" ownership={{ forChannel: true, home: "home/ch1", canArchive: true, mustArchive: false, runsIn: [{ channel: "home/ch2", name: "Two", archived: false }] }} />);
    const buttons = [...document.querySelectorAll<HTMLButtonElement>('[role="alertdialog"] button')].map((b) => b.textContent?.trim());
    expect(buttons).toContain(t("channel.removeArchive"));
    expect(buttons).toContain(t("channel.removeOnly"));
  });
});
