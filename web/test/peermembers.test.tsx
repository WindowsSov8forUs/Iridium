// Cross-node member rights in one person card, invite peer grants, and unified Link page (kumo #14, #55, #114).
import { Dialog } from "@base-ui/react/dialog";
import { Tooltip } from "@base-ui/react/tooltip";
import { QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { api, apiAt, clientAt, queryClient } from "../src/api/client";
import type { App, Apps, Login, Me, Phone, ServerLink } from "../src/api/types.gen";
import { setLang, t } from "../src/i18n";
import { NewInvite, SettingsWindow } from "../src/manage";
import { PeerMemberRights } from "../src/peermembers";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const HERE = "mtpequv7ss2tfzzv";
const PEER = "bezws27lqpb3rnkp";
const OFFLINE_PEER = "qcucng4ctbuimkpy";
const NO_ADMIN_PEER = "zzzzzzzzzzzzzzzz";

const ME: Me = {
  id: `${HERE}/kumo`,
  name: "kumo",
  app: HERE,
  node: HERE,
  login: "kumo",
  web: true,
  master: true,
  admin: true,
  bash: true,
  all: true,
  public: true,
  usedToday: 0,
};

const PEER_ONLINE: App = {
  id: PEER,
  name: "StarFX",
  type: "iridium",
  online: true,
  usedToday: 0,
  linkGrant: { admin: true, bash: true },
  received: { on: true, users: [], offered: ["claude", "agy"], all: false, groups: [] },
};
const PEER_OFFLINE: App = {
  id: OFFLINE_PEER,
  name: "OfflinePeer",
  type: "iridium",
  online: false,
  usedToday: 0,
  linkGrant: { admin: true, bash: true },
};
const PEER_NO_ADMIN: App = {
  id: NO_ADMIN_PEER,
  name: "ReadOnlyPeer",
  type: "iridium",
  online: true,
  usedToday: 0,
  linkGrant: { admin: false, bash: true },
};

const roots: ReturnType<typeof createRoot>[] = [];
async function draw(node: ReactNode) {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  roots.push(root);
  await act(async () =>
    root.render(
      <QueryClientProvider client={queryClient}>
        <Tooltip.Provider>{node}</Tooltip.Provider>
      </QueryClientProvider>,
    ),
  );
  return host;
}
const click = (el: Element | null | undefined) => act(async () => (el as HTMLElement).click());
const flush = () => act(async () => void (await new Promise((r) => setTimeout(r, 0))));

beforeEach(() => {
  setLang("zh");
  localStorage.clear();
  queryClient.clear();
  clientAt(PEER).clear();
  queryClient.setDefaultOptions({ queries: { staleTime: Infinity, retry: false } });
  clientAt(PEER).setDefaultOptions({ queries: { staleTime: Infinity, retry: false } });
  queryClient.setQueryData(["me"], ME);
  queryClient.setQueryData(["settings"], { linkOrder: [] });
  queryClient.setQueryData(["agents"], [{ agent: "claude", name: "Claude" }, { agent: "agy", name: "Antigravity" }]);
  queryClient.setQueryData(["workspaces"], [{ id: 1, name: "proj", path: "/srv/proj" }]);
  queryClient.setQueryData(["phones"], { phones: [] });
  queryClient.setQueryData(["joincode"], { code: "ABCD", expiresAt: Date.now() + 600_000 });
  vi.stubGlobal("matchMedia", (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} }));
  vi.stubGlobal("fetch", async () => new Response("{}", { status: 404, headers: { "content-type": "application/json" } }));
});

afterEach(() => {
  for (const r of roots.splice(0)) act(() => r.unmount());
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  document.body.innerHTML = "";
});

