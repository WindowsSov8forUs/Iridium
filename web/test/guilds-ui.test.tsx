import { Tooltip } from "@base-ui/react/tooltip";
import { QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { api, queryClient, speakAs } from "../src/api/client";
import type { Guilds, Session } from "../src/api/types.gen";
import { newChannel } from "../src/create";
import { WorkingDirectory } from "../src/directory";
import { createGroup, makeGroup } from "../src/guilds";
import { GroupEdit } from "../src/groupedit";
import { t } from "../src/i18n";
import { setOwnNode } from "../src/places";
import { reset } from "../src/pending";
import { Sidebar } from "../src/sidebar";
import { getCarried, setCarried } from "../src/store";
import { buildTree, groupHolding, madeByHand, withNodes } from "../src/tree";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
const group = { id: 7, name: "Research", path: "", avatar: "/g.png" };
const room = {
  id: "room",
  workspace: group.id,
  channel: true,
  cwd: "/home/me/Iridium",
  agent: "claude",
  hosted: false,
  live: false,
  status: "idle",
  updatedAt: 1,
} as Session;
const owner = { id: "home/me", node: "home", name: "Me", login: "me", app: "home", bash: true };
let host: HTMLDivElement;
let root: ReturnType<typeof createRoot>;

async function draw(content: ReactNode) {
  await act(async () =>
    root.render(
      <QueryClientProvider client={queryClient}>
        <Tooltip.Provider>{content}</Tooltip.Provider>
      </QueryClientProvider>,
    ),
  );
}
beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  queryClient.clear();
  speakAs("home", "me");
  setOwnNode("Home");
  queryClient.setQueryData(["me"], owner);
  vi.spyOn(api, "me").mockResolvedValue(owner as never);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  reset();
  setCarried("list", undefined);
  setCarried("guilds", undefined);
  madeByHand.clear();
  queryClient.clear();
  speakAs("", "");
});

test("an unbound group survives a reload and owns its channels without claiming their folders", async () => {
  const other = { id: 3, name: "Project", path: "/work" };
  setCarried("guilds", { guilds: [other], folders: [], order: ["w3"] });
  vi.spyOn(api, "newGuild").mockResolvedValue(group);
  await createGroup({ name: group.name });
  const state = getCarried<Guilds>("guilds")!;
  expect(state.guilds).toEqual([other, group]);
  expect(state.order).toEqual(["w3"]);
  madeByHand.clear();
  const empty = buildTree([], state.guilds, "");
  expect(empty.top.map((w) => w.id)).toEqual([7]);
  const tree = buildTree([room], state.guilds, "");
  expect(tree.top[0]).toMatchObject({ avatar: group.avatar, rows: [{ kind: "session", s: room }] });
  expect(groupHolding(tree.top, "")).toBeUndefined();
  expect(groupHolding(tree.top, room.cwd)).toBeUndefined();
  const remote = withNodes(tree, [{ ...group, node: "far", avatar: "/there.png" }], [{ ...room, node: "far", id: "far/ch" }]);
  expect(remote.top.find((x) => x.node === "far")?.avatar).toBe("/there.png");
  const create = vi.spyOn(api, "create").mockResolvedValue({ id: "second" });
  await newChannel("", [], 7);
  expect(create).toHaveBeenCalledWith(expect.objectContaining({ workspace: 7, cwd: "" }));
});

