// The desktop app's other Iridiums (side.ts, internal/desktop/side.go): in the favorites' block
// after this one's, in the rail's order, no heads (otae-c #821), each row with its Iridium's face;
// a row pressed asks the app to show its Iridium at it. 待办: its count of what needs me, here
// and there, and its parts.
import { Tooltip } from "@base-ui/react/tooltip";
import { QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { api, queryClient } from "../src/api/client";
import { setCarried } from "../src/store";
import type { Need, Session, Side, SideRow } from "../src/api/types.gen";
import { Sidebar } from "../src/sidebar";
import { buildTree } from "../src/tree";
import { setFavorite } from "../src/favorites";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const LOCAL_ME = { id: "home/o1", name: "kumo", app: "home", node: "home", login: "o1", local: true, public: false, usedToday: 0 };
const ses = (id: string, updatedAt: number) =>
  ({ id, title: id, cwd: "/w", updatedAt, agent: "claude", status: "idle", hosted: false, live: false, workspace: 1, channel: true }) as Session;
const row = (id: string, more: Partial<SideRow> = {}): SideRow => ({ id, title: id, agent: "claude", lamp: "idle", updatedAt: 5, ...more });
const side = (more: Partial<Side> = {}): Side => ({ needs: [], done: [], running: [], favs: [], ...more });
const tell = (detail: unknown) => window.dispatchEvent(new CustomEvent("ir-app", { detail }));

const invoke = vi.fn();
beforeEach(() => {
  setCarried("side", undefined);
  tell({ side: { self: "", servers: [] } });
  vi.spyOn(api, "favorites").mockResolvedValue({ channels: [] });
  vi.spyOn(api, "apps").mockResolvedValue({ apps: [], logins: [], invites: [] });
  vi.spyOn(api, "workspaces").mockResolvedValue([]);
  vi.spyOn(api, "settings").mockResolvedValue({} as never);
  queryClient.setQueryData(["me"], LOCAL_ME);
  (window as unknown as { _wails: unknown })._wails = { invoke };
});
afterEach(() => (localStorage.clear(), vi.restoreAllMocks(), invoke.mockReset()));

const mount = async (confirms: Need[] = [], favoritesOpen = true) => {
  const sessions = [ses("mine", 9), ses("asks", 8), ses("ended", 7)];
  setCarried("list", sessions);
  const tree = buildTree(sessions, [{ id: 1, name: "proj", path: "/w" }], "未归类", 0);
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  await act(async () =>
    root.render(
      <QueryClientProvider client={queryClient}>
        <Tooltip.Provider>
          <Sidebar tree={tree} expanded={(key) => key !== "fav" || favoritesOpen} toggle={() => {}} more={() => 0} showMore={() => {}} foldBack={() => {}} selected="" onSelect={() => {}} phone={false} searching={false} search={null} onSearch={() => {}} confirms={confirms} onConfirm={() => {}} wsPlus={(_w, el) => el} me={null} chatCode={() => {}} panelsCode={() => {}} />
        </Tooltip.Provider>
      </QueryClientProvider>,
    ),
  );
  return { host, done: async () => (await act(async () => root.unmount()), host.remove()) };
};
const flips = (el: ParentNode) => [...el.querySelectorAll<HTMLElement>("[data-flip]")].map((x) => x.dataset.flip);

test("other Iridiums' favorites after this one's, no heads", async () => {
  const { host, done } = await mount();
  await act(async () =>
    tell({
      side: {
        self: "http://a",
        servers: [
          { url: "http://a", title: "此电脑", local: true, up: true, side: side({}) },
          { url: "http://b", title: "霓虹", up: true, side: side({ done: [row("qq", { unread: 3, where: "ir" })], favs: [row("qq", { unread: 3 }), row("readme")] }) },
          { url: "http://c", title: "Star", up: false, out: true },
        ],
      },
    }),
  );
  await act(async () => setFavorite("mine", true));
  expect(flips(host).filter((f) => f?.startsWith("srv:") || f?.startsWith("fav"))).toEqual(["fav", "fav:mine", "fav:http://b#qq", "fav:http://b#readme"]);
  const qq = host.querySelector<HTMLElement>('[data-flip="fav:http://b#qq"]')!;
  // Its Iridium's face on it, the first of its name drawn (none fetched).
  expect(qq.textContent).toContain("霓");
  // Pressed: its chat read ahead in its Iridium's page first (otae-c #558), then that one shown.
  await act(async () => qq.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true, pointerType: "mouse" })));
  expect(invoke).toHaveBeenCalledWith(`ir:side:${JSON.stringify({ op: "ahead", server: "http://b", id: "qq", press: true })}`);
  await act(async () => qq.click());
  expect(invoke).toHaveBeenCalledWith(`ir:side:${JSON.stringify({ op: "open", server: "http://b", id: "qq" })}`);
  await done();
});

