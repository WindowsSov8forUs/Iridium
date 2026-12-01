// 身份 on the page (docs/api.md "身份"; src/trust.tsx): the channels a basic login may be given,
// the invite form's submit rules, a login's class changed with the server's warnings and the last
// trusted login's refusal, an agent's invite need's defaults; and every entry point a basic login
// does not have, absent for it and there for a trusted one.
import { Dialog } from "@base-ui/react/dialog";
import { Tooltip } from "@base-ui/react/tooltip";
import { QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { api, ApiError, queryClient } from "../src/api/client";
import type { Ask, Login, Me, Need, Session } from "../src/api/types.gen";
import { AskLine, Asks } from "../src/chat/asks";
import { ChannelCard } from "../src/chat/channel/channelcard";
import { AgentCard } from "../src/chat/channel/members";
import { memberMenu } from "../src/chat/channel/menu";
import { PersonCard } from "../src/chat/channel/person";
import { TopRight } from "../src/chat/channel/top";
import { WorkLine } from "../src/chat/work";
import { ConfirmCard } from "../src/confirms";
import { t } from "../src/i18n";
import { LoginDetail, ManagePage, NewInvite } from "../src/manage";
import { sessionActions, sessionTags, Sidebar } from "../src/sidebar";
import { setCarried } from "../src/store";
import { buildTree, flat, flatTree } from "../src/tree";
import { watchUnread } from "../src/unread";
import { ChannelPicker, grantable, offered, sendable } from "../src/trust";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const row = (id: string, title: string, more: Partial<Session> = {}) => ({ id, title, agent: "", cwd: "/w", status: "idle", hosted: false, live: false, updatedAt: 1, bare: true, ...more }) as Session;
// Channels of their own (bare), one archived; an agent's own session; a subagent's.
// The list as the server marks it: channels a basic login may be given (grantable), one given
// before and no longer so, two people's, an agent's own session, a subagent's.
const LIST = [row("c2", "Beta", { grantable: true }), row("c1", "Alpha", { grantable: true }), row("old", "Old", { archived: true }), row("dm", "kumo · mika", { dm: true }), row("a1", "agent", { agent: "claude", bare: false }), row("sub", "sub", { subagent: true })];

const BASIC: Me = { id: "m1", name: "mika", app: "ir_web", login: "m1", web: true, public: true, usedToday: 0 };
const TRUSTED: Me = { id: "k1", name: "kumo", app: "ir_web", login: "k1", web: true, trusted: true, public: true, usedToday: 0 };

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
const radio = (el: HTMLElement, label: string) => el.querySelector<HTMLButtonElement>(`button[role="radio"][aria-label="${label}"]`);
const box = (el: HTMLElement, name: string) => [...el.querySelectorAll<HTMLButtonElement>('button[role="checkbox"]')].find((b) => b.textContent?.includes(name));
const keyOf = (el: HTMLElement, words: string) => [...el.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === words);

beforeEach(() => {
  queryClient.clear();
  setCarried("list", LIST);
  // Nothing is asked of a daemon: what is not set here is not there.
  vi.stubGlobal("fetch", async () => new Response("{}", { status: 404, headers: { "content-type": "application/json" } }));
});
afterEach(() => {
  for (const r of roots.splice(0)) act(() => r.unmount());
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});

describe("the channels a basic login may be given", () => {
  test("offered: exactly those the server marks grantable, by name; one no longer so while it is given", () => {
    expect(LIST.filter(grantable).map((s) => s.id)).toEqual(["c2", "c1"]);
    expect(offered(LIST, []).map((s) => s.id)).toEqual(["c1", "c2"]);
    expect(offered(LIST, ["old"]).map((s) => s.id)).toEqual(["c1", "c2", "old"]);
  });

  test("the picker: a row each, checked as given, a press picks or drops", async () => {
    as(TRUSTED);
    const set = vi.fn();
    const el = await draw(<ChannelPicker picked={["c2"]} set={set} />);
    const rows = [...el.querySelectorAll('button[role="checkbox"]')];
    expect(rows.map((r) => r.textContent)).toEqual(["Alpha", "Beta"]);
    expect(rows.map((r) => r.getAttribute("aria-checked"))).toEqual(["false", "true"]);
    await click(rows[0]);
    expect(set).toHaveBeenLastCalledWith(["c2", "c1"]);
    await click(rows[1]);
    expect(set).toHaveBeenLastCalledWith([]);
  });
});

describe("the invite form", () => {
  test("信任 at first, sent as it is; 基本 not sent without a channel; sent with those picked", async () => {
    expect(sendable("trusted", [])).toBe(true);
    expect(sendable("basic", [])).toBe(false);
    as(TRUSTED);
    const invite = vi.spyOn(api, "invite").mockResolvedValue({ id: "i1", url: "http://x/_ir/join#t", expiresAt: 1 });
    const el = await draw(<NewInvite done={() => {}} />);
    const make = () => keyOf(el, t("manage.makeLink"))!;
    expect(radio(el, t("class.trusted"))!.getAttribute("aria-checked")).toBe("true");
    expect(make().disabled).toBe(false);
    await click(radio(el, t("class.basic")));
    expect(make().disabled).toBe(true);
    await click(box(el, "Alpha"));
    expect(make().disabled).toBe(false);
    await click(make());
    expect(invite).toHaveBeenCalledWith("", "basic", ["c1"]);
  });
});

describe("a login's class in 管理", () => {
  const mika: Login = { app: "ir_web", id: "m1", name: "mika", online: false, usedToday: 0, approvedAt: 1, class: "trusted" };

  test("基本 at once, a channel given: the server's warn lines under it", async () => {
    as(TRUSTED);
    const put = vi.spyOn(api, "setClass").mockResolvedValueOnce({ class: "basic", channels: [] }).mockResolvedValueOnce({ class: "basic", channels: ["c1"], warn: [{ channel: "c1", name: "Alpha", agent: "claude", nick: "builder", mode: "bypassPermissions" }] });
    const el = await draw(<LoginDetail l={mika} />);
    await click(radio(el, t("class.basic")));
    expect(put).toHaveBeenLastCalledWith("m1", "basic", []);
    expect(radio(el, t("class.basic"))!.getAttribute("aria-checked")).toBe("true");
    await click(box(el, "Alpha"));
    expect(put).toHaveBeenLastCalledWith("m1", "basic", ["c1"]);
    // Worded here, the mode by the product's name for it.
    expect(el.querySelector('[role="status"]')?.textContent).toBe(t("class.warn", { channel: "Alpha", agent: "@builder", mode: t("mode.bypass") }));
    expect(box(el, "Alpha")!.getAttribute("aria-checked")).toBe("true");
  });

  test("the last trusted login making itself basic: refused (409), as it was, a short state", async () => {
    as(TRUSTED);
    vi.spyOn(api, "setClass").mockRejectedValue(new ApiError(409, "the last trusted login does not make itself basic", { code: "last_trusted" }));
    const el = await draw(<LoginDetail l={{ ...mika, id: "k1", name: "kumo" }} />);
    await click(radio(el, t("class.basic")));
    expect(radio(el, t("class.trusted"))!.getAttribute("aria-checked")).toBe("true");
    expect(el.textContent).toContain(t("class.lastTrusted"));
  });
});

describe("an agent's invite need", () => {
  const need: Need = { id: "n1", kind: "invite", name: "ipad", asker: "builder", session: "a1", createdAt: 1, expiresAt: 2, channels: ["c1"] };

  test("基本 with the channel it was called in; 信任 sends no channels; none picked, not allowed", async () => {
    as(TRUSTED);
    const answer = vi.spyOn(api, "answerConfirm").mockResolvedValue({ id: "n1", kind: "invite", state: "allowed" } as never);
    const el = await draw(<ConfirmCard c={need} at="a1" />);
    expect(radio(el, t("class.basic"))!.getAttribute("aria-checked")).toBe("true");
    expect(box(el, "Alpha")!.getAttribute("aria-checked")).toBe("true");
    expect(box(el, "Beta")!.getAttribute("aria-checked")).toBe("false");
    const allow = () => keyOf(el, t("confirm.allow"))!;
    await click(allow());
    expect(answer).toHaveBeenLastCalledWith("n1", true, { class: "basic", channels: ["c1"] });
  });

  test("信任, or 基本 with none", async () => {
    as(TRUSTED);
    const answer = vi.spyOn(api, "answerConfirm").mockResolvedValue({ id: "n1", kind: "invite", state: "allowed" } as never);
    const el = await draw(<ConfirmCard c={need} at="a1" />);
    const allow = () => keyOf(el, t("confirm.allow"))!;
    await click(box(el, "Alpha"));
    expect(allow().disabled).toBe(true);
    await click(radio(el, t("class.trusted")));
    expect(allow().disabled).toBe(false);
    await click(allow());
    expect(answer).toHaveBeenLastCalledWith("n1", true, { class: "trusted" });
  });
});

// Each entry point a basic login does not have (docs/api.md "身份"): absent for it (hidden, not
// greyed), there for a trusted one. present(el) says whether it is in what was drawn.
type Entry = { name: string; draw: () => Promise<HTMLElement> | HTMLElement; present: (el: HTMLElement) => boolean };
const has = (words: string) => (el: HTMLElement) => !!el.textContent?.includes(words);
const label = (words: string) => (el: HTMLElement) => !!el.querySelector(`[aria-label="${words}"]`);
const agent = { session: "a1", member: "agent:a1", agent: "claude" as const, nick: "builder", name: "Claude", status: "idle" as const, on: [] };
const plan: Ask = { requestId: "p1", kind: "plan", tool: "ExitPlanMode", input: { plan: "1. do it" } };
const sidebar = (trusted: boolean) => {
  const tree = buildTree(LIST.map((s) => ({ ...s, workspace: 1 })), [{ id: 1, name: "proj", path: "/w" }], "未归类", 0);
  return draw(<Sidebar tree={trusted ? tree : flatTree(tree)} expanded={() => true} toggle={() => {}} more={() => 0} showMore={() => {}} foldBack={() => {}} selected="" onSelect={() => {}} phone={false} searching={false} search={null} onSearch={() => {}} confirms={[]} onConfirm={() => {}} wsPlus={(_w, el) => el} me={null} chatCode={() => {}} panelsCode={() => {}} />);
};
const listOf = (items: { label: string }[]) => {
  const el = document.createElement("div");
  el.textContent = items.map((x) => x.label).join("|");
  return el;
};
const ENTRIES = (trusted: boolean): Entry[] => [
  { name: "a row's and ⋯'s 归档", draw: () => listOf(sessionActions(LIST[1]!, () => {}, trusted)), present: has(t("menu.archive")) },
  { name: "a row's and ⋯'s 置顶", draw: () => listOf(sessionActions(LIST[1]!, () => {}, trusted)), present: has(t("menu.pin")) },
  { name: "a row's and ⋯'s 重命名", draw: () => listOf(sessionActions(LIST[1]!, () => {}, trusted)), present: has(t("menu.rename")) },
  { name: "a row's colour tags", draw: () => listOf(sessionTags(LIST[1]!, trusted) ? [{ label: "tags" }] : []), present: has("tags") },
  { name: "an agent's menu beyond 提及", draw: () => listOf(memberMenu({ may: trusted, own: false, call: true, models: 2, modes: 2, busy: true, session: true }).map((x) => ({ label: x.key }))), present: has("model") },
  { name: "the sidebar's groups and their +", draw: () => sidebar(trusted), present: label(t("nav.newHere", { ws: "proj" })) },
  { name: "the channel's 邀请 key", draw: () => draw(<TopRight id="c1" />), present: label(t("channel.invite")) },
  { name: "an agent card's 编辑资料", draw: () => draw(<AgentCard channel="c1" a={agent} may done={() => {}} />), present: has(t("profile.edit")) },
  { name: "an agent card's way to its own session", draw: () => draw(<AgentCard channel="c1" a={agent} may done={() => {}} />), present: has(t("channel.talk")) },
  { name: "a person card's 私聊", draw: () => draw(<PersonCard user="local" name="Iridium" />), present: has(t("channel.dm")) },
  { name: "the channel card's 编辑资料", draw: () => draw(<ChannelCard id="c1" agent={"" as never} done={() => {}} />), present: has(t("profile.edit")) },
  { name: "a running work line's stop key", draw: () => draw(<WorkLine channel="c1" n={1} session="a1" work={{ steps: 2, running: true, tool: "Bash", from: 1 }} may />), present: (el) => el.querySelectorAll("button").length > 1 },
  { name: "a plan's approve key", draw: () => draw(<Asks session="a1" asks={[plan]} cwd="/w" />), present: has(t("ask.approve")) },
  { name: "管理 › Iridium's 公网访问 (asked for by its address, unfolded)", draw: () => draw(<Dialog.Root open><ManagePage tab="public" theme="auto" setTheme={() => {}} /></Dialog.Root>), present: has(t("public.title")) },
  { name: "a login's class and removal in 管理", draw: () => draw(<LoginDetail l={{ app: "ir_web", id: "m1", name: "mika", online: false, usedToday: 0, class: "basic" }} />), present: (el) => !!radio(el, t("class.basic")) },
];

describe("a basic login's page: what it may not do is not there", () => {
  beforeEach(() => queryClient.setQueryData(["members", "c1"], { channel: "c1", multi: false, members: [], joined: true }));
  for (const e of ENTRIES(false))
    test(`basic: no ${e.name}`, async () => {
      as(BASIC);
      expect(e.present(await e.draw())).toBe(false);
    });
  for (const e of ENTRIES(true))
    test(`trusted: ${e.name}`, async () => {
      as(TRUSTED);
      expect(e.present(await e.draw())).toBe(true);
    });
  test("basic: its channels in the sidebar, flat, no group's row", async () => {
    as(BASIC);
    const el = await sidebar(false);
    const rows = [...el.querySelectorAll('[role="treeitem"]')].map((r) => r.textContent ?? "");
    expect(rows.some((r) => r.includes("Alpha"))).toBe(true);
    expect(el.querySelector('[data-flip^="w:"]')).toBeNull();
  });
  test("basic: its channels flat whatever the groups' nesting (a group in another's folder too)", () => {
    const list = [{ ...LIST[0]!, workspace: 1 }, { ...LIST[1]!, cwd: "/w/sub", workspace: 2 }];
    const ws = [{ id: 1, name: "proj", path: "/w" }, { id: 2, name: "sub", path: "/w/sub" }];
    for (const view of ["nested", "flat"] as const) {
      const tree = flatTree(buildTree(list, ws, "未归类", 0, undefined, undefined, view));
      expect(tree.top.length).toBe(1);
      expect(flat(tree).map((s) => s.id).sort()).toEqual(["c1", "c2"]);
    }
  });
  test("basic: 标为已读 on its channel's row where something is unread", () => {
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
  test("basic: a plan says what it waits on", async () => {
    as(BASIC);
    expect((await draw(<Asks session="a1" asks={[plan]} cwd="/w" />)).textContent).toContain(t("ask.waitTrusted"));
  });
});

// An ask's message in a channel, as a basic login sees it (docs/api.md "身份"): open while the
// message carries the live ask; hers when it is among her needs (the stream's "needs").
describe("a basic login's asks", () => {
  const q: Ask = { requestId: "q1", kind: "question", tool: "AskUserQuestion", input: { questions: [{ question: "Which color?", options: [{ label: "Red" }, { label: "Blue" }] }] } };
  const mine: Need = { id: "ask:a1:q1", kind: "ask", asker: "claude", session: "a1", createdAt: 1, expiresAt: 2, origin: "m1" };
  const line = (m: Parameters<typeof AskLine>[0]["m"]) => draw(<AskLine session="a1" m={m} cwd="/w" />);
  const keys = (el: HTMLElement) => el.querySelectorAll("button").length;
  beforeEach(() => as(BASIC));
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
    test(`open ${a.kind}, even of her own turn: a trusted member's`, async () => {
      setCarried("needs", { pending: [{ ...mine, id: `ask:a1:${a.requestId}` }] });
      const el = await line({ ask: a, text: "" });
      // Its head's own key (its details) stays; none that answers.
      for (const k of [t("ask.approve"), t("ask.keepPlanning"), t("ask.allow"), t("ask.deny"), t("ask.agree"), t("ask.refuse")]) expect(keyOf(el, k)).toBeUndefined();
      expect(el.querySelectorAll("button")).toHaveLength(1);
      expect(el.textContent).toContain(t("ask.waitTrusted"));
    });
  for (const me of [BASIC, TRUSTED])
    test(`closed, answered: the past line, who answered what (${me.trusted ? "trusted" : "basic"})`, async () => {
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
