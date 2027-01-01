// Cross-node member rights in one person card, standby classification, and Link same-machine dedup (kumo #14, #55, #114).
import { Dialog } from "@base-ui/react/dialog";
import { Tooltip } from "@base-ui/react/tooltip";
import { QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { api, apiAt, clientAt, queryClient } from "../src/api/client";
import type { App, Apps, Login, Me, ServerLink } from "../src/api/types.gen";
import { setLang, t } from "../src/i18n";
import { isStandbyComputer } from "../src/machines";
import { NewInvite, SettingsWindow } from "../src/manage";
import { PeerMemberRights } from "../src/peermembers";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const HERE = "mtpequv7ss2tfzzv";
const PEER = "bezws27lqpb3rnkp";
const PEER2 = "aaaaaaaaaaaaaaaa";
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
const PEER_ONLINE_2: App = {
  id: PEER2,
  name: "Winsov8",
  type: "iridium",
  online: true,
  usedToday: 0,
  linkGrant: { admin: true, bash: true },
  received: { on: true, users: [], offered: ["claude"], all: false, groups: [] },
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
  clientAt(PEER2).clear();
  queryClient.setDefaultOptions({ queries: { staleTime: Infinity, retry: false } });
  clientAt(PEER).setDefaultOptions({ queries: { staleTime: Infinity, retry: false } });
  clientAt(PEER2).setDefaultOptions({ queries: { staleTime: Infinity, retry: false } });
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

describe("isStandbyComputer", () => {
  const basePC = (patch: Partial<NonNullable<App["computer"]>>, appPatch: Partial<App> = {}): App => ({
    id: "pc1",
    name: "Mac",
    type: "computer",
    online: true,
    usedToday: 0,
    computer: { os: "darwin", arch: "arm64", home: "/Users/kumo", sep: "/", agents: [], seenAt: 1, shell: false, cu: false, grant: true, program: "iridium 0.3", ...patch },
    ...appPatch,
  });

  test("only 0-privilege no-fs desktop connections qualify as standby, never file-sharing or script PCs", () => {
    // True 0-privilege standby: no shell, no CU, empty no-fs sentinel root.
    expect(isStandbyComputer(basePC({ roots: ["/Users/kumo/.local/state/iridium/k/no-fs"] }))).toBe(true);
    expect(isStandbyComputer(basePC({ roots: ["C:\\Users\\kumo\\iridium\\k\\no-fs"] }))).toBe(true);
    // Shell off but sharing all folders (empty roots) or specific folders -> NOT standby.
    expect(isStandbyComputer(basePC({ roots: undefined }))).toBe(false);
    expect(isStandbyComputer(basePC({ roots: [] }))).toBe(false);
    expect(isStandbyComputer(basePC({ roots: ["/Users/kumo/work"] }))).toBe(false);
    // Shell on, CU on, Lite Script, offline, or linked node -> NOT standby.
    expect(isStandbyComputer(basePC({ shell: true, roots: ["/x/no-fs"] }))).toBe(false);
    expect(isStandbyComputer(basePC({ cu: true, roots: ["/x/no-fs"] }))).toBe(false);
    expect(isStandbyComputer(basePC({ program: "ir-script 1", roots: ["/x/no-fs"] }))).toBe(false);
    expect(isStandbyComputer(basePC({ roots: ["/x/no-fs"] }, { online: false }))).toBe(false);
    expect(isStandbyComputer(basePC({ roots: ["/x/no-fs"] }, { node: PEER }))).toBe(false);
  });
});

describe("cross-node member rights & invites", () => {
  beforeEach(() => {
    queryClient.setQueryData(["apps"], {
      ownName: "Kumo-2",
      apps: [PEER_OFFLINE, PEER_ONLINE, PEER_ONLINE_2, PEER_NO_ADMIN],
      logins: [{ app: HERE, id: "alice", name: "alice", online: true, usedToday: 0 } as Login],
      invites: [],
      links: [],
    } as unknown as Apps);

    for (const [peerId, linkId] of [[PEER, "lk_here"], [PEER2, "lk_here2"]] as const) {
      const peerClient = clientAt(peerId);
      peerClient.setQueryData(["apps"], {
        ownName: peerId === PEER ? "StarFX" : "Winsov8",
        apps: [],
        logins: [],
        invites: [],
        links: [{ id: linkId, on: true, name: "Kumo-2", url: "https://kumo.example", app: HERE, connected: true, offered: ["agy", "claude"] }],
      });
      peerClient.setQueryData(["agents"], [{ agent: "agy", name: "Antigravity" }, { agent: "claude", name: "Claude" }]);
      peerClient.setQueryData(["guilds"], { guilds: [{ id: 10, name: "fxproj", path: "/srv/fxproj" }] });
      peerClient.setQueryData(["machineAccess", `link:${linkId}`], {
        master: `${peerId}/fx`,
        users: [{ who: `${HERE}/*`, admin: false, bash: false, all: false, guilds: [], harness: peerId === PEER ? ["claude"] : [] }],
      });
    }
  });

  test("PeerMemberRights orders online peers before offline, shows all without truncation, saves without stale flash, hides non-admin peers, and supports cancelling/dismissing queued peer grants", async () => {
    const setAccess = vi.spyOn(apiAt(PEER), "setAccess").mockResolvedValue({ who: `${HERE}/alice`, admin: false, bash: false, harness: ["claude", "agy"] });
    const cancelGrant = vi.spyOn(api, "cancelPeerGrant").mockResolvedValue({ ok: true });
    const appsPayload = {
      ownName: "Kumo-2",
      apps: [PEER_OFFLINE, PEER_ONLINE, PEER_ONLINE_2, PEER_NO_ADMIN],
      logins: [{ app: HERE, id: "alice", name: "alice", online: true, usedToday: 0 } as Login],
      invites: [],
      links: [],
      pendingPeerGrants: [
        { who: `${HERE}/alice`, node: OFFLINE_PEER, grant: { node: OFFLINE_PEER, admin: true, harness: ["claude", "codex"] }, state: "pending", createdAt: 1 },
        { who: `${HERE}/alice`, node: NO_ADMIN_PEER, grant: { node: NO_ADMIN_PEER, harness: ["agy"] }, state: "failed", error: "no_admin", createdAt: 2 },
      ],
    } as unknown as Apps;
    queryClient.setQueryData(["apps"], appsPayload);
    vi.spyOn(api, "apps").mockResolvedValue(appsPayload);
    const el = await draw(<PeerMemberRights who={`${HERE}/alice`} />);
    await flush();

    // Online manageable peers first, offline peer next, and orphaned failed peer (even without admin) still visible.
    const renderedIds = [...el.querySelectorAll<HTMLElement>("[data-peer-rights]")].map((n) => n.dataset.peerRights);
    expect(renderedIds).toEqual([PEER, PEER2, OFFLINE_PEER, NO_ADMIN_PEER]);

    // Pending banner on offline peer shows the queued grant summary and is cancellable.
    const pendingBanner = el.querySelector<HTMLElement>(`[data-pending-peer-grant="${OFFLINE_PEER}"][data-pending-state="pending"]`)!;
    expect(pendingBanner.textContent).toContain("Claude");
    expect(pendingBanner.textContent).toContain("Codex");
    await click(pendingBanner.querySelector("button"));
    expect(cancelGrant).toHaveBeenCalledWith(OFFLINE_PEER, "alice");

    // Failed banner on a peer where caller lost admin is still shown with localized reason and dismissible.
    const failedBanner = el.querySelector<HTMLElement>(`[data-pending-peer-grant="${NO_ADMIN_PEER}"][data-pending-state="failed"]`)!;
    expect(failedBanner.textContent).toContain(t("members.peerSyncErr.no_admin"));
    expect(failedBanner.textContent).toContain("Antigravity");
    await click(failedBanner.querySelector("button"));
    expect(cancelGrant).toHaveBeenCalledWith(NO_ADMIN_PEER, "alice");

    const onlineBlock = el.querySelector<HTMLElement>(`[data-peer-rights="${PEER}"]`)!;
    const agyBtn = [...onlineBlock.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.includes("Antigravity"))!;
    await click(agyBtn);
    await flush();

    expect(setAccess).toHaveBeenCalledWith("link:lk_here", `${HERE}/alice`, {
      admin: false,
      bash: false,
      all: false,
      guilds: [],
      harness: ["claude", "agy"],
    });
    // Cache updated immediately so chip remains checked without flashing back to empty.
    expect(agyBtn.getAttribute("aria-checked")).toBe("true");
  });

  test("NewInvite starts from peer default access (never drops default Harness when adding a group) and resets back to default", async () => {
    const invite = vi.spyOn(api, "invite").mockResolvedValue({ id: "i1", url: "https://kumo.example/_ir/join#t", expiresAt: 1 });
    const el = await draw(<NewInvite done={() => {}} />);
    await flush();

    const localClaude = [...el.querySelectorAll<HTMLButtonElement>('[role="group"][aria-label="Harness"] button')].find((b) => b.textContent?.trim() === "Claude");
    await click(localClaude);

    // PEER default already includes Claude; checking a group preserves Claude instead of wiping it out.
    const peerBlock = el.querySelector<HTMLElement>(`[data-invite-peer="${PEER}"]`)!;
    const peerClaude = [...peerBlock.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === "Claude")!;
    expect(peerClaude.getAttribute("aria-checked")).toBe("true");

    const peerGroup = [...peerBlock.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.includes("fxproj"))!;
    await click(peerGroup);

    const createBtn = [...el.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === t("manage.makeLink"));
    await click(createBtn);
    expect(invite).toHaveBeenCalledWith("", {
      admin: false,
      all: false,
      guilds: [],
      harness: ["claude"],
      peers: [{ node: PEER, admin: false, bash: false, all: false, guilds: [10], harness: ["claude"] }],
    });
  });
});

describe("unified Link page deduplication", () => {
  test("multiple computers on the same linked machine all appear inside that single Link card, never dropped or duplicated", async () => {
    const linkedPC1: App = {
      id: "pc_same_1",
      name: "StarFX-PC-1",
      type: "computer",
      online: true,
      node: PEER,
      usedToday: 0,
      owner: { id: "kumo", name: "kumo" },
      computer: { os: "darwin", arch: "arm64", home: "/Users/kumo", sep: "/", agents: [], seenAt: 1, shell: true, grant: true, program: "iridium 0.3" },
    };
    const linkedPC2: App = {
      id: "pc_same_2",
      name: "StarFX-PC-2",
      type: "computer",
      online: true,
      node: PEER,
      usedToday: 0,
      owner: { id: "alice", name: "alice" },
      computer: { os: "darwin", arch: "arm64", home: "/Users/alice", sep: "/", agents: [], seenAt: 1, shell: true, grant: true, program: "iridium 0.3" },
    };
    const standalonePC: App = {
      id: "pc_only",
      name: "LinuxBox",
      type: "computer",
      online: true,
      usedToday: 0,
      owner: { id: "kumo", name: "kumo" },
      computer: { os: "linux", arch: "amd64", home: "/home/kumo", sep: "/", agents: [], seenAt: 1, shell: true, grant: true, program: "ir-script 1" },
    };
    const srvLink: ServerLink = { on: true, id: "lk1", name: "StarFX", url: "https://fx.example", app: PEER, connected: true, offered: [] };

    queryClient.setQueryData(["apps"], {
      ownName: "Kumo-2",
      apps: [linkedPC1, linkedPC2, standalonePC, PEER_ONLINE],
      logins: [{ app: HERE, id: "kumo", name: "kumo", online: true, usedToday: 0 } as Login],
      invites: [],
      links: [srvLink],
    } as unknown as Apps);

    const el = await draw(
      <Dialog.Root open>
        <SettingsWindow tab="links" theme="auto" setTheme={() => {}} />
      </Dialog.Root>,
    );
    await flush();

    // Standalone computer is listed in the computers section; neither linked PC is duplicated there.
    expect(el.querySelector('[data-flip="item:computer:pc_only"]')).not.toBeNull();
    expect(el.querySelector('[data-flip="item:computer:pc_same_1"]')).toBeNull();
    expect(el.querySelector('[data-flip="item:computer:pc_same_2"]')).toBeNull();

    // Unfolding the StarFX Link card reveals BOTH attached computer rows, and clicking opens ComputerDetail.
    const starCard = el.querySelector<HTMLElement>('section[aria-label="Link"] [aria-label="StarFX"]')!;
    await click(starCard.querySelector('[role="button"]'));
    expect(starCard.querySelector('[data-flip="item:computer:pc_same_1"]')).not.toBeNull();
    expect(starCard.querySelector('[data-flip="item:computer:pc_same_2"]')).not.toBeNull();
    await click(starCard.querySelector('[data-flip="item:computer:pc_same_2"]'));
    expect(el.textContent).toContain("StarFX-PC-2");
  });
});
