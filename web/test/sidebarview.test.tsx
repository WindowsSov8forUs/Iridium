// The sidebar's two views (kumo, 2026-11-30): nested, folders in folders and groups in groups by
// their paths, worked out by the page (the server stores no nesting); flat, one level of each,
// same-named groups told apart by their parent folder's path. 新建子文件夹 only in the nested view.
import { Tooltip } from "@base-ui/react/tooltip";
import { QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { api, queryClient } from "../src/api/client";
import type { Session, SidebarView, Workspace } from "../src/api/types.gen";
import { t } from "../src/i18n";
import { Sidebar } from "../src/sidebar";
import { buildTree, flat, nameSuffixes, nestedIn, type Folder, type WsNode } from "../src/tree";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const S = (id: string, cwd: string, workspace: number, more: Partial<Session> = {}): Session => ({ id, agent: "claude", cwd, status: "idle", hosted: true, live: true, updatedAt: 0, title: id, workspace, ...more });

describe("nestedIn", () => {
  test("below another's folder, at the same computer, by whole names", () => {
    expect(nestedIn("/a/b", "/a")).toBe(true);
    expect(nestedIn("/a/b/c", "/a")).toBe(true);
    expect(nestedIn("/a", "/a")).toBe(false);
    expect(nestedIn("/a", "/a/b")).toBe(false);
    // Not a path boundary.
    expect(nestedIn("/a/bc", "/a/b")).toBe(false);
    expect(nestedIn("/a/b", "/a/bc")).toBe(false);
    // Trailing slashes.
    expect(nestedIn("/a/b/", "/a")).toBe(true);
    expect(nestedIn("/a/b", "/a/")).toBe(true);
    expect(nestedIn("/a/", "/a")).toBe(false);
    expect(nestedIn("/a/b", "/")).toBe(true);
  });
  test("at another computer: its own paths only", () => {
    expect(nestedIn("m:/a/b", "m:/a")).toBe(true);
    expect(nestedIn("m:/a/b", "/a")).toBe(false);
    expect(nestedIn("/a/b", "m:/a")).toBe(false);
    expect(nestedIn("m:/a/b", "n:/a")).toBe(false);
    expect(nestedIn("mm:/a/b", "m:/a")).toBe(false);
  });
  test("Windows paths", () => {
    expect(nestedIn("m:C:/Code/x", "m:C:/Code")).toBe(true);
    expect(nestedIn("m:C:/Code/x", "m:C:/")).toBe(true);
    expect(nestedIn("m:C:/Code", "m:D:/Code")).toBe(false);
    expect(nestedIn("m:C:/Codex", "m:C:/Code")).toBe(false);
    expect(nestedIn("m:C:/Code/x/", "m:C:/Code/")).toBe(true);
    expect(nestedIn("C:/Code/x", "C:/Code")).toBe(true);
    expect(nestedIn("m:C:/Code/x", "C:/Code")).toBe(false);
  });
});

/** A group as the tree draws it: its rows, its folders' groups, then those at its root. */
const shape = (w: WsNode): string => {
  const f = (x: Folder): string => `${x.name}${x.children.length || x.groups?.length ? `(${[...x.children.map(f), ...(x.groups ?? []).map(shape)].join(",")})` : ""}`;
  const inner = [...w.rows.map((r) => (r.kind === "session" ? r.s.id : `[${f(r.f)}]`)), ...(w.groups ?? []).map(shape)];
  return `${w.name}{${inner.join(",")}}`;
};

describe("the views", () => {
  const ws: Workspace[] = [
    { id: 1, name: "A", path: "/p/A" },
    { id: 2, name: "B", path: "/p/A/B" },
    { id: 3, name: "Y", path: "/p/A/x/y" },
    { id: 4, name: "R", path: "m:/p/A/r" },
    { id: 5, name: "u", path: "/home/u", only: true },
    { id: 6, name: "proj", path: "/home/u/proj" },
    { id: 7, name: "Bc", path: "/p/A/Bc/d" },
  ];
  const list = [
    S("a", "/p/A", 1),
    S("ax", "/p/A/x", 1),
    S("b", "/p/A/B", 2),
    S("bs", "/p/A/B/s", 2),
    S("bd", "/p/A/B/s/t", 2),
    S("y", "/p/A/x/y", 3),
    S("r", "/p/A/r", 4, { machine: "m", own: true }),
    S("u", "/home/u", 5),
    S("proj", "/home/u/proj", 6),
    S("bc", "/p/A/Bc/d", 7),
  ];
  test("nested: a group under the deepest group whose folder holds it, in that one's folder holding it; not across computers, nor under one of its own folder only", () => {
    const tr = buildTree(list, ws, "未归类", 0, new Map(), undefined, "nested");
    expect(tr.workspaces.map((w) => w.name)).toEqual(["A", "B", "Y", "R", "u", "proj", "Bc"]);
    expect(tr.top.map(shape)).toEqual(["A{a,[x(Y{y})],B{b,[s(t)]},Bc{bc}}", "R{r}", "u{u}", "proj{proj}"]);
    expect(Object.fromEntries(tr.up)).toEqual({ w2: ["w1"], w3: ["w1", "w1/x"], w7: ["w1"] });
    // Alt+↑↓ goes as drawn.
    expect(flat(tr).map((s) => s.id)).toEqual(["a", "ax", "y", "b", "bs", "bd", "bc", "r", "u", "proj"]);
  });
  test("flat: every group at the top, a folder a/b one row", () => {
    const tr = buildTree(list, ws, "未归类", 0, new Map(), undefined, "flat");
    expect(tr.top.map(shape)).toEqual(["A{a,[x]}", "B{b,[s],[s/t]}", "Y{y}", "R{r}", "u{u}", "proj{proj}", "Bc{bc}"]);
    expect(tr.up.size).toBe(0);
  });
  test("the order dragged to holds in both: at the top, and among those under one group", () => {
    const places = { groups: ["w7", "w4", "w2", "w1"], order: {}, pinned: [] };
    expect(buildTree(list, ws, "未归类", 0, new Map(), places, "nested").top.map(shape)).toEqual(["R{r}", "A{a,[x(Y{y})],Bc{bc},B{b,[s(t)]}}", "u{u}", "proj{proj}"]);
    expect(buildTree(list, ws, "未归类", 0, new Map(), places, "flat").top.map((w) => w.name)).toEqual(["Bc", "R", "B", "A", "Y", "u", "proj"]);
  });
});

describe("nameSuffixes", () => {
  const shown = (p: string) => (p.startsWith("/home/u") ? "~" + p.slice("/home/u".length) : p.includes(":") ? p.slice(p.indexOf(":") + 1).replace(/^\/home\/o/, "~") : p);
  const g = (id: number, name: string, root: string) => ({ key: `w${id}`, id, name, root });
  test("the fewest names of the parent folder that tell same-named groups apart; none for a name of one", () => {
    const got = nameSuffixes([g(1, "git", "/home/u/kumo/git"), g(2, "git", "/home/u/work/git"), g(3, "ir", "/home/u/ir")], shown);
    expect(Object.fromEntries(got)).toEqual({ w1: "kumo", w2: "work" });
  });
  test("more names where the last ones are alike; all of a path that takes all", () => {
    const got = nameSuffixes([g(1, "git", "/home/u/a/kumo/git"), g(2, "git", "/srv/kumo/git"), g(3, "git", "/home/u/b/kumo/git")], shown);
    expect(Object.fromEntries(got)).toEqual({ w1: "a/kumo", w2: "/srv/kumo", w3: "b/kumo" });
  });
  test("at two computers, the same path: the whole of it, ~ for a home", () => {
    const got = nameSuffixes([g(1, "git", "/home/u/kumo/git"), g(2, "git", "m:/home/o/kumo/git")], shown);
    expect(Object.fromEntries(got)).toEqual({ w1: "~/kumo", w2: "~/kumo" });
  });
  test("Windows paths and a drive's root", () => {
    const got = nameSuffixes([g(1, "x", "m:C:/Code/x"), g(2, "x", "m:D:/x"), g(3, "x", "/x")], shown);
    expect(Object.fromEntries(got)).toEqual({ w1: "Code", w2: "D:/", w3: "/" });
  });
});

describe("新建子文件夹 in the menus", () => {
  beforeEach(() => {
    vi.spyOn(api, "favorites").mockResolvedValue({ channels: [] });
    vi.spyOn(api, "apps").mockResolvedValue({ apps: [], logins: [], invites: [] });
    vi.spyOn(api, "me").mockResolvedValue({ id: "me", host: true } as never);
    // The host's page, known before it is drawn (a basic login's list has no group rows).
    queryClient.setQueryData(["me"], { id: "me", host: true });
    vi.spyOn(api, "workspaces").mockResolvedValue([]);
    vi.spyOn(api, "settings").mockResolvedValue({} as never);
  });
  afterEach(() => {
    vi.restoreAllMocks();
    queryClient.removeQueries({ queryKey: ["prefs"] });
    document.body.innerHTML = "";
  });

  // The items with words (not the colour dots), a picked one marked.
  const items = () => [...document.body.querySelectorAll<HTMLElement>('[role="menuitem"], [role="menuitemradio"]')].filter((el) => el.textContent).map((el) => `${el.textContent}${el.getAttribute("aria-checked") === "true" ? " ✓" : ""}`);

  async function menuOf(view: SidebarView, label: string): Promise<string[]> {
    queryClient.setQueryData(["prefs"], { sidebar: view });
    vi.spyOn(api, "prefs").mockResolvedValue({ sidebar: view });
    const list = [S("r", "/w", 1), S("s", "/w/sub", 1)];
    const tree = buildTree(list, [{ id: 1, name: "proj", path: "/w" }], "未归类", 0, new Map(), undefined, view);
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
    const row = [...host.querySelectorAll<HTMLElement>('[role="treeitem"]')].find((el) => el.textContent?.startsWith(label))!;
    expect(row).toBeTruthy();
    await act(async () => void row.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 10, clientY: 10 })));
    const got = items();
    await act(async () => root.unmount());
    return got;
  }

  test("nested: in the group's menu and the folder's; the view picked", async () => {
    const group = await menuOf("nested", "proj");
    expect(group).toContain(t("new.subFolder"));
    expect(group.slice(-2)).toEqual([t("menu.viewFlat"), `${t("menu.viewNested")} ✓`]);
    expect(await menuOf("nested", "sub")).toContain(t("new.subFolder"));
  });
  test("flat: in neither", async () => {
    const group = await menuOf("flat", "proj");
    expect(group).not.toContain(t("new.subFolder"));
    expect(group.slice(-2)).toEqual([`${t("menu.viewFlat")} ✓`, t("menu.viewNested")]);
    expect(await menuOf("flat", "sub")).not.toContain(t("new.subFolder"));
  });
});
