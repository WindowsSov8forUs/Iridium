// 身份 on the page (docs/api.md "身份"; src/guest.tsx): the channels a guest may be given,
// the invite form's submit rules, a login's 访客模式 changed with the server's warnings and the last
// full login's refusal, an agent's invite need's defaults; and every entry point a guest
// does not have, absent for it and there for a full one.
import { Dialog } from "@base-ui/react/dialog";
import { Tooltip } from "@base-ui/react/tooltip";
import { QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { api, queryClient } from "../src/api/client";
import type { Ask, Login, Me, Need, Session } from "../src/api/types.gen";
import { AskLine, Asks } from "../src/chat/asks";
import { ChannelCard } from "../src/chat/channel/channelcard";
import { AgentCard } from "../src/chat/channel/members";
import { memberMenu } from "../src/chat/channel/menu";
import { TopRight } from "../src/chat/channel/top";
import { WorkLine } from "../src/chat/work";
import { useMode } from "../src/chat/meters";
import { ConfirmCard } from "../src/confirms";
import { t } from "../src/i18n";
import { agentName } from "../src/ui";
import { LoginDetail, NewInvite, SettingsWindow } from "../src/manage";
import { sessionActions, sessionTags, Sidebar } from "../src/sidebar";
import { setCarried } from "../src/store";
import { buildTree, flat, guestTree, type Tree } from "../src/tree";
import { watchUnread } from "../src/unread";
import { ChannelPicker, grantable, offered, sendable } from "../src/guest";
import { closeRoles, roleShown, useRolesOpen } from "../src/rolesopen";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const row = (id: string, title: string, more: Partial<Session> = {}) => ({ id, title, agent: "", cwd: "/w", status: "idle", hosted: false, live: false, updatedAt: 1, channel: true, ...more }) as Session;
// Channels, one archived; an agent's session; a subagent's.
// The list as the server marks it: channels a guest may be given (grantable), one given
// before and no longer so, an agent's own session, a subagent's.
const LIST = [row("c2", "Beta", { grantable: true, workspace: 2, cwd: "/s" }), row("c1", "Alpha", { grantable: true, workspace: 1 }), row("old", "Old", { archived: true }), row("a1", "agent", { agent: "claude", channel: false }), row("sub", "sub", { subagent: true })];

const GUEST: Me = { id: "m1", name: "mika", app: "ir_web", login: "m1", web: true, guest: true, public: true, usedToday: 0 };
const FULL: Me = { id: "k1", name: "kumo", app: "ir_web", login: "k1", web: true, public: true, usedToday: 0 };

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
const click = async (el: Element | null | undefined) => {
  expect(el).toBeTruthy();
  await act(async () => (el as HTMLElement).click());
};
const toggle = (el: HTMLElement, label = t("guest.mode")) => el.querySelector<HTMLButtonElement>(`button[role="switch"][aria-label="${label}"]`);
const keyOf = (el: HTMLElement, words: string) => [...el.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === words);
// The channels' line (guest.tsx GrantPicker) and its popover's rows, in the page's portal.
const line = (el: HTMLElement, label = t("guest.channels")) => [...el.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.startsWith(label));
const folders = (el: HTMLElement) => line(el, t("guest.folders"));
const rows = () => [...document.body.querySelectorAll<HTMLButtonElement>('[role="group"] button[role="checkbox"]')];
const rowOf = (name: string) => rows().find((b) => b.textContent?.includes(name));
/** Opens the line's popover, presses the rows named, then 确定. */
const choose = async (el: HTMLElement, names: string[], label?: string) => {
  await click(line(el, label));
  for (const n of names) await click(rowOf(n));
  await click(keyOf(document.body, t("guest.pick")));
};

beforeEach(() => {
  queryClient.clear();
  setCarried("list", LIST);
  // The folder groups, as the stream carries them: proj and side.
  setCarried("guilds", { guilds: [{ id: 1, name: "proj", path: "/w" }, { id: 2, name: "side", path: "/s" }], folders: [] });
  // Nothing is asked of a daemon: what is not set here is not there.
  vi.stubGlobal("fetch", async () => new Response("{}", { status: 404, headers: { "content-type": "application/json" } }));
});
afterEach(() => {
  for (const r of roots.splice(0)) act(() => r.unmount());
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});

describe("the channels a guest may be given", () => {
  test("offered: exactly those the server marks grantable, by name; one no longer so while it is given", () => {
    expect(LIST.filter(grantable).map((s) => s.id)).toEqual(["c2", "c1"]);
    expect(offered(LIST, []).map((s) => s.id)).toEqual(["c1", "c2"]);
    expect(offered(LIST, ["old"]).map((s) => s.id)).toEqual(["c1", "c2", "old"]);
  });

  test("the picker: a line saying what is given; its popover a row each, checked as given; 确定 sets what was checked, closed otherwise as it was", async () => {
    as(FULL);
    const set = vi.fn();
    const el = await draw(<ChannelPicker picked={["c2"]} set={set} />);
    expect(line(el)!.textContent).toBe(`${t("guest.channels")}Beta`);
    expect(rows()).toHaveLength(0);
    await click(line(el));
    expect(rows().map((r) => r.textContent)).toEqual(["Alpha", "Beta"]);
    expect(rows().map((r) => r.getAttribute("aria-checked"))).toEqual(["false", "true"]);
    await click(rows()[0]);
    await click(rows()[1]);
    expect(rows().map((r) => r.getAttribute("aria-checked"))).toEqual(["true", "false"]);
    expect(set).not.toHaveBeenCalled();
    await click(keyOf(document.body, t("guest.pick")));
    expect(set).toHaveBeenLastCalledWith(["c1"]);
    // Opened again: as given (c2 still, the parent not changed here); Esc leaves it.
    await click(line(el));
    expect(rows().map((r) => r.getAttribute("aria-checked"))).toEqual(["false", "true"]);
    await click(rows()[0]);
    await act(async () => void document.activeElement?.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
    expect(set).toHaveBeenCalledTimes(1);
  });
});

describe("the invite form", () => {
  test("访客模式 off at first, sent as it is; on, not sent without a folder group; sent with those picked", async () => {
    expect(sendable(false, { guilds: [], channels: [] })).toBe(true);
    expect(sendable(true, { guilds: [], channels: [] })).toBe(false);
    expect(sendable(true, { guilds: [1], channels: [] })).toBe(true);
    as(FULL);
    const invite = vi.spyOn(api, "invite").mockResolvedValue({ id: "i1", url: "http://x/_ir/join#t", expiresAt: 1 });
    const el = await draw(<NewInvite done={() => {}} />);
    const make = () => keyOf(el, t("manage.makeLink"))!;
    expect(toggle(el)!.getAttribute("aria-checked")).toBe("false");
    expect(make().disabled).toBe(false);
    await click(toggle(el));
    expect(make().disabled).toBe(true);
    await click(folders(el));
    // The folder groups, no channel by itself.
    expect(rows().map((r) => r.textContent)).toEqual(["proj", "side"]);
    await click(rowOf("proj"));
    await click(keyOf(document.body, t("guest.pick")));
    expect(make().disabled).toBe(false);
    await click(make());
    expect(invite).toHaveBeenCalledWith("", true, [1]);
  });
});

describe("a login's 访客模式 in 管理", () => {
  const mika: Login = { app: "ir_web", id: "m1", name: "mika", online: false, usedToday: 0, approvedAt: 1, guest: false };

  test("访客模式 at once, a folder group given: no list of unattended agents under it", async () => {
    as(FULL);
    const put = vi.spyOn(api, "setGuest").mockResolvedValueOnce({ guest: true, guilds: [], channels: [] }).mockResolvedValueOnce({ guest: true, guilds: [1], channels: [], warn: [{ channel: "c1", name: "Alpha", agent: "claude", nick: "builder", mode: "bypassPermissions" }] });
    const el = await draw(<LoginDetail l={mika} />);
    await click(toggle(el));
    expect(put).toHaveBeenLastCalledWith("m1", true, [], []);
    expect(toggle(el)!.getAttribute("aria-checked")).toBe("true");
    await choose(el, ["proj"], t("guest.folders"));
    expect(put).toHaveBeenLastCalledWith("m1", true, [1], []);
    // The server's warn is not drawn (kumo, 2026-12-03).
    expect(el.querySelector('[role="status"]')).toBeNull();
    expect(folders(el)!.textContent).toBe(`${t("guest.folders")}proj`);
  });

  test("a channel given by itself before: its own row, checked; taken off, not offered again", async () => {
    as(FULL);
    const put = vi.spyOn(api, "setGuest").mockResolvedValueOnce({ guest: true, guilds: [1], channels: [] });
    const el = await draw(<LoginDetail l={{ ...mika, guest: true, guilds: [1], channels: ["c2"] }} />);
    expect(folders(el)!.textContent).toBe(`${t("guest.folders")}proj  Beta`);
    await click(folders(el));
    expect(rows().map((r) => [r.textContent, r.getAttribute("aria-checked")])).toEqual([["proj", "true"], ["side", "false"], ["Beta", "true"]]);
    await click(rowOf("Beta"));
    await click(keyOf(document.body, t("guest.pick")));
    expect(put).toHaveBeenLastCalledWith("m1", true, [1], []);
    await click(folders(el));
    expect(rows().map((r) => r.textContent)).toEqual(["proj", "side"]);
  });

  test("one's own login: no 访客模式 switch; another's has it", async () => {
    as(FULL);
    const own = await draw(<LoginDetail l={{ ...mika, id: "k1", name: "kumo" }} />);
    expect(toggle(own)).toBeNull();
    const other = await draw(<LoginDetail l={mika} />);
    expect(toggle(other)).not.toBeNull();
  });
});

describe("an agent's invite need", () => {
  const need: Need = { id: "n1", kind: "invite", name: "ipad", asker: "builder", session: "a1", createdAt: 1, expiresAt: 2, channels: ["c1"] };

  test("访客模式 with the channel it was called in; off sends no channels; none picked, not allowed", async () => {
    as(FULL);
    const answer = vi.spyOn(api, "answerConfirm").mockResolvedValue({ id: "n1", kind: "invite", state: "allowed" } as never);
    const el = await draw(<ConfirmCard c={need} at="a1" />);
    expect(toggle(el)!.getAttribute("aria-checked")).toBe("true");
    expect(line(el)!.textContent).toBe(`${t("guest.channels")}Alpha`);
    await click(line(el));
    expect(rowOf("Alpha")!.getAttribute("aria-checked")).toBe("true");
    expect(rowOf("Beta")!.getAttribute("aria-checked")).toBe("false");
    await click(keyOf(document.body, t("guest.pick")));
    const allow = () => keyOf(el, t("confirm.allow"))!;
    await click(allow());
    expect(answer).toHaveBeenLastCalledWith("n1", true, { guest: true, channels: ["c1"] });
  });

  test("访客模式 off, or on with none", async () => {
    as(FULL);
    const answer = vi.spyOn(api, "answerConfirm").mockResolvedValue({ id: "n1", kind: "invite", state: "allowed" } as never);
    const el = await draw(<ConfirmCard c={need} at="a1" />);
    const allow = () => keyOf(el, t("confirm.allow"))!;
    await choose(el, ["Alpha"]);
    expect(allow().disabled).toBe(true);
    await click(toggle(el));
    expect(allow().disabled).toBe(false);
    await click(allow());
    expect(answer).toHaveBeenLastCalledWith("n1", true, { guest: false });
  });
});

// Each entry point a guest does not have (docs/api.md "身份"): absent for it (hidden, not
// greyed), there for a full one. present(el) says whether it is in what was drawn.
type Entry = { name: string; draw: () => Promise<HTMLElement> | HTMLElement; present: (el: HTMLElement) => boolean };
const has = (words: string) => (el: HTMLElement) => !!el.textContent?.includes(words);
const label = (words: string) => (el: HTMLElement) => !!el.querySelector(`[aria-label="${words}"]`);
const agent = { session: "a1", member: "agent:a1", agent: "claude" as const, nick: "builder", name: "Claude", status: "idle" as const, on: [] };
const plan: Ask = { requestId: "p1", kind: "plan", tool: "ExitPlanMode", input: { plan: "1. do it" } };
const sidebarOf = (tree: Tree) =>
  draw(<Sidebar tree={tree} expanded={() => true} toggle={() => {}} more={() => 0} showMore={() => {}} foldBack={() => {}} selected="" onSelect={() => {}} phone={false} searching={false} search={null} onSearch={() => {}} confirms={[]} onConfirm={() => {}} wsPlus={(_w, el) => el} me={null} chatCode={() => {}} panelsCode={() => {}} />);
const sidebar = (full: boolean) => {
  const tree = buildTree(LIST.map((s) => ({ ...s, workspace: 1 })), [{ id: 1, name: "proj", path: "/w" }], "未归类", 0);
  return draw(<Sidebar tree={full ? tree : guestTree(tree)} expanded={() => true} toggle={() => {}} more={() => 0} showMore={() => {}} foldBack={() => {}} selected="" onSelect={() => {}} phone={false} searching={false} search={null} onSearch={() => {}} confirms={[]} onConfirm={() => {}} wsPlus={(_w, el) => el} me={null} chatCode={() => {}} panelsCode={() => {}} />);
};
const listOf = (items: { label: string }[]) => {
  const el = document.createElement("div");
  el.textContent = items.map((x) => x.label).join("|");
  return el;
};
const ENTRIES = (full: boolean): Entry[] => [
  { name: "a row's and ⋯'s 归档", draw: () => listOf(sessionActions(LIST[1]!, () => {}, full)), present: has(t("menu.archive")) },
  { name: "an agent's menu's 编辑资料", draw: () => listOf(memberMenu({ may: true, full, call: true, models: 2, modes: 2, busy: true, session: true }).map((x) => ({ label: x.key }))), present: has("edit") },
  { name: "an agent card's 编辑资料", draw: () => draw(<AgentCard channel="c1" a={agent} may done={() => {}} />), present: has(t("profile.edit")) },
  { name: "a plan's approve key", draw: () => draw(<Asks session="a1" asks={[plan]} cwd="/w" />), present: has(t("ask.approve")) },
  { name: "设置's Iridium line (its update, 公网访问)", draw: () => draw(<Dialog.Root open><SettingsWindow theme="auto" setTheme={() => {}} /></Dialog.Root>), present: label("Iridium") },
  { name: "设置's 成员, Bot, Link", draw: () => draw(<Dialog.Root open><SettingsWindow theme="auto" setTheme={() => {}} /></Dialog.Root>), present: (el) => label(t("manage.members"))(el) && label(t("settings.apps"))(el) && label("Link")(el) },
  { name: "a login's 访客模式 and removal in 设置", draw: () => draw(<LoginDetail l={{ app: "ir_web", id: "m1", name: "mika", online: false, usedToday: 0, guest: true }} />), present: (el) => !!toggle(el) },
];

// What a guest of a channel does as a member (kumo, 2026-12-07; docs/api.md "身份"): there for it
// as for one not a guest.
const MEMBER_ENTRIES = (full: boolean): Entry[] => [
  { name: "a row's and ⋯'s 置顶", draw: () => listOf(sessionActions(LIST[1]!, () => {}, full)), present: has(t("menu.pin")) },
  { name: "a row's and ⋯'s 重命名", draw: () => listOf(sessionActions(LIST[1]!, () => {}, full)), present: has(t("menu.rename")) },
  { name: "a row's colour tags", draw: () => listOf(sessionTags(LIST[1]!, full) ? [{ label: "tags" }] : []), present: has("tags") },
  { name: "an agent's menu: model, stop, 移出", draw: () => listOf(memberMenu({ may: true, full, call: true, models: 2, modes: 2, busy: true, session: true }).map((x) => ({ label: x.key }))), present: (el) => ["model", "stop", "remove"].every((k) => has(k)(el)) },
  { name: "the sidebar's group's +", draw: () => sidebar(full), present: label(t("nav.newHere", { ws: "proj" })) },
  { name: "the channel's 邀请 key", draw: () => draw(<TopRight id="c1" />), present: label(t("channel.invite")) },
  { name: "the channel card's 编辑资料", draw: () => draw(<ChannelCard id="c1" agent={"" as never} done={() => {}} />), present: has(t("profile.edit")) },
  { name: "a running work line's stop key", draw: () => draw(<WorkLine channel="c1" n={1} session="a1" work={{ steps: 2, running: true, tool: "Bash", from: 1 }} may />), present: (el) => el.querySelectorAll("button").length > 1 },
];

describe("a guest of a channel acts there as a member", () => {
  beforeEach(() => queryClient.setQueryData(["members", "c1"], { channel: "c1", multi: false, members: [], joined: true }));
  for (const full of [false, true])
    for (const e of MEMBER_ENTRIES(full))
      test(`${full ? "not a guest" : "guest"}: ${e.name}`, async () => {
        as(full ? FULL : GUEST);
        expect(e.present(await e.draw())).toBe(true);
      });
  // Its mode menu: no mode that asks nobody, unless the agent is in one already.
  const MODES = ["manual", "plan", "auto", "dontAsk", "bypassPermissions"];
  const Modes = ({ mode }: { mode: string }) => {
    const m = useMode({ id: "a1", agent: "claude", modes: MODES, mode } as unknown as Parameters<typeof useMode>[0]);
    return <span>{m.modes.map((x) => x.id).join("|")}</span>;
  };
  for (const [me, mode, want] of [
    [GUEST, "auto", "manual|plan|auto"],
    [GUEST, "bypassPermissions", "manual|plan|auto|bypassPermissions"],
    [FULL, "auto", MODES.join("|")],
  ] as const)
    test(`${me.guest ? "guest" : "not a guest"}, in ${mode}: ${want}`, async () => {
      as(me);
      expect((await draw(<Modes mode={mode} />)).textContent).toBe(want);
    });
});

describe("设置's Agent page; 角色 a page of the cards read only (kumo, 2026-12-08)", () => {
  test("asked for the agents: the Agent page, a line a kind, no quota", async () => {
    as(FULL);
    queryClient.setQueryData(["agents"], [{ agent: "claude", modes: [] }]);
    await draw(<Dialog.Root open><SettingsWindow tab="agents" theme="auto" setTheme={() => {}} /></Dialog.Root>);
    expect(document.body.textContent).toContain(agentName("claude"));
    expect(document.body.textContent).not.toContain(t("quota.title"));
  });
  test("a guest: no Agent line", async () => {
    as(GUEST);
    await draw(<Dialog.Root open><SettingsWindow theme="auto" setTheme={() => {}} /></Dialog.Root>);
    expect(document.querySelector('button[aria-label="Agent"]')).toBeNull();
  });
  test("角色 pressed: its page, the cards; 管理角色 in its head opens the roles' page, a card that role", async () => {
    as(FULL);
    queryClient.setQueryData(["agents"], [{ agent: "claude", modes: [] }]);
    queryClient.setQueryData(["roles", 0], [{ id: "r1", name: "builder", agent: "claude" }]);
    await draw(<Dialog.Root open><SettingsWindow theme="auto" setTheme={() => {}} /></Dialog.Root>);
    // A narrow window's: the rail's key (its name its label).
    const row = document.querySelector<HTMLElement>(`button[aria-label="${t("role.title")}"]`);
    expect(row).not.toBeNull();
    const Lamp = () => <i data-roles-open={String(useRolesOpen())} />;
    const lamp = await draw(<Lamp />);
    await click(row);
    expect(lamp.querySelector("[data-roles-open]")?.getAttribute("data-roles-open")).toBe("false");
    expect(document.body.textContent).toContain("builder");
    const manage = [...document.querySelectorAll("button")].find((b) => b.textContent === t("role.manage"));
    // In the page's head (kumo, 2026-12-08: not at its foot), beside the title.
    expect(manage?.closest(".page-head")?.textContent).toContain(t("role.title"));
    await click(manage);
    expect(lamp.querySelector("[data-roles-open]")?.getAttribute("data-roles-open")).toBe("true");
    expect(roleShown()).toBe("");
    await act(async () => closeRoles());
    await click([...document.querySelectorAll("section button")].find((b) => b.textContent?.includes("builder")));
    expect(lamp.querySelector("[data-roles-open]")?.getAttribute("data-roles-open")).toBe("true");
    expect(roleShown()).toBe("r1");
    await act(async () => closeRoles());
  });
  test("a guest: no 角色", async () => {
    as(GUEST);
    await draw(<Dialog.Root open><SettingsWindow theme="auto" setTheme={() => {}} /></Dialog.Root>);
    expect(document.querySelector(`button[aria-label="${t("role.title")}"]`)).toBeNull();
  });
});

describe("a guest's page: what it may not do is not there", () => {
  beforeEach(() => queryClient.setQueryData(["members", "c1"], { channel: "c1", multi: false, members: [], joined: true }));
  for (const e of ENTRIES(false))
    test(`guest: no ${e.name}`, async () => {
      as(GUEST);
      expect(e.present(await e.draw())).toBe(false);
    });
  for (const e of ENTRIES(true))
    test(`not a guest: ${e.name}`, async () => {
      as(FULL);
      expect(e.present(await e.draw())).toBe(true);
    });
  // Given a folder group (kumo, 2026-12-03: its sidebar was a flat list, no folder): the group's
  // row and its folders, as a non-guest's, nothing to change them by.
  test("guest: its folder group in the sidebar, its channels and folders in it", async () => {
    as(GUEST);
    const list = [{ ...LIST[0]!, workspace: 1 }, { ...LIST[1]!, cwd: "/w/sub", workspace: 1 }];
    const el = await sidebarOf(guestTree(buildTree(list, [{ id: 1, name: "kumo OC", path: "/w" }], "未归类", 0)));
    const group = el.querySelector('[data-flip="w:w1"]');
    expect(group?.textContent).toContain("kumo OC");
    expect(el.querySelector('[data-flip="f:w1/sub"]')?.textContent).toContain("sub");
    const rows = [...el.querySelectorAll('[role="treeitem"]')].map((r) => r.textContent ?? "");
    expect(rows.some((r) => r.includes("Alpha")) && rows.some((r) => r.includes("Beta"))).toBe(true);
    // A channel made in it, or in its folder (kumo, 2026-12-07).
    expect(el.querySelector(`[aria-label="${t("nav.newHere", { ws: "kumo OC" })}"]`)).not.toBeNull();
    expect(el.querySelector(`[aria-label="${t("nav.newHere", { ws: "sub" })}"]`)).not.toBeNull();
  });
  test("guest: a channel given by itself, its group not given, flat under its groups", async () => {
    as(GUEST);
    const list = [{ ...LIST[0]!, workspace: 1 }, { ...LIST[1]!, cwd: "/x/deep", workspace: 2 }];
    const tree = guestTree(buildTree(list, [{ id: 1, name: "proj", path: "/w" }], "未归类", 0));
    expect(tree.top.map((w) => w.id)).toEqual([1, 0]);
    expect(tree.top[1]!.rows.map((r) => (r.kind === "session" ? r.s.id : r.kind))).toEqual(["c1"]);
    expect(flat(tree).map((s) => s.id)).toEqual(["c2", "c1"]);
    const el = await sidebarOf(tree);
    expect(el.querySelector('[data-flip="w:w0"]')).toBeNull();
    expect(el.querySelector('[data-flip^="f:w0"]')).toBeNull();
    expect(el.querySelector('[data-flip="s:c1"]')).not.toBeNull();
  });
  test("guest: 标为已读 on its channel's row where something is unread", () => {
    const w = watchUnread(() => ({ chat: "", visible: true, focused: true }));
    try {
      expect(sessionActions(LIST[1]!, () => {}, false).map((x) => x.label)).not.toContain(t("menu.markRead"));
      setCarried("unread", { c1: { read: 1, end: 3, n: 2 } });
      expect(sessionActions(LIST[1]!, () => {}, false).map((x) => x.label)).toContain(t("menu.markRead"));
    } finally {
      w.stop();
      setCarried("unread", null);
    }
  });
  test("guest: a plan says what it waits on", async () => {
    as(GUEST);
    expect((await draw(<Asks session="a1" asks={[plan]} cwd="/w" />)).textContent).toContain(t("ask.waitNonGuest"));
  });
});

// An ask's message in a channel, as a guest sees it (docs/api.md "身份"): open while the
// message carries the live ask; hers when it is among her needs (the stream's "needs").
describe("a guest's asks", () => {
  const q: Ask = { requestId: "q1", kind: "question", tool: "AskUserQuestion", input: { questions: [{ question: "Which color?", options: [{ label: "Red" }, { label: "Blue" }] }] } };
  const mine: Need = { id: "ask:a1:q1", kind: "ask", asker: "claude", session: "a1", createdAt: 1, expiresAt: 2, origin: "m1" };
  const line = (m: Parameters<typeof AskLine>[0]["m"]) => draw(<AskLine session="a1" m={m} cwd="/w" />);
  const keys = (el: HTMLElement) => el.querySelectorAll("button").length;
  beforeEach(() => as(GUEST));
  afterEach(() => setCarried("needs", null));

  test("open and hers: its keys", async () => {
    setCarried("needs", { pending: [mine] });
    const el = await line({ ask: q, text: "" });
    expect(keys(el)).toBeGreaterThan(0);
    expect(el.textContent).not.toContain(t("ask.waitAsker"));
  });
  test("open and not hers: no keys, what it waits on", async () => {
    setCarried("needs", { pending: [] });
    const el = await line({ ask: q, text: "" });
    expect(keys(el)).toBe(0);
    expect(el.textContent).toContain(t("ask.waitAsker"));
  });
  test("open, her needs not come yet: no keys, and not drawn as another's", async () => {
    const el = await line({ ask: q, text: "" });
    expect(keys(el)).toBe(0);
    expect(el.textContent).not.toContain(t("ask.waitAsker"));
    // They come: hers, its keys.
    await act(async () => setCarried("needs", { pending: [mine] }));
    expect(keys(el)).toBeGreaterThan(0);
  });
  for (const a of [
    { requestId: "p1", kind: "plan", tool: "ExitPlanMode", input: { plan: "1. do it" } },
    { requestId: "t1", kind: "permission", tool: "Bash", input: { command: "ls" } },
    { requestId: "m1", kind: "manual", tool: "", input: { reason: "npx", steps: 2 }, description: "npx" },
  ] as Ask[])
    test(`open ${a.kind}, even of her own turn: a non-guest member's`, async () => {
      setCarried("needs", { pending: [{ ...mine, id: `ask:a1:${a.requestId}` }] });
      const el = await line({ ask: a, text: "" });
      // Its head's own key (its details) stays; none that answers.
      for (const k of [t("ask.approve"), t("ask.keepPlanning"), t("ask.allow"), t("ask.deny"), t("ask.agree"), t("ask.refuse")]) expect(keyOf(el, k)).toBeUndefined();
      expect(el.querySelectorAll("button")).toHaveLength(1);
      expect(el.textContent).toContain(t("ask.waitNonGuest"));
    });
  for (const me of [GUEST, FULL])
    test(`closed, answered: the past line, who answered what (${me.guest ? "a guest" : "not a guest"})`, async () => {
      as(me);
      setCarried("needs", { pending: [] });
      const el = await line({ asked: { kind: "question", tool: "AskUserQuestion", summary: "Which color?" }, answer: { name: "mika", label: "Red" }, text: "" });
      expect(el.querySelector('[role="alertdialog"]')).toBeNull();
      expect(el.textContent).toContain("Which color?");
      expect(el.textContent).toContain("Red");
      expect(el.textContent).toContain("mika");
      expect(el.textContent).not.toContain(t("ask.waitAsker"));
    });
  test("closed, not answered: the past line says so, waiting on no one", async () => {
    setCarried("needs", { pending: [] });
    const el = await line({ asked: { kind: "question", tool: "AskUserQuestion", summary: "Which color?" }, text: "" });
    expect(el.querySelector('[role="alertdialog"]')).toBeNull();
    expect(el.textContent).toContain(t("ask.over"));
    expect(el.textContent).not.toContain(t("ask.waitAsker"));
  });
});
