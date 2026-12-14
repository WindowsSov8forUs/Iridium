// 身份 on the page (docs/api.md "身份"; src/guest.tsx): the channels a guest may be given,
// the invite form's submit rules, a login's host access changed with the server's warnings and the last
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
import { AskLine } from "../src/chat/asks";
import { useMode } from "../src/chat/meters";
import { ConfirmCard } from "../src/confirms";
import { t } from "../src/i18n";
import { LoginDetail, NewInvite, SettingsWindow } from "../src/manage";
import { Sidebar } from "../src/sidebar";
import { setCarried } from "../src/store";
import { buildTree, flat, guestTree, type Tree } from "../src/tree";
import { grantable, offered, sendable } from "../src/guest";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const row = (id: string, title: string, more: Partial<Session> = {}) => ({ id, title, agent: "", cwd: "/w", status: "idle", hosted: false, live: false, updatedAt: 1, channel: true, ...more }) as Session;
// Channels, one archived; an agent's session; a subagent's.
// The list as the server marks it: channels a guest may be given (grantable), one given
// before and no longer so, an agent's own session, a subagent's.
const LIST = [row("c2", "Beta", { grantable: true, workspace: 2, cwd: "/s" }), row("c1", "Alpha", { grantable: true, workspace: 1 }), row("old", "Old", { archived: true }), row("a1", "agent", { agent: "claude", channel: false }), row("sub", "sub", { subagent: true })];

const GUEST: Me = { id: "home/m1", name: "mika", app: "home", node: "home", login: "m1", web: true, admin: false, bash: false, public: true, usedToday: 0 };
const FULL: Me = { id: "home/k1", name: "kumo", app: "home", node: "home", login: "k1", web: true, public: true, admin: true, bash: true, usedToday: 0 };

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
const toggle = (el: HTMLElement, label = t("access.bash")) => el.querySelector<HTMLButtonElement>(`button[role="switch"][aria-label="${label}"]`);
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

});

for (const bash of [false, true]) {
  test(`settings separate admin and bash (bash=${bash})`, async () => {
    as({ ...FULL, admin: !bash, bash });
    await draw(
      <Dialog.Root open>
        <SettingsWindow theme="auto" setTheme={() => {}} />
      </Dialog.Root>,
    );
    expect(label(t("manage.members"))(document.body)).toBe(!bash);
    expect(label(t("role.title"))(document.body)).toBe(bash);
    expect(label("Harness")(document.body)).toBe(bash);
    expect(label("群组管理")(document.body)).toBe(false);
  });
}

describe("the invite form", () => {
  test("a bash invitation can be narrowed to the selected groups", async () => {
    expect(sendable(false, { guilds: [], channels: [] })).toBe(true);
    expect(sendable(true, { guilds: [], channels: [] })).toBe(false);
    expect(sendable(true, { guilds: [1], channels: [] })).toBe(true);
    as(FULL);
    const invite = vi.spyOn(api, "invite").mockResolvedValue({ id: "i1", url: "http://x/_ir/join#t", expiresAt: 1 });
    const el = await draw(<NewInvite done={() => {}} />);
    const make = () => keyOf(el, t("manage.makeLink"))!;
    expect(toggle(el)!.getAttribute("aria-checked")).toBe("true");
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
    expect(invite).toHaveBeenCalledWith("", expect.objectContaining({ bash: false, guilds: [1] }));
  });
});

describe("a login's host access in 管理", () => {
  const mika: Login = { app: "home", id: "m1", name: "mika", online: false, usedToday: 0, approvedAt: 1, admin: false, bash: true };

  test("one's own login: no host access switch; another's has it", async () => {
    as(FULL);
    const own = await draw(<LoginDetail l={{ ...mika, id: "k1", name: "kumo" }} />);
    expect(toggle(own)).toBeNull();
    const other = await draw(<LoginDetail l={mika} />);
    expect(toggle(other)).not.toBeNull();
  });

  test("a non-guest sees and unbinds the selected member's GitHub account", async () => {
    as(FULL);
    queryClient.setQueryData(["apps"], { apps: [{ id: "home", web: true }], logins: [mika], invites: [] });
    queryClient.setQueryData(["github"], {
      bindings: [
        { member: "peer/m1", id: 17, login: "another-account", at: 1 },
        { member: "home/m1", id: 42, login: "octocat", at: 2 },
      ],
    });
    const unbind = vi.spyOn(api, "unbindGitHub").mockResolvedValue({ ok: true });
    vi.spyOn(api, "github").mockResolvedValue({ bindings: [] });

    const own = await draw(<LoginDetail l={{ ...mika, id: "k1", name: "kumo" }} />);
    expect(line(own, "GitHub")?.textContent).toContain(t("manage.unbound"));
    const other = await draw(<LoginDetail l={mika} />);
    const github = line(other, "GitHub");
    expect(github?.textContent).toContain("@octocat");
    await click(github);
    expect(other.querySelector('a[href="https://github.com/octocat"]')).not.toBeNull();
    await click(other.querySelector(`button[aria-label="${t("github.unbind")}"]`));
    await click(other.querySelector(`button[aria-label="${t("github.unbindSure")}"]`));
    expect(unbind).toHaveBeenCalledExactlyOnceWith("home/m1");
  });
});

