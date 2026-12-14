// Web sidebar isolation & empty favorites behavior:
//  - Cross-server favorites and inbox items are NEVER injected into a server's web sidebar/inbox
//    (they live in the desktop app's standalone Hub window instead).
//  - When favorites has nothing in it, the Favorites block is completely hidden at the top.
import { Tooltip } from "@base-ui/react/tooltip";
import { QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { api, queryClient } from "../src/api/client";
import type { Need, Session, Side, SideRow } from "../src/api/types.gen";
import { setFavorite } from "../src/favorites";
import { Sidebar } from "../src/sidebar";
import { setCarried } from "../src/store";
import { buildTree } from "../src/tree";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const LOCAL_ME = { id: "home/o1", name: "kumo", app: "home", node: "home", login: "o1", local: true, public: false, admin: true, bash: true, usedToday: 0 };
const ses = (id: string, updatedAt: number, more: Partial<Session> = {}) =>
  ({ id, title: id, cwd: "/w", updatedAt, agent: "claude", status: "idle", hosted: false, live: false, workspace: 1, channel: true, ...more }) as Session;
const row = (id: string, more: Partial<SideRow> = {}): SideRow => ({ id, title: id, agent: "claude", lamp: "idle", updatedAt: 5, ...more });
const side = (more: Partial<Side> = {}): Side => ({ needs: [], done: [], running: [], favs: [], ...more });
const tell = (detail: unknown) => window.dispatchEvent(new CustomEvent("ir-app", { detail }));

const invoke = vi.fn();
beforeEach(() => {
  setCarried("side", undefined);
  queryClient.clear();
  vi.spyOn(api, "favorites").mockResolvedValue({ channels: [] });
  vi.spyOn(api, "putFavorites").mockImplementation(async (channels) => ({ channels }));
  vi.spyOn(api, "apps").mockResolvedValue({ apps: [], logins: [], invites: [] });
  vi.spyOn(api, "workspaces").mockResolvedValue([]);
  vi.spyOn(api, "settings").mockResolvedValue({} as never);
  queryClient.setQueryData(["me"], LOCAL_ME);
  (window as unknown as { _wails: unknown })._wails = { invoke };
});
afterEach(() => (localStorage.clear(), vi.restoreAllMocks(), invoke.mockReset()));

const mount = async (confirms: Need[] = [], sessions: Session[] = [ses("mine", 9), ses("asks", 8), ses("ended", 7)]) => {
  setCarried("list", sessions);
  const tree = buildTree(sessions, [{ id: 1, name: "proj", path: "/w" }], "未归类", 0);
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  await act(async () =>
    root.render(
      <QueryClientProvider client={queryClient}>
        <Tooltip.Provider>
          <Sidebar
            tree={tree}
            expanded={() => true}
            toggle={() => {}}
            more={() => 0}
            showMore={() => {}}
            foldBack={() => {}}
            selected=""
            onSelect={() => {}}
            phone={false}
            searching={false}
            search={null}
            onSearch={() => {}}
            confirms={confirms}
            onConfirm={() => {}}
            wsPlus={(_w, el) => el}
            me={null}
            chatCode={() => {}}
            panelsCode={() => {}}
          />
        </Tooltip.Provider>
      </QueryClientProvider>,
    ),
  );
  return { host, done: async () => (await act(async () => root.unmount()), host.remove()) };
};

const flips = (el: ParentNode) => [...el.querySelectorAll<HTMLElement>("[data-flip]")].map((x) => x.dataset.flip);

test("favorites block is completely hidden when empty and never injects other servers' favorites", async () => {
  const { host, done } = await mount();
  // Even if an old/stray side event arrives over ir-app, sidebar ignores it completely.
  await act(async () =>
    tell({
      side: {
        self: "http://a",
        servers: [
          { url: "http://b", title: "霓虹", up: true, side: side({ favs: [row("qq"), row("readme")] }) },
        ],
      },
    }),
  );
  expect(flips(host).filter((f) => f?.startsWith("fav"))).toEqual([]);

  // Favoriting a local channel shows the Favorites block; unfavoriting hides it again.
  await act(async () => setFavorite("mine", true));
  expect(flips(host).filter((f) => f?.startsWith("fav"))).toEqual(["fav", "fav:mine"]);

  await act(async () => setFavorite("mine", false));
  expect(flips(host).filter((f) => f?.startsWith("fav"))).toEqual([]);
  await done();
});

test("favorites block stays hidden when only archived channels are in favorites", async () => {
  const { host, done } = await mount([], [ses("arch", 9, { archived: true })]);
  await act(async () => setFavorite("arch", true));
  expect(flips(host).filter((f) => f?.startsWith("fav"))).toEqual([]);
  await done();
});

test("local inbox shows only this server's needs, done, and running without cross-server injection", async () => {
  const ask = { id: "n1", kind: "invite", title: "邀请" } as unknown as Need;
  setCarried("side", side({ needs: [row("asks", { asked: true }), row("mine", { at: "me", unread: 1 })], done: [row("ended")], asks: 1 }));
  const { host, done } = await mount([ask]);
  await act(async () =>
    tell({
      side: {
        self: "http://a",
        servers: [
          { url: "http://b", title: "霓虹", up: true, side: side({ needs: [row("qq")], running: [row("go")], asks: 2 }) },
        ],
      },
    }),
  );

  // Only this server's 1 ask + 2 needs = 3 (none from http://b).
  const key = host.querySelector<HTMLElement>('button[aria-label^="Inbox"]')!;
  expect(key.textContent).toBe("3");
  await act(async () => key.click());
  const pop = document.body.querySelector<HTMLElement>("[data-flip='in:asks']")!.closest<HTMLElement>("[role=dialog]") ?? document.body;
  expect(flips(pop).filter((f) => f?.startsWith("in:"))).toEqual(["in:c:n1", "in:asks", "in:mine", "in:ended"]);
  setCarried("side", undefined);
  await done();
});
