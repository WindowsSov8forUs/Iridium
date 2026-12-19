// A channel of another Iridium (otae) read here, by the IDs that are the same everywhere (docs/node.md
// "身份", kumo, 2026-12-10): an <at id="otae/agent:k1"/> in its words is Kaede by her nick, never her
// raw ID (nick.tsx nickBy: by the whole member ID, among the agents and the people alike); its agents
// at work are in the top bar's work key, their states read where their node's are carried
// ("session:otae/<session>", chats.ts nodeStateAhead; gate.ts useFarAgents), never by a session of
// this one's of the same name.
import { Menu } from "@base-ui/react/menu";
import { Tooltip } from "@base-ui/react/tooltip";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, useEffect, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { api, farPeopleOf, knowMe, setFarPeople, type ChannelMessage } from "../src/api/client";
import type { App, ChannelMembers, Login, Session, SessionState } from "../src/api/types.gen";
import { useFarAgents } from "../src/chat/channel/gate";
import { msgOf, type AgentRow } from "../src/chat/channel/lib";
import { nickBy, Nicks, NickWords, SeqRefs, type Named } from "../src/chat/channel/nick";
import { GroupView } from "../src/chat/channel/page";
import { grouped, ordered } from "../src/chat/channel/rows";
import { ChannelCard } from "../src/chat/channel/channelcard";
import { BotList, InviteBody } from "../src/chat/channel/top";
import { Bar } from "../src/chat/chat";
import { SessionFace } from "../src/chat/mention";
import { lendWork, unlendWork, WorkKey } from "../src/chat/channel/workkey";
import { Assistant } from "../src/chat/said";
import { fromSatori } from "../src/chat/refs";
import { t } from "../src/i18n";
import { getCarried, setCarried, useSession } from "../src/store";
import { useModelMenu } from "../src/chat/meters";
import { nodeStateAhead, revokeTurnPermission } from "../src/chats";
import { appsAt, agentsAt } from "../src/data";
import { appPrefixAt } from "../src/who";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

// This Iridium is "home" (Me.node); otae a node linked to it.
const APPS = [{ id: "otae", name: "otae", type: "iridium", online: true, usedToday: 0 }, { id: "home", name: "ir_web", web: true, online: true, usedToday: 0 }] as App[];
const ME = { id: "home/o1", name: "kumo", app: "home", node: "home", login: "o1", local: true, public: false, admin: true, bash: true, usedToday: 0 };
knowMe(ME);

const FAR = "otae/c1";
// Its members as api.ts farMembers gives them: no session (it is otae's), each by its ID whole.
const MEMBERS: ChannelMembers = {
  channel: FAR,
  joined: true,
  me: "home/o1",
  members: [
    { member: "otae/agent:k1", name: "Kaede", node: "otae", agent: "claude" },
    { member: "otae/agent:r1", name: "Ren", node: "otae", agent: "codex" },
    { member: "home/o1", name: "kumo" },
  ],
  apps: [],
  logins: [],
};
const row = (member: string, nick: string, more: Partial<AgentRow> = {}): AgentRow => ({ session: "", member, agent: "claude", nick, name: "", status: "idle", on: [], ...more });
const state = (id: string, status: string) => ({ id, agent: "claude", cwd: "", status, hosted: true, live: true, updatedAt: 1, asks: [], tasks: [], queue: [], end: 0, proc: 1 }) as unknown as SessionState;

let client: QueryClient;
let fetched: typeof fetch;
const roots: ReturnType<typeof createRoot>[] = [];
beforeEach(() => {
  fetched = globalThis.fetch;
  globalThis.fetch = (async () => new Response("{}", { status: 404 })) as typeof fetch;
  client = new QueryClient({ defaultOptions: { queries: { enabled: false, retry: false } } });
  client.setQueryData(["me"], ME);
  client.setQueryData(["apps"], { apps: APPS, logins: [] as Login[], invites: [] });
  client.setQueryData(["members", FAR], MEMBERS);
});
afterEach(async () => {
  for (const r of roots.splice(0)) await act(async () => r.unmount());
  for (const k of ["binds", "session:otae/k1", "session:otae/r1", "session:k1"]) setCarried(k, undefined);
  unlendWork(FAR);
  client.clear();
  vi.restoreAllMocks();
  globalThis.fetch = fetched;
  document.body.innerHTML = "";
});
async function draw(node: ReactNode): Promise<HTMLDivElement> {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  roots.push(root);
  await act(async () => root.render(<QueryClientProvider client={client}>{node}</QueryClientProvider>));
  return host;
}