test("only a Master may appoint admins, independently of host use", async () => {
  const login: Login = { app: "home", id: "m2", name: "other", online: false, usedToday: 0 };
  as({ ...FULL, master: true });
  const change = vi.spyOn(api, "setAccess").mockResolvedValue({ who: "home/m2", admin: true, bash: false });
  const el = await draw(<LoginDetail l={login} />);
  await click(toggle(el, t("access.admin")));
  expect(change).toHaveBeenCalledWith("host", "home/m2", expect.objectContaining({ admin: true }));
  as({ ...FULL, master: false, bash: false });
  const restricted = await draw(<LoginDetail l={login} />);
  expect(toggle(restricted, t("access.admin"))).toBeNull();
  expect(toggle(restricted, t("access.bash"))).toBeNull();
});

describe("an agent's invite need", () => {
  const need: Need = { id: "n1", kind: "invite", name: "ipad", asker: "builder", session: "a1", createdAt: 1, expiresAt: 2, channels: ["c1"] };

  test("host access with the channel it was called in; off sends no channels; none picked, not allowed", async () => {
    as(FULL);
    const answer = vi.spyOn(api, "answerConfirm").mockResolvedValue({ id: "n1", kind: "invite", state: "allowed" } as never);
    const el = await draw(<ConfirmCard c={need} at="a1" />);
    expect(toggle(el)!.getAttribute("aria-checked")).toBe("false");
    expect(line(el)!.textContent).toBe(`${t("guest.channels")}Alpha`);
    await click(line(el));
    expect(rowOf("Alpha")!.getAttribute("aria-checked")).toBe("true");
    expect(rowOf("Beta")!.getAttribute("aria-checked")).toBe("false");
    await click(keyOf(document.body, t("guest.pick")));
    const allow = () => keyOf(el, t("confirm.allow"))!;
    await click(allow());
    expect(answer).toHaveBeenLastCalledWith("n1", true, { bash: false, channels: ["c1"] });
  });

  test("host access off, or on with none", async () => {
    as(FULL);
    const answer = vi.spyOn(api, "answerConfirm").mockResolvedValue({ id: "n1", kind: "invite", state: "allowed" } as never);
    const el = await draw(<ConfirmCard c={need} at="a1" />);
    const allow = () => keyOf(el, t("confirm.allow"))!;
    await choose(el, ["Alpha"]);
    expect(allow().disabled).toBe(true);
    await click(toggle(el));
    expect(allow().disabled).toBe(false);
    await click(allow());
    expect(answer).toHaveBeenLastCalledWith("n1", true, { bash: true });
  });
});

// Each entry point a guest does not have (docs/api.md "身份"): absent for it (hidden, not
// greyed), there for a full one. present(el) says whether it is in what was drawn.
type Entry = { name: string; draw: () => Promise<HTMLElement> | HTMLElement; present: (el: HTMLElement) => boolean };
const label = (words: string) => (el: HTMLElement) => !!el.querySelector(`[aria-label="${words}"]`);
const sidebarOf = (tree: Tree) =>
  draw(<Sidebar tree={tree} expanded={() => true} toggle={() => {}} more={() => 0} showMore={() => {}} foldBack={() => {}} selected="" onSelect={() => {}} phone={false} searching={false} search={null} onSearch={() => {}} confirms={[]} onConfirm={() => {}} wsPlus={(_w, el) => el} me={null} chatCode={() => {}} panelsCode={() => {}} />);
const ENTRIES: Entry[] = [
  {
    name: "设置's Iridium line (its update, 公网访问)",
    draw: () =>
      draw(
        <Dialog.Root open>
          <SettingsWindow theme="auto" setTheme={() => {}} />
        </Dialog.Root>,
      ),
    present: label("Iridium"),
  },
  {
    name: "设置's 成员 and Bot",
    draw: () =>
      draw(
        <Dialog.Root open>
          <SettingsWindow theme="auto" setTheme={() => {}} />
        </Dialog.Root>,
      ),
    present: (el) => label(t("manage.members"))(el) && label(t("settings.apps"))(el),
  },
  {
    name: "a login's host access and removal in 设置",
    draw: () => draw(<LoginDetail l={{ app: "home", id: "m1", name: "mika", online: false, usedToday: 0, admin: false, bash: false }} />),
    present: (el) => !!toggle(el),
  },
];

test("settings sidebar omits the Connected Computers section; personal computers live under Me", async () => {
  const login = (m: Me): Login => ({ app: m.app, id: m.login!, name: m.name, online: true, usedToday: 0 });
  for (const me of [GUEST, { ...FULL, admin: false }, { ...FULL, bash: false }]) {
    as(me);
    queryClient.setQueryData(["apps"], { apps: [{ id: "host", host: true, name: "home" }], logins: [login(me)], invites: [] });
    const el = await draw(
      <Dialog.Root open>
        <SettingsWindow theme="auto" setTheme={() => {}} />
      </Dialog.Root>,
    );
    expect(el.querySelector(`section[aria-label="${t("manage.connectedComputers")}"]`)).toBeNull();
    expect(el.querySelector(`[data-flip="item:computer-add:${me.login}"]`)).not.toBeNull();
  }
});

