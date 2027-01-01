// The settings: a phone's list of pages and its way back, the Links with who may use what, a new
// Link, the members, the computers, the Bots and scripts.
import { Dialog } from "@base-ui/react/dialog";
import { Tooltip } from "@base-ui/react/tooltip";
import { QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { api, queryClient } from "../src/api/client";
import type { App, Login, Me, ServerLink } from "../src/api/types.gen";
import { setLang, t } from "../src/i18n";
import { accessQ, linkAccessQ, membersAhead, peerLoginsQ } from "../src/machineroster";
import { SettingsWindow } from "../src/manage";
import { setCarried } from "../src/store";
import { PHONE } from "../src/ui";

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
const MAC: App = {
  id: "mac",
  name: "kumodeMac",
  type: "computer",
  online: true,
  owner: { id: "k1", name: "kumo" },
  computer: { id: "mac", name: "kumodeMac", os: "darwin", online: true, shell: true, agents: [], roots: [], only: false, home: "/Users/kumo", sep: "/", seenAt: 1 },
  usedToday: 0,
} as App;
const PEER: App = {
  id: "ir_starfx",
  name: "StarFX-GServ",
  type: "iridium",
  far: true,
  shares: ["claude"],
  online: true,
  version: "v0.3.0",
  usedToday: 0,
  received: {
    on: true,
    offered: ["claude", "codex"],
    all: false,
    groups: [10],
    folders: [{ id: 10, name: "Iridium 开发" }],
    users: [{ who: "home/k1", admin: false, bash: true }],
  },
} as App;
const OUT_LINK: ServerLink = {
  id: "lk1",
  name: "StarFX-GServ",
  url: "https://starfx.example",
  app: "ir_starfx",
  on: true,
  connected: true,
  offered: [{ login: "claude", agent: "claude", state: "ok" }],
};
const LOGINS: Login[] = [
  { id: "k1", name: "kumo", app: "home", web: true, online: true, master: true, admin: true, bash: true, approvedAt: 1, createdAt: 1, lastSeenAt: 1, usedToday: 0 } as Login,
  { id: "alice", name: "Alice", app: "ir_starfx", online: true, approvedAt: 1, createdAt: 1, lastSeenAt: 1, usedToday: 0 } as Login,
];

const roots: ReturnType<typeof createRoot>[] = [];
async function draw(node: ReactNode): Promise<HTMLDivElement> {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  roots.push(root);
  await act(async () =>
    root.render(
      <QueryClientProvider client={queryClient}>
        <Tooltip.Provider>
          <Dialog.Root open>{node}</Dialog.Root>
        </Tooltip.Provider>
      </QueryClientProvider>,
    ),
  );
  return host;
}

const flush = () => act(async () => void (await new Promise((r) => setTimeout(r, 0))));
const click = async (el: Element | null | undefined) => {
  expect(el).toBeTruthy();
  await act(async () => (el as HTMLElement).click());
  await flush();
};

beforeEach(() => {
  setLang("zh");
  queryClient.clear();
  queryClient.setQueryData(["me"], ME);
  queryClient.setQueryData(["update"], { source: "github", version: "0.3.0" });
  queryClient.setQueryData(["public"], {});
  queryClient.setQueryData(["secrets"], { secrets: [] });
  queryClient.setQueryData(["agents"], [{ agent: "claude", modes: [] }, { agent: "codex", modes: [] }]);
  queryClient.setQueryData(["workspaces"], [{ id: 1, name: "proj", path: "/w" }]);
  queryClient.setQueryData(["joincode"], { code: "ABCD", expiresAt: Date.now() + 600_000 });
  queryClient.setQueryData(["apps"], { apps: [HOST, MAC, PEER], logins: LOGINS, invites: [], links: [OUT_LINK] });
  queryClient.setQueryData(linkAccessQ(OUT_LINK.id).queryKey, { master: "", users: [] });
  vi.spyOn(api, "apps").mockResolvedValue({ apps: [HOST, MAC, PEER], logins: LOGINS, invites: [], links: [OUT_LINK] } as never);
  vi.spyOn(api, "access").mockResolvedValue({ master: "", users: [] });
  setCarried("guilds", { guilds: [{ id: 1, name: "proj", path: "/w" }], folders: [] });
  setCarried("list", [{ id: "c1", title: "Alpha", agent: "", cwd: "/w", status: "idle", hosted: false, live: false, updatedAt: 1, channel: true, workspace: 1 }] as never);
  vi.stubGlobal("fetch", async () => new Response("{}", { status: 404, headers: { "content-type": "application/json" } }));
});

afterEach(() => {
  for (const r of roots.splice(0)) act(() => r.unmount());
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});

describe("Settings v3 (S2)", () => {
  test("on a phone: the list of pages, a page of it, and back", async () => {
    vi.stubGlobal("matchMedia", (q: string) => ({
      matches: q === PHONE,
      media: q,
      onchange: null,
      addEventListener() {},
      removeEventListener() {},
      addListener() {},
      removeListener() {},
      dispatchEvent: () => false,
    }));
    const el = await draw(<SettingsWindow theme="auto" setTheme={() => {}} />);

    expect(el.querySelector(`button[aria-label="${t("nav.back")}"]`)).toBeNull();
    expect(el.querySelector('[data-flip="settings:links"]')).not.toBeNull();

    // Tap Link row -> flips to single-page LinksPage (cards default-collapsed) -> unfold StarFX-GServ.
    await click(el.querySelector<HTMLElement>('[data-flip="settings:links"]')!);
    const peerCard = el.querySelector<HTMLElement>('section[aria-label="Link"] [aria-label="StarFX-GServ"]')!;
    expect(el.textContent).not.toContain(OUT_LINK.url);
    await click(peerCard.querySelector<HTMLElement>('[role="button"]'));
    expect(el.textContent).toContain(OUT_LINK.url);
    const backBtn = () => el.querySelector<HTMLButtonElement>(`button[aria-label="${t("nav.back")}"]`)!;
    expect(backBtn()).not.toBeNull();

    // Back returns to overview list -> open 成员, 本机 unfolded as it opens (no second-level jump) -> back once to list.
    await click(backBtn());
    expect(el.querySelector(`button[aria-label="${t("nav.back")}"]`)).toBeNull();
    await click(el.querySelector<HTMLElement>('[data-flip="settings:members"]')!);
    expect(backBtn()).not.toBeNull();
    expect(el.querySelector('[data-member$="/k1"]')).not.toBeNull();
    await click(backBtn());
    expect(el.querySelector(`button[aria-label="${t("nav.back")}"]`)).toBeNull();
  });

  test("a Link both ways is one card, folded at first; its people's access is set one by one in Members, one's own account there on one's own page", async () => {
    const setAccess = vi.spyOn(api, "setAccess").mockImplementation(async (_m, who, g) => ({ who, admin: !!g.admin, bash: !!g.admin, ...g }));
    const el = await draw(<SettingsWindow tab="links" theme="auto" setTheme={() => {}} />);

    const linkSection = el.querySelector('section[aria-label="Link"]')!;
    const card = linkSection.querySelector<HTMLElement>('[aria-label="StarFX-GServ"]')!;
    expect(linkSection.querySelectorAll('[aria-label="StarFX-GServ"]')).toHaveLength(1);
    expect(linkSection.querySelector(`[aria-label="${t("link.dirBoth", { name: "StarFX-GServ" })}"]`)).not.toBeNull();
    expect(el.textContent).not.toContain(OUT_LINK.url);

    await click(card.querySelector<HTMLElement>('[role="button"]'));
    expect(el.textContent).toContain(OUT_LINK.url);
    expect(el.textContent).toContain(t("link.askAccess"));

    await click(el.querySelector<HTMLElement>('[data-flip="settings:members"]')!);
    await click(el.querySelector<HTMLElement>('[data-flip="item:m:lk1"] [role="button"]')!);
    const aliceCard = el.querySelector<HTMLElement>('[data-member="ir_starfx/alice"]')!;
    await click(aliceCard.querySelector<HTMLElement>('[role="button"]'));
    const everyGroup = [...aliceCard.querySelectorAll<HTMLButtonElement>(`[role="group"][aria-label="${t("members.groups")}"] button[role="checkbox"]`)][0]!;
    expect(everyGroup.textContent).toBe(t("members.all"));
    await click(everyGroup);
    expect(setAccess).toHaveBeenCalledWith("link:lk1", "ir_starfx/alice", expect.objectContaining({ all: true, guilds: [] }));

    // Account binding (我的账号) lives on the user's own kumo (me) personal page.
    await click(el.querySelector<HTMLElement>('[data-flip="settings:me"]')!);
    const mine = [...el.querySelectorAll<HTMLElement>('[role="button"][aria-expanded]')].find((b) => b.textContent?.includes(t("bind.unbound")))!;
    await click(mine);
    const bindKey = [...el.querySelectorAll("button")].find((b) => b.textContent === t("bind.start"))!;
    await act(async () => bindKey.click());
    await flush();
    const people = [...document.querySelectorAll('[role="menu"] [role="menuitem"]')];
    expect(people.length).toBeGreaterThan(0);
    await act(async () => (people[0] as HTMLElement).click());
    await flush();
    expect(document.body.textContent).toContain(t("bind.note"));
  });

  test("a new Link: one of three directions, Member given only as asked", async () => {
    const newLink = vi.spyOn(api, "newLink").mockResolvedValue({ ...OUT_LINK, id: "lk2", pairing: "pending" });
    const el = await draw(<SettingsWindow tab="links" theme="auto" setTheme={() => {}} />);

    const add = el.querySelector<HTMLElement>('[data-flip="item:link-add"]');
    expect(add).not.toBeNull();
    await click(add!);
    const way = (w: "use" | "share" | "both") => [...el.querySelectorAll<HTMLButtonElement>('button[role="radio"]')].find((b) => b.textContent === t(`link.way.${w}`))!;
    const grant = () => el.querySelector<HTMLElement>("[data-member-grant] [role=switch]");
    // Using the other, the default, gives nothing here: no Member to give.
    expect(way("use").getAttribute("aria-checked")).toBe("true");
    expect(grant()).toBeNull();

    const urlInput = el.querySelector<HTMLInputElement>(`input[aria-label="${t("manage.endpoint")}"]`)!;
    await act(async () => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(urlInput, "peer.example");
      urlInput.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await click(way("both"));
    expect(way("both").getAttribute("aria-checked")).toBe("true");
    expect(grant()?.getAttribute("aria-checked")).toBe("false");
    await click(grant()!);
    expect(el.querySelector(`[aria-label="${t("link.groups")}"]`)).toBeNull();

    const createBtn = [...el.querySelectorAll<HTMLButtonElement>("button[type='submit']")].find((b) => b.textContent?.trim() === t("manage.create"))!;
    await click(createBtn);
    expect(newLink).toHaveBeenCalledWith({
      v: 2,
      url: "https://peer.example",
      back: {},
      member: true,
    });
  });

  test("a member is removed by two presses of the key on its card", async () => {
    const revokeSpy = vi.spyOn(api, "revoke").mockResolvedValue({} as never);
    const guestLogin: Login = { id: "g1", name: "Sora", app: "home", web: true, online: false, approvedAt: 1, createdAt: 1, lastSeenAt: 1, usedToday: 0 } as Login;
    const guestPayload = { apps: [HOST, MAC, PEER], logins: [...LOGINS, guestLogin], invites: [], links: [OUT_LINK] };
    queryClient.setQueryData(["apps"], guestPayload);
    vi.spyOn(api, "apps").mockResolvedValue(guestPayload as never);
    const el = await draw(<SettingsWindow tab="members" theme="auto" setTheme={() => {}} />);
    const soraCard = el.querySelector<HTMLElement>('[data-member="home/g1"]')!;
    await click(soraCard.querySelector<HTMLElement>('[role="button"]'));
    const rmBtn = [...soraCard.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === t("apps.removeLogin"))!;
    await click(rmBtn);
    expect(revokeSpy).not.toHaveBeenCalled();
    await click(rmBtn);
    expect(revokeSpy).toHaveBeenCalledWith("g1");
  });

  test("a computer deleted by two presses, access asked for and offered back over a Link, a Link deleted, and whom a Bot and a script run as", async () => {
    const revokeSpy = vi.spyOn(api, "revoke").mockResolvedValue({} as never);
    const removeLink = vi.spyOn(api, "removeLink").mockResolvedValue({} as never);
    const askAccess = vi.spyOn(api, "askLinkAccess").mockResolvedValue({ peer: "ir_starfx", node: "StarFX-GServ", who: "home/k1", whoName: "kumo", at: 1 });
    const offerBack = vi.spyOn(api, "offerReverseLink").mockResolvedValue({ peer: "ir_in", node: "MacIn", who: "home/k1", whoName: "kumo", all: true, at: 1 });
    const inboundOnlyPeer: App = {
      id: "ir_in",
      name: "MacIn",
      type: "iridium",
      online: true,
      usedToday: 0,
      received: { on: true, offered: ["claude"], all: false, groups: [], folders: [], users: [] },
    } as App;
    const runningBot: App = {
      id: "bot:k",
      name: "koishi",
      type: "bot",
      online: true,
      owner: { id: "k1", name: "kumo" },
      runAs: { who: "home/k1", name: "kumo", channel: "general" },
      usedToday: 0,
    } as App;
    const richPayload = { apps: [HOST, MAC, PEER, inboundOnlyPeer, runningBot], logins: LOGINS, invites: [], links: [OUT_LINK] };
    queryClient.setQueryData(["apps"], richPayload);
    vi.spyOn(api, "apps").mockResolvedValue(richPayload as never);
    const actorsPayload = {
      bots: [],
      scripts: [{ who: "home/script:deploy", name: "deploy", channel: "ops", enabled: true, owner: { id: "home/k1", name: "kumo" }, runAs: { who: "home/k1", name: "kumo" } }],
      crons: [{ who: "home/script:cron:nightly", name: "nightly", channel: "ops", cron: "0 3 * * *", enabled: false }],
    };
    queryClient.setQueryData(["actors", ""], actorsPayload);
    vi.spyOn(api, "actors").mockResolvedValue(actorsPayload as never);

    const el = await draw(<SettingsWindow theme="auto" setTheme={() => {}} />);

    // 1. Delete personal computer in two immediate clicks (no ir-app program -> listed under Lite Bash page).
    await click(el.querySelector<HTMLElement>('[data-flip="settings:computers"]')!);
    await click(el.querySelector<HTMLElement>('[data-flip="item:computer:mac"]')!);
    const delBtn = [...el.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === t("apps.deleteComputer"))!;
    await click(delBtn);
    expect(revokeSpy).not.toHaveBeenCalled();
    await click(delBtn);
    expect(revokeSpy).toHaveBeenCalledWith("mac");

    // 2. LinksPage: 申请权限 on StarFX-GServ, 开放给对方 on inbound-only MacIn, and the Link deleted.
    await click(el.querySelector<HTMLElement>('[data-flip="settings:links"]')!);
    const starCard = el.querySelector<HTMLElement>('section[aria-label="Link"] [aria-label="StarFX-GServ"]')!;
    await click(starCard.querySelector<HTMLElement>('[role="button"]'));
    await click([...starCard.querySelectorAll("button")].find((b) => b.textContent?.trim() === t("link.askAccess")));
    await click([...starCard.querySelectorAll("button")].find((b) => b.textContent?.trim() === t("link.askAdmin")));
    await click([...starCard.querySelectorAll("button")].find((b) => b.textContent?.trim() === t("link.askSend")));
    expect(askAccess).toHaveBeenCalledWith("ir_starfx", { admin: true });

    const macInCard = el.querySelector<HTMLElement>('section[aria-label="Link"] [aria-label="MacIn"]')!;
    await click(macInCard.querySelector<HTMLElement>('[role="button"]'));
    await click([...macInCard.querySelectorAll("button")].find((b) => b.textContent?.trim() === t("link.offerBack")));
    expect(offerBack).toHaveBeenCalledWith("ir_in", {});

    const delLink = [...starCard.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === t("apps.delete"))!;
    await click(delLink);
    await click(delLink);
    expect(removeLink).toHaveBeenCalledWith("lk1");

    // 3. Bot page & Scripts page: who made each, and whom it runs as now.
    await click(el.querySelector<HTMLElement>('[data-flip="settings:bots"]')!);
    expect(el.textContent).toContain("koishi");
    expect(el.textContent).toContain(t("actors.creator", { name: "kumo" }));
    expect(el.querySelector('[data-run-holder="home/k1"]')).not.toBeNull();

    await click(el.querySelector<HTMLElement>('[data-flip="settings:scripts"]')!);
    expect(el.textContent).toContain("deploy");
    expect(el.textContent).toContain("#ops");
    expect(el.querySelector('[data-run-holder="home/k1"]')).not.toBeNull();
    expect(el.querySelector('[data-flip="item:actor:home/script:cron:nightly"]')!.textContent).toContain(t("actors.disabled"));
  });

  test("top-bar server perspective switcher is removed; top row opens local server directly", async () => {
    const node = "bezws27lqpb3rnkp";
    const peer = { ...PEER, id: node, linkGrant: { admin: true, bash: true } } as App;
    const here = { ownName: "Kumo-2", apps: [HOST, peer], logins: LOGINS, invites: [], links: [OUT_LINK] };
    queryClient.setQueryData(["apps"], here);
    vi.spyOn(api, "apps").mockResolvedValue(here as never);
    const el = await draw(<SettingsWindow fullPage theme="auto" setTheme={() => {}} />);
    const meRow = el.querySelector('[data-flip="settings:me"]');
    expect(meRow).toBeTruthy();
    expect(meRow?.textContent).not.toContain("Kumo-2");
    expect(meRow?.textContent).not.toContain("Admin");
    expect(el.querySelector("[data-server-pick]")).toBeNull();
    expect(el.querySelector('[data-flip="settings:ir"]')?.textContent).toContain("Kumo-2");
    await click(el.querySelector('[data-flip="settings:ir"]'));
    // Duplicate idleReap removed from IrPage (kept only in HarnessOverviewPage).
    expect(el.textContent).not.toContain(t("manage.idle"));
  });

  test("on a computer: each page opened from the list at its side, and the key back closes the settings", async () => {
    queryClient.setQueryData(["apps"], { ownName: "Kumo-2", apps: [HOST, MAC, PEER], logins: LOGINS, invites: [], links: [OUT_LINK] });
    vi.spyOn(api, "apps").mockResolvedValue({ ownName: "Kumo-2", apps: [HOST, MAC, PEER], logins: LOGINS, invites: [], links: [OUT_LINK] } as never);
    const onClose = vi.fn();
    const el = await draw(<SettingsWindow fullPage onClose={onClose} theme="auto" setTheme={() => {}} />);
    expect(el.querySelector('[data-flip="settings:ir"]')!.textContent).toContain("Kumo-2");

    // Roles shows default-collapsed node cards -> expands Local RoleBoard inline.
    await click(el.querySelector<HTMLElement>('[data-flip="settings:roles"]')!);
    expect(el.querySelector('[data-flip="item:r:local"]')).toBeTruthy();
    expect(el.querySelector('[data-flip="item:r:ir_starfx"]')).toBeTruthy();

    // Harness shows default-collapsed cards -> expands Claude inline.
    await click(el.querySelector<HTMLElement>('[data-flip="settings:harness"]')!);
    await click(el.querySelector<HTMLElement>('[data-flip="item:h:claude"] [role="button"]')!);
    expect(el.textContent).toContain("Claude");
    expect(el.textContent).toContain(t("harness.inMembers"));

    const guideBtn = el.querySelector<HTMLElement>('[data-flip="settings:guide"]');
    await click(guideBtn);
    expect(el.textContent).toContain(t("guide.secWhat"));

    await click(el.querySelector("[data-settings-return]"));
    expect(onClose).toHaveBeenCalled();
  });

  test("one's own page says which servers one is bound to", async () => {
    setCarried("binds", {
      binds: [{ here: "home/k1", there: "ir_starfx/alice", peer: "ir_starfx", peerName: "StarFX-GServ", state: "bound", name: "kumo", hereName: "kumo", thereName: "Alice" }],
    } as never);

    const el = await draw(<SettingsWindow theme="auto" setTheme={() => {}} />);
    expect(el.textContent).toContain(t("bind.boundTo", { names: "StarFX-GServ" }));
  });

  test("bound topology: indirect peer via intermediate node, unified group looks with instant head refresh, and live peer people fetch", async () => {
    const peerKumo: App = { id: "ir_kumo2", name: "Kumo-2", type: "iridium", online: true, usedToday: 0 };
    const peerFx: App = { id: "ir_starfx", name: "StarFX-GServ", type: "iridium", online: true, usedToday: 0 };
    const peerMac: App = { id: "ir_mac", name: "luomansideM", type: "iridium", online: true, usedToday: 0 };
    const appsPayload = {
      ownName: "Winsov8-2",
      apps: [HOST, peerKumo, peerFx, peerMac],
      logins: [{ ...LOGINS[0]!, name: "kumo", ownName: "kumo-neo", avatar: "/kumo2.png", ownAvatar: undefined }],
      invites: [],
      links: [
        { ...OUT_LINK, id: "lk_k", app: "ir_kumo2", name: "Kumo-2" },
        { ...OUT_LINK, id: "lk_fx", app: "ir_starfx", name: "StarFX-GServ" },
      ],
    };
    queryClient.setQueryData(["apps"], appsPayload);
    vi.spyOn(api, "apps").mockResolvedValue(appsPayload as never);
    queryClient.setQueryData(["me"], { ...ME, name: "kumo", ownName: "kumo-neo", avatar: "/kumo2.png" });
    setCarried("binds", {
      binds: [
        {
          here: "home/k1",
          there: "ir_kumo2/kumo",
          peer: "ir_kumo2",
          peerName: "Kumo-2",
          state: "bound",
          nameNode: "ir_kumo2",
          faceNode: "ir_kumo2",
          name: "kumo",
          avatar: "/kumo2.png",
          hereName: "kumo-neo",
          thereName: "kumo",
          thereAvatar: "/kumo2.png",
        },
        {
          here: "home/k1",
          there: "ir_starfx/kumo_fx",
          peer: "ir_starfx",
          peerName: "StarFX-GServ",
          state: "bound",
          via: "Kumo-2",
          nameNode: "ir_kumo2",
          faceNode: "ir_kumo2",
          name: "kumo",
          avatar: "/kumo2.png",
          hereName: "kumo-neo",
          thereName: "kumo-fx",
          thereAvatar: "/fx.png",
        },
      ],
    } as never);
    vi.spyOn(api, "nodeLogins").mockImplementation(async (node) =>
      node === "ir_mac" ? ([{ app: "ir_mac", id: "m1", name: "mac-kumo" }] as Login[]) : [],
    );
    const bindLooks = vi.spyOn(api, "bindLooks").mockResolvedValue({} as never);

    const el = await draw(<SettingsWindow theme="auto" setTheme={() => {}} />);

    // Head shows effective bound name ("kumo"), not stale local ownName ("kumo-neo").
    expect(el.textContent).toContain(t("bind.boundTo", { names: "Kumo-2 StarFX-GServ" }));
    expect(el.textContent).not.toContain("kumo-neo");

    // Unfold 我的账号: indirect peer shows "经 Kumo-2", unbound online peer fetches live logins for 绑定,
    // and only ONE unified pair of Name/Avatar switches is rendered across all bound peers.
    const fold = [...el.querySelectorAll<HTMLElement>('[role="button"][aria-expanded]')].find((b) =>
      b.textContent?.includes(t("bind.boundTo", { names: "Kumo-2 StarFX-GServ" })),
    )!;
    await click(fold);
    await flush();

    expect(el.textContent).toContain(t("bind.via", { node: "Kumo-2" }));
    expect(el.querySelectorAll(`[role="radiogroup"][aria-label="${t("bind.name")}"]`).length).toBe(1);
    expect(el.querySelectorAll(`[role="radiogroup"][aria-label="${t("bind.face")}"]`).length).toBe(1);
    expect([...el.querySelectorAll("button")].some((b) => b.textContent === t("bind.start"))).toBe(true);

    // Switching name source to StarFX-GServ updates header and card optimistically in 0ms.
    const fxNameRadio = el.querySelector<HTMLElement>(`[role="radiogroup"][aria-label="${t("bind.name")}"] [role="radio"][aria-label="StarFX-GServ"]`)!;
    await click(fxNameRadio);
    expect(bindLooks).toHaveBeenCalledWith({ nameNode: "ir_starfx" });
    expect(el.textContent).toContain("kumo-fx");
  });

  test("the networks a direct way may go by: how many, and which once unfolded; a direct Link says so", async () => {
    const directLink: ServerLink = { ...OUT_LINK, path: "direct", latency: 3, via: { addr: "192.168.50.12", if: "en0" } };
    const appsPayload = { apps: [HOST, MAC, PEER], logins: LOGINS, invites: [], links: [directLink] };
    queryClient.setQueryData(["apps"], appsPayload);
    vi.spyOn(api, "apps").mockResolvedValue(appsPayload as never);
    queryClient.setQueryData(["settings"], {
      linkDirect: {
        on: true,
        anynet: false,
        nets: [{ gw: "192.168.50.1", name: "Kumo-Office-5G" }],
        current: [{ gw: "192.168.50.1", name: "Kumo-Office-5G", addrs: ["192.168.50.0/24"], if: "en0" }],
      },
    });

    const el = await draw(<SettingsWindow tab="links" theme="auto" setTheme={() => {}} />);

    const linkSection = el.querySelector('section[aria-label="Link"]')!;
    const lanToggle = el.querySelector<HTMLButtonElement>(`button[aria-label="${t("link.allowNet")}"]`)!;
    expect(lanToggle.getAttribute("aria-expanded")).toBe("false");
    expect(el.textContent).toContain(t("link.directAllowed", { n: 1 }));
    expect(el.textContent).not.toContain("192.168.50.0/24");

    await click(lanToggle);
    expect(el.textContent).toContain("Kumo-Office-5G");
    expect(el.textContent).toContain("192.168.50.0/24");

    const card = linkSection.querySelector<HTMLElement>('[aria-label="StarFX-GServ"]')!;
    await click(card.querySelector<HTMLElement>('[role="button"]'));
    expect(el.textContent).toContain(t("link.directMs", { ms: 3 }));
  });

  test("a Link's people in Members are those its server has now, this one's records among them once", async () => {
    const liveLogins = [
      { id: "alice", name: "Alice" },
      { id: "bob", name: "Bob" },
      { id: "carol", name: "Carol" },
    ];
    queryClient.setQueryData(peerLoginsQ("ir_starfx").queryKey, liveLogins);
    vi.spyOn(api, "nodeLogins").mockResolvedValue(liveLogins as Login[]);

    const el = await draw(<SettingsWindow tab="members" theme="auto" setTheme={() => {}} />);
    const card = el.querySelector<HTMLElement>('[data-flip="item:m:lk1"]')!;
    expect(card.textContent).toContain(t("manage.count", { n: 3 }));

    await click(card.querySelector<HTMLElement>('[role="button"]'));
    // 默认配置, then the three.
    expect([...card.querySelectorAll('[data-member^="ir_starfx/"]')].map((c) => c.getAttribute("data-member") === "ir_starfx/*")).toEqual([true, false, false, false]);
  });

  test("成员 opens with 本机 unfolded, whole as it opens; pressed, it folds; a Link's stay folded", async () => {
    await draw(<SettingsWindow tab="looks" theme="auto" setTheme={() => {}} fullPage />);
    act(() => document.querySelector<HTMLElement>('[data-flip="settings:members"]')!.click());
    const head = (key: string) => document.querySelector<HTMLElement>(`[data-flip="item:${key}"] [role="button"]`)!;
    expect(head("m:local").getAttribute("aria-expanded")).toBe("true");
    expect(document.querySelector('[data-flip="item:m:local"] [data-member="home/k1"]')).toBeTruthy();
    expect(document.querySelector("header h1")!.textContent).toBe(t("settings.members"));
    expect(head("m:lk1").getAttribute("aria-expanded")).toBe("false");
    await click(head("m:local"));
    expect(head("m:local").getAttribute("aria-expanded")).toBe("false");
  });

  test("成员 asked ahead: who may do what here and by each Link, and each Link's people, are in hand", async () => {
    vi.spyOn(api, "nodeLogins").mockResolvedValue([{ id: "alice", name: "Alice" }] as Login[]);
    queryClient.removeQueries({ queryKey: ["machineAccess"] });
    await act(async () => membersAhead(queryClient));
    for (const q of [accessQ("host"), linkAccessQ("lk1"), peerLoginsQ("ir_starfx")]) expect(queryClient.getQueryData(q.queryKey), String(q.queryKey)).toBeDefined();
  });
});
