// New channel creation (#15): opens Hand whole on frame 0 without waiting on IndexedDB / GET /first,
// keeps sidebar scroll even when workspace is 0/undefined, and settles making:N -> real id in one pass.
import { Tooltip } from "@base-ui/react/tooltip";
import { QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { api, knowMe, queryClient } from "../src/api/client";
import type { Session } from "../src/api/types.gen";
import { listKept } from "../src/chat/channel/adding";
import { ChannelPage } from "../src/chat/channel/page";
import { isWhole } from "../src/chats";
import { newChannelAt } from "../src/create";
import { making, reset } from "../src/pending";
import { knowApps } from "../src/places";
import { Sidebar } from "../src/sidebar";
import { getCarried, setCarried } from "../src/store";
import { buildTree } from "../src/tree";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const LOCAL_ME = { id: "home/o1", name: "kumo", app: "home", node: "home", login: "o1", local: true, public: false, admin: true, bash: true, usedToday: 0 };

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  vi.spyOn(globalThis, "fetch").mockImplementation(() => new Promise(() => {}));
  reset();
  knowMe(LOCAL_ME);
  knowApps({
    ownName: "Kumo-2",
    apps: [{ id: "host" }],
  });
  queryClient.setQueryData(["me"], LOCAL_ME);
  queryClient.setQueryData(["apps"], {
    apps: [{ id: "host", name: "Kumo-2", host: true, online: true, computer: { os: "linux", arch: "amd64" } }],
    logins: [{ app: "home", id: "o1", name: "kumo" }],
    invites: [],
  });
  queryClient.setQueryData(["agents"], [{ agent: "claude", name: "Claude", missing: false }]);
  queryClient.setQueryData(["roles", 0], [{ id: "r1", name: "Mr_Jun", agent: "claude", model: "claude-opus-4-6" }]);
  setCarried("roles", 0);
  setCarried("list", []);
  setCarried("side", undefined);
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
  vi.restoreAllMocks();
});

test("newChannelAt keeps sidebar scroll in workspace 0 and draws Hand on frame 0 without awaiting /first", async () => {
  vi.spyOn(api, "create").mockResolvedValue({ id: "ch-brand-new" } as never);
  const firstSpy = vi.spyOn(api, "first").mockImplementation(() => new Promise(() => {}));
  vi.spyOn(api, "session").mockImplementation(() => new Promise(() => {}));
  vi.spyOn(api, "members").mockImplementation(() => new Promise(() => {}));
  vi.spyOn(api, "agentChoices").mockResolvedValue({ models: [] } as never);

  const id = await newChannelAt("/work", undefined, 0);
  expect(id).toBe("ch-brand-new");
  // Even with workspace = 0 (or undefined), sidebar scroll is kept still.
  expect(listKept("ch-brand-new")).toBe(true);
  // First screen and carried state are immediately whole without waiting on IndexedDB or GET /first.
  expect(isWhole("ch-brand-new")).toBe(true);
  expect(getCarried("session:ch-brand-new")).toBeTruthy();

  act(() => {
    root.render(
      <QueryClientProvider client={queryClient}>
        <Tooltip.Provider>
          <ChannelPage id="ch-brand-new" record={() => {}} />
        </Tooltip.Provider>
      </QueryClientProvider>,
    );
  });

  // Synchronously on frame 0 (while api.first / api.session / api.members never resolved), Hand is visible with cached role cards!
  expect(firstSpy).not.toHaveBeenCalled();
  expect(host.textContent).toContain("Mr_Jun");
});

test("sidebar creating a channel drops old peeking row at frame 0 instead of bouncing down then up", async () => {
  queryClient.setQueryData(["favorites"], { channels: [] });
  queryClient.setQueryData(["workspaces"], []);
  queryClient.setQueryData(["settings"], {});
  const scrollSpy = vi.spyOn(HTMLElement.prototype, "scrollIntoView");

  const ses = (id: string, updatedAt: number): Session =>
    ({ id, cwd: "/w", updatedAt, agent: "" as never, status: "idle", hosted: false, live: false, workspace: 1, channel: true }) as Session;

  setCarried("list", [ses("old-selected", 10)]);

  let resolveCreate!: (v: { id: string }) => void;
  vi.spyOn(api, "create").mockImplementation(
    () =>
      new Promise<{ id: string }>((r) => {
        resolveCreate = r;
      }) as never,
  );

  const renderSidebar = async (selected: string) => {
    const list = getCarried<Session[]>("list") ?? [];
    const tree = buildTree(list, [{ id: 1, name: "proj", path: "/w" }], "未归类", 0);
    await act(async () => {
      root.render(
        <QueryClientProvider client={queryClient}>
          <Tooltip.Provider>
            <Sidebar
              tree={tree}
              expanded={() => false}
              toggle={() => {}}
              more={() => 0}
              showMore={() => {}}
              foldBack={() => {}}
              selected={selected}
              onSelect={() => {}}
              phone={false}
              searching={false}
              search={null}
              onSearch={() => {}}
              confirms={[]}
              onConfirm={() => {}}
              wsPlus={(_w, el) => el}
              chatCode={() => {}}
              panelsCode={() => {}}
              me={null}
            />
          </Tooltip.Provider>
        </QueryClientProvider>,
      );
    });
  };

  // Initial: w1 is folded, old-selected peeks out (1 session row).
  await renderSidebar("old-selected");
  const visibleRows = () => [...host.querySelectorAll<HTMLElement>('[data-flip^="s:"]')].map((el) => el.dataset.flip);
  expect(visibleRows()).toEqual(["s:old-selected"]);

  // t=0ms: user clicks +, making() inserts temporary row while newChannelAt -> POST /sessions is in flight.
  let p!: Promise<string | null>;
  act(() => {
    p = making({ agent: "" as never, cwd: "/w", workspace: 1, channel: true, status: "idle", hosted: false, live: false, updatedAt: 100 }, () => newChannelAt("/w", undefined, 0));
  });
  await renderSidebar("old-selected");
  // Must already have swapped old-selected out for making:1 (1 row, NOT 2 rows that later collapse back to 1!).
  expect(visibleRows()).toHaveLength(1);
  expect(visibleRows()[0]).toMatch(/^s:making:/);

  // t=120ms: POST /sessions resolves -> ch-settled, route selects ch-settled.
  await act(async () => {
    resolveCreate({ id: "ch-settled" });
    await p;
  });
  await renderSidebar("ch-settled");
  expect(visibleRows()).toEqual(["s:ch-settled"]);
  expect(scrollSpy).not.toHaveBeenCalled();
});