describe("an <at id/> of a node's agent", () => {
  const kaede = row("otae/agent:k1", "Kaede", { node: "otae" });
  test("named by its nick, by its whole ID among the agents and the people alike", () => {
    // A node's channel: its agents among its people (person.tsx usePeople).
    const far = { agents: [], people: [kaede] };
    expect(nickBy(far, "otae/agent:k1")).toBe("Kaede");
    expect(fromSatori('<at id="otae/agent:k1"/> look', (id) => nickBy(far, id))).toBe("@Kaede look");
    // One of this Iridium's, among the agents.
    const here = { agents: [row("home/agent:s1", "Mio", { session: "s1" })], people: [] };
    expect(nickBy(here, "home/agent:s1")).toBe("Mio");
    // A session of this one's of the same name is not otae's agent.
    expect(nickBy({ agents: [row("home/agent:k1", "Here", { session: "k1" })], people: [] }, "otae/agent:k1")).toBeUndefined();
  });

  test("drawn in an agent's words in otae's channel: its nick, not its ID", async () => {
    const ren = { id: "otae/agent:r1", name: "Ren", is_bot: true, _data: { node: "otae", runs: "GPT", agent: "codex" } };
    const cm: ChannelMessage = { id: "2", content: '@Kaede over to you, <at id="otae/agent:k1"/> <at name="Kaede"/> <at type="all"/> <at role="agent"/>', user: ren, created_at: 1_000_000, _data: { kind: "reply" } };
    const g = grouped(ordered([msgOf(cm)!], new Map(), []), () => false)[0]!;
    const named: Named = { agents: [], people: [kaede, row("otae/agent:r1", "Ren", { node: "otae" })], names: ["Kaede", "Ren"], card: () => null, channel: FAR };
    const box = await draw(
      <Nicks.Provider value={named}>
        <GroupView g={g} channel={FAR} agents={[]} who={() => ({ mine: false, who: { kind: "you", name: "?", device: "none" } }) as never} record={() => {}} call={() => {}} may quoted={() => undefined} bars={() => null} />
      </Nicks.Provider>,
    );
    await act(async () => new Promise((r) => setTimeout(r, 20)));
    const said = box.querySelector('[data-seq="2"]')?.textContent ?? "";
    expect(said).toContain("@Kaede over to you");
    expect(Array.from(box.querySelectorAll(".chat-body-text button"), (b) => b.textContent)).toEqual(["@Kaede", "@Kaede"]);
    expect(box.querySelector(".chat-body-text .lucide-users")).not.toBeNull();
    expect(box.querySelector(".chat-body-text .lucide-bot")).not.toBeNull();
    expect(said).not.toContain("otae/agent:k1");
  });
});

test("live agent words, script output and human messages use their own mention rules", async () => {
  const named: Named = { agents: [row("home/agent:r1", "Rin")], people: [], names: ["Rin"], card: () => null };
  const block = { at: "4", kind: "assistant" as const, text: '@Rin <at name="Rin"/> #3 owner/repo#123' };
  const box = await draw(
    <Nicks.Provider value={named}>
      <SeqRefs.Provider value={{ end: 4, jump: () => {} }}>
        <section><Assistant b={block} session={FAR} draft={{ live: true }} /></section>
        <section><Assistant b={block} session={FAR} plainNicks /></section>
        <section><NickWords text="@Rin" /></section>
      </SeqRefs.Provider>
    </Nicks.Provider>,
  );
  const [agent, script, human] = box.querySelectorAll("section");
  const buttons = (el: Element) => Array.from(el.querySelectorAll("button, [role=button]"), (b) => b.textContent);
  expect(buttons(agent!)).toEqual(["@Rin", "#3", "owner/repo#123"]);
  expect(agent!.textContent).toContain("@Rin @Rin");
  expect(buttons(script!)).toEqual(["@Rin", "@Rin", "#3", "owner/repo#123"]);
  expect(buttons(human!)).toEqual(["@Rin"]);
});

