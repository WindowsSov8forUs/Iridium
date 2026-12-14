// A computer's page in 设置 (manage.tsx ComputerDetail): its owner, and who manages, change its
// face, its command lines and its folders by pressing them, connected now or not; anyone else reads
// them as text (kumo, 2026-12-08: one's own computer drawn as text, nothing to press).
import { Dialog } from "@base-ui/react/dialog";
import { Tooltip } from "@base-ui/react/tooltip";
import { QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { api, queryClient } from "../src/api/client";
import type { App, Computer, Login, Me } from "../src/api/types.gen";
import { t } from "../src/i18n";
import { ComputerDetail, SettingsWindow } from "../src/manage";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

// kumo-test, a guest here (who manages nothing), owner of the Mac; and another guest, not.
const OWNER: Me = { id: "home/k1", name: "kumo-test", app: "home", node: "home", login: "k1", web: true, admin: false, bash: false, public: true, usedToday: 0 };
const OTHER: Me = { ...OWNER, id: "home/k2", name: "other", login: "k2" };
const ADMIN: Me = { ...OWNER, id: "home/k3", name: "admin", login: "k3", admin: true, bash: true };
// Each as a login of this node in GET internal/apps (Login.id: its login ID).
const loginOf = (m: Me): Login => ({ app: m.app, id: m.login!, name: m.name, online: true, usedToday: 0 });
const MAC_M: Computer = { os: "darwin", arch: "arm64", home: "/Users/kumo", sep: "/", agents: [], seenAt: 1, shell: true, grant: true };
// Away now: what is pressed is told it is not connected, the keys there all the same.
const MAC: App = { id: "mac", name: "kumodeMacBoo", type: "computer", online: false, owner: { id: "k1", name: "kumo-test" }, computer: MAC_M } as App;

const roots: ReturnType<typeof createRoot>[] = [];
async function draw(node: ReactNode): Promise<HTMLDivElement> {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  roots.push(root);
  await act(async () =>
    root.render(
      <QueryClientProvider client={queryClient}>
        <Tooltip.Provider>{node}</Tooltip.Provider>
      </QueryClientProvider>,
    ),
  );
  return host;
}
const as = (me: Me) => queryClient.setQueryData(["me"], me);
const shellSwitch = (el: HTMLElement) => el.querySelector<HTMLButtonElement>(`button[role="switch"][aria-label="${t("apps.shell")}"]`);
const foldersLine = (el: HTMLElement) => [...el.querySelectorAll<HTMLButtonElement>("button[aria-expanded]")].find((b) => b.textContent?.startsWith(t("manage.folders")));
// 共享给: the settings' picker's line (guest.tsx GrantPicker), its rows in the page's portal.
const sharedLine = (el: HTMLElement) => [...el.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.startsWith(t("share.with")));
const keyOf = (el: HTMLElement, words: string) => [...el.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === words);
const faceKey = (el: HTMLElement) => el.querySelector<HTMLButtonElement>(`button[aria-label="${t("term.avatar")}"]`);
const deleteKey = (el: HTMLElement) => [...el.querySelectorAll("button")].find((b) => b.textContent?.includes(t("apps.deleteComputer")));

beforeEach(() => {
  queryClient.clear();
  localStorage.clear();
  queryClient.setQueryData(["apps"], { apps: [MAC], logins: [], invites: [] });
  vi.stubGlobal("fetch", async () => new Response("{}", { status: 404, headers: { "content-type": "application/json" } }));
});
afterEach(() => {
  for (const r of roots.splice(0)) act(() => r.unmount());
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});

describe("a computer's page", () => {
  test("its owner: its face, command lines and folders are keys, away or not", async () => {
    as(OWNER);
    const el = await draw(<ComputerDetail a={MAC} />);
    expect(faceKey(el)).toBeTruthy();
    expect(shellSwitch(el)?.getAttribute("aria-checked")).toBe("true");
    expect(foldersLine(el)?.textContent).toContain(t("grant.allFolders"));
    expect(deleteKey(el)).toBeTruthy();
  });

  test("a personal computer is locked to its single owner: no transfer, release, or sharing controls", async () => {
    as(OWNER);
    queryClient.setQueryData(["apps"], { apps: [MAC], logins: [loginOf(OWNER), loginOf(OTHER)], invites: [] });
    const el = await draw(<ComputerDetail a={MAC} />);
    expect(sharedLine(el)).toBeUndefined();
    expect(keyOf(el, t("apps.notMine"))).toBeUndefined();
    expect(el.querySelector(`button[aria-label="${t("machines.login")}"]`)).toBeNull();
    expect(el.querySelector(`button[aria-label="${t("access.master")}"]`)).toBeNull();
  });

  test("anyone other than the owner (including admins) has no controls on another user's personal computer", async () => {
    for (const viewer of [ADMIN, OTHER]) {
      as(viewer);
      const el = await draw(<ComputerDetail a={MAC} />);
      expect(faceKey(el)).toBeNull();
      expect(shellSwitch(el)).toBeNull();
      expect(foldersLine(el)).toBeUndefined();
      expect(sharedLine(el)).toBeUndefined();
      expect(deleteKey(el)).toBeUndefined();
    }
  });

  test("personal computers live under Me (not a top-level Computers sidebar section) with no sharing picker", async () => {
    as(OWNER);
    queryClient.setQueryData(["apps"], { apps: [MAC], logins: [loginOf(OWNER), loginOf(OTHER)], invites: [] });
    const el = await draw(<Dialog.Root open><SettingsWindow tab="computers" theme="auto" setTheme={() => {}} /></Dialog.Root>);
    // Connected Computers sidebar section is completely removed.
    expect(el.querySelector(`section[aria-label="${t("manage.connectedComputers")}"]`)).toBeNull();
    // Clicking the owner's computer inside Me opens its detail with owner controls and no sharing picker.
    const row = el.querySelector<HTMLElement>(`[data-flip="item:computer:${MAC.id}"]`)!;
    expect(row).toBeTruthy();
    await act(async () => row.click());
    expect(shellSwitch(el)?.getAttribute("aria-checked")).toBe("true");
    expect(sharedLine(el)).toBeUndefined();
    expect(deleteKey(el)).toBeTruthy();
  });

  test("an incoming Link shows its received summary as read-only independently of a computer with the same name", async () => {
    as(OWNER);
    const incoming: App = {
      id: "east",
      name: MAC.name,
      type: "iridium",
      online: true,
      usedToday: 0,
      linkGrant: { admin: false, bash: true },
      received: { on: true, users: [{ who: OWNER.id, admin: false, bash: true }], offered: [], all: true, groups: [] },
    };
    queryClient.setQueryData(["apps"], { apps: [MAC, incoming], logins: [loginOf(OWNER), loginOf(OTHER)], invites: [] });
    const el = await draw(
      <Dialog.Root open>
        <SettingsWindow tab="machines" theme="auto" setTheme={() => {}} />
      </Dialog.Root>,
    );
    expect(el.querySelector(`section[aria-label="${t("manage.connectedComputers")}"]`)).toBeNull();
    const linkGroup = el.querySelector('section[aria-label="Link"]')!;
    const peer = linkGroup.querySelector<HTMLElement>(`[aria-label="${MAC.name}"]`)!;
    await act(async () => peer.click());
    expect(peer.matches('[aria-current="true"],[aria-selected="true"]')).toBe(true);
    expect(el.querySelector(`[aria-label="${t("nav.back")}"]`)).toBeNull();
    expect(el.querySelector(`button[aria-label="${t("machines.addUser")}"]`)).toBeNull();
  });

  test("its folders: one taken off (not its last), or all of them again", async () => {
    as(OWNER);
    const grant = vi.spyOn(api, "grantMachine").mockResolvedValue(MAC_M);
    const two = { ...MAC, computer: { ...MAC_M, roots: ["/Users/kumo/a", "/Users/kumo/b"] } } as App;
    queryClient.setQueryData(["apps"], { apps: [two], logins: [], invites: [] });
    const el = await draw(<ComputerDetail a={two} />);
    await act(async () => foldersLine(el)!.click());
    const offs = el.querySelectorAll<HTMLButtonElement>(`button[aria-label="${t("grant.takeOff")}"]`);
    expect(offs.length).toBe(2);
    await act(async () => offs[1].click());
    expect(grant).toHaveBeenLastCalledWith("mac", { roots: ["/Users/kumo/a"], only: true });
    const all = [...el.querySelectorAll<HTMLElement>("[role=treeitem]")].find((b) => b.textContent === t("grant.allFolders"));
    expect(all).toBeTruthy();
    await act(async () => all!.click());
    expect(grant).toHaveBeenLastCalledWith("mac", { roots: [], only: true });
  });
});