test("a folder becomes a group with inline naming, and neither menu nor card offers edit group", async () => {
  const folder = { id: 7, path: "/work/project", name: "project" };
  vi.spyOn(api, "newGuild").mockResolvedValue(folder);
  vi.spyOn(api, "apps").mockResolvedValue({ apps: [], logins: [], invites: [] });
  vi.spyOn(api, "favorites").mockResolvedValue({ channels: [] });
  const patch = vi.spyOn(api, "patchGuild").mockResolvedValue({ ok: true });
  await makeGroup({ path: folder.path });
  const tree = buildTree([], getCarried<Guilds>("guilds")!.guilds, "");
  await draw(
    <Sidebar
      tree={tree}
      expanded={() => true}
      toggle={vi.fn()}
      more={() => 0}
      showMore={vi.fn()}
      foldBack={vi.fn()}
      selected=""
      onSelect={vi.fn()}
      phone={false}
      searching={false}
      search={null}
      onSearch={vi.fn()}
      confirms={[]}
      onConfirm={vi.fn()}
      wsPlus={(_w, el) => el}
      me={null}
      chatCode={vi.fn()}
      panelsCode={vi.fn()}
    />,
  );
  const row = host.querySelector<HTMLElement>('[data-flip="w:w7"]')!;
  const input = row.querySelector("input")!;
  expect(input.value).toBe(folder.name);
  input.value = "Research";
  await act(async () => void input.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true })));
  expect(patch).toHaveBeenCalledExactlyOnceWith(folder.id, { name: "Research" });
  await act(async () => void row.dispatchEvent(new MouseEvent("contextmenu", { button: 2, bubbles: true, cancelable: true })));
  const actions = [...document.querySelectorAll('[role="menuitem"]')].map((item) => item.textContent?.trim());
  expect(actions).not.toContain(t("group.edit"));
  expect(actions).not.toContain(t("menu.rename"));
  // Local group card opens from its mark, omits Edit group, and keeps the default folder icon when no custom avatar.
  const infoBtn = row.querySelector<HTMLButtonElement>(`button[aria-label="${t("group.infoOf", { name: folder.name })}"]`)!;
  expect(infoBtn).toBeTruthy();
  expect(infoBtn.querySelector(".lucide-folder")).toBeTruthy();
  expect(infoBtn.querySelector(".lucide-server")).toBeNull();
  await act(async () => infoBtn.click());
  expect(document.body.textContent).not.toContain(t("group.edit"));
  // Local non-scratch group card supports inline rename, avatar editing, and folder editing.
  await act(async () => document.body.querySelector<HTMLButtonElement>(`button[aria-label="${t("menu.rename")}"]`)!.click());
  const cardInput = document.body.querySelector<HTMLInputElement>(`input[aria-label="${t("group.name")}"]`)!;
  const setVal = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
  await act(async () => {
    setVal.call(cardInput, "Renamed");
    cardInput.dispatchEvent(new Event("input", { bubbles: true }));
  });
  await act(async () => void cardInput.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true })));
  expect(patch).toHaveBeenLastCalledWith(folder.id, { name: "Renamed" });
  expect(document.body.querySelector<HTMLButtonElement>(`button[aria-label="${t("profile.avatarChange")}"]`)).toBeTruthy();
  const rebindBtn = document.body.querySelector<HTMLButtonElement>(`button[aria-label="${t("group.rebind")}"]`)!;
  expect(rebindBtn).toBeTruthy();
  await act(async () => rebindBtn.click());
  await act(async () => await Promise.resolve());
  const unbindBtn = document.body.querySelector<HTMLButtonElement>(`button[aria-label="${t("group.unbind")}"]`)!;
  expect(unbindBtn).toBeTruthy();
  await act(async () => unbindBtn.click());
  expect(patch).toHaveBeenLastCalledWith(folder.id, { path: "" });
});

