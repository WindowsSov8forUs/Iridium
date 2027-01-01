// The sidebar's groups (kumo, 2026-12-01): one level, every group a row at the top, one whose
// folder is in another's too; the folders in a group by their paths, a/b under a. Plus the
// local-only recent (time-ordered, group-free, lazy-loaded) display mode, headerless recent
// favorites, clickable channel avatar cards, new-channel group picker, and dock/footer toggles
// (kumo, 2026-12-17).
import { Tooltip } from "@base-ui/react/tooltip";
import { QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { api, queryClient } from "../src/api/client";
import type { Session, Workspace } from "../src/api/types.gen";
import { t } from "../src/i18n";
import { MeKey } from "../src/me";
import { MobileDockBar } from "../src/mobiledock";
import { NewChannelPick, pickableGroups } from "../src/newchannel";
import { SIDEBAR_MODE_KEY, sidebarMode } from "../src/sidebarmode";
import { cycleSidebarView, setSidebarOverview, sidebarViewNow } from "../src/sidebarzoom";
import { HeadKeys, RECENT_STEP, Sidebar } from "../src/sidebar";
import { setCarried } from "../src/store";
import { buildTree, flat, flatRecent, recentList, type Folder, type WsNode } from "../src/tree";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const S = (id: string, cwd: string, workspace: number, more: Partial<Session> = {}): Session => ({ id, agent: "claude", cwd, status: "idle", hosted: true, live: true, updatedAt: 0, title: id, workspace, channel: !more.subagent, ...more });

/** A group as the tree draws it: its rows, a folder's folders in it. */
const shape = (w: WsNode): string => {
  const f = (x: Folder): string => `${x.name}${x.children.length ? `(${x.children.map(f).join(",")})` : ""}`;
  return `${w.name}{${w.rows.map((r) => (r.kind === "session" ? r.s.id : `[${f(r.f)}]`)).join(",")}}`;
};

describe("the groups", () => {
  const ws: Workspace[] = [
    { id: 1, name: "A", path: "/p/A" },
    { id: 2, name: "B", path: "/p/A/B" },
    { id: 3, name: "Y", path: "/p/A/x/y" },
    { id: 4, name: "R", path: "m:/p/A/r" },
    { id: 5, name: "u", path: "/home/u", only: true },
    { id: 6, name: "proj", path: "/home/u/proj" },
  ];
  const list = [
    S("a", "/p/A", 1),
    S("ax", "/p/A/x", 1),
    S("b", "/p/A/B", 2),
    S("bs", "/p/A/B/s", 2),
    S("bd", "/p/A/B/s/t", 2),
    S("bq", "/p/A/B/q/r", 2),
    S("y", "/p/A/x/y", 3),
    S("r", "/p/A/r", 4, { computer: "m", own: true }),
    S("u", "/home/u", 5),
    S("proj", "/home/u/proj", 6),
  ];
  test("every group at the top, those in another's folder too (kept as they are); the folders in one by their paths", () => {
    const tr = buildTree(list, ws, "未归类", 0, new Map());
    expect(tr.top.map(shape)).toEqual(["A{a,[x]}", "B{b,[s(t)],[q/r]}", "Y{y}", "R{r}", "u{u}", "proj{proj}"]);
    expect(tr.top).toEqual(tr.workspaces);
    // Alt+↑↓ goes as drawn.
    expect(flat(tr).map((s) => s.id)).toEqual(["a", "ax", "b", "bs", "bd", "bq", "y", "r", "u", "proj"]);
  });
});

describe("recent view (time-ordered, local-only, lazy loaded)", () => {
  beforeEach(() => {
    localStorage.clear();
    setSidebarOverview(false);
    sidebarMode.set("groups");
    setCarried("list", undefined);
    queryClient.clear();
    vi.spyOn(api, "favorites").mockResolvedValue({ channels: [] });
    vi.spyOn(api, "apps").mockResolvedValue({ apps: [], logins: [], invites: [] });
    vi.spyOn(api, "me").mockResolvedValue({ id: "me", name: "kumo", host: true, hostAccess: true } as never);
    queryClient.setQueryData(["me"], { id: "me", name: "kumo", host: true, hostAccess: true });
    queryClient.setQueryData(["apps"], { apps: [], logins: [], invites: [] });
    queryClient.setQueryData(["favorites"], { channels: [] });
    vi.spyOn(api, "workspaces").mockResolvedValue([]);
    vi.spyOn(api, "settings").mockResolvedValue({} as never);
  });
  afterEach(() => {
    vi.restoreAllMocks();
    setSidebarOverview(false);
    sidebarMode.set("groups");
    localStorage.removeItem(SIDEBAR_MODE_KEY);
    setCarried("list", undefined);
    document.body.innerHTML = "";
  });

  const menuText = () =>
    [...document.body.querySelectorAll<HTMLElement>('[role="menuitem"], [role="menuitemradio"]')]
      .filter((el) => el.textContent)
      .map((el) => `${el.textContent}${el.getAttribute("aria-checked") === "true" ? " ✓" : ""}`);

  test("recentList sorts across groups by updatedAt descending, attaches group/folder labels, and respects skip", () => {
    const ws: Workspace[] = [
      { id: 1, name: "Alpha", path: "/a" },
      { id: 2, name: "Beta", path: "/b" },
      { id: 3, name: "Hidden", path: "/h" },
    ];
    const list = [
      S("old", "/a", 1, { updatedAt: 100 }),
      S("newest", "/b/sub", 2, { updatedAt: 300 }),
      S("mid", "/a/deep/x", 1, { updatedAt: 200 }),
      S("hid", "/h", 3, { updatedAt: 500 }),
      S("arch", "/a", 1, { updatedAt: 999, archived: true }),
    ];
    const tr = buildTree(list, ws, "未归类", 0, new Map());
    const rec = recentList(tr, (w) => w.id === 3);
    expect(rec.sessions.map((s) => s.id)).toEqual(["newest", "mid", "old"]);
    expect(Object.fromEntries(rec.where)).toEqual({ newest: "Beta/sub", mid: "Alpha/deep/x", old: "Alpha" });
    expect(flatRecent(tr, (w) => w.id === 3).map((s) => s.id)).toEqual(["newest", "mid", "old"]);
  });

  test("switches to recent from group context menu locally, and switches back from channel or blank-area menu", async () => {
    const list = [S("a", "/w", 1, { updatedAt: 100, title: "Alpha" }), S("b", "/v", 2, { updatedAt: 200, title: "Beta" })];
    const ws: Workspace[] = [
      { id: 1, name: "projA", path: "/w" },
      { id: 2, name: "projB", path: "/v" },
    ];
    const tree = buildTree(list, ws, "未归类", 0, new Map());
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    await act(async () =>
      root.render(
        <QueryClientProvider client={queryClient}>
          <Tooltip.Provider>
            <Sidebar tree={tree} expanded={() => true} toggle={() => {}} more={() => 0} showMore={() => {}} foldBack={() => {}} selected="" onSelect={() => {}} phone={false} searching={false} search={null} onSearch={() => {}} confirms={[]} onConfirm={() => {}} wsPlus={(_w, el) => el} me={null} chatCode={() => {}} panelsCode={() => {}} />
          </Tooltip.Provider>
        </QueryClientProvider>,
      ),
    );

    // Group context menu includes Display radio group (Groups / Recent).
    const groupRow = [...host.querySelectorAll<HTMLElement>('[role="treeitem"]')].find((el) => el.textContent?.startsWith("projA"))!;
    await act(async () => void groupRow.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 10, clientY: 10 })));
    expect(menuText().slice(-2)).toEqual([`${t("menu.viewGroups")} ✓`, t("menu.viewRecent")]);

    const recentOpt = [...document.body.querySelectorAll<HTMLElement>('[role="menuitemradio"]')].find((el) => el.textContent === t("menu.viewRecent"))!;
    await act(async () => recentOpt.click());
    expect(localStorage.getItem(SIDEBAR_MODE_KEY)).toBe("recent");

    // No groups: the channels, newest first.
    const rows = [...host.querySelectorAll<HTMLElement>('[role="treeitem"]')];
    expect(rows.map((r) => r.getAttribute("data-flip"))).toEqual(["s:b", "s:a"]);

    // Channel right-click menu in recent mode exposes Display options.
    await act(async () => void rows[0]!.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 12, clientY: 12 })));
    expect(menuText().slice(-2)).toEqual([t("menu.viewGroups"), `${t("menu.viewRecent")} ✓`]);
    await act(async () => void document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })));

    // Blank-area right-click on the list container switches back to groups.
    const listEl = host.querySelector<HTMLElement>('[role="tree"]')!;
    await act(async () => void listEl.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 20, clientY: 200 })));
    expect(menuText()).toEqual([t("menu.viewGroups"), `${t("menu.viewRecent")} ✓`]);
    const groupsOpt = [...document.body.querySelectorAll<HTMLElement>('[role="menuitemradio"]')].find((el) => el.textContent === t("menu.viewGroups"))!;
    await act(async () => groupsOpt.click());

    expect(localStorage.getItem(SIDEBAR_MODE_KEY)).toBeNull();
    expect([...host.querySelectorAll<HTMLElement>('[role="treeitem"]')].some((el) => el.textContent?.startsWith("projA"))).toBe(true);
    await act(async () => root.unmount());
  });

  test("recent view has the favorites at its top, and not again in the list below", async () => {
    sidebarMode.set("recent");
    const list = [
      S("f1", "/w", 1, { updatedAt: 100, title: "PinnedFav", pinned: true }),
      S("r1", "/v", 2, { updatedAt: 300, title: "RecentOne" }),
      S("r2", "/v", 2, { updatedAt: 200, title: "RecentTwo" }),
    ];
    setCarried("list", list);
    queryClient.setQueryData(["favorites"], { channels: ["f1"] });
    vi.spyOn(api, "favorites").mockResolvedValue({ channels: ["f1"] });
    const tree = buildTree(list, [{ id: 1, name: "G1", path: "/w" }, { id: 2, name: "G2", path: "/v" }], "未归类", 0);
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    await act(async () =>
      root.render(
        <QueryClientProvider client={queryClient}>
          <Tooltip.Provider>
            <Sidebar tree={tree} expanded={() => false} toggle={() => {}} more={() => 0} showMore={() => {}} foldBack={() => {}} selected="" onSelect={() => {}} phone={false} searching={false} search={null} onSearch={() => {}} confirms={[]} onConfirm={() => {}} wsPlus={(_w, el) => el} me={null} chatCode={() => {}} panelsCode={() => {}} />
          </Tooltip.Provider>
        </QueryClientProvider>,
      ),
    );

    // No 收藏 header row in recent mode, even when expanded("fav") is false.
    expect(host.querySelector('[data-flip="fav"]')).toBeNull();
    const rows = [...host.querySelectorAll<HTMLElement>('[role="treeitem"]')];
    // f1 appears once at the top (fav:f1), and is deduplicated from the recent list below.
    expect(rows.map((r) => r.getAttribute("data-flip"))).toEqual(["fav:f1", "s:r1", "s:r2"]);
    await act(async () => root.unmount());
  });

  test("clicking channel avatar opens unified ChannelCard with group slide in both recent and grouped modes without selecting row", async () => {
    vi.spyOn(api, "channelProfile").mockResolvedValue({ name: "DesignChat" } as never);
    vi.spyOn(api, "members").mockResolvedValue({ channel: "c1", joined: true, members: [] } as never);
    const list = [S("c1", "/w", 1, { updatedAt: 200, title: "DesignChat", status: "running" })];
    const tree = buildTree(list, [{ id: 1, name: "IridiumDev", path: "/w" }], "未归类", 0);
    const onSelect = vi.fn();
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);

    for (const mode of ["recent", "groups"] as const) {
      sidebarMode.set(mode);
      await act(async () =>
        root.render(
          <QueryClientProvider client={queryClient}>
            <Tooltip.Provider>
              <Sidebar tree={tree} expanded={() => true} toggle={() => {}} more={() => 0} showMore={() => {}} foldBack={() => {}} selected="" onSelect={onSelect} phone={false} searching={false} search={null} onSearch={() => {}} confirms={[]} onConfirm={() => {}} wsPlus={(_w, el) => el} me={null} chatCode={() => {}} panelsCode={() => {}} />
            </Tooltip.Provider>
          </QueryClientProvider>,
        ),
      );
      const faceBtn = host.querySelector<HTMLButtonElement>("[data-channel-face]")!;
      expect(faceBtn).not.toBeNull();
      await act(async () => faceBtn.click());
      await act(async () => {
        await import("../src/chat/channel/channelcard");
      });
      expect(onSelect).not.toHaveBeenCalled();
      const groupBlock = document.body.querySelector<HTMLButtonElement>("[data-card-group]")!;
      expect(groupBlock).not.toBeNull();
      expect(groupBlock.textContent).toContain("IridiumDev");
      expect(groupBlock.textContent).toContain(t("group.channels", { n: 1 }));
      // Clicking the group row slides in-place to GroupCard and back returns to ChannelCard.
      await act(async () => groupBlock.click());
      const backBtn = document.body.querySelector<HTMLButtonElement>(`button[aria-label="${t("nav.back")}"]`)!;
      expect(backBtn).not.toBeNull();
      expect(document.body.textContent).toContain("IridiumDev");
      await act(async () => backBtn.click());
      expect(document.body.querySelector("[data-card-group]")).not.toBeNull();
      await act(async () => void document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
    }
    await act(async () => root.unmount());
  });

  test("desktop PlusKey and mobile NewChannelPick pick a group and create a channel directly", async () => {
    const createSpy = vi.spyOn(api, "create").mockResolvedValue({ id: "ch-new" });
    vi.spyOn(api, "place").mockResolvedValue("/@ir/host@local/w");
    const list = [S("a", "/w", 1, { updatedAt: 100 })];
    const ws: Workspace[] = [
      { id: 1, name: "Alpha", path: "/w" },
      { id: 2, name: "Child", path: "/w/c", parent: 1 },
    ];
    const tree = buildTree([...list, S("b", "/w/c", 2, { updatedAt: 90 })], ws, "未归类", 0);

    // Desktop PlusKey -> 新建频道 -> PopSurface -> click Alpha
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    await act(async () =>
      root.render(
        <QueryClientProvider client={queryClient}>
          <Tooltip.Provider>
            <HeadKeys tree={tree} searching={false} onSearch={() => {}} panelsCode={() => {}} selected="" onSelect={() => {}} onConfirm={() => {}} chatCode={() => {}} />
          </Tooltip.Provider>
        </QueryClientProvider>,
      ),
    );
    await act(async () => host.querySelector<HTMLButtonElement>("[data-plus-key]")!.click());
    const newChItem = [...document.body.querySelectorAll<HTMLButtonElement>("[role=menuitem]")].find((el) => el.textContent === t("channel.new"))!;
    expect(newChItem).toBeTruthy();
    await act(async () => newChItem.click());
    const pop = document.body.querySelector<HTMLElement>("[data-pick-list]")!;
    expect(pop).not.toBeNull();
    const search = document.body.querySelector<HTMLInputElement>(`input[aria-label="${t("group.search")}"]`)!;
    expect(search).not.toBeNull();
    const setVal = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
    await act(async () => {
      setVal.call(search, "zzz-no-match");
      search.dispatchEvent(new Event("input", { bubbles: true }));
    });
    expect(pop.textContent).toContain(t("managed.noMatch"));
    await act(async () => {
      setVal.call(search, "alp");
      search.dispatchEvent(new Event("input", { bubbles: true }));
    });
    const alphaBtn = [...pop.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.includes("Alpha"))!;
    await act(async () => alphaBtn.click());
    expect(createSpy).toHaveBeenCalledTimes(1);

    // Unified NewChannelPick reuses the same PopSurface picker across desktop and mobile dock.
    const groups = pickableGroups(tree, [], { id: "me", name: "kumo", host: true, hostAccess: true } as never, [], []);
    const opened = vi.fn();
    const done = vi.fn();
    await act(async () =>
      root.render(
        <QueryClientProvider client={queryClient}>
          <Tooltip.Provider>
            <NewChannelPick groups={groups} done={done} opened={opened} />
          </Tooltip.Provider>
        </QueryClientProvider>,
      ),
    );
    const unified = host.querySelector<HTMLElement>("[data-pick-list]")!;
    expect(unified).not.toBeNull();
    const childBtn = [...unified.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.includes("Child"))!;
    await act(async () => childBtn.click());
    expect(done).toHaveBeenCalledTimes(1);
    expect(createSpy).toHaveBeenCalledTimes(2);
    await act(async () => root.unmount());
  });

  test("another Iridium's group in the picker has that server's chip after its name, one here none", async () => {
    const node = "aaaaaaaaaaaaaaaa";
    queryClient.setQueryData(["apps"], { apps: [{ id: node, name: "otae", type: "iridium", online: true }] });
    const all = [
      { key: "w1", id: 1, name: "kumo", root: "/w", rows: [], count: 0 },
      { key: `${node}/w1`, id: 1, name: "kumo", root: "/w", rows: [], count: 0, node },
    ];
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    await act(async () =>
      root.render(
        <QueryClientProvider client={queryClient}>
          <Tooltip.Provider>
            <NewChannelPick groups={{ top: all, subsOf: new Map(), all, count: 2 }} done={() => {}} />
          </Tooltip.Provider>
        </QueryClientProvider>,
      ),
    );
    const rows = [...host.querySelectorAll<HTMLButtonElement>("[data-pick-list] button")];
    expect(rows.map((r) => r.querySelector("[data-node-chip]")?.getAttribute("aria-label"))).toEqual([undefined, "otae"]);
    await act(async () => root.unmount());
    queryClient.removeQueries({ queryKey: ["apps"] });
  });

  test("MeKey footer toggle and MobileDockBar toggle switch sidebar mode in one click", async () => {
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    await act(async () =>
      root.render(
        <QueryClientProvider client={queryClient}>
          <Tooltip.Provider>
            <MeKey open={false} onOpen={() => {}} settings={() => {}} />
          </Tooltip.Provider>
        </QueryClientProvider>,
      ),
    );
    const btn = host.querySelector<HTMLButtonElement>("[data-sidebar-mode-key]")!;
    expect(btn).not.toBeNull();
    expect(sidebarViewNow()).toBe("groups");
    await act(async () => btn.click());
    expect(sidebarViewNow()).toBe("folded");
    expect(sidebarMode.now()).toBe("groups");
    await act(async () => btn.click());
    expect(sidebarViewNow()).toBe("recent");
    expect(sidebarMode.now()).toBe("recent");
    await act(async () => btn.click());
    expect(sidebarViewNow()).toBe("groups");
    expect(sidebarMode.now()).toBe("groups");

    // A phone's bar: the same 3-state cycle, and a new channel from its + menu.
    const onMode = vi.fn(() => cycleSidebarView());
    const onNewGr = vi.fn();
    const dockTree = buildTree([S("a", "/a", 1, { updatedAt: 100 })], [{ id: 1, name: "Alpha", path: "/a" }], "未归类", 0);
    const dockPickable = pickableGroups(dockTree, [], { id: "me", name: "kumo", host: true, hostAccess: true } as never, [], []);
    await act(async () =>
      root.render(
        <QueryClientProvider client={queryClient}>
          <Tooltip.Provider>
            <MobileDockBar
              pickable={dockPickable}
              onNewGroup={onNewGr}
              onSidebarMode={onMode}
              onSearch={() => {}}
              onQuota={() => {}}
              version="0.1.0"
            />
          </Tooltip.Provider>
        </QueryClientProvider>,
      ),
    );
    await act(async () => host.querySelector<HTMLButtonElement>("[data-dock-key='new-group']")!.click());
    const mobNewCh = [...document.body.querySelectorAll<HTMLButtonElement>("[role=menuitem]")].find((el) => el.textContent === t("channel.new"))!;
    expect(mobNewCh).toBeTruthy();
    await act(async () => mobNewCh.click());
    expect(document.body.querySelector("[data-pick-list]")).not.toBeNull();
    await act(async () => host.querySelector<HTMLButtonElement>("[data-dock-key='sidebar-mode']")!.click());
    expect(sidebarViewNow()).toBe("folded");
    await act(async () => host.querySelector<HTMLButtonElement>("[data-dock-key='sidebar-mode']")!.click());
    expect(sidebarViewNow()).toBe("recent");
    await act(async () => host.querySelector<HTMLButtonElement>("[data-dock-key='sidebar-mode']")!.click());
    expect(sidebarViewNow()).toBe("groups");
    await act(async () => root.unmount());
  });

  test("folding all groups reuses the real sidebar list (keeping active channel, +, new-subfolder, archive, subgroup hiding) and picking a group restores memory plus opens it", async () => {
    queryClient.setQueryData(["me"], { id: "me", name: "kumo", local: true, admin: true, bash: true, all: true });
    vi.spyOn(api, "me").mockResolvedValue({ id: "me", name: "kumo", local: true, admin: true, bash: true, all: true } as never);
    const tree = buildTree(
      [
        S("a1", "/a", 1, { updatedAt: 300, title: "Alpha Active" }),
        S("a2", "/a", 1, { updatedAt: 280, title: "Alpha Sibling" }),
        S("sub1", "/a/sub", 4, { updatedAt: 250, title: "Sub Chat" }),
        S("b1", "/b", 2, { updatedAt: 200, title: "Beta Chat" }),
        S("c1", "/c", 3, { updatedAt: 100, title: "Gamma Chat" }),
        S("arch1", "/a", 1, { updatedAt: 50, title: "Old Archived", archived: true }),
      ],
      [
        { id: 1, name: "Alpha", path: "/a" },
        { id: 2, name: "Beta", path: "/b" },
        { id: 3, name: "Gamma", path: "/c" },
        { id: 4, name: "AlphaSub", path: "/a/sub", parent: 1 },
      ],
      "未归类",
      0,
    );
    const alphaKey = tree.top.find((w) => w.id === 1)!.key;
    const gammaKey = tree.top.find((w) => w.id === 3)!.key;
    const open = new Set<string>([alphaKey]);
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    const render = () =>
      root.render(
        <QueryClientProvider client={queryClient}>
          <Tooltip.Provider>
            <Sidebar
              tree={tree}
              expanded={(k) => open.has(k)}
              toggle={(k) => {
                if (open.has(k)) open.delete(k);
                else open.add(k);
                render();
              }}
              more={() => 0}
              showMore={() => {}}
              foldBack={() => {}}
              selected="a1"
              onSelect={() => {}}
              phone={false}
              searching={false}
              search={null}
              onSearch={() => {}}
              confirms={[]}
              onConfirm={() => {}}
              wsPlus={(_w, el) => el}
              me={null}
              chatCode={() => {}}
              panelsCode={() => {}}
            />
          </Tooltip.Provider>
        </QueryClientProvider>,
      );

    try {
      await act(async () => render());
      expect(host.textContent).toContain("Alpha Active");
      expect(host.textContent).toContain("Alpha Sibling");
      expect(host.textContent).toContain("AlphaSub");
      expect(host.textContent).not.toContain("Gamma Chat");

      // Cycle to folded: active channel peeks under its folded group (kumo #428), unselected siblings & subgroups collapse, remembered set untouched.
      await act(async () => cycleSidebarView());
      expect(sidebarViewNow()).toBe("folded");
      expect(host.textContent).toContain("Alpha Active");
      expect(host.textContent).not.toContain("Alpha Sibling");
      expect(host.textContent).not.toContain("AlphaSub");
      expect(host.querySelector('[data-flip="archive"]')).not.toBeNull();
      expect([...open]).toEqual([alphaKey]);

      const gammaRow = host.querySelector<HTMLElement>(`[data-flip="w:${gammaKey}"]`)!;
      expect(gammaRow).not.toBeNull();
      // Real WsRow keeps the new-channel "+" button and the "新建子文件夹" context-menu item.
      expect(gammaRow.querySelector(`button[aria-label="${t("nav.newHere", { ws: "Gamma" })}"]`)).not.toBeNull();
      await act(async () => void gammaRow.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 10, clientY: 10 })));
      expect(menuText()).toContain(t("new.subFolder"));
      await act(async () => void document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })));

      // Clicking Gamma exits folded, restores Alpha (remembered, including sibling & subgroup), and opens Gamma.
      await act(async () => gammaRow.click());
      expect(sidebarViewNow()).toBe("groups");
      expect(host.textContent).toContain("Alpha Active");
      expect(host.textContent).toContain("Alpha Sibling");
      expect(host.textContent).toContain("AlphaSub");
      expect(host.textContent).toContain("Gamma Chat");
      expect(host.textContent).not.toContain("Beta Chat");
    } finally {
      await act(async () => root.unmount());
    }
  });

  test("zoom gesture fold-out and zoom-in preserves sidebar scroll position", async () => {
    const list = Array.from({ length: 12 }, (_, i) => S(`s${i}`, "/w", 1, { updatedAt: 1000 - i }));
    const tree = buildTree(list, [{ id: 1, name: "proj", path: "/w" }], "未归类", 0);
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    try {
      await act(async () =>
        root.render(
          <QueryClientProvider client={queryClient}>
            <Tooltip.Provider>
              <Sidebar tree={tree} expanded={() => true} toggle={() => {}} more={() => 0} showMore={() => {}} foldBack={() => {}} selected="" onSelect={() => {}} phone={false} searching={false} search={null} onSearch={() => {}} confirms={[]} onConfirm={() => {}} wsPlus={(_w, el) => el} me={null} chatCode={() => {}} panelsCode={() => {}} />
            </Tooltip.Provider>
          </QueryClientProvider>,
        ),
      );
      const listEl = host.querySelector<HTMLElement>('[role="tree"]')!;
      listEl.scrollTop = 600;
      await act(async () => void listEl.dispatchEvent(new Event("scroll")));

      const wheelZoom = (deltaY: number, timeStamp: number) => {
        const ev = new WheelEvent("wheel", { bubbles: true, cancelable: true, deltaY });
        Object.defineProperty(ev, "ctrlKey", { value: true });
        Object.defineProperty(ev, "timeStamp", { value: timeStamp });
        listEl.dispatchEvent(ev);
      };

      // Simulate zoom-out via Ctrl+wheel; browser clamps scrollTop to 0 as folded list shrinks.
      await act(async () => {
        wheelZoom(120, 1000);
        listEl.scrollTop = 0;
      });
      expect(sidebarViewNow()).toBe("folded");
      expect(listEl.scrollTop).toBe(0);

      // Zoom back in via Ctrl+wheel after quiet window -> restores 600.
      await act(async () => {
        wheelZoom(-120, 1500);
      });
      expect(sidebarViewNow()).toBe("groups");
      expect(listEl.scrollTop).toBe(600);
    } finally {
      await act(async () => root.unmount());
    }
  });

  test("recent view: the rest comes as it is scrolled to, and the one open is there however far down", async () => {
    sidebarMode.set("recent");
    const total = RECENT_STEP * 2 + 5;
    const list = Array.from({ length: total }, (_, i) => S(`s${i}`, "/w", 1, { updatedAt: 10_000 - i, title: `Chat ${i}` }));
    const tree = buildTree(list, [{ id: 1, name: "proj", path: "/w" }], "未归类", 0);
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    const render = (selected: string) =>
      root.render(
        <QueryClientProvider client={queryClient}>
          <Tooltip.Provider>
            <Sidebar tree={tree} expanded={() => true} toggle={() => {}} more={() => 0} showMore={() => {}} foldBack={() => {}} selected={selected} onSelect={() => {}} phone={false} searching={false} search={null} onSearch={() => {}} confirms={[]} onConfirm={() => {}} wsPlus={(_w, el) => el} me={null} chatCode={() => {}} panelsCode={() => {}} />
          </Tooltip.Provider>
        </QueryClientProvider>,
      );

    await act(async () => render(""));
    const shown = () => host.querySelectorAll('[role="treeitem"]').length;
    const first = shown();
    expect(first).toBeLessThan(total);

    // Scrolling near bottom loads the next batch.
    const listEl = host.querySelector<HTMLElement>('[role="tree"]')!;
    Object.defineProperty(listEl, "scrollHeight", { value: 1000, configurable: true });
    Object.defineProperty(listEl, "clientHeight", { value: 400, configurable: true });
    listEl.scrollTop = 550;
    await act(async () => void listEl.dispatchEvent(new Event("scroll")));
    expect(shown()).toBeGreaterThan(first);

    await act(async () => render(`s${total - 1}`));
    expect(host.querySelector(`[data-flip="s:s${total - 1}"]`)).not.toBeNull();

    await act(async () => root.unmount());
  });

  test("switching to recent scrolls to top and switching back to groups restores the remembered scroll position", async () => {
    const list = Array.from({ length: 10 }, (_, i) => S(`s${i}`, "/w", 1, { updatedAt: 1000 - i }));
    const tree = buildTree(list, [{ id: 1, name: "proj", path: "/w" }], "未归类", 0);
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    await act(async () =>
      root.render(
        <QueryClientProvider client={queryClient}>
          <Tooltip.Provider>
            <Sidebar tree={tree} expanded={() => true} toggle={() => {}} more={() => 0} showMore={() => {}} foldBack={() => {}} selected="" onSelect={() => {}} phone={false} searching={false} search={null} onSearch={() => {}} confirms={[]} onConfirm={() => {}} wsPlus={(_w, el) => el} me={null} chatCode={() => {}} panelsCode={() => {}} />
          </Tooltip.Provider>
        </QueryClientProvider>,
      ),
    );
    const listEl = host.querySelector<HTMLElement>('[role="tree"]')!;
    listEl.scrollTop = 320;
    await act(async () => void listEl.dispatchEvent(new Event("scroll")));

    // Switch to recent -> resets to top (0).
    await act(async () => sidebarMode.set("recent"));
    expect(listEl.scrollTop).toBe(0);

    // Scroll inside recent -> does not overwrite remembered groups position.
    listEl.scrollTop = 140;
    await act(async () => void listEl.dispatchEvent(new Event("scroll")));

    // Switch back to groups -> restores 320.
    await act(async () => sidebarMode.set("groups"));
    expect(listEl.scrollTop).toBe(320);

    await act(async () => root.unmount());
  });
});