describe("the work key of a node's channel", () => {
  /** The channel's page as it lends its workers (page.tsx): a node's channel's agents, their states
   *  by where their records are. */
  function Page() {
    const { rows, recs, states } = useFarAgents(FAR, MEMBERS);
    useEffect(() => lendWork(FAR, { agents: rows, stateAt: (rec) => states[recs.indexOf(rec)], msgs: [], jump: () => {}, may: true, solo: rows.length === 1 }));
    return <WorkKey id={FAR} />;
  }
  const key = () => document.querySelector<HTMLButtonElement>(`button[aria-label^="${t("bar.label")}"]`);

  test("a bound login can withdraw only from its own remote turn, even with names and session ids repeated", async () => {
    const pair = { here: ME.id, there: "otae/pair" };
    const mine = { who: pair.there, name: ME.name, role: "member", initiator: true };
    const other = { ...mine, who: "otae/other" };
    const peer = { who: "otae/peer", name: "Peer", role: "member" };
    const run = (id: string) => ({ ...state(id, "running"), node: "otae" });
    setCarried("session:k1", { ...state("k1", "running"), turnHolders: [{ ...mine, who: ME.id }, peer] });
    setCarried("session:otae/k1", { ...run("otae/k1"), turnHolders: [mine, peer] });
    setCarried("session:otae/r1", { ...run("otae/r1"), turnHolders: [other] });
    setCarried("binds", { binds: [{ ...pair, state: "sent" }] });
    const revoke = vi.spyOn(api, "revokeTurnPermission").mockResolvedValue({ ok: true, changed: true, turnHolders: [peer], turnRevoked: false });
    let finishRead!: (value: SessionState) => void;
    vi.spyOn(api, "session").mockReturnValueOnce(new Promise<SessionState>((resolve) => { finishRead = resolve; }));
    const buttons = () => document.querySelectorAll<HTMLButtonElement>(`button[aria-label="${t("bar.revokePerm")}"]`);
    await draw(
      <Tooltip.Provider>
        <Page />
      </Tooltip.Provider>,
    );
    await act(async () => key()!.click());
    expect(buttons()).toHaveLength(0);
    await act(async () => setCarried("binds", { binds: [{ ...pair, state: "bound" }] }));
    expect(buttons()).toHaveLength(1);
    const pending = nodeStateAhead("otae/k1", true);
    await act(async () => buttons()[0]!.click());
    expect(revoke).toHaveBeenCalledExactlyOnceWith("otae/k1");
    // Shared-channel state is fetched on demand. The agent may stay silent after the response.
    expect(buttons()).toHaveLength(0);
    // An older prefetched response must not restore the button.
    await act(async () => {
      finishRead({ ...run("otae/k1"), turnHolders: [mine, peer] });
      await pending;
    });
    expect(buttons()).toHaveLength(0);
    await act(async () => setCarried("session:otae/r1", { ...run("otae/r1"), turnHolders: [other, { ...mine, who: ME.id, initiator: false }] }));
    expect(buttons()).toHaveLength(1);
    await act(async () => buttons()[0]!.click());
    expect(revoke).toHaveBeenLastCalledWith("otae/r1");
  });

  test.each(["old", "new"])("a member joining during withdrawal is shown when the %s read finishes first", async (first) => {
    const id = "otae/k1";
    const key = `session:${id}`;
    const mine = { who: ME.id, name: ME.name, role: "member", initiator: true };
    const joined = { who: "otae/new", name: "Ren", role: "member" };
    const old = { ...state(id, "running"), turnHolders: [mine] };
    const latest = { ...old, turnHolders: [{ ...joined, avatar: "/proxy/new" }] };
    setCarried(key, old);
    let finishOld!: (st: SessionState) => void;
    let finishNew!: (st: SessionState) => void;
    const read = vi.spyOn(api, "session")
      .mockReturnValueOnce(new Promise<SessionState>((resolve) => { finishOld = resolve; }))
      .mockReturnValueOnce(new Promise<SessionState>((resolve) => { finishNew = resolve; }));
    vi.spyOn(api, "revokeTurnPermission").mockResolvedValue({ ok: true, changed: true, turnHolders: [joined], turnRevoked: false });
    const pending = nodeStateAhead(id, true);
    const withdrawing = revokeTurnPermission(id);
    await Promise.resolve();
    if (first === "old") {
      finishOld({ ...old });
      await pending;
      // Finishing the old read must not evict the newer one from the in-flight map.
      void nodeStateAhead(id, true);
      finishNew(latest);
    } else {
      finishNew(latest);
      expect(read).toHaveBeenCalledTimes(2);
      await withdrawing;
      finishOld({ ...old });
    }
    await Promise.all([pending, withdrawing]);
    expect(read).toHaveBeenCalledTimes(2);
    expect(getCarried<SessionState>(key)?.turnHolders).toEqual(latest.turnHolders);
  });

  test("its agent at work by its state carried as otae's (session:otae/k1): the key, its count", async () => {
    setCarried("session:otae/k1", { ...state("otae/k1", "running"), node: "otae" } as SessionState);
    await draw(<Page />);
    await act(async () => new Promise((r) => setTimeout(r, 20)));
    expect(key()?.getAttribute("aria-label")).toBe(`${t("bar.label")} 1`);
    // Its turn ends there: the key goes.
    await act(async () => setCarried("session:otae/k1", { ...state("otae/k1", "idle"), node: "otae" } as SessionState));
    await act(async () => new Promise((r) => setTimeout(r, 20)));
    expect(key()).toBeNull();
  });

  test("a session of this one's of the same name at work: no key", async () => {
    setCarried("session:k1", state("k1", "running"));
    await draw(<Page />);
    await act(async () => new Promise((r) => setTimeout(r, 20)));
    expect(key()).toBeNull();
  });
});