describe("a guest of a channel acts there as a member", () => {
  beforeEach(() => queryClient.setQueryData(["members", "c1"], { channel: "c1", multi: false, members: [], joined: true }));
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
    test(`${!me.bash ? "guest" : "not a guest"}, in ${mode}: ${want}`, async () => {
      as(me);
      expect((await draw(<Modes mode={mode} />)).textContent).toBe(want);
    });
});

describe("设置's Harness page; 角色 a page of the cards read only (kumo, 2026-12-08)", () => {
  test("a guest: no Harness line", async () => {
    as(GUEST);
    await draw(<Dialog.Root open><SettingsWindow theme="auto" setTheme={() => {}} /></Dialog.Root>);
    expect(document.querySelector('button[aria-label="Harness"]')).toBeNull();
  });
  test("a guest: no 角色", async () => {
    as(GUEST);
    await draw(<Dialog.Root open><SettingsWindow theme="auto" setTheme={() => {}} /></Dialog.Root>);
    expect(document.querySelector(`button[aria-label="${t("role.title")}"]`)).toBeNull();
  });
});

describe("a guest's page: what it may not do is not there", () => {
  beforeEach(() => queryClient.setQueryData(["members", "c1"], { channel: "c1", multi: false, members: [], joined: true }));
  for (const e of ENTRIES)
    test(`guest: no ${e.name}`, async () => {
      as(GUEST);
      expect(e.present(await e.draw())).toBe(false);
    });
  for (const e of ENTRIES)
    test(`not a guest: ${e.name}`, async () => {
      as(FULL);
      expect(e.present(await e.draw())).toBe(true);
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
});

// An ask's message in a channel, as a guest sees it (docs/api.md "身份"): open while the
// message carries the live ask; hers when it is among her needs (the stream's "needs").
describe("a guest's asks", () => {
  const card = (id: string, kind: string) => ({ id, kind, title: "", summary: [], options: [] });
  const q: Ask = { requestId: "q1", kind: "question", tool: "AskUserQuestion", input: { questions: [{ question: "Which color?", options: [{ label: "Red" }, { label: "Blue" }] }] }, card: card("ask:a1:q1", "question") };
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
  // In another Iridium's channel the route is the channel's ID; the card is the ask's own.
  test("hers in a linked channel: by the ask's card, not the route", async () => {
    setCarried("needs", { pending: [mine] });
    const el = await draw(<AskLine session="other-node/channel" m={{ ask: q, text: "" }} cwd="/w" />);
    expect(keys(el)).toBeGreaterThan(0);
    expect(el.textContent).not.toContain(t("ask.waitAsker"));
  });
  test("open and not hers: no keys, what it waits on", async () => {
    setCarried("needs", { pending: [] });
    const el = await line({ ask: q, text: "" });
    expect(keys(el)).toBe(0);
    expect(el.textContent).toContain(t("ask.waitAsker"));
  });
  for (const a of [
    { requestId: "p1", kind: "plan", tool: "ExitPlanMode", input: { plan: "1. do it" }, card: card("ask:a1:p1", "plan") },
    { requestId: "t1", kind: "permission", tool: "Bash", input: { command: "ls" }, card: card("ask:a1:t1", "permission") },
  ] as Ask[])
    test(`open ${a.kind}, even of her own turn: a non-guest member's`, async () => {
      setCarried("needs", { pending: [{ ...mine, id: `ask:a1:${a.requestId}` }] });
      const el = await line({ ask: a, text: "" });
      // Its head's own key (its details) stays; none that answers.
      for (const k of [t("ask.approve"), t("ask.keepPlanning"), t("ask.allow"), t("ask.deny")]) expect(keyOf(el, k)).toBeUndefined();
      expect(el.querySelectorAll("button")).toHaveLength(1);
      expect(el.textContent).toContain(t("ask.waitNonGuest"));
    });
});

// Answered in another Iridium's channel at once (its live message): the ask's own card, sent by
// the channel's route; never one made of the route (no_such_session there).
test("a live remote permission prompt submits the ask's own card", async () => {
  as(FULL);
  const answer = vi.spyOn(api, "answer").mockResolvedValue({});
  const card = "ask:agent-session:r1";
  const ask: Ask = { requestId: "r1", kind: "permission", tool: "Bash", input: { command: "ls" }, card: { id: card, kind: "permission", title: "", summary: [], options: [] } };
  const channel = "other-node/channel";
  const el = await draw(<AskLine session={channel} m={{ ask, text: "" }} cwd="/w" />);
  await click(keyOf(el, t("ask.allow")));
  expect(answer).toHaveBeenCalledWith(channel, { card, option: "allow" });
});
