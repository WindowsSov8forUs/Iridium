// A group at a computer joined here goes grey while that computer is not connected (kumo,
// 2026-12-09), as a node's group does: its row, its channels, its owner's badge; 已断开 after its
// name, its "+" taking no press, saying why; its channels still opened. One gone as the page opens
// is grey at once; one seen connected, once it has stayed gone (machines.tsx useAway); back as soon
// as it is connected again.
import { Tooltip } from "@base-ui/react/tooltip";
import { QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { api, queryClient } from "../src/api/client";
import type { Apps, Session, Workspace } from "../src/api/types.gen";
import { t } from "../src/i18n";
import { AWAY_AFTER } from "../src/machines";
import { Sidebar } from "../src/sidebar";
import { buildTree } from "../src/tree";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const S = (id: string, cwd: string, workspace: number, more: Partial<Session> = {}): Session => ({ id, agent: "claude", cwd, status: "idle", hosted: true, live: false, updatedAt: 0, title: id, workspace, channel: true, ...more });
const computer = (os: string, home: string) => ({ os, home, sep: "/", agents: [], seenAt: 0 });
const apps = (id: string, online: boolean): Apps => ({
  apps: [
    { id: "host", name: "otae", host: true, online: true, usedToday: 0, computer: computer("linux", "/home/iridium") },
    { id, name: "kumo-mac", type: "computer", online, usedToday: 0, computer: computer("darwin", "/Users/kumo"), owner: { id: "u1", name: "Ann" } },
  ],
  logins: [{ app: "home", id: "u1", name: "Ann", avatar: "/ann.png" } as Apps["logins"][number]],
  invites: [],
});
const ws = (id: string, offline: boolean): Workspace[] => [
  { id: 1, name: "proj", path: "/w/proj" },
  { id: 2, name: "app", path: `${id}:/Users/kumo/app`, computer: id, computerName: "kumo-mac", folder: "/Users/kumo/app", ...(offline ? { offline } : {}) },
];
const list = (id: string, offline: boolean) => [S("a", "/w/proj", 1), S("r", "/Users/kumo/app", 2, { computer: id, own: true, ...(offline ? { offline } : {}) })];

beforeEach(() => {
  vi.spyOn(globalThis, "fetch").mockImplementation(async () => new Response("{}", { status: 404 }));
  vi.spyOn(api, "favorites").mockResolvedValue({ channels: [] });
  vi.spyOn(api, "me").mockResolvedValue({ id: "me", app: "home", login: "me", local: true, admin: true, bash: true } as never);
  queryClient.setQueryData(["me"], { id: "me", app: "home", login: "me", local: true, admin: true, bash: true });
  vi.spyOn(api, "workspaces").mockResolvedValue([]);
  vi.spyOn(api, "settings").mockResolvedValue({} as never);
});
afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});

/** The sidebar as the stream has it now: computer id connected or not, the groups saying so. */
async function draw(root: Root, id: string, online: boolean, selected = "") {
  vi.spyOn(api, "apps").mockResolvedValue(apps(id, online));
  queryClient.setQueryData(["apps"], apps(id, online));
  const tree = buildTree(list(id, !online), ws(id, !online), "未归类", 0, new Map());
  await act(async () =>
    root.render(
      <QueryClientProvider client={queryClient}>
        <Tooltip.Provider>
          <Sidebar tree={tree} expanded={() => true} toggle={() => {}} more={() => 0} showMore={() => {}} foldBack={() => {}} selected={selected} onSelect={onSelect} phone={false} searching={false} search={null} onSearch={() => {}} confirms={[]} onConfirm={() => {}} wsPlus={(_w, el) => el} me={null} chatCode={() => {}} panelsCode={() => {}} />
        </Tooltip.Provider>
      </QueryClientProvider>,
    ),
  );
}
const onSelect = vi.fn();

function mount() {
  const host = document.createElement("div");
  document.body.append(host);
  return { host, root: createRoot(host) };
}

/** What the page shows of the group at the computer, and of this computer's. */
function seen(host: HTMLElement) {
  const group = host.querySelector<HTMLElement>('[data-flip="w:w2"]')!;
  const chan = host.querySelector<HTMLElement>('[data-flip="s:r"]')!;
  const here = host.querySelector<HTMLElement>('[data-flip="w:w1"]')!;
  const plus = group.querySelector<HTMLButtonElement>(`[aria-label="${t("nav.newHere", { ws: "app" })}"]`)!;
  return {
    grey: group.classList.contains("opacity-60"),
    said: group.textContent?.includes(t("status.offline")) ?? false,
    badge: group.querySelector("[data-owner]")?.hasAttribute("data-off") ?? false,
    chanGrey: chan.classList.contains("opacity-60"),
    plusOff: plus.disabled,
    hereGrey: here.classList.contains("opacity-60") || !!here.textContent?.includes(t("status.offline")),
    chan,
  };
}

test("gone as the page opens: grey at once, its channels read; back as soon as it connects", async () => {
  const { host, root } = mount();
  await draw(root, "mA", false);
  let s = seen(host);
  expect(s).toMatchObject({ grey: true, said: true, badge: true, chanGrey: true, plusOff: true, hereGrey: false });
  // Its channels opened all the same.
  onSelect.mockClear();
  await act(async () => s.chan.click());
  expect(onSelect).toHaveBeenCalledWith("r");

  await draw(root, "mA", true);
  s = seen(host);
  expect(s).toMatchObject({ grey: false, said: false, badge: false, chanGrey: false, plusOff: false, hereGrey: false });
  await act(async () => root.unmount());
});

test("seen connected, then gone: grey once it stays gone, back at once", async () => {
  const { host, root } = mount();
  await draw(root, "mB", true);
  expect(seen(host)).toMatchObject({ grey: false, said: false, badge: false, chanGrey: false, plusOff: false });

  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
  await draw(root, "mB", false);
  // Gone a moment is not said gone.
  expect(seen(host)).toMatchObject({ grey: false, said: false, plusOff: false });
  await act(async () => void vi.advanceTimersByTime(AWAY_AFTER));
  expect(seen(host)).toMatchObject({ grey: true, said: true, badge: true, chanGrey: true, plusOff: true, hereGrey: false });

  await draw(root, "mB", true);
  expect(seen(host)).toMatchObject({ grey: false, said: false, badge: false, chanGrey: false, plusOff: false });
  await act(async () => root.unmount());
});
