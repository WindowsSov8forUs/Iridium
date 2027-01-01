import { Tooltip } from "@base-ui/react/tooltip";
import { QueryClientProvider } from "@tanstack/react-query";
import { act, useState } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { api, queryClient } from "../src/api/client";
import type { Session } from "../src/api/types.gen";
import { favoriteAt, keepFavoriteRows, put, useFavorites } from "../src/favorites";
import { t } from "../src/i18n";
import { Sidebar } from "../src/sidebar";
import { setCarried } from "../src/store";
import { buildTree, FOLD_STEP, foldMore } from "../src/tree";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

/** Waits for what f says, the page's own timers and promises let through meanwhile. */
const until = (f: () => void) =>
  vi.waitFor(async () => {
    await act(async () => new Promise((r) => setTimeout(r)));
    f();
  }, 10_000);

const LOCAL_ME = { id: "home/o1", name: "kumo", app: "home", node: "home", login: "o1", local: true, public: false, usedToday: 0 };

describe("favorites", () => {
  beforeEach(() => {
    localStorage.clear();
    setCarried("list", undefined);
    setCarried("side", undefined);
    window.dispatchEvent(new CustomEvent("ir-app", { detail: { side: { self: "", servers: [] } } }));
    queryClient.removeQueries({ queryKey: ["favorites"] });
  });

  afterEach(() => vi.restoreAllMocks());

  // kumo, 2026-11-26: reloaded, the block came a moment after the list, the groups pushed down.
  test("reloaded: the list kept on the device drawn at once, then asked again", async () => {
    localStorage.setItem("favorites", JSON.stringify({ channels: ["A", "B"] }));
    vi.spyOn(api, "favorites").mockResolvedValue({ channels: ["B"] });
    const seen: string[][] = [];
    function Probe() {
      seen.push(useFavorites());
      return null;
    }
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    await act(async () => root.render(<Probe />));
    await until(() => expect(seen.at(-1)).toEqual(["B"]));
    expect(seen[0]).toEqual(["A", "B"]);
    expect(JSON.parse(localStorage.getItem("favorites")!)).toEqual({ channels: ["B"] });
    await act(async () => root.unmount());
    host.remove();
  });

  test("a favourite moved, or one from elsewhere put, at a row's edge", () => {
    expect(favoriteAt(["a", "b", "c"], "c", "a", "top")).toEqual(["c", "a", "b"]);
    expect(favoriteAt(["a", "b", "c"], "a", "c", "bottom")).toEqual(["b", "c", "a"]);
    expect(favoriteAt(["a", "b"], "x", "b", "top")).toEqual(["a", "x", "b"]);
    expect(favoriteAt(["a", "b"], "x", "gone", "top")).toEqual(["a", "b", "x"]);
  });

  // kumo, 2026-12-23: held, it left a phone's list no room; on a computer it is held only once pinned.
  test("scrolls with the list; a computer's may be pinned, a phone's never", async () => {
    const s = { id: "c1", title: "chat", cwd: "/w", updatedAt: 9, agent: "claude", status: "idle", hosted: false, live: false, workspace: 1, channel: true } as Session;
    setCarried("list", [s]);
    queryClient.setQueryData(["me"], LOCAL_ME);
    queryClient.setQueryData(["favorites"], { channels: ["c1"] });
    vi.spyOn(api, "favorites").mockResolvedValue({ channels: ["c1"] });
    vi.spyOn(api, "apps").mockResolvedValue({ apps: [], logins: [], invites: [] });
    vi.spyOn(api, "workspaces").mockResolvedValue([]);
    vi.spyOn(api, "settings").mockResolvedValue({} as never);
    vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockReturnValue(800);
    const tree = buildTree([s], [{ id: 1, name: "proj", path: "/w" }], "未归类", 0);
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    const render = async (phone: boolean) =>
      act(async () =>
        root.render(
          <QueryClientProvider client={queryClient}>
            <Tooltip.Provider>
              <Sidebar tree={tree} expanded={() => true} toggle={() => {}} more={() => 0} showMore={() => {}} foldBack={() => {}} selected="" onSelect={() => {}} phone={phone} searching={false} search={null} onSearch={() => {}} confirms={[]} onConfirm={() => {}} wsPlus={(_w, el) => el} me={null} chatCode={() => {}} panelsCode={() => {}} />
            </Tooltip.Provider>
          </QueryClientProvider>,
        ),
      );
    const held = () => host.querySelector("[data-held]") !== null;
    const pin = () => host.querySelector<HTMLElement>(`[aria-label="${t("nav.favPin")}"]`);

    await render(false);
    expect(held()).toBe(false);
    await act(async () => pin()!.click());
    expect(held()).toBe(true);
    await render(true);
    expect(host.querySelector(`[data-flip="fav"]`)).not.toBeNull();
    expect(held()).toBe(false);
    expect(host.querySelector(`[aria-label="${t("nav.favUnpin")}"]`)).toBeNull();
    expect(pin()).toBeNull();

    await act(async () => root.unmount());
    host.remove();
  });

  test("empty local and cross-server favorites omit FavHead; folded with no visible rows omits empty group", async () => {
    const s = { id: "c1", title: "chat", cwd: "/w", updatedAt: 9, agent: "claude", status: "idle", hosted: false, live: false, workspace: 1, channel: true } as Session;
    setCarried("list", [s]);
    queryClient.setQueryData(["me"], LOCAL_ME);
    vi.spyOn(api, "favorites").mockResolvedValue({ channels: [] });
    vi.spyOn(api, "apps").mockResolvedValue({ apps: [], logins: [], invites: [] });
    vi.spyOn(api, "workspaces").mockResolvedValue([]);
    vi.spyOn(api, "settings").mockResolvedValue({} as never);
    const tree = buildTree([s], [{ id: 1, name: "proj", path: "/w" }], "未归类", 0);
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    const render = async (favOpen: boolean) =>
      act(async () =>
        root.render(
          <QueryClientProvider client={queryClient}>
            <Tooltip.Provider>
              <Sidebar tree={tree} expanded={(k) => k !== "fav" || favOpen} toggle={() => {}} more={() => 0} showMore={() => {}} foldBack={() => {}} selected="" onSelect={() => {}} phone={false} searching={false} search={null} onSearch={() => {}} confirms={[]} onConfirm={() => {}} wsPlus={(_w, el) => el} me={null} chatCode={() => {}} panelsCode={() => {}} />
            </Tooltip.Provider>
          </QueryClientProvider>,
        ),
      );

    await render(true);
    expect(host.querySelector(`[data-flip="fav"]`)).toBeNull();

    queryClient.setQueryData(["favorites"], { channels: ["c1"] });
    await render(false);
    expect(host.querySelector(`[data-flip="fav"]`)).not.toBeNull();
    expect(host.querySelector(`[role="group"][aria-label="${t("nav.favorites")}"]`)).toBeNull();

    await act(async () => root.unmount());
    host.remove();
  });

  test("reloaded before list/noderows arrive: draws cached favorite rows on frame 0 and prunes once live list arrives", async () => {
    const s1 = { id: "c1", name: "PinnedLocal", cwd: "/w", updatedAt: 9, agent: "claude", status: "idle", hosted: false, live: false, workspace: 1, channel: true } as Session;
    const s2 = { id: "n1/c2", name: "PinnedRemote", cwd: "/r", updatedAt: 9, agent: "claude", status: "idle", hosted: false, live: false, workspace: 1, channel: true } as Session;
    localStorage.setItem("favorites", JSON.stringify({ channels: ["c1", "n1/c2"] }));
    keepFavoriteRows([s1, s2]);
    queryClient.setQueryData(["me"], LOCAL_ME);
    // Keep api.favorites pending so frame 0 relies strictly on localStorage cache.
    vi.spyOn(api, "favorites").mockReturnValue(new Promise(() => {}));
    vi.spyOn(api, "apps").mockResolvedValue({ apps: [], logins: [], invites: [] });
    vi.spyOn(api, "workspaces").mockResolvedValue([]);
    vi.spyOn(api, "settings").mockResolvedValue({} as never);
    const emptyTree = buildTree([], [], "未归类", 0);
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    const render = async () =>
      act(async () =>
        root.render(
          <QueryClientProvider client={queryClient}>
            <Tooltip.Provider>
              <Sidebar tree={emptyTree} expanded={() => true} toggle={() => {}} more={() => 0} showMore={() => {}} foldBack={() => {}} selected="" onSelect={() => {}} phone={false} searching={false} search={null} onSearch={() => {}} confirms={[]} onConfirm={() => {}} wsPlus={(_w, el) => el} me={null} chatCode={() => {}} panelsCode={() => {}} />
            </Tooltip.Provider>
          </QueryClientProvider>,
        ),
      );

    // Frame 0 with no list and no noderows yet: Favorites block and both cached rows render immediately.
    await render();
    expect(host.querySelector(`[data-flip="fav"]`)).not.toBeNull();
    expect(host.querySelector(`[data-flip="fav:c1"]`)).not.toBeNull();
    expect(host.querySelector(`[data-flip="fav:n1/c2"]`)).not.toBeNull();

    // Once live local list arrives without c1 (deleted/archived on server), c1 is pruned while n1/c2 stays until noderows arrives.
    setCarried("list", []);
    await render();
    expect(host.querySelector(`[data-flip="fav:c1"]`)).toBeNull();
    expect(host.querySelector(`[data-flip="fav:n1/c2"]`)).not.toBeNull();

    await act(async () => root.unmount());
    host.remove();
  });

  test("put persists favorites optimistically before network completes", async () => {
    let finish!: (v: { channels: string[] }) => void;
    const req = vi.spyOn(api, "putFavorites").mockImplementation(() => new Promise((r) => (finish = r)));
    put(["ch-a", "ch-b"]);
    expect(JSON.parse(localStorage.getItem("favorites")!).channels).toEqual(["ch-a", "ch-b"]);
    await Promise.resolve();
    expect(req).toHaveBeenCalledWith(["ch-a", "ch-b"]);
    finish({ channels: ["ch-a", "ch-b"] });
    await act(async () => void (await new Promise((r) => setTimeout(r, 0))));
  });

  test("a favourite pressed leaves its folded group as it is; gone to from elsewhere, its row there shows", async () => {
    const c1 = { id: "c1", title: "FavChan", cwd: "/w", updatedAt: 10, agent: "claude", status: "idle", hosted: false, live: false, workspace: 1, channel: true } as Session;
    const c2 = { id: "c2", title: "OtherChan", cwd: "/w", updatedAt: 9, agent: "claude", status: "idle", hosted: false, live: false, workspace: 1, channel: true } as Session;
    setCarried("list", [c1, c2]);
    queryClient.setQueryData(["me"], LOCAL_ME);
    queryClient.setQueryData(["favorites"], { channels: ["c1"] });
    vi.spyOn(api, "favorites").mockResolvedValue({ channels: ["c1"] });
    vi.spyOn(api, "apps").mockResolvedValue({ apps: [], logins: [], invites: [] });
    vi.spyOn(api, "workspaces").mockResolvedValue([]);
    vi.spyOn(api, "settings").mockResolvedValue({} as never);
    const tree = buildTree([c1, c2], [{ id: 1, name: "proj", path: "/w" }], "未归类", 0);
    let jump!: (id: string) => void;
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    function Harness() {
      const [selected, setSelected] = useState("c2");
      jump = setSelected;
      return (
        <QueryClientProvider client={queryClient}>
          <Tooltip.Provider>
            <Sidebar
              tree={tree}
              expanded={(k) => k === "fav"}
              toggle={() => {}}
              more={() => 0}
              showMore={() => {}}
              foldBack={() => {}}
              selected={selected}
              onSelect={setSelected}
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
        </QueryClientProvider>
      );
    }
    try {
      await act(async () => root.render(<Harness />));
      const favBtn = host.querySelector<HTMLElement>('[data-flip="fav:c1"]')!;
      // Click favorite c1 -> group copy stays hidden; clicking c1 again while selected must not leave stale click ref.
      await act(async () => favBtn.click());
      expect(host.querySelector('[data-flip="s:c1"]')).toBeNull();
      await act(async () => favBtn.click());
      // Gone to c2 from elsewhere, then back to c1: the press before is forgotten, the group's own row peeks.
      await act(async () => jump("c2"));
      await act(async () => jump("c1"));
      expect(host.querySelector('[data-flip="s:c1"]')).not.toBeNull();
    } finally {
      await act(async () => root.unmount());
      host.remove();
    }
  });

  test("7 expanded favorites keep 收起 across all items and clicking 收起 folds the unselected tail, matching foldMore", async () => {
    const makeFavs = (count: number) =>
      Array.from({ length: count }, (_, i) => ({
        id: `f${i}`,
        title: `Fav ${i}`,
        cwd: "/w",
        updatedAt: 100 - i,
        agent: "claude",
        status: "idle",
        hosted: false,
        live: false,
        workspace: 1,
        channel: true,
      }) as Session);

    const seven = makeFavs(7);
    setCarried("list", seven);
    queryClient.setQueryData(["me"], LOCAL_ME);
    queryClient.setQueryData(["favorites"], { channels: seven.map((s) => s.id) });
    vi.spyOn(api, "favorites").mockResolvedValue({ channels: seven.map((s) => s.id) });
    vi.spyOn(api, "apps").mockResolvedValue({ apps: [], logins: [], invites: [] });
    vi.spyOn(api, "workspaces").mockResolvedValue([]);
    vi.spyOn(api, "settings").mockResolvedValue({} as never);
    const tree = buildTree(seven, [{ id: 1, name: "proj", path: "/w" }], "未归类", 0);

    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    let setSel!: (id: string) => void;
    function Harness() {
      const [selected, setSelected] = useState("f0");
      const [moreMap, setMoreMap] = useState<Record<string, number>>({ fav: FOLD_STEP });
      setSel = setSelected;
      return (
        <QueryClientProvider client={queryClient}>
          <Tooltip.Provider>
            <Sidebar
              tree={tree}
              expanded={(k) => k === "fav"}
              toggle={() => {}}
              more={(k) => moreMap[k] ?? 0}
              showMore={(k, by = FOLD_STEP) => setMoreMap((o) => ({ ...o, [k]: (o[k] ?? 0) + by }))}
              foldBack={(ks) =>
                setMoreMap((o) => {
                  const next = { ...o };
                  for (const k of ks) delete next[k];
                  return next;
                })
              }
              selected={selected}
              onSelect={setSelected}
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
        </QueryClientProvider>
      );
    }

    const favCount = () => host.querySelectorAll('[data-flip^="fav:"]').length;
    const moreBtn = () => host.querySelector<HTMLButtonElement>('[data-flip="more:fav"]');
    try {
      await act(async () => root.render(<Harness />));
      // Expanded with 7 favorites: selecting items 1, 6, or 7 keeps all 7 rows and the 收起 control visible.
      for (const id of ["f0", "f5", "f6"]) {
        await act(async () => setSel(id));
        expect(favCount()).toBe(7);
        expect(moreBtn()?.getAttribute("aria-expanded")).toBe("true");
      }

      // Clicking 收起 while the 6th favorite (f5) is selected folds f6 while keeping f0..f4 + f5.
      await act(async () => setSel("f5"));
      await act(async () => moreBtn()!.click());
      expect(favCount()).toBe(6);
      expect(host.querySelector('[data-flip="fav:f5"]')).not.toBeNull();
      expect(host.querySelector('[data-flip="fav:f6"]')).toBeNull();
      expect(moreBtn()?.getAttribute("aria-expanded")).toBe("false");

      // Clicking 还有 1 个 expands f6 back and restores 收起.
      await act(async () => moreBtn()!.click());
      expect(favCount()).toBe(7);
      expect(host.querySelector('[data-flip="fav:f6"]')).not.toBeNull();
      expect(moreBtn()?.getAttribute("aria-expanded")).toBe("true");

      // Folding on f5 then moving selection to f0 folds f5 too.
      await act(async () => moreBtn()!.click());
      await act(async () => setSel("f0"));
      expect(favCount()).toBe(5);
      expect(host.querySelector('[data-flip="fav:f5"]')).toBeNull();
      expect(host.querySelector('[data-flip="fav:f6"]')).toBeNull();
    } finally {
      await act(async () => root.unmount());
      host.remove();
    }

    // Same foldMore rule applies to groups/folders: 6 items never fold, 7 items fold consistently, all-kept never shows a dead 收起.
    const six = makeFavs(6);
    expect(foldMore(six, (s) => s.id === "f5", 0)).toEqual({ shown: six, rest: 0, less: false });
    expect(foldMore(six, (s) => s.id === "f5", FOLD_STEP)).toEqual({ shown: six, rest: 0, less: false });
    expect(foldMore(seven, (s) => s.id === "f5", FOLD_STEP)).toEqual({ shown: seven, rest: 0, less: true });
    expect(foldMore(seven, (s) => s.id === "f5", 0)).toEqual({ shown: seven.slice(0, 6), rest: 1, less: false });
    expect(foldMore(seven, () => true, FOLD_STEP)).toEqual({ shown: seven, rest: 0, less: false });
  });
});