test("rapid model picks show the latest choice and send it after the in-flight write", async () => {
  const id = "otae/k1";
  const models = ["old", "a", "b", "c"].map((value) => ({ value, name: value.toUpperCase() }));
  const old = { ...state(id, "running"), model: "old", models };
  setCarried(`session:${id}`, old);
  let finish!: () => void;
  const write = vi.spyOn(api, "model").mockResolvedValue({ ok: true })
    .mockImplementationOnce(() => new Promise((resolve) => { finish = () => resolve({ ok: true }); }));
  const read = vi.spyOn(api, "session").mockResolvedValue({ ...old, model: "c", pick: "c" });
  let menu!: ReturnType<typeof useModelMenu>;
  function Model() {
    menu = useModelMenu(useSession(id)!);
    return <span>{menu.label}</span>;
  }
  const host = await draw(<Model />);
  let first!: Promise<void>;
  await act(async () => { first = menu.pickModel("a"); });
  await act(async () => { void menu.pickModel("b"); void menu.pickModel("c"); });
  expect(menu.switching?.value).toBe("c");
  expect(host.textContent).toBe("OLD");
  expect(write.mock.calls).toEqual([[id, "a"]]);
  await act(async () => { finish(); await first; });
  expect(write.mock.calls).toEqual([[id, "a"], [id, "c"]]);
  expect(read).toHaveBeenCalledTimes(1);
  expect(host.textContent).toBe("C");
  expect(menu.switching).toBeUndefined();
});