test("remote group opens its card with node badge, and folded group with peeking rows shows more count", async () => {
  queryClient.setQueryData(["apps"], {
    apps: [{ id: "otae", name: "Otae", type: "iridium", online: true, usedToday: 0, linkGrant: { guilds: [49] } }],
    logins: [],
    invites: [],
  });
  queryClient.setQueryData(["favorites"], { channels: [] });
  vi.spyOn(api, "apps").mockResolvedValue({
    apps: [{ id: "otae", name: "Otae", type: "iridium", online: true, usedToday: 0, linkGrant: { guilds: [49] } }],
    logins: [],
    invites: [],
  } as never);
  vi.spyOn(api, "favorites").mockResolvedValue({ channels: [] });
  const toggle = vi.fn();
  const baseTree = buildTree([], [], "");
  const tree = withNodes(
    baseTree,
    [{ id: 49, name: "QGI", path: "", node: "otae" }],
    [
      { ...room, id: "otae/c1", workspace: 49, node: "otae", updatedAt: 10 },
      { ...room, id: "otae/c2", workspace: 49, node: "otae", updatedAt: 9 },
      { ...room, id: "otae/c3", workspace: 49, node: "otae", updatedAt: 8 },
    ],
  );
  await draw(
    <Sidebar
      tree={tree}
      expanded={() => false}
      toggle={toggle}
      more={() => 0}
      showMore={vi.fn()}
      foldBack={vi.fn()}
      selected="otae/c1"
      onSelect={vi.fn()}
      phone={false}
      searching={false}
      search={null}
      onSearch={vi.fn()}
      confirms={[]}
      onConfirm={vi.fn()}
      wsPlus={(_w, el) => el}
      me={null}
      chatCode={vi.fn()}
      panelsCode={vi.fn()}
    />,
  );
  const remoteRow = host.querySelector<HTMLElement>('[data-flip="w:wotae/49"]')!;
  // Remote group mark is clickable, uses the generic server icon, and keeps node badge at corner.
  const infoBtn = remoteRow.querySelector<HTMLButtonElement>(`button[aria-label="${t("group.infoOf", { name: "QGI" })}"]`)!;
  expect(infoBtn).toBeTruthy();
  expect(infoBtn.querySelector(".lucide-server")).toBeTruthy();
  expect(infoBtn.className).toContain("cursor-pointer");
  const nodeAvatar = infoBtn.querySelector<HTMLElement>('[data-node="otae"]')!;
  expect(nodeAvatar).toBeTruthy();
  expect(nodeAvatar.className).not.toContain("absolute");
  await act(async () => infoBtn.click());
  expect(document.body.textContent).toContain("Otae");
  expect(document.body.textContent).toContain(t("group.newChannel"));
  expect(document.body.textContent).not.toContain(t("group.edit"));
  expect(document.body.querySelector(`button[aria-label="${t("profile.avatarChange")}"]`)).toBeNull();
  expect(document.body.querySelector(`button[aria-label="${t("menu.rename")}"]`)).toBeNull();
  expect(document.body.querySelector(`button[aria-label="${t("group.rebind")}"]`)).toBeNull();
  // Folded group with 1 peeking row and 2 hidden rows shows "还有 2 个" and toggles open on click.
  const moreRow = host.querySelector<HTMLElement>('[data-flip="more:wotae/49"]')!;
  expect(moreRow).toBeTruthy();
  expect(moreRow.textContent).toContain(t("nav.more", { n: 2 }));
  await act(async () => moreRow.click());
  expect(toggle).toHaveBeenCalledWith("wotae/49");
});

test("new group picks a coloured folder and submits the chosen colour", async () => {
  const created = { id: 12, name: "Palette", path: "", color: "green" as const };
  const make = vi.spyOn(api, "newGuild").mockResolvedValue(created);
  const done = vi.fn();
  await draw(<GroupEdit mobile done={done} />);
  const greenBtn = host.querySelector<HTMLButtonElement>('button[data-color-option="green"]')!;
  expect(greenBtn).toBeTruthy();
  await act(async () => greenBtn.click());
  const nameInput = host.querySelector<HTMLInputElement>("input[required]")!;
  const setVal = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
  await act(async () => {
    setVal.call(nameInput, "Palette");
    nameInput.dispatchEvent(new Event("input", { bubbles: true }));
  });
  await act(async () => host.querySelector("form")!.requestSubmit());
  expect(make).toHaveBeenCalledWith({ name: "Palette", color: "green" });
  expect(done).toHaveBeenCalledOnce();
});