test("待办: what needs me counted, its parts", async () => {
  const ask = { id: "n1", kind: "invite", title: "邀请" } as unknown as Need;
  // "mine" in 需要你 for an @ alone (otae-c #1042): counted, its lamp not lit amber.
  setCarried("side", side({ needs: [row("asks", { asked: true }), row("mine", { at: "me", unread: 1 })], done: [row("ended")], asks: 1 }));
  const { host, done } = await mount([ask]);
  await act(async () =>
    tell({
      side: {
        self: "http://a",
        servers: [
          { url: "http://a", title: "此电脑", local: true, up: true, side: side({}) },
          { url: "http://b", title: "霓虹", up: true, side: side({ needs: [row("qq")], running: [row("go")], asks: 2 }) },
        ],
      },
    }),
  );
  // This one's ask of no row (as its server counts it), its row waiting, its @, the other's, its 2 asks: 6.
  const key = host.querySelector<HTMLElement>('[aria-label^="Inbox"]')!;
  expect(key.textContent).toBe("6");
  await act(async () => key.click());
  const pop = document.body.querySelector<HTMLElement>("[data-flip='in:asks']")!.closest<HTMLElement>("[role=dialog]") ?? document.body;
  expect(flips(pop).filter((f) => f?.startsWith("in:"))).toEqual(["in:c:n1", "in:asks", "in:mine", "in:http://b#qq", "in:ended", "in:http://b#go"]);
  const lit = (f: string) => !!pop.querySelector(`[data-flip='${f}'] [data-s='needs']`);
  expect([lit("in:asks"), lit("in:mine")]).toEqual([true, false]);
  expect(pop.textContent).toContain("2 requests");
  setCarried("side", undefined);
  await done();
});


test("folded cross-server favorites follow each login's side even when row IDs match", async () => {
  const { host, done } = await mount([], false);
  const favorites = [row("ch", { lamp: "running" }), row("ask", { lamp: "waiting" }), row("end", { unread: 1 }), row("mention")];
  await act(async () => tell({ side: { self: "a", servers: [
    { url: "b", up: true, title: "B", side: side({ favs: favorites, running: [row("ch")], needs: [row("ask", { asked: true, mine: true }), row("mention", { at: "me" })], done: [row("end")] }) },
    { url: "c", up: true, title: "C", side: side({ favs: favorites, needs: [row("ask", { asked: true })] }) },
  ] } }));
  expect(flips(host).filter((k) => k?.startsWith("fav:"))).toEqual(["fav:b#ch", "fav:b#ask", "fav:b#end", "fav:b#mention"]);
  await done();
});

test("completed badge counts unread rows here and elsewhere and yields to requests", async () => {
  setCarried("side", side({ done: [row("ended")] }));
  const { host, done } = await mount();
  const remote = (rows: SideRow[]) => tell({ side: { self: "a", servers: [
    { url: "b", up: true, title: "B", side: side({ done: rows }) },
  ] } });
  await act(async () => remote([row("read", { unread: 3 })]));
  const key = host.querySelector<HTMLElement>('button[aria-label^="Inbox"]')!;
  expect(key.textContent).toBe("2");
  expect(key.getAttribute("aria-label")).toBe("Inbox, Done 2");
  await act(async () => key.click());
  await act(async () => document.body.querySelector<HTMLElement>('[data-flip="in:b#read"]')!.click());
  await act(async () => remote([])); // the opened row is held in the inbox as read
  expect(key.textContent).toBe("1");
  await act(async () => setCarried("side", side({ needs: [row("asks")], done: [row("ended")] })));
  expect(key.getAttribute("aria-label")).toBe("Inbox, 1");
  await act(async () => setCarried("side", side()));
  expect(key.textContent).toBe("");
  expect(key.getAttribute("aria-label")).toBe("Inbox");
  await done();
});