test("a model change supersedes a pending peer read and stays usable after a failed refresh", async () => {
  const id = "otae/k1";
  const old = { ...state(id, "running"), model: "opus", models: [{ value: "opus", name: "Opus" }, { value: "haiku", name: "Haiku" }] };
  setCarried(`session:${id}`, old);
  let finishOld!: (s: SessionState) => void;
  const write = vi.spyOn(api, "model").mockResolvedValue({ ok: true });
  vi.spyOn(api, "session")
    .mockReturnValueOnce(new Promise<SessionState>((resolve) => { finishOld = resolve; }))
    .mockResolvedValueOnce({ ...old, model: "haiku", pick: "haiku" })
    .mockRejectedValueOnce(new Error("disconnected"))
    .mockResolvedValueOnce(old);
  let menu!: ReturnType<typeof useModelMenu>;
  function Model() {
    menu = useModelMenu(useSession(id)!);
    return <span>{menu.label}</span>;
  }
  const host = await draw(<Model />);
  const pending = nodeStateAhead(id, true);
  await act(async () => menu.pickModel("haiku"));
  expect(host.textContent).toBe("Haiku");
  finishOld(old);
  await act(async () => { await pending; });
  expect(host.textContent).toBe("Haiku");
  await act(async () => menu.pickModel("opus"));
  expect(menu.switching).toBeUndefined();
  await act(async () => menu.pickModel("opus"));
  expect(write).toHaveBeenCalledTimes(3);
  expect(host.textContent).toBe("Opus");
});