test("group card avatar removal works for host users and stays read-only for guests", async () => {
  const withFace = { id: 7, name: "Research", path: "/work/project", avatar: "/v1/internal/guilds/7/avatar?v=1" };
  vi.spyOn(api, "apps").mockResolvedValue({ apps: [], logins: [], invites: [] });
  vi.spyOn(api, "favorites").mockResolvedValue({ channels: [] });
  const avatar = vi.spyOn(api, "guildAvatar").mockResolvedValue({ ok: true });
  vi.stubGlobal("fetch", vi.fn(async () => Response.json({ _data: { ...withFace, avatar: "" } })));
  setCarried("guilds", { guilds: [withFace], folders: [], order: ["w7"] });
  const tree = buildTree([room], [withFace], "");
  const renderSidebar = () =>
    draw(
      <Sidebar
        tree={tree}
        expanded={() => true}
        toggle={vi.fn()}
        more={() => 0}
        showMore={vi.fn()}
        foldBack={vi.fn()}
        selected=""
        onSelect={vi.fn()}
        phone={false}
        searching={false}
        search={null}
        onSearch={vi.fn()}
        confirms={[]}
        onConfirm={vi.fn()}
        wsPlus={(_w, el) => el}
        me={null}
        chatCode={vi.fn()}
        panelsCode={vi.fn()}
      />,
    );
  await renderSidebar();
  const row = host.querySelector<HTMLElement>('[data-flip="w:w7"]')!;
  await act(async () => row.querySelector<HTMLButtonElement>(`button[aria-label="${t("group.infoOf", { name: withFace.name })}"]`)!.click());
  const removeBtn = [...document.body.querySelectorAll("button")].find((b) => b.textContent === t("group.removeFace"))!;
  expect(removeBtn).toBeTruthy();
  await act(async () => removeBtn.click());
  expect(avatar).toHaveBeenCalledExactlyOnceWith(withFace.id, null);

  const guest = { id: "home/guest", node: "home", name: "Guest", login: "guest", app: "home", bash: false };
  queryClient.setQueryData(["me"], guest);
  vi.spyOn(api, "me").mockResolvedValue(guest as never);
  await renderSidebar();
  expect(document.body.querySelector(`button[aria-label="${t("profile.avatarChange")}"]`)).toBeNull();
  expect(document.body.querySelector(`button[aria-label="${t("menu.rename")}"]`)).toBeNull();
  expect(document.body.querySelector(`button[aria-label="${t("group.rebind")}"]`)).toBeNull();
});

test("unlinking a folder sends an explicit empty path and leaves the name alone", async () => {
  const patch = vi.spyOn(api, "patchGuild").mockResolvedValue({ ok: true });
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => Response.json({ _data: group })),
  );
  const done = vi.fn();
  await draw(<GroupEdit group={{ ...group, root: "/work", sessions: [], makes: true, browses: true }} done={done} />);
  await act(async () => host.querySelector<HTMLButtonElement>('button[aria-label="' + t("group.unbind") + '"]')!.click());
  await act(async () => host.querySelector("form")!.requestSubmit());
  expect(patch).toHaveBeenCalledWith(7, { path: "" });
  expect(done).toHaveBeenCalledOnce();
});

test("working directory writes only to the selected local channel or hosted agent", async () => {
  const agent = { ...room, id: "agent", channel: false, hosted: true };
  const far = { ...agent, id: "far", node: "elsewhere" };
  setCarried("list", [room, agent, far]);
  const fetch = vi.fn(async (_url: string, _init: RequestInit) => Response.json({}));
  vi.stubGlobal("fetch", fetch);
  vi.spyOn(api, "folders").mockResolvedValue({ path: "/next", folders: [] });
  await draw(<WorkingDirectory id={far.id} agent />);
  expect(host.querySelector("button")).toBeNull();
  for (const session of [room, agent]) {
    await draw(<WorkingDirectory key={session.id} id={session.id} agent={!session.channel} />);
    await act(async () => host.querySelector("button")!.click());
    await act(async () => [...host.querySelectorAll("button")].find((b) => b.textContent === t("pick.choose"))!.click());
    const url = "/v1/internal/" + (session.channel ? "channels" : "sessions") + "/" + session.id;
    const call = fetch.mock.calls.find(([path, req]) => path === url && req.method === "PATCH");
    expect(JSON.parse(String(call?.[1].body))).toEqual({ cwd: "/@ir/host@Home/next" });
  }
});
