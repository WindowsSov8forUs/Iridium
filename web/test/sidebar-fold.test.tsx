// Folding a sidebar group or folder folds any expanded sessions inside it (otae-c, 2026-11-27).
import { Tooltip } from "@base-ui/react/tooltip";
import { QueryClientProvider } from "@tanstack/react-query";
import { act, useState } from "react";
import { createRoot } from "react-dom/client";
import { beforeEach, describe, expect, test, vi } from "vitest";
import { api, queryClient } from "../src/api/client";
import type { Session, Side, SideRow } from "../src/api/types.gen";
import { aheadDone, warmTo } from "../src/chats";
import { t } from "../src/i18n";
import { setCarried } from "../src/store";
import { watchUnread } from "../src/unread";
import { Sidebar } from "../src/sidebar";
import { openPlace } from "../src/places";
import { buildTree, withNodes } from "../src/tree";

/** This machine's own page, logged in as a person (docs/node.md "本机"). */
const LOCAL_ME = { id: "home/o1", name: "kumo", app: "home", node: "home", login: "o1", local: true, public: false, admin: true, bash: true, usedToday: 0 };

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const ses = (id: string, cwd: string, updatedAt: number) =>
  ({ id, cwd, updatedAt, agent: "claude", status: "idle", hosted: false, live: false, workspace: 1, channel: true }) as Session;

const row = (id: string, extra: Partial<SideRow> = {}): SideRow => ({ id, title: id, agent: "claude", lamp: "idle", updatedAt: 1, ...extra });
const side = (extra: Partial<Side> = {}): Side => ({ needs: [], running: [], done: [], favs: [], ...extra });