describe("far channel + invite tabs", () => {
  const HOST_APP = { id: "local", name: "Iridium", host: true, online: true, computer: { os: "linux", arch: "amd64", hostname: "home", agents: [] }, usedToday: 0 } as unknown as App;
  const FAR_APPS = [
    { id: "otae", name: "ir_web", web: true, online: true, usedToday: 0 },
    { id: "koishi", name: "Koishi", type: "satori", online: true, usedToday: 0 },
    { id: "starfx", name: "starfx", type: "iridium", online: true, far: true, shares: ["claude"], usedToday: 0 },
  ] as App[];
  const FAR_LOGINS = [
    { app: "koishi", id: "bot1", name: "BotOne", approvedAt: 1, online: true },
    { app: "starfx", id: "claude", name: "Claude", approvedAt: 1, online: true },
  ] as Login[];

  test("appPrefixAt uses the target node for another node's bots, keeping link IDs bare", () => {
    expect(appPrefixAt({ id: "koishi", type: "satori" }, "otae")).toBe("otae/koishi");
    expect(appPrefixAt({ id: "starfx", type: "iridium" }, "otae")).toBe("starfx");
    expect(appPrefixAt({ id: "otae", web: true }, "otae")).toBe("otae");
  });

  test("shows only node tabs, reads roles/choices via channel+node, and adds peer agent", async () => {
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    qc.setQueryData(["me"], ME);
    qc.setQueryData(["apps"], { apps: [HOST_APP, ...APPS], logins: [] as Login[], invites: [] });
    qc.setQueryData(appsAt(FAR).queryKey, { apps: FAR_APPS, logins: FAR_LOGINS, invites: [] });
    qc.setQueryData<ChannelMembers>(["members", FAR], setFarPeople({ ...MEMBERS }, ["*"]));
    qc.setQueryData(agentsAt(FAR).queryKey, [{ agent: "claude", version: "2" }]);
    qc.setQueryData(["roles", "at", "otae"], []);
    const rolesSpy = vi.spyOn(api, "roles").mockResolvedValue([]);
    const choicesSpy = vi.spyOn(api, "agentChoices").mockResolvedValue({ models: [], efforts: [] });
    const addSpy = vi.spyOn(api, "addMember").mockResolvedValue({ channel: FAR, joined: true, members: [{ member: "starfx/agent:s2" }], apps: [], logins: [] });

    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    roots.push(root);
    await act(async () =>
      root.render(
        <QueryClientProvider client={qc}>
          <Tooltip.Provider>
            <Menu.Root open>
              <Menu.Portal>
                <Menu.Positioner>
                  <Menu.Popup>
                    <InviteBody id={FAR} done={() => {}} />
                  </Menu.Popup>
                </Menu.Positioner>
              </Menu.Portal>
            </Menu.Root>
          </Tooltip.Provider>
        </QueryClientProvider>,
      ),
    );
    const tabBtn = (label: string) => [...document.body.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.includes(label));
    expect(tabBtn(t("term.local"))).toBeTruthy();
    expect(tabBtn("Bot")).toBeUndefined();
    expect(tabBtn("starfx")).toBeTruthy();

    // Switch to starfx tab: queries roles and choices with channel=FAR and node=starfx.
    await act(async () => tabBtn("starfx")!.click());
    await act(async () => new Promise((r) => setTimeout(r, 20)));
    expect(rolesSpy).toHaveBeenCalledWith("starfx", FAR);
    expect(choicesSpy).toHaveBeenCalledWith("claude", { channel: FAR, node: "starfx" }, false);

    // A peer with an empty model list still requires confirmation.
    const claudeItem = [...document.body.querySelectorAll<HTMLElement>('[role="menuitem"]')].find((el) => el.textContent?.includes("Claude"));
    expect(claudeItem).toBeTruthy();
    await act(async () => claudeItem!.click());
    expect(addSpy).not.toHaveBeenCalled();
    const invite = [...document.body.querySelectorAll<HTMLElement>('[role="menuitem"]')].find((el) => el.textContent === t("channel.invite"))!;
    await act(async () => invite.click());
    expect(addSpy).toHaveBeenCalledWith(FAR, expect.objectContaining({ node: "starfx", agent: "claude", greet: true }));
    qc.clear();
  });

  test("toggling a Bot on a far channel sends target node's prefix and keeps existing people", async () => {
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    qc.setQueryData(["me"], ME);
    qc.setQueryData(["apps"], { apps: [HOST_APP, ...APPS], logins: [] as Login[], invites: [] });
    qc.setQueryData(appsAt(FAR).queryKey, { apps: FAR_APPS, logins: FAR_LOGINS, invites: [] });
    qc.setQueryData<ChannelMembers>(["members", FAR], setFarPeople({ ...MEMBERS }, ["*"]));
    qc.setQueryData(agentsAt(FAR).queryKey, [{ agent: "claude", version: "2" }]);
    qc.setQueryData(["roles", "at", "otae"], []);
    const setPeopleSpy = vi
      .spyOn(api, "setPeople")
      .mockResolvedValueOnce({ channel: FAR, joined: true, members: [{ member: "otae/*" }, { member: "starfx/*" }], apps: [], logins: [] })
      .mockResolvedValueOnce({ channel: FAR, joined: true, members: [{ member: "*" }], apps: [], logins: [] });

    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    roots.push(root);
    await act(async () =>
      root.render(
        <QueryClientProvider client={qc}>
          <Tooltip.Provider>
            <Menu.Root open>
              <Menu.Portal>
                <Menu.Positioner>
                  <Menu.Popup>
                    <BotList id={FAR} />
                  </Menu.Popup>
                </Menu.Positioner>
              </Menu.Portal>
            </Menu.Root>
          </Tooltip.Provider>
        </QueryClientProvider>,
      ),
    );
    const koishi = [...document.body.querySelectorAll<HTMLElement>('[role="menuitem"]')].find((el) => el.textContent?.includes("Koishi"));
    expect(koishi).toBeTruthy();
    await act(async () => {
      koishi!.dispatchEvent(new PointerEvent("pointermove", { bubbles: true }));
      koishi!.dispatchEvent(new MouseEvent("mouseenter", { bubbles: true }));
      koishi!.click();
    });
    await act(async () => new Promise((r) => setTimeout(r, 40)));
    const everyoneItem = [...document.body.querySelectorAll<HTMLElement>('[role="menuitem"]')].find((el) => el.textContent?.trim() === t("channel.everyone"));
    expect(everyoneItem).toBeTruthy();
    await act(async () => everyoneItem!.click());
    expect(setPeopleSpy).toHaveBeenCalledTimes(1);
    const [ch, next] = setPeopleSpy.mock.calls[0]!;
    expect(ch).toBe(FAR);
    // Turning off otae/koishi/* from "*" keeps otae/*, starfx/*, and caller home/o1; excludes otae/koishi/*.
    expect(next).toContain("otae/*");
    expect(next).toContain("starfx/*");
    expect(next).not.toContain("otae/koishi/*");
    expect(next).not.toContain("home/koishi/*");
    // Wait for setPeople's response to update cached farPeople, then toggle back on: "*" must be preserved from ms.members.
    await act(async () => new Promise((r) => setTimeout(r, 10)));
    expect(farPeopleOf(qc.getQueryData<ChannelMembers>(["members", FAR]))).toEqual(["otae/*", "starfx/*"]);
    await act(async () => everyoneItem!.click());
    await act(async () => new Promise((r) => setTimeout(r, 10)));
    expect(setPeopleSpy).toHaveBeenCalledTimes(2);
    expect(farPeopleOf(qc.getQueryData<ChannelMembers>(["members", FAR]))).toEqual(["*"]);
    qc.clear();
  });
});

