// Folding a sidebar group or folder folds any expanded sessions inside it (otae-c, 2026-11-27).
import { Tooltip } from "@base-ui/react/tooltip";
import { QueryClientProvider } from "@tanstack/react-query";
import { act, useState } from "react";
import { createRoot } from "react-dom/client";
import { beforeEach, describe, expect, test, vi } from "vitest";
import { api, queryClient } from "../src/api/client";
import type { Session, Side, SideRow } from "../src/api/types.gen";
import { aheadDone, warmTo } from "../src/chats";
import { setCarried } from "../src/store";
import { watchUnread } from "../src/unread";
import { Sidebar } from "../src/sidebar";
import { openPlace } from "../src/places";
import { buildTree, withNodes } from "../src/tree";

/** This machine's own page, logged in as a person (docs/node.md "本机"). */
const LOCAL_ME = { id: "home/o1", name: "kumo", app: "home", node: "home", login: "o1", local: true, public: false, usedToday: 0 };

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

  test("a folded group warms its visible favorite and todo, then a focus prepares the first hidden row", async () => {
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
        await vi.waitFor(() => expect(requests).toHaveLength(2), { timeout: 5000 });
      });
      expect(new Set(requests)).toEqual(new Set(["favorite", "todo"]));
      await act(async () => {
        host.querySelector<HTMLElement>('[data-flip="w:w1"]')!.focus();
        await aheadDone("hidden");
      });
      expect(requests.slice(2)).toEqual(["hidden"]);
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

  test.each(["local", "linked"])("folded past its first few, a group still shows my running channel, its %s agent at work", async (kind) => {
    const agent = { id: "ag", cwd: "/elsewhere", updatedAt: 1, agent: "claude", status: "running", hosted: true, live: true, in: ["ch"] } as Session;
    const linked = kind === "linked";
    const ch = { ...ses("ch", "/w", 2), agents: [{ session: "ag", agent: "claude", status: "running" }] } as Session;
    setCarried("side", side({ running: [row("ch")] }));
    const sessions = [...Array.from({ length: 8 }, (_, i) => ses(`r${i}`, "/w", 100 - i)), ch, ...(linked ? [] : [agent])];
    setCarried("list", sessions);
    const tree = buildTree(sessions, [{ id: 1, name: "proj", path: "/w" }], "未归类", 0);
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    await act(async () =>
      root.render(
        <QueryClientProvider client={queryClient}>
          <Tooltip.Provider>
            <Sidebar tree={tree} expanded={(k) => k !== "archive"} toggle={() => {}} more={() => 0} showMore={() => {}} foldBack={() => {}} selected="" onSelect={() => {}} phone={false} searching={false} search={null} onSearch={() => {}} confirms={[]} onConfirm={() => {}} wsPlus={(_w, el) => el} me={null} chatCode={() => {}} panelsCode={() => {}} />
          </Tooltip.Provider>
        </QueryClientProvider>,
      ),
    );
    const rows = [...host.querySelectorAll<HTMLElement>('[data-flip^="s:"]')].map((el) => el.dataset.flip);
    expect(rows).toContain("s:ch");
    expect(rows).not.toContain("s:r7");
    expect(rows).not.toContain("s:ag");
    expect(host.querySelector('[data-flip="s:ch"] [data-s="running"]')).not.toBeNull();
    await act(async () => root.unmount());
    host.remove();
    setCarried("list", undefined);
  });

  test.each([
    ["w1", "s:ch"], ["w1/sub", "s:ch"], ["fav", "fav:ch"],
  ])("selecting a row under folded %s keeps its ancestors folded", async (folded, clicked) => {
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
    function Harness() {
      const [selected, select] = useState("open");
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
    expect(find("s:open")).toBeTruthy();
    expect(find("s:busy")).toBeNull();
    await act(async () => setCarried("side", side({
      needs: [row("ch", { asked: true, mine: true }), row("mentioned", { at: "me", mine: true }), row("theirs", { asked: true })],
      done: [row("done")],
    })));
    for (const key of ["s:mentioned", "s:done", "fav:ch", "fav:done"]) expect(find(key)).toBeTruthy();
    for (const key of ["s:theirs", "fav:theirs", "s:busy", "s:remote/ch"]) expect(find(key)).toBeNull();
    if (folded === "w1") {
      await act(async () => setCarried("ats", { "remote/ch": { seq: 2, everyone: true } }));
      expect(find("s:remote/ch")).toBeNull();
      await act(async () => setCarried("ats", { "remote/ch": { seq: 3 } }));
      expect(find("s:remote/ch")).toBeTruthy();
      await act(async () => setCarried("ats", {}));
    }
    await act(async () => find(clicked)!.click());
    await act(async () => setCarried("side", side()));
    expect(find(clicked)).toBeTruthy(); // selected, even after the request is resolved
    expect(find("s:done")).toBeNull();
    expect(toggle).not.toHaveBeenCalled();
    await act(async () => openPlace({ path: "/w/sub" }));
    expect(toggle).toHaveBeenCalledWith("w1/sub");
    if (folded !== "w1/sub") expect(toggle).toHaveBeenCalledWith("w1");
    await act(async () => root.unmount());
    host.remove();
    unread.stop();
    setCarried("list", undefined);
  });

  test("one done with its work stays under the folded head till it is read and left (otae-c #1106)", async () => {
    const w = watchUnread(() => ({ chat: "", visible: true, focused: true }), async () => {});
    const agent = (status: string) => ({ id: "ag", cwd: "/elsewhere", updatedAt: 1, agent: "claude", status, hosted: true, live: true, in: ["ch"] }) as Session;
    const ch = { ...ses("ch", "/w", 2), agents: [{ session: "ag", agent: "claude" }] } as Session;
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    const draw = async (status: string) => {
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
              <Sidebar tree={tree} expanded={(k) => k !== "archive" && k !== "w1"} toggle={() => {}} more={() => 0} showMore={() => {}} foldBack={() => {}} selected="" onSelect={() => {}} phone={false} searching={false} search={null} onSearch={() => {}} confirms={[]} onConfirm={() => {}} wsPlus={(_w, el) => el} me={null} chatCode={() => {}} panelsCode={() => {}} />
            </Tooltip.Provider>
          </QueryClientProvider>,
        ),
      );
    };
    const rows = () => [...host.querySelectorAll<HTMLElement>('[data-flip^="s:"]')].map((el) => el.dataset.flip);
    await draw("running");
    expect(rows()).toEqual(["s:ch"]);
    // Done, its answer unread: still there.
    await act(async () => setCarried("unread", { ch: { read: 1, end: 3, n: 2 } }));
    // Side and the session list arrive independently; the old lamp may still say running.
    await act(async () => setCarried("side", side()));
    expect(rows()).toEqual(["s:ch"]);
    await draw("idle");
    expect(rows()).toEqual(["s:ch"]);
    // Read: folded away.
    await act(async () => setCarried("unread", { ch: { read: 3, end: 3, n: 0 } }));
    expect(rows()).toEqual([]);
    await act(async () => root.unmount());
    host.remove();
    w.stop();
    setCarried("list", undefined);
    setCarried("unread", undefined);
  });
});