describe("sidebar fold resets expanded sessions", () => {
  beforeEach(() => {
    setCarried("side", undefined);
    vi.spyOn(api, "favorites").mockResolvedValue({ channels: [] });
    vi.spyOn(api, "apps").mockResolvedValue({ apps: [], logins: [], invites: [] });
    vi.spyOn(api, "me").mockResolvedValue({ id: "me", app: "home", login: "me", local: true } as never);
    // Non-guest from the first draw: its groups and folders (a guest's list is flat).
    queryClient.setQueryData(["me"], LOCAL_ME);
    vi.spyOn(api, "workspaces").mockResolvedValue([]);
    vi.spyOn(api, "settings").mockResolvedValue({} as never);
  });

  test("folding an open folder or group calls foldBack for itself and nested folders", async () => {
    const sessions = [
      ...Array.from({ length: 8 }, (_, i) => ses(`r${i}`, "/w", 100 - i)),
      ...Array.from({ length: 8 }, (_, i) => ses(`a${i}`, "/w/sub", 200 - i)),
      ...Array.from({ length: 8 }, (_, i) => ses(`b${i}`, "/w/sub/deep", 300 - i)),
    ];
    const tree = buildTree(sessions, [{ id: 1, name: "proj", path: "/w" }], "未归类", 0);
    const foldBack = vi.fn();

    function Harness() {
      const [open, setOpen] = useState<Record<string, boolean>>({});
      const expanded = (k: string) => open[k] ?? k !== "archive";
      const toggle = (k: string) => setOpen((o) => ({ ...o, [k]: !(o[k] ?? k !== "archive") }));
      return (
        <QueryClientProvider client={queryClient}>
          <Tooltip.Provider>
            <Sidebar
              tree={tree}
              expanded={expanded}
              toggle={toggle}
              more={() => 5}
              showMore={() => {}}
              foldBack={foldBack}
              selected=""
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
        </QueryClientProvider>
      );
    }

    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    await act(async () => root.render(<Harness />));

    const findRow = (label: string) =>
      [...host.querySelectorAll<HTMLElement>('[role="treeitem"]')].find((el) => el.textContent?.includes(label))!;

    // Folding folder "sub" folds sessions in "sub" and its nested folder "deep".
    const subRow = findRow("sub");
    expect(subRow).toBeTruthy();
    await act(async () => subRow.click());
    expect(foldBack).toHaveBeenCalledTimes(1);
    expect(foldBack).toHaveBeenLastCalledWith(["w1/sub", "w1/sub/deep"]);

    // Expanding "sub" again does NOT call foldBack.
    await act(async () => findRow("sub").click());
    expect(foldBack).toHaveBeenCalledTimes(1);

    // Folding group "proj" folds sessions at the group root and all nested folders.
    await act(async () => findRow("proj").click());
    expect(foldBack).toHaveBeenCalledTimes(2);
    expect(foldBack).toHaveBeenLastCalledWith(["w1", "w1/sub", "w1/sub/deep"]);

    await act(async () => root.unmount());
    host.remove();
  });

  test("a folded group warms only visible rows (open favorite, not folded todo), then a focus prepares the first hidden row", async () => {
    const sessions = [ses("hidden", "/w", 4), ses("favorite", "/w/sub", 3), ses("todo", "/w", 2), ses("other", "/w/sub", 1)];
    const tree = buildTree(sessions, [{ id: 1, name: "proj", path: "/w" }], "none");
    setCarried("list", sessions);
    setCarried("side", side({ needs: [row("todo", { mine: true })] }));
    queryClient.setQueryData(["favorites"], { channels: ["favorite"] });
    const requests: string[] = [];
    const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const id = /\/sessions\/([^/]+)\/first/.exec(String(input))?.[1];
      if (id) requests.push(id);
      return Response.json(id ? { session: { id } } : { data: [] });
    });
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    try {
      await act(async () => root.render(
        <QueryClientProvider client={queryClient}>
          <Tooltip.Provider>
            <Sidebar tree={tree} expanded={(key) => key === "fav"} toggle={() => {}} more={() => 0} showMore={() => {}} foldBack={() => {}} selected="" onSelect={() => {}} phone={false} searching={false} search={null} onSearch={() => {}} confirms={[]} onConfirm={() => {}} wsPlus={(_w, el) => el} me={null} chatCode={() => {}} panelsCode={() => {}} />
          </Tooltip.Provider>
        </QueryClientProvider>,
      ));
      await act(async () => {
        await vi.waitFor(() => expect(requests).toHaveLength(1), { timeout: 5000 });
      });
      expect(requests).toEqual(["favorite"]);
      await act(async () => {
        host.querySelector<HTMLElement>('[data-flip="w:w1"]')!.focus();
        await aheadDone("hidden");
      });
      expect(requests.slice(1)).toEqual(["hidden"]);
    } finally {
      await act(async () => root.unmount());
      host.remove();
      warmTo(new Map());
      fetch.mockRestore();
      setCarried("list", undefined);
      for (const { id } of sessions) setCarried(`session:${id}`, null);
      queryClient.removeQueries({ queryKey: ["favorites"] });
    }
  });

  test.each(["local", "linked"])("folded past its first few, a group folds unselected running %s channels and keeps only the selected one", async (kind) => {
    const agent = { id: "ag", cwd: "/elsewhere", updatedAt: 1, agent: "claude", status: "running", hosted: true, live: true, in: ["ch"] } as Session;
    const linked = kind === "linked";
    const ch = { ...ses("ch", "/w", 2), agents: [{ session: "ag", agent: "claude", status: "running" }] } as Session;
    const selected = ses("sel", "/w", 1);
    setCarried("side", side({ running: [row("ch")] }));
    const sessions = [...Array.from({ length: 8 }, (_, i) => ses(`r${i}`, "/w", 100 - i)), ch, selected, ...(linked ? [] : [agent])];
    setCarried("list", sessions);
    const tree = buildTree(sessions, [{ id: 1, name: "proj", path: "/w" }], "未归类", 0);
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    await act(async () =>
      root.render(
        <QueryClientProvider client={queryClient}>
          <Tooltip.Provider>
            <Sidebar tree={tree} expanded={(k) => k !== "archive"} toggle={() => {}} more={() => 0} showMore={() => {}} foldBack={() => {}} selected="sel" onSelect={() => {}} phone={false} searching={false} search={null} onSearch={() => {}} confirms={[]} onConfirm={() => {}} wsPlus={(_w, el) => el} me={null} chatCode={() => {}} panelsCode={() => {}} />
          </Tooltip.Provider>
        </QueryClientProvider>,
      ),
    );
    const rows = [...host.querySelectorAll<HTMLElement>('[data-flip^="s:"]')].map((el) => el.dataset.flip);
    expect(rows).not.toContain("s:ch");
    expect(rows).toContain("s:sel");
    expect(rows).not.toContain("s:r7");
    expect(rows).not.toContain("s:ag");
    await act(async () => root.unmount());
    host.remove();
    setCarried("list", undefined);
  });

  test.each([
    ["w1", "s:open"], ["w1/sub", "s:ch"], ["fav", "fav:ch"],
  ])("folded %s keeps only the single currently selected session visible and keeps ancestors folded", async (folded, expected) => {
    const sessions = [
      ses("ch", "/w/sub", 10), ses("open", "/w", 8), ses("mentioned", "/w/sub", 7),
      ses("done", "/w/sub", 6), { ...ses("theirs", "/w/sub", 5), status: "waiting" as const },
      { ...ses("busy", "/w/sub", 4), status: "running" as const },
    ];
    setCarried("list", sessions);
    queryClient.setQueryData(["favorites"], { channels: sessions.map((s) => s.id) });
    const group = { id: 1, name: "proj", path: "/w" };
    const tree = withNodes(buildTree(sessions, [group], "未归类", 0), [{ ...group, node: "remote" }], [
      { ...ses("remote/ch", "/w", 1), node: "remote", status: "running" },
    ]);
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    const toggle = vi.fn();
    const initial = folded === "w1" ? "open" : "ch";
    function Harness() {
      const [selected, select] = useState(initial);
      return (
        <QueryClientProvider client={queryClient}>
          <Tooltip.Provider>
            <Sidebar tree={tree} expanded={(k) => k === "w1" && folded === "w1/sub"} toggle={toggle} more={() => 0} showMore={() => {}} foldBack={() => {}} selected={selected} onSelect={select} phone={false} searching={false} search={null} onSearch={() => {}} confirms={[]} onConfirm={() => {}} wsPlus={(_w, el) => el} me={null} chatCode={() => {}} panelsCode={() => {}} />
          </Tooltip.Provider>
        </QueryClientProvider>
      );
    }
    const unread = watchUnread(() => ({ chat: "", visible: true, focused: true }), async () => {});
    await act(async () => root.render(<Harness />));
    const find = (id: string) => host.querySelector<HTMLElement>(`[data-flip="${id}"]`);
    await act(async () => setCarried("side", side({
      needs: [row("ch", { asked: true, mine: true }), row("mentioned", { at: "me", mine: true }), row("theirs", { asked: true })],
      running: [row("busy")],
      done: [row("done")],
    })));
    await act(async () => setCarried("ats", { "remote/ch": { seq: 3 } }));
    // Only the currently selected session is shown under a folded head; running, needs, done, and @me all fold away.
    expect(find(expected)).toBeTruthy();
    for (const key of ["s:mentioned", "s:done", "s:theirs", "s:busy", "s:remote/ch", "fav:mentioned", "fav:done", "fav:theirs", "fav:busy"]) {
      expect(find(key)).toBeNull();
    }
    if (folded === "w1") {
      expect(find("s:ch")).toBeNull();
      expect(find("fav:ch")).toBeNull();
    } else if (folded === "fav") {
      expect(find("s:open")).toBeNull();
    } else {
      // w1 is open (holding s:open at root), only w1/sub is folded (holding s:ch).
      expect(find("s:open")).toBeTruthy();
    }
    expect(toggle).not.toHaveBeenCalled();
    await act(async () => openPlace({ path: "/w/sub" }));
    expect(toggle).toHaveBeenCalledWith("w1/sub");
    if (folded !== "w1/sub") expect(toggle).toHaveBeenCalledWith("w1");
    await act(async () => root.unmount());
    host.remove();
    unread.stop();
    setCarried("ats", {});
    setCarried("list", undefined);
  });

  test("unselected running or unread-done sessions stay folded under a folded head", async () => {
    const w = watchUnread(() => ({ chat: "", visible: true, focused: true }), async () => {});
    const agent = (status: string) => ({ id: "ag", cwd: "/elsewhere", updatedAt: 1, agent: "claude", status, hosted: true, live: true, in: ["ch"] }) as Session;
    const ch = { ...ses("ch", "/w", 2), agents: [{ session: "ag", agent: "claude" }] } as Session;
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    const draw = async (status: string, selected = "") => {
      const sessions = [ses("r0", "/w", 10), ch, agent(status)];
      await act(async () => {
        setCarried("list", sessions);
        setCarried("side", side({ running: status === "running" ? [row("ch")] : [] }));
      });
      const tree = buildTree(sessions, [{ id: 1, name: "proj", path: "/w" }], "未归类", 0);
      await act(async () =>
        root.render(
          <QueryClientProvider client={queryClient}>
            <Tooltip.Provider>
              <Sidebar tree={tree} expanded={(k) => k !== "archive" && k !== "w1"} toggle={() => {}} more={() => 0} showMore={() => {}} foldBack={() => {}} selected={selected} onSelect={() => {}} phone={false} searching={false} search={null} onSearch={() => {}} confirms={[]} onConfirm={() => {}} wsPlus={(_w, el) => el} me={null} chatCode={() => {}} panelsCode={() => {}} />
            </Tooltip.Provider>
          </QueryClientProvider>,
        ),
      );
    };
    const rows = () => [...host.querySelectorAll<HTMLElement>('[data-flip^="s:"]')].map((el) => el.dataset.flip);
    await draw("running");
    expect(rows()).toEqual([]);
    await act(async () => setCarried("unread", { ch: { read: 1, end: 3, n: 2 } }));
    await act(async () => setCarried("side", side({ done: [row("ch")] })));
    await draw("idle");
    expect(rows()).toEqual([]);
    // Once selected as the current page's session, only that one peeks under the folded head.
    await draw("idle", "ch");
    expect(rows()).toEqual(["s:ch"]);
    await act(async () => root.unmount());
    host.remove();
    w.stop();
    setCarried("list", undefined);
    setCarried("unread", undefined);
  });

  test("right-clicking '... N more' offers Expand all, and right-clicking a channel enters multi-select batch archive", async () => {
    queryClient.setQueryData(["me"], { id: "u1", name: "kumo", app: "", node: "", admin: true, bash: true, usedToday: 0, public: false });
    const sessions = Array.from({ length: 12 }, (_, i) => ({ ...ses(`c${i}`, "/w", 100 - i), title: `Chan ${i}` }));
    setCarried("list", sessions);
    const tree = buildTree(sessions, [{ id: 1, name: "proj", path: "/w" }], "未归类", 0);
    const showMore = vi.fn();
    const onSelect = vi.fn();
    const archiveSpy = vi.spyOn(api, "archiveChannels").mockResolvedValue({ ok: true });

    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    await act(async () =>
      root.render(
        <QueryClientProvider client={queryClient}>
          <Tooltip.Provider>
            <Sidebar tree={tree} expanded={() => true} toggle={() => {}} more={() => 0} showMore={showMore} foldBack={() => {}} selected="" onSelect={onSelect} phone={false} searching={false} search={null} onSearch={() => {}} confirms={[]} onConfirm={() => {}} wsPlus={(_w, el) => el} me={null} chatCode={() => {}} panelsCode={() => {}} />
          </Tooltip.Provider>
        </QueryClientProvider>,
      ),
    );

    // 1. Right-click "... N more" -> Expand all opens all remaining rows of the section.
    const moreRow = host.querySelector<HTMLElement>('[data-flip="more:w1"]')!;
    expect(moreRow).toBeTruthy();
    await act(async () => void moreRow.dispatchEvent(new MouseEvent("contextmenu", { button: 2, bubbles: true, cancelable: true })));
    const expandItem = [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')].find((el) => el.textContent?.includes(t("menu.expandAll")));
    expect(expandItem).toBeTruthy();
    await act(async () => expandItem!.click());
    expect(showMore).toHaveBeenCalledWith("w1", 12);

    // 2. Right-click a channel -> Select enters multi-select mode, Shift-click selects range, Archive batches via archiveChannels.
    const c0 = host.querySelector<HTMLElement>('[data-flip="s:c0"]')!;
    const c2 = host.querySelector<HTMLElement>('[data-flip="s:c2"]')!;
    await act(async () => void c0.dispatchEvent(new MouseEvent("contextmenu", { button: 2, bubbles: true, cancelable: true })));
    const pickItem = [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')].find((el) => el.textContent?.includes(t("msg.pick")));
    expect(pickItem).toBeTruthy();
    await act(async () => pickItem!.click());

    const bar = () => host.querySelector<HTMLElement>("[data-sidebar-pick]");
    expect(bar()?.textContent).toContain(t("managed.picked", { n: 1 }));
    // Shift-click c2 selects c0, c1, c2 without navigating.
    await act(async () => void c2.dispatchEvent(new MouseEvent("click", { bubbles: true, shiftKey: true })));
    expect(onSelect).not.toHaveBeenCalled();
    expect(bar()?.textContent).toContain(t("managed.picked", { n: 3 }));

    const archiveBtn = [...bar()!.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.includes(t("menu.archive")))!;
    await act(async () => archiveBtn.click());
    expect(archiveSpy).toHaveBeenCalledWith(["c0", "c1", "c2"], true);
    expect(bar()).toBeNull();

    await act(async () => root.unmount());
    host.remove();
    archiveSpy.mockRestore();
    setCarried("list", undefined);
    queryClient.clear();
  });
});