describe("SessionFace on a far channel (#885)", () => {
  test("passes remote agent avatar src for single and multi-agent far channels", async () => {
    const a1 = "/v1/internal/nodes/otae/avatar?src=%2Fv1%2Finternal%2Fchannels%2Fk1%2Favatar&v=1";
    const a2 = "/v1/internal/nodes/otae/avatar?src=%2Fv1%2Finternal%2Fchannels%2Fk2%2Favatar&v=2";
    const single = { id: FAR, node: "otae", agent: "", cwd: "", status: "idle", hosted: false, live: false, updatedAt: 1, channel: true, agents: [{ session: "k1", agent: "claude", avatar: a1 }] } as unknown as Session;
    const multi = { ...single, agents: [{ session: "k1", agent: "claude", avatar: a1 }, { session: "k2", agent: "codex", avatar: a2 }] } as unknown as Session;
    const el1 = await draw(<SessionFace s={single} list={[]} size={14} />);
    expect([...el1.querySelectorAll("img")].map((i) => i.getAttribute("src"))).toContain(a1);
    const el2 = await draw(<SessionFace s={multi} list={[]} size={14} />);
    const srcs = [...el2.querySelectorAll("img")].map((i) => i.getAttribute("src"));
    expect(srcs).toContain(a1);
    expect(srcs).toContain(a2);
  });

  test("Bar and ChannelCard pass remote agent avatar src for far channels (#924)", async () => {
    const a1 = "/v1/internal/nodes/otae/avatar?src=%2Fv1%2Finternal%2Fchannels%2Fk1%2Favatar&v=1";
    const a2 = "/v1/internal/nodes/otae/avatar?src=%2Fv1%2Finternal%2Fchannels%2Fk2%2Favatar&v=2";
    const single = { id: FAR, node: "otae", agent: "", cwd: "", status: "idle", hosted: false, live: false, updatedAt: 1, channel: true, agents: [{ session: "k1", agent: "claude", avatar: a1 }] } as unknown as Session;
    const multi = { ...single, agents: [{ session: "k1", agent: "claude", avatar: a1 }, { session: "k2", agent: "codex", avatar: a2 }] } as unknown as Session;
    const bar1 = await draw(<Tooltip.Provider><Bar s={single} /></Tooltip.Provider>);
    expect([...bar1.querySelectorAll("img")].map((i) => i.getAttribute("src"))).toContain(a1);
    const bar2 = await draw(<Tooltip.Provider><Bar s={multi} /></Tooltip.Provider>);
    const bar2Srcs = [...bar2.querySelectorAll("img")].map((i) => i.getAttribute("src"));
    expect(bar2Srcs).toContain(a1);
    expect(bar2Srcs).toContain(a2);

    client.setQueryData(["members", FAR], {
      ...MEMBERS,
      members: [
        { member: "otae/agent:k1", name: "Kaede", node: "otae", agent: "claude", avatar: a1 },
        { member: "otae/agent:k2", name: "Ren", node: "otae", agent: "codex", avatar: a2 },
      ],
    });
    const card = await draw(<ChannelCard id={FAR} agent={"" as never} />);
    const cardSrcs = [...card.querySelectorAll("img")].map((i) => i.getAttribute("src"));
    expect(cardSrcs).toContain(a1);
    expect(cardSrcs).toContain(a2);
  });
});