describe("cross-node member rights & invites", () => {
  beforeEach(() => {
    queryClient.setQueryData(["apps"], {
      ownName: "Kumo-2",
      apps: [PEER_ONLINE, PEER_OFFLINE, PEER_NO_ADMIN],
      logins: [{ app: HERE, id: "alice", name: "alice", online: true, usedToday: 0 } as Login],
      invites: [],
      links: [],
    } as unknown as Apps);

    const peerClient = clientAt(PEER);
    peerClient.setQueryData(["apps"], {
      ownName: "StarFX",
      apps: [],
      logins: [],
      invites: [],
      links: [{ id: "lk_here", on: true, name: "Kumo-2", url: "https://kumo.example", app: HERE, connected: true, offered: ["agy"] }],
    });
    peerClient.setQueryData(["agents"], [{ agent: "agy", name: "Antigravity" }, { agent: "claude", name: "Claude" }]);
    peerClient.setQueryData(["guilds"], { guilds: [] });
    peerClient.setQueryData(["machineAccess", "link:lk_here"], {
      master: `${PEER}/fx`,
      users: [{ who: `${HERE}/*`, admin: false, bash: false, all: false, guilds: [], harness: [] }],
    });
  });

  test("PeerMemberRights edits online peer via apiAt, shows offline peer read-only, hides non-admin peer", async () => {
    const setAccess = vi.spyOn(apiAt(PEER), "setAccess").mockResolvedValue({ who: `${HERE}/alice`, admin: false, bash: false });
    const el = await draw(<PeerMemberRights who={`${HERE}/alice`} />);
    await flush();

    // Online manageable peer rendered; offline peer read-only; non-admin peer hidden.
    const onlineBlock = el.querySelector<HTMLElement>(`[data-peer-rights="${PEER}"]`)!;
    expect(onlineBlock).toBeTruthy();
    expect(el.querySelector(`[data-peer-rights="${OFFLINE_PEER}"]`)?.textContent).toContain(t("server.offline"));
    expect(el.querySelector(`[data-peer-rights="${NO_ADMIN_PEER}"]`)).toBeNull();

    const agyBtn = [...onlineBlock.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.includes("Antigravity"));
    expect(agyBtn).toBeTruthy();
    await click(agyBtn);
    expect(setAccess).toHaveBeenCalledWith("link:lk_here", `${HERE}/alice`, {
      admin: false,
      bash: false,
      all: false,
      guilds: [],
      harness: ["agy"],
    });
  });

  test("NewInvite sends selected peer grants in peers payload", async () => {
    const invite = vi.spyOn(api, "invite").mockResolvedValue({ id: "i1", url: "https://kumo.example/_ir/join#t", expiresAt: 1 });
    const el = await draw(<NewInvite done={() => {}} />);
    await flush();

    const localClaude = [...el.querySelectorAll<HTMLButtonElement>('[role="group"][aria-label="Harness"] button')].find((b) => b.textContent?.trim() === "Claude");
    await click(localClaude);

    const peerBlock = el.querySelector<HTMLElement>(`[data-invite-peer="${PEER}"]`)!;
    expect(peerBlock).toBeTruthy();
    const peerAgy = [...peerBlock.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.includes("Antigravity"));
    await click(peerAgy);

    const createBtn = [...el.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === t("manage.makeLink"));
    await click(createBtn);
    expect(invite).toHaveBeenCalledWith("", {
      admin: false,
      all: false,
      guilds: [],
      harness: ["claude"],
      peers: [{ node: PEER, admin: false, bash: false, all: false, guilds: [], harness: ["agy"] }],
    });
  });
});

describe("unified Link page, corner badges & 4-tab New Link", () => {
  test("renders computers (script & standby badges), IPO phones, server Links, and 4-tab New Link", async () => {
    const scriptPC: App = {
      id: "pc_script",
      name: "LinuxBox",
      type: "computer",
      online: true,
      usedToday: 0,
      owner: { id: "kumo", name: "kumo" },
      computer: { os: "linux", arch: "amd64", home: "/home/kumo", sep: "/", agents: [], seenAt: 1, shell: true, grant: true, program: "ir-script 1" },
    };
    const standbyPC: App = {
      id: "pc_standby",
      name: "MacStandby",
      type: "computer",
      online: true,
      usedToday: 0,
      owner: { id: "kumo", name: "kumo" },
      computer: { os: "darwin", arch: "arm64", home: "/Users/kumo", sep: "/", agents: [], seenAt: 1, shell: false, cu: false, grant: true, program: "iridium 0.3" },
    };
    const srvLink: ServerLink = { on: true, id: "lk1", name: "StarFX", url: "https://fx.example", app: PEER, connected: true, offered: [] };
    const phone: Phone = { id: "ph1", name: "Pixel", machine: "pc_script", machineName: "LinuxBox", model: "Pixel 9", serial: "s1", status: "online" } as Phone;

    queryClient.setQueryData(["apps"], {
      ownName: "Kumo-2",
      apps: [scriptPC, standbyPC, PEER_ONLINE],
      logins: [{ app: HERE, id: "kumo", name: "kumo", online: true, usedToday: 0 } as Login],
      invites: [],
      links: [srvLink],
    } as unknown as Apps);
    queryClient.setQueryData(["phones"], { phones: [phone] });

    const el = await draw(
      <Dialog.Root open>
        <SettingsWindow tab="links" theme="auto" setTheme={() => {}} />
      </Dialog.Root>,
    );
    await flush();

    expect(el.querySelector('[data-flip="item:computer:pc_script"] [data-badge="script"]')).not.toBeNull();
    expect(el.querySelector('[data-flip="item:computer:pc_standby"] [data-badge="standby"]')).not.toBeNull();
    expect(el.textContent).toContain("Pixel");
    expect(el.textContent).toContain("StarFX");

    // Bottom AddItemRow opens 4-tab New Link page.
    await click(el.querySelector('[data-flip="item:link-add"]'));
    await flush();
    const tabs = [...el.querySelectorAll('[role="tab"]')].map((x) => x.textContent?.trim());
    expect(tabs).toEqual([t("link.tab.server"), t("link.tab.desktop"), t("link.tab.script"), t("link.tab.phone")]);
  });
});
