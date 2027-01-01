// An agent of another Iridium drawn by the same code as one of this one's (who.ts; docs/link.md
// "谁"; kumo, 2026-12-08: "依赖注入 … 复用驱动器"): one AgentFace, one AgentCard, one WorkLine,
// what may be done with it here (canOf) what its node lets a guest of its channel do, done there by
// "otae/k1", "otae/c1" (its line opened, its record read, its turn stopped, its model set, its menu
// the same but 编辑资料): nothing asked here by its session as this one's. A node's
// channel's members: its agents agents, its people people (person.tsx usePeople). A person of
// another Iridium carries the face it gave (lib.ts msgOf).
import { Tooltip } from "@base-ui/react/tooltip";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { api, knowMe } from "../src/api/client";
import type { App, ChannelMembers, Login } from "../src/api/types.gen";
import { agentRow, farAgentRow, msgOf, type AgentRow } from "../src/chat/channel/lib";
import { AgentBars, GroupView, personWho } from "../src/chat/channel/page";
import { sessionQuotaQ } from "../src/chats";
import { channelLog } from "../src/chat/channel/log";
import { forgetRefreshes } from "../src/quota";
import { go, route, useUsageAt } from "../src/route";
import { usePlaceName } from "../src/usage";
import { grouped, ordered } from "../src/chat/channel/rows";
import { MemberPic } from "../src/chat/channel/face";
import { AgentFace, RemoveAsk } from "../src/chat/channel/members";
import { useNamed, usePeople } from "../src/chat/channel/person";
import { useRecvGroups, type RecvGroups } from "../src/chat/channel/recv";
import { WorkLine } from "../src/chat/work";
import { collectSpans, resetSpans } from "../src/chat/spans";
import { setLang, t } from "../src/i18n";
import { agentOfRecord, CAN_ALL, CAN_NODE, CAN_NONE, canOf, localSession, noteMounted, recordOf, resetMounted } from "../src/who";
import { setCarried, useCarried } from "../src/store";
import { events, opened } from "../src/stream";
import { Dialog } from "@base-ui/react/dialog";
import { RecordPage } from "../src/chat/recordwindow";
import type { NodeRows, Session, SessionState } from "../src/api/types.gen";
import { useQuery } from "../src/api/query";
import { agentsAt } from "../src/data";
import { useTemplates } from "../src/libraries";
import { farNode } from "../src/node";
import { ChannelCard } from "../src/chat/channel/channelcard";
import { TopRight } from "../src/chat/channel/top";
import { sessionTags } from "../src/colors";
import { useChannelWork } from "../src/chat/channel/workkey";
import { writingOf } from "../src/chat/channel/workstate";
import { SessionRow, sessionActions } from "../src/sidebar";
import { sessionStatusText } from "../src/ui";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const app = (id: string, more: Partial<App>): App => ({ id, name: id, online: true, usedToday: 0, ...more });
// This Iridium is "home" (Me.node), its people "home/<login>", its agents "home/agent:<session>".
const APPS = [app("otae", { type: "iridium", name: "otae" }), app("home", { web: true })];
const ME = { id: "home/o1", name: "kumo", app: "home", node: "home", login: "o1", local: true, public: false, admin: true, bash: true, usedToday: 0 };
knowMe(ME);

// Kaede, an agent of otae, as its channel's member and its message's author give it here.
const AVATAR = "/v1/internal/nodes/otae/avatar?src=%2Fk1&v=3";
const kaede: AgentRow = { session: "k1", member: "otae/agent:k1", agent: "claude", nick: "Kaede", name: "Claude Opus", status: "idle", on: [], avatar: AVATAR, node: "otae" };

let client: QueryClient;
let asked: string[];
let fetched: typeof fetch;
const roots: ReturnType<typeof createRoot>[] = [];
beforeEach(() => {
  forgetRefreshes();
  asked = [];
  fetched = globalThis.fetch;
  globalThis.fetch = (async (u: RequestInfo | URL) => {
    asked.push(String(u));
    return new Response("{}", { status: 404 });
  }) as typeof fetch;
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  client.setQueryData(["me"], ME);
  client.setQueryData(["apps"], { apps: APPS, logins: [] as Login[], invites: [] });
});
afterEach(async () => {
  for (const r of roots.splice(0)) await act(async () => r.unmount());
  client.clear();
  globalThis.fetch = fetched;
  document.body.innerHTML = "";
});
async function draw(node: ReactNode): Promise<HTMLDivElement> {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  roots.push(root);
  await act(async () =>
    root.render(
      <QueryClientProvider client={client}>
        <Tooltip.Provider>{node}</Tooltip.Provider>
      </QueryClientProvider>,
    ),
  );
  return host;
}
/** Waits till it is so. */
const until = (so: () => unknown) =>
  vi.waitFor(
    async () => {
      await act(async () => {});
      expect(so()).toBeTruthy();
    },
    { timeout: 10_000, interval: 5 },
  );
/** Whatever was asked of this Iridium by k1, or drawn from where k1 would be its session here. */
const byK1 = () => [...asked, ...[...document.querySelectorAll("img")].map((i) => i.getAttribute("src") ?? "")].filter((u) => /sessions\/k1|channels\/k1|agent%3Ak1|[?&]session=k1/.test(u));

describe("what may be done with an agent here", () => {
  test("all of it for one of this Iridium's, one a node runs for it too; a node's own its line opened alone", () => {
    expect(canOf("home/agent:s1")).toEqual(CAN_ALL);
    // Run by otae for this one: member ID uses its running node; bare session when mounted.
    expect(localSession("otae/agent:s1")).toBeUndefined();
    expect(canOf("otae/agent:s1")).toEqual(CAN_NODE);
    expect(localSession({ member: "otae/agent:s1", node: "otae", local: true })).toBe("s1");
    expect(canOf({ member: "otae/agent:s1", node: "otae", local: true })).toEqual(CAN_ALL);
    noteMounted([{ member: "otae/agent:s1", session: "s1" }]);
    try {
      expect(localSession("otae/agent:s1")).toBe("s1");
      expect(canOf("otae/agent:s1")).toEqual(CAN_ALL);
      expect(agentOfRecord("s1")).toBe("otae/agent:s1");
    } finally {
      resetMounted();
    }
    expect(canOf(kaede)).toEqual(CAN_NODE);
    expect(canOf({ id: "otae/agent:k1", _data: { node: "otae" } })).toEqual(CAN_NODE);
    expect(agentOfRecord("otae/k1")).toBe("otae/agent:k1");
    expect(agentOfRecord("s1")).toBe("home/agent:s1");
    // A person of a node's, an app's login: none.
    expect(canOf({ id: "otae/mio", _data: { node: "otae" } })).toEqual(CAN_NONE);
  });
});

describe("a node's agent's line opened (CAN_NODE)", () => {
  /** block.list's answer: two calls of k1's record at otae, lines 10 and 12. */
  const record = () => {
    knowMe(ME);
    act(() => resetSpans());
    const bodies: { channel_id?: string }[] = [];
    globalThis.fetch = (async (u: RequestInfo | URL, init?: RequestInit) => {
      asked.push(String(u));
      if (!String(u).endsWith("/block.list")) return new Response("{}", { status: 404 });
      bodies.push(JSON.parse(String(init?.body)));
      const data = [
        { id: "10.0", content: '<iridium:tool name="Bash" id="t1"><iridium:input>{"command":"go test"}</iridium:input><iridium:result at="11.0">ok</iridium:result></iridium:tool>' },
        { id: "12.0", content: '<iridium:tool name="Read" id="t2"><iridium:input>{"file_path":"/a.go"}</iridium:input><iridium:result at="13.0">x</iridium:result></iridium:tool>' },
      ];
      return new Response(JSON.stringify({ data, _data: { start: 10, end: 20, more: false } }), { headers: { "content-type": "application/json" } });
    }) as typeof fetch;
    return bodies;
  };

  test("its steps read from its record through its node, by otae/k1; its stop key stops it there; nothing asked by k1 as this one's", async () => {
    const bodies = record();
    const box = await draw(<WorkLine channel="otae/c1" n={7} session="otae/k1" work={{ steps: 2, running: false, tool: "Read", from: 10, to: 20, ms: 900 }} may can={CAN_NODE} />);
    const key = box.querySelector<HTMLButtonElement>("button[aria-expanded]:not([aria-haspopup])")!;
    expect(key.disabled).toBe(false);
    await act(async () => key.click());
    await until(() => box.querySelectorAll("[data-step-row]").length === 2);
    expect(key.getAttribute("aria-expanded")).toBe("true");
    expect(bodies[0]).toMatchObject({ channel_id: "otae/k1", next: "10", direction: "after" });
    expect(bodies.every((b) => b.channel_id === "otae/k1")).toBe(true);
    expect(box.querySelector("[data-step-row]")!.textContent).toContain("go test");
    const running = await draw(<WorkLine channel="otae/c1" n={8} session="otae/k1" work={{ steps: 1, running: true, tool: "Bash", from: 10, at: Date.now() }} may can={CAN_NODE} />);
    // Its stop key: its turn stopped at otae, by otae/k1 (docs/link.md "谁").
    const stop = running.querySelector<HTMLButtonElement>(`button[aria-label="${t("channel.stop")}"]`)!;
    expect(stop).not.toBeNull();
    await act(async () => stop.click());
    expect(asked.filter((u) => /\/interrupt$/.test(u))).toEqual(["/v1/internal/sessions/otae%2Fk1/interrupt"]);
    expect(byK1()).toEqual([]);
  });

  test("its turn in the channel as one of this one's: one head, one line of its two steps, its record by otae/k1", async () => {
    const bodies = record();
    const user = { id: "otae/agent:k1", name: "Kaede", avatar: AVATAR, is_bot: true, _data: { node: "otae", agent: "claude", runs: "Claude Opus" } };
    const said = msgOf({ id: "6", content: 'Looking first.<iridium:work steps="2" tool="Read" at="1" ms="900" from="10" to="20"/>', user, created_at: 1, _data: { kind: "progress", session: "k1" } } as never)!;
    const reply = msgOf({ id: "7", content: "Here is what I found.", user, created_at: 2, _data: { kind: "reply", session: "k1" } } as never)!;
    const groups = grouped(ordered([said, reply], new Map(), []), () => false);
    expect(groups).toHaveLength(1);
    const who = personWho({ id: "o1", name: "kumo" } as never, [], [], []);
    const box = await draw(<GroupView g={groups[0]!} channel="otae/c1" agents={[]} who={who} record={() => {}} call={() => {}} may quoted={() => undefined} bars={() => null} />);
    await until(() => bodies.length);
    expect(box.textContent?.match(/Kaede/g)).toHaveLength(1);
    // One line, opened: its steps read through otae.
    const lines = box.querySelectorAll<HTMLButtonElement>("button[aria-expanded]:not([aria-haspopup])");
    expect(lines).toHaveLength(1);
    expect(lines[0]!.disabled).toBe(false);
    expect(bodies.every((b) => b.channel_id === "otae/k1")).toBe(true);
    // Kept on this device by the same key.
    expect(collectSpans([said]).map((x) => x.session)).toEqual(["otae/k1"]);
    expect(byK1()).toEqual([]);
  });
});

describe("a node's channel's members", () => {
  test("its agents agents' rows (of no session here), its people people", async () => {
    let rows: AgentRow[] = [];
    const members: ChannelMembers = {
      channel: "otae/c1",
      joined: true,
      members: [
        { member: "otae/agent:k1", name: "Kaede", node: "otae", agent: "claude", avatar: AVATAR },
        { member: "otae/mio", name: "Mio", node: "otae" },
      ],
      apps: [],
      logins: [],
    };
    function Probe() {
      rows = usePeople(members);
      return null;
    }
    await draw(<Probe />);
    const [k, m] = rows;
    expect(k).toMatchObject({ member: "otae/agent:k1", session: "k1", agent: "claude", nick: "Kaede", node: "otae", avatar: AVATAR });
    expect(k!.person).toBeUndefined();
    expect(canOf(k)).toEqual(CAN_NODE);
    expect(m).toMatchObject({ member: "otae/mio", nick: "Mio", node: "otae", person: true, session: "" });
  });

  test("local channel @ people excludes Link agent sessions, shared kinds, scripts and seats", async () => {
    client.setQueryData(["apps"], {
      apps: [
        { id: "home", name: "otae", web: true },
        { id: "kumo", name: "kumo", type: "iridium" },
        { id: "starfx", name: "StarFX_JP", type: "iridium" },
      ],
      logins: [
        { app: "home", id: "win", name: "WindowsSov8", approvedAt: 1 },
        { app: "kumo", id: "u1", name: "kumo", approvedAt: 1 },
        { app: "kumo", id: "agent:maki-1", name: "Maki", approvedAt: 1 },
        { app: "kumo", id: "agent:airi-1", name: "Airi", approvedAt: 1 },
        { app: "kumo", id: "script:ci", name: "ci", approvedAt: 1 },
        { app: "kumo", id: "claude~abc123", name: "seat", approvedAt: 1 },
        { app: "starfx", id: "u2", name: "StarFX_Mac", approvedAt: 1 },
        { app: "starfx", id: "opencode", name: "OpenCode", approvedAt: 1 },
        { app: "starfx", id: "agy", name: "agy", approvedAt: 1 },
        { app: "starfx", id: "codex", name: "codex", approvedAt: 1 },
        { app: "starfx", id: "agent:maki-2", name: "Maki", approvedAt: 1 },
      ],
      invites: [],
    });
    const members: ChannelMembers = {
      channel: "c1",
      joined: true,
      me: "home/win",
      members: [
        { member: "kumo/agent:s1", session: "s1", nick: "Maki", agent: "claude", node: "kumo", model: "Opus 5.5 High" },
        { member: "*" },
      ],
      apps: [],
      logins: [],
    };
    const channelAgent: AgentRow = {
      session: "s1",
      member: "kumo/agent:s1",
      agent: "claude",
      nick: "Maki",
      name: "Opus 5.5 High",
      status: "idle",
      on: [],
      node: "kumo",
      local: true,
    };
    let people: AgentRow[] = [];
    let others: AgentRow[] = [];
    function Probe() {
      people = usePeople(members);
      others = useNamed({ channel: "c1", agents: [channelAgent], members, may: true, call: () => {} }).others;
      return null;
    }
    await draw(<Probe />);
    expect(people.map((r) => r.member)).toEqual(["home/win", "kumo/*", "kumo/u1", "starfx/*", "starfx/u2"]);
    expect(others.map((r) => r.member)).toEqual(["kumo/u1", "starfx/u2"]);
  });

  test("local channel @ people returns empty while members are not loaded", async () => {
    client.setQueryData(["apps"], {
      apps: [
        { id: "home", name: "Winsov8-2", web: true },
        { id: "kumo", name: "kumo", type: "iridium" },
      ],
      logins: [
        { app: "home", id: "win", name: "WindowsSov8", approvedAt: 1 },
        { app: "kumo", id: "u1", name: "kumo", approvedAt: 1 },
      ],
      invites: [],
    });
    let people: AgentRow[] = [];
    let others: AgentRow[] = [];
    function Probe() {
      people = usePeople(undefined);
      others = useNamed({ channel: "c1", agents: [], members: undefined, may: true, call: () => {} }).others;
      return null;
    }
    await draw(<Probe />);
    expect(people).toEqual([]);
    expect(others).toEqual([]);
  });

  test("far channel @ people keeps peer members and logins without local apps or Link agents in logins", async () => {
    client.setQueryData(["apps"], {
      apps: [
        { id: "home", name: "Winsov8-2", web: true },
        { id: "kumo", name: "kumo", type: "iridium" },
      ],
      logins: [
        { app: "home", id: "win", name: "WindowsSov8", approvedAt: 1 },
        { app: "kumo", id: "u1", name: "kumo", approvedAt: 1 },
      ],
      invites: [],
    });
    const members: ChannelMembers = {
      channel: "otae/c1",
      joined: true,
      members: [
        { member: "otae/agent:k1", name: "Kaede", node: "otae", agent: "claude" },
        { member: "home/u2", name: "kumo2" },
      ],
      apps: [
        { id: "otae", name: "otae", web: true, member: "otae/*", whole: true },
        { id: "home", name: "kumo", type: "iridium", member: "home/*", whole: true },
      ],
      logins: [
        { app: "home", id: "u2", name: "kumo2", member: "home/u2" },
        { app: "otae", id: "u1", name: "otae", member: "otae/u1", node: "otae" },
        { app: "home", id: "agent:stale", name: "Stale", member: "home/agent:stale" },
      ],
    };
    let others: AgentRow[] = [];
    function Probe() {
      others = useNamed({ channel: "otae/c1", agents: [], members, may: true, call: () => {} }).others;
      return null;
    }
    await draw(<Probe />);
    expect(others.map((r) => r.member)).toEqual(["otae/agent:k1", "home/u2", "otae/u1"]);
  });
});

// 唤醒's list in a node's channel (kumo #5108): the rows otae's own page has, of the apps and
// logins among the channel's people as otae gave them with its members: 全体成员, its people, its
// agents, then each app by its own name with its logins under it; no row titled by a login.
describe("a node's channel's 唤醒", () => {
  test("people and agents first, then each app by its own name", async () => {
    const members: ChannelMembers = {
      channel: "otae/c1",
      joined: true,
      members: [
        { member: "otae/agent:k1", name: "Kaede", node: "otae", agent: "claude", avatar: AVATAR },
        { member: "otae/agent:k2", name: "Mio", node: "otae", agent: "claude" },
        { member: "home/o1", name: "kumo" },
        { member: "otae/bot:q1", name: "QQ", node: "otae" },
      ],
      // Each app by its ID at otae (bare; docs/node.md "身份"): its own people's its node's ID,
      // this one (a node linked there) its own; their logins by their IDs whole.
      apps: [
        { id: "otae", name: "otae", web: true, member: "otae/*", whole: true },
        { id: "home", name: "kumo", type: "iridium", member: "home/*", whole: true },
        { id: "bot:q1", name: "QQ", type: "bot", member: "otae/bot:q1/*" },
      ],
      logins: [
        { app: "otae", id: "u1", name: "otae", member: "otae/u1", node: "otae" },
        { app: "bot:q1", id: "bot:q1", name: "QQ", member: "otae/bot:q1", node: "otae" },
      ],
    };
    client.setQueryData(["members", "otae/c1"], members);
    let got: RecvGroups | undefined;
    function Probe() {
      got = useRecvGroups("otae/c1", "otae/agent:k1");
      return null;
    }
    await draw(<Probe />);
    expect(got!.main.map((o) => `${o.entry} ${o.label}`)).toEqual([`* ${t("channel.recvEveryone")}`, "otae/u1 otae", "otae/agent:k2 @Mio"]);
    expect(got!.apps.map((a) => ({ name: a.name, direct: a.direct, all: a.all, logins: a.logins.map((l) => `${l.entry} ${l.label}`) }))).toEqual([
      { name: "kumo", direct: "home/*", all: undefined, logins: [] },
      { name: "QQ", direct: "otae/bot:q1", all: undefined, logins: [] },
    ]);
  });
});

describe("a node's agent's record's window (上下文)", () => {
  test("its record read through otae by otae/k1, what it was given asked of otae too", async () => {
    knowMe(ME);
    setCarried("session:otae/k1", { id: "otae/k1", node: "otae", agent: "claude", status: "idle", hosted: true, live: true, updatedAt: 1, asks: [], tasks: [], queue: [], end: 0, proc: 1 } as unknown as SessionState);
    const bodies: { channel_id?: string }[] = [];
    globalThis.fetch = (async (u: RequestInfo | URL, init?: RequestInit) => {
      asked.push(String(u));
      if (!String(u).endsWith("/block.list")) return new Response("{}", { status: 404 });
      bodies.push(JSON.parse(String(init?.body)));
      return new Response(JSON.stringify({ data: [{ id: "10.0", content: "Found it in a.go." }], _data: { start: 10, end: 11, more: false } }), { headers: { "content-type": "application/json" } });
    }) as typeof fetch;
    await draw(
      <Dialog.Root open>
        <RecordPage at={{ id: "otae/k1", name: "Kaede" }} />
      </Dialog.Root>,
    );
    await until(() => document.body.textContent?.includes("Found it in a.go."));
    expect(document.body.textContent).toContain("Kaede");
    expect(bodies.every((b) => b.channel_id === "otae/k1")).toBe(true);
    expect(asked.filter((u) => /injections/.test(u)).every((u) => u.includes("/sessions/otae%2Fk1/injections"))).toBe(true);
    expect(byK1()).toEqual([]);
    setCarried("session:otae/k1", undefined);
  });
});

describe("a node's agent's menu (docs/link.md \"谁\"; kumo, 2026-12-08: 远端和本地一样)", () => {
  const MODELS = [
    { value: "opus", name: "Opus", efforts: ["low", "high"] },
    { value: "haiku", name: "Haiku", efforts: ["low", "high"] },
  ];
  const state = (id: string, more: object = {}) => ({ id, agent: "claude", status: "running", hosted: true, live: true, updatedAt: 1, asks: [], tasks: [], queue: [], end: 0, proc: 1, model: "opus", models: MODELS, efforts: ["low", "high"], ...more }) as unknown as SessionState;
  let sent: { method: string; url: string; body?: unknown }[];
  beforeEach(() => {
    knowMe(ME);
    sent = [];
    globalThis.fetch = (async (u: RequestInfo | URL, init?: RequestInit) => {
      const url = String(u);
      asked.push(url);
      sent.push({ method: init?.method ?? "GET", url, ...(init?.body ? { body: JSON.parse(String(init.body)) } : {}) });
      if (/\/templates$/.test(url) && (init?.method ?? "GET") === "GET") return new Response("[]", { headers: { "content-type": "application/json" } });
      if (url.endsWith("/v1/internal/sessions/otae%2Fk1")) return new Response(JSON.stringify(state("otae/k1", { node: "otae" })), { headers: { "content-type": "application/json" } });
      if (url.endsWith("/v1/internal/sessions/otae%2Fs1")) return new Response(JSON.stringify(state("otae/s1", { node: "home", status: "running" })), { headers: { "content-type": "application/json" } });
      if (url.endsWith("/v1/internal/sessions/otae%2Fk2")) return new Response(JSON.stringify(state("otae/k2", { node: "kumo", status: "running" })), { headers: { "content-type": "application/json" } });
      if (/\/members(\/|$)/.test(url)) return new Response(JSON.stringify({ channel: "otae/c1", joined: true, members: [] }), { headers: { "content-type": "application/json" } });
      return new Response("{}", { headers: { "content-type": "application/json" } });
    }) as typeof fetch;
    setCarried("session:otae/k1", state("otae/k1", { node: "otae" }));
    setCarried("session:s1", state("s1"));
    client.setQueryData(["members", "otae/c1"], {
      channel: "otae/c1",
      joined: true,
      members: [{ member: "otae/agent:k1", name: "Kaede", node: "otae", agent: "claude", on: [] }],
      apps: [{ id: "otae", name: "otae", web: true, member: "otae/*", whole: true }],
      logins: [{ app: "otae", id: "u1", name: "otae", member: "otae/u1", node: "otae" }],
    });
    client.setQueryData(["members", "c1"], { channel: "c1", joined: true, members: [{ member: "otae/agent:s1", session: "s1", agent: "claude", node: "otae", nick: "Mio", on: [] }] });
    client.setQueryData(["agents"], []);
    client.setQueryData(["templates", 0, "", ""], []);
    client.setQueryData(["appearances", 0, "", ""], []);
    client.setQueryData(["profile", "c1", "s1"], { name: "Mio", persona: "Check the draft" });
    client.setQueryData(["profile", "otae/c1", "otae/k1"], { name: "Kaede", persona: "Check the draft" });
  });
  afterEach(() => {
    resetMounted();
    setCarried("session:otae/k1", undefined);
    setCarried("session:s1", undefined);
  });
  const item = (items: HTMLElement[], label: string) => items.find((i) => (i.textContent ?? "").startsWith(label))!;

  test("a Link agent in this channel shows offline when its node disconnects", async () => {
    client.setQueryData(["apps"], { apps: [app("otae", { type: "iridium", name: "otae", online: false }), app("home", { web: true })], logins: [] as Login[], invites: [] });
    const row = { ...kaede, session: "s1", member: "otae/agent:s1", nick: "Mio", local: true };
    setCarried("session:s1", state("s1", { node: "otae", live: false, status: "idle" }));
    const host = await draw(<AgentFace channel="c1" a={row} call={() => {}} may />);
    await act(async () => host.querySelector("button")!.click());
    const card = document.body.querySelector('[role="dialog"]') ?? document.body;
    const chip = card.querySelector('[data-node-chip="otae"]');
    expect(chip).not.toBeNull();
    expect(chip!.className).toContain("grayscale");
  });

  test("a three-node peer channel routes card, state, quota, and interrupt via the channel node without ?channel=", async () => {
    const row = farAgentRow({ member: "kumo/agent:k1", node: "kumo", nick: "Kaede", agent: "claude", on: [] }, undefined, "otae");
    expect(recordOf(row)).toBe("otae/k1");
    expect(row.node).toBe("kumo");
    expect(row.member).toBe("kumo/agent:k1");
    setCarried("session:otae/k1", state("otae/k1", { node: "kumo", status: "running" }));
    const host = await draw(<AgentFace channel="otae/c1" a={row} call={() => {}} may />);
    const face = host.querySelector("button")!;
    await act(async () => {
      face.dispatchEvent(new PointerEvent("pointerover", { bubbles: true }));
      face.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, clientX: 10, clientY: 10 }));
    });
    await until(() => document.querySelector("[role=menu][data-open] [role=menuitem]"));
    await act(async () => item([...document.querySelectorAll<HTMLElement>("[role=menuitem]")], t("channel.stop")).click());
    await until(() => sent.some((x) => x.url.endsWith("/interrupt")));
    expect(asked.some((u) => u.includes("/v1/internal/members/otae%2Fagent%3Ak1"))).toBe(true);
    expect(asked.some((u) => u.includes("/v1/internal/sessions/otae%2Fk1/quota"))).toBe(true);
    expect(sent.filter((x) => x.url.endsWith("/interrupt")).map((x) => x.url)).toEqual(["/v1/internal/sessions/otae%2Fk1/interrupt"]);
    expect(asked.filter((u) => u.includes("kumo%2F") || (/\/(members|sessions)\//.test(u) && u.includes("?channel=")))).toEqual([]);

    // Same far channel otae/c1 when the agent is C's own session, or a 3rd-node session also mounted locally on C.
    noteMounted([{ member: "kumo/agent:k2", session: "k2" }]);
    expect(localSession("kumo/agent:k2")).toBe("k2");
    const pwho = personWho({ id: "o1", name: "kumo" } as never, [], [], []);
    for (const tc of [
      { member: "home/agent:s1", session: "s1", nick: "Sora", node: undefined as string | undefined, userNode: undefined as string | undefined },
      { member: "kumo/agent:k2", session: "k2", nick: "Rin", node: "kumo", userNode: "kumo" },
    ]) {
      const rec = `otae/${tc.session}`;
      const r = farAgentRow({ member: tc.member, session: tc.session, nick: tc.nick, agent: "claude", node: tc.node, on: [] }, undefined, "otae");
      expect(localSession(r)).toBeUndefined();
      expect(recordOf(r)).toBe(rec);
      expect(canOf(r)).toEqual(CAN_NODE);
      setCarried(`session:${rec}`, state(rec, { node: tc.node ?? "home", status: "running" }));
      const user = { id: tc.member, name: tc.nick, is_bot: true, _data: { agent: "claude", runs: "Claude Opus", ...(tc.userNode ? { node: tc.userNode } : {}) } };
      const writing = msgOf({ id: "90", content: "Working...", user, created_at: 10, _data: { kind: "progress", session: tc.session, writing: true } } as never)!;
      expect(writingOf([writing], rec, "otae")?.n).toBe(writing.n);
      const grp = grouped(ordered([writing], new Map(), []), () => false)[0]!;
      const gbox = await draw(<GroupView g={grp} channel="otae/c1" agents={[]} who={pwho} record={() => {}} call={() => {}} may quoted={() => undefined} bars={() => null} />);
      const gface = gbox.querySelector<HTMLButtonElement>(`button[aria-label^="${tc.nick}"]`);
      expect(gface, `avatar missing for ${tc.member} in otae/c1`).toBeTruthy();
      sent.length = 0;
      await act(async () => gface!.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, clientX: 10, clientY: 10 })));
      await until(() => document.querySelector("[role=menu][data-open] [role=menuitem]"));
      await act(async () => item([...document.querySelectorAll<HTMLElement>("[role=menuitem]")], t("channel.stop")).click());
      await until(() => sent.some((x) => x.url.endsWith("/interrupt")));
      expect(sent.filter((x) => x.url.endsWith("/interrupt")).map((x) => x.url)).toEqual([`/v1/internal/sessions/otae%2F${tc.session}/interrupt`]);
      await act(async () => void document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })));

      let workRecs: string[] = [];
      let pRows: AgentRow[] = [];
      const fMembers: ChannelMembers = { channel: "otae/c1", joined: true, members: [{ member: tc.member, session: tc.session, nick: tc.nick, name: tc.nick, agent: "claude", node: tc.node, on: [] }], apps: [], logins: [] };
      function WorkProbe() {
        workRecs = useChannelWork("otae/c1", fMembers, true).ws.map((w) => recordOf(w.a));
        pRows = usePeople(fMembers);
        return null;
      }
      await draw(<WorkProbe />);
      // Wait for async fetch responses so stale empty responses cannot hide regressions.
      await act(async () => { await new Promise((res) => setTimeout(res, 50)); });
      expect(workRecs).toEqual([rec]);
      expect(pRows).toHaveLength(1);
      expect(pRows[0]!.via).toBe("otae");
      expect(localSession(pRows[0]!)).toBeUndefined();
      expect(recordOf(pRows[0]!)).toBe(rec);
      expect(canOf(pRows[0]!)).toEqual(CAN_NODE);
      let unnamedRows: AgentRow[] = [];
      const unnamedMembers: ChannelMembers = { channel: "otae/c1", joined: true, members: [{ member: tc.member, session: tc.session, name: "Gemini Neon", agent: "claude", node: tc.node, on: [] }], apps: [], logins: [] };
      function UnnamedProbe() {
        unnamedRows = usePeople(unnamedMembers);
        return null;
      }
      await draw(<UnnamedProbe />);
      expect(unnamedRows[0]!.call).toBe(tc.member);
      setCarried(`session:${rec}`, undefined);
    }
    // RemoveAsk on C's own agent in A's channel must keep 取消 / 仅移出 / 移出并归档 (not treat it as a local single-channel agent).
    const prevList = undefined;
    setCarried("list", [{ id: "s1", agent: "claude", status: "idle", cwd: "/w", createdAt: 1, updatedAt: 2, in: ["otae/c1"], spawned: { channel: "otae/c1" } } as Session]);
    try {
      const ownInFar = farAgentRow({ member: "home/agent:s1", session: "s1", nick: "Sora", agent: "claude", on: [], ownership: { forChannel: true, home: "otae/c1", canArchive: true, mustArchive: false, runsIn: [{ channel: "home/c2", name: "Local2", archived: false }] } }, undefined, "otae");
      await draw(<RemoveAsk channel="otae/c1" a={ownInFar} anchor={{ current: document.body }} open onOpenChange={() => {}} />);
      const buttons = [...document.querySelectorAll<HTMLButtonElement>('[role="alertdialog"] button')].map((b) => b.textContent?.trim());
      expect(buttons).toEqual([t("me.cancel"), t("channel.removeOnly"), t("channel.removeArchive")]);
    } finally {
      setCarried("list", prevList);
    }
  });

  test("farMembers preserves ownership through RemoveAsk and sends expectedRev on far channels", async () => {
    const cases: { name: string; ownership?: import("../src/api/types.gen").Ownership; buttons: string[]; expectRev?: number }[] = [
      {
        name: "home channel",
        ownership: { forChannel: true, home: "otae/c1", canArchive: true, mustArchive: false, rev: 7, runsIn: [{ channel: "otae/c1", name: "One" }, { channel: "otae/c2", name: "Two" }] },
        buttons: [t("me.cancel"), t("channel.removeOnly"), t("channel.removeArchive")],
        expectRev: 7,
      },
      {
        name: "non-home channel",
        ownership: { forChannel: true, home: "otae/c2", canArchive: false, mustArchive: false, rev: 3, runsIn: [{ channel: "otae/c1", name: "One" }, { channel: "otae/c2", name: "Two" }] },
        buttons: [t("me.cancel"), t("channel.remove")],
      },
      {
        name: "last channel",
        ownership: { forChannel: true, home: "otae/c1", canArchive: true, mustArchive: true, rev: 9, runsIn: [{ channel: "otae/c1", name: "One" }] },
        buttons: [t("me.cancel"), t("channel.removeArchive")],
        expectRev: 9,
      },
      {
        name: "old node without ownership",
        ownership: undefined,
        buttons: [t("me.cancel"), t("channel.removeOnly"), t("channel.removeArchive")],
      },
    ];
    for (const tc of cases) {
      const calls: { method: string; url: string }[] = [];
      globalThis.fetch = (async (u: RequestInfo | URL, init?: RequestInit) => {
        const url = String(u);
        const method = init?.method ?? "GET";
        calls.push({ method, url });
        if (url.endsWith("/v1/guild.member.list")) {
          return new Response(JSON.stringify({ data: [{ user: { id: "otae/agent:k1", name: "Kaede", _data: { node: "otae", agent: "claude" } }, nick: "Kaede" }] }), { status: 200, headers: { "content-type": "application/json" } });
        }
        if (url.includes("/v1/internal/channels/otae%2Fc1/members") && method === "GET") {
          const member = { member: "otae/agent:k1", session: "k1", nick: "Kaede", agent: "claude", on: [], ...(tc.ownership ? { ownership: tc.ownership } : {}) };
          return new Response(JSON.stringify({ channel: "c1", joined: true, members: [member], apps: [], logins: [] }), { status: 200, headers: { "content-type": "application/json" } });
        }
        if (method === "DELETE") {
          return new Response(JSON.stringify({ channel: "c1", joined: true, members: [], apps: [], logins: [] }), { status: 200, headers: { "content-type": "application/json" } });
        }
        return new Response("{}", { status: 404 });
      }) as typeof fetch;
      const merged = await api.members("otae/c1");
      expect(merged.members[0]?.ownership, tc.name).toEqual(tc.ownership);
      const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
      qc.setQueryData<ChannelMembers>(["members", "otae/c1"], merged);
      const row = farAgentRow(merged.members[0]!, undefined, "otae");
      const host = document.createElement("div");
      document.body.appendChild(host);
      const root = createRoot(host);
      try {
        await act(async () => {
          root.render(
            <QueryClientProvider client={qc}>
              <Tooltip.Provider>
                <RemoveAsk channel="otae/c1" a={row} anchor={{ current: document.body }} open onOpenChange={() => {}} />
              </Tooltip.Provider>
            </QueryClientProvider>,
          );
        });
        const buttons = [...document.querySelectorAll<HTMLButtonElement>('[role="alertdialog"] button')];
        expect(buttons.map((b) => b.textContent?.trim()), tc.name).toEqual(tc.buttons);
        const archBtn = buttons.find((b) => b.textContent?.trim() === t("channel.removeArchive"));
        if (archBtn) {
          await act(async () => {
            archBtn.click();
          });
          await until(() => calls.some((c) => c.method === "DELETE"));
          const del = calls.find((c) => c.method === "DELETE")!;
          expect(del.url, tc.name).toContain("?archive=1");
          if (tc.expectRev !== undefined) {
            expect(del.url, tc.name).toContain(`expectedRev=${tc.expectRev}`);
          } else {
            expect(del.url, tc.name).not.toContain("expectedRev=");
          }
        }
      } finally {
        await act(async () => root.unmount());
        host.remove();
        qc.clear();
      }
    }
  });

  test("RemoveAsk offers remove-only after non-409 archive failure and resets on reopen or member switch", async () => {
    setLang("zh");
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const makeRow = (sid: string, nick: string) =>
      agentRow(sid, {
        member: `otae/agent:${sid}`,
        session: sid,
        nick,
        agent: "claude",
        on: [],
        ownership: { forChannel: true, home: "otae/c1", canArchive: true, mustArchive: true, rev: 1, runsIn: [{ channel: "otae/c1", name: "One" }], otherChannelsCount: 0 },
      });
    const row1 = makeRow("s1", "Mio");
    const row2 = makeRow("s2", "Rin");
    const deletes: string[] = [];
    let deleteStatus = 503;
    let deleteBody: Record<string, string> = { code: "node_offline", message: "offline" };
    let getCount = 0;
    const prevFetch = globalThis.fetch;
    globalThis.fetch = (async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = (init?.method ?? "GET").toUpperCase();
      if (method === "DELETE") {
        deletes.push(url);
        if (deleteStatus >= 400) {
          return new Response(JSON.stringify(deleteBody), { status: deleteStatus, headers: { "content-type": "application/json" } });
        }
        return new Response(JSON.stringify({ channel: "c1", joined: true, members: [], apps: [], logins: [] }), { status: 200, headers: { "content-type": "application/json" } });
      }
      if (url.endsWith("/v1/guild.member.list")) {
        return new Response(JSON.stringify({ data: [] }), { status: 200, headers: { "content-type": "application/json" } });
      }
      if (url.includes("/members") && method === "GET") {
        getCount++;
        return new Response(JSON.stringify({ channel: "c1", joined: true, members: [], apps: [], logins: [] }), { status: 200, headers: { "content-type": "application/json" } });
      }
      return new Response("{}", { status: 404 });
    }) as typeof fetch;

    const host = document.createElement("div");
    document.body.appendChild(host);
    const root = createRoot(host);
    const closed: boolean[] = [];
    const render = async (open: boolean, a: ReturnType<typeof makeRow>) => {
      await act(async () => {
        root.render(
          <QueryClientProvider client={qc}>
            <Tooltip.Provider>
              <RemoveAsk channel="otae/c1" a={a} anchor={{ current: document.body }} open={open} onOpenChange={(o) => closed.push(o)} />
            </Tooltip.Provider>
          </QueryClientProvider>,
        );
      });
    };
    const buttonLabels = () => [...document.querySelectorAll<HTMLButtonElement>('[role="alertdialog"] button')].map((b) => b.textContent?.trim());
    const clickButton = async (label: string) => {
      const btn = [...document.querySelectorAll<HTMLButtonElement>('[role="alertdialog"] button')].find((b) => b.textContent?.trim() === label);
      expect(btn, label).toBeDefined();
      await act(async () => {
        btn!.click();
      });
    };

    try {
      // 1. Normally only 取消 and 移出并归档 are shown for a single-channel agent.
      qc.setQueryData<ChannelMembers>(["members", "otae/c1"], { channel: "c1", joined: true, members: [{ member: row1.member, session: "s1", nick: "Mio", agent: "claude", on: [], ownership: row1.ownership }], apps: [], logins: [] });
      await render(true, row1);
      expect(buttonLabels()).toEqual([t("me.cancel"), t("channel.removeArchive")]);

      // 2. 409 conflict refreshes members and does NOT reveal 仅移出.
      deleteStatus = 409;
      deleteBody = { code: "conflict", message: "ownership changed" };
      const getsBefore = getCount;
      await clickButton(t("channel.removeArchive"));
      await until(() => deletes.length === 1 && getCount > getsBefore);
      expect(buttonLabels()).toEqual([t("me.cancel"), t("channel.removeArchive")]);
      expect(closed).toEqual([]);

      // 3. Non-409 archive failure (e.g. 503 offline) keeps dialog open and reveals 仅移出.
      deleteStatus = 503;
      deleteBody = { code: "node_offline", message: "offline" };
      await clickButton(t("channel.removeArchive"));
      await until(() => buttonLabels().includes(t("channel.removeOnly")));
      expect(closed).toEqual([]);

      // 4. Closing and reopening resets 仅移出.
      await render(false, row1);
      await render(true, row1);
      expect(buttonLabels()).toEqual([t("me.cancel"), t("channel.removeArchive")]);

      // 5. Switching to another agent resets 仅移出 too.
      await clickButton(t("channel.removeArchive"));
      await until(() => buttonLabels().includes(t("channel.removeOnly")));
      await render(true, row2);
      expect(buttonLabels()).toEqual([t("me.cancel"), t("channel.removeArchive")]);

      // 6. Clicking 仅移出 after failure sends a plain remove (no archive=1, no expectedRev).
      await clickButton(t("channel.removeArchive"));
      await until(() => buttonLabels().includes(t("channel.removeOnly")));
      deleteStatus = 200;
      const beforePlain = deletes.length;
      await clickButton(t("channel.removeOnly"));
      await until(() => deletes.length === beforePlain + 1);
      expect(deletes[beforePlain]).not.toContain("archive=1");
      expect(deletes[beforePlain]).not.toContain("expectedRev=");
      await until(() => closed.includes(false));
    } finally {
      globalThis.fetch = prevFetch;
      await act(async () => root.unmount());
      host.remove();
      qc.clear();
    }
  });

  test("RemoveAsk follows fresh member ownership updates and uses locale-specific separators", async () => {
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const row = agentRow("s1", {
      member: "home/agent:s1",
      session: "s1",
      nick: "Mio",
      agent: "claude",
      on: [],
      ownership: { forChannel: true, home: "c1", canArchive: true, mustArchive: false, rev: 1, runsIn: [{ channel: "c1", name: "One" }, { channel: "c2", name: "Two" }, { channel: "c3", name: "Three" }], otherChannelsCount: 1 },
    });
    const host = document.createElement("div");
    document.body.appendChild(host);
    const root = createRoot(host);
    const render = async () => {
      await act(async () => {
        root.render(
          <QueryClientProvider client={qc}>
            <Tooltip.Provider>
              <RemoveAsk channel="c1" a={row} anchor={{ current: document.body }} open onOpenChange={() => {}} />
            </Tooltip.Provider>
          </QueryClientProvider>,
        );
      });
    };
    try {
      setLang("zh");
      qc.setQueryData<ChannelMembers>(["members", "c1"], { channel: "c1", joined: true, members: [{ member: row.member, session: "s1", nick: "Mio", agent: "claude", on: [], ownership: row.ownership }], apps: [], logins: [] });
      await render();
      expect(document.querySelector('[role="alertdialog"]')?.textContent).toContain("“Two、Three”及另外 1 个频道");
      expect(document.querySelector('[role="alertdialog"]')?.textContent).not.toContain("个其他频道");
      // Simulate post-409 refetch updating cached ownership inside the open dialog.
      await act(async () => {
        qc.setQueryData<ChannelMembers>(["members", "c1"], {
          channel: "c1",
          joined: true,
          members: [{ member: row.member, session: "s1", nick: "Mio", agent: "claude", on: [], ownership: { forChannel: true, home: "c1", canArchive: true, mustArchive: false, rev: 2, runsIn: [{ channel: "c1", name: "One" }, { channel: "c2", name: "Two" }, { channel: "c4", name: "Four" }], otherChannelsCount: 2 } }],
          apps: [],
          logins: [],
        });
      });
      await until(() => document.querySelector('[role="alertdialog"]')?.textContent?.includes("“Two、Four”及另外 2 个频道"));
      const summaryEl = [...(document.querySelector('[role="alertdialog"]')?.querySelectorAll("span") ?? [])].find((el) => el.children.length === 0 && el.textContent?.includes("“Two、Four”及另外 2 个频道"));
      expect(summaryEl?.className).not.toContain("truncate");
      expect(summaryEl?.className).toContain("whitespace-normal");
      await act(async () => setLang("en"));
      expect(document.querySelector('[role="alertdialog"]')?.textContent).toContain("“Two, Four” and 2 other channels");
      // Four long channel names stay full and unwrapped-truncated in both zh and en.
      await act(async () => {
        setLang("zh");
        qc.setQueryData<ChannelMembers>(["members", "c1"], {
          channel: "c1",
          joined: true,
          members: [{
            member: row.member,
            session: "s1",
            nick: "Mio",
            agent: "claude",
            on: [],
            ownership: {
              forChannel: true,
              home: "c1",
              canArchive: true,
              mustArchive: false,
              rev: 3,
              runsIn: [
                { channel: "c1", name: "HomeChannel" },
                { channel: "c2", name: "VeryLongChannelAlphaName" },
                { channel: "c3", name: "VeryLongChannelBetaName" },
                { channel: "c4", name: "VeryLongChannelGammaName" },
                { channel: "c5", name: "VeryLongChannelDeltaName" },
              ],
            },
          }],
          apps: [],
          logins: [],
        });
      });
      await until(() => document.querySelector('[role="alertdialog"]')?.textContent?.includes("VeryLongChannelAlphaName、VeryLongChannelBetaName、VeryLongChannelGammaName、VeryLongChannelDeltaName"));
      await act(async () => setLang("en"));
      expect(document.querySelector('[role="alertdialog"]')?.textContent).toContain("VeryLongChannelAlphaName, VeryLongChannelBetaName, VeryLongChannelGammaName, VeryLongChannelDeltaName");
    } finally {
      await act(async () => root.unmount());
      host.remove();
      setLang("zh");
      qc.clear();
    }
  });

  test("a Link agent in this channel saves a template here by its local session ID", async () => {
    const row = { ...kaede, session: "s1", member: "otae/agent:s1", nick: "Mio", local: true };
    setCarried("session:s1", state("s1", { node: "otae", status: "running" }));
    const host = await draw(<AgentFace channel="c1" a={row} call={() => {}} may />);
    expect(host.querySelector("button")!.getAttribute("aria-label")).toContain(sessionStatusText({ status: "running" }));
    const face = host.querySelector("button")!;
    await act(async () => face.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, clientX: 10, clientY: 10 })));
    const items = [...document.querySelectorAll<HTMLElement>("[role=menuitem]")].map((x) => x.textContent ?? "");
    for (const label of [t("channel.call"), t("channel.compact"), t("composer.model"), t("channel.stop"), t("channel.recv"), t("channel.approve"), t("channel.remove")]) {
      expect(items.some((text) => text.startsWith(label)), `${label} missing in ${JSON.stringify(items)}`).toBe(true);
    }
    const save = item([...document.querySelectorAll<HTMLElement>("[role=menuitem]")], t("profile.roleSave"));
    expect(save).toBeDefined();
    await act(async () => save.click());
    expect(sent.find((x) => x.method === "POST" && x.url.endsWith("/v1/internal/templates"))?.body).toEqual({ session: "s1" });
  });

  test("each done there, by otae/k1, otae/agent:k1, otae/c1; nothing asked by k1 as this one's", async () => {
    const box = await draw(<AgentFace channel="otae/c1" a={{ ...kaede, ownership: { forChannel: true, home: "otae/c1", canArchive: true, mustArchive: false } }} call={() => {}} record={() => {}} may size={28} />);
    const face = box.querySelector<HTMLButtonElement>("button[aria-label^='Kaede']")!;
    const open = async () => {
      await act(async () => face.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, clientX: 10, clientY: 10 })));
      await until(() => document.querySelector("[role=menu][data-open] [role=menuitem]"));
      return [...document.querySelectorAll<HTMLElement>("[role=menuitem]")];
    };
    const press = async (label: string) => {
      const items = await open();
      if (!item(items, label)) throw new Error(`${label} not in ${items.map((i) => i.textContent).join("|")}`);
      await act(async () => item(items, label).click());
    };
    await press(t("channel.compact"));
    const said = () => sent.find((x) => x.url.endsWith("/message.create"));
    await until(said);
    const compact = said();
    expect(compact?.body).toMatchObject({ channel_id: "otae/c1" });
    expect(JSON.stringify(compact?.body)).toContain('<at id=\\"otae/agent:k1\\"/> /compact');
    await press(t("channel.stop"));
    await until(() => sent.some((x) => x.url.endsWith("/interrupt")));
    expect(sent.filter((x) => x.url.endsWith("/interrupt")).map((x) => x.url)).toEqual(["/v1/internal/sessions/otae%2Fk1/interrupt"]);
    await press(t("profile.roleSave"));
    const role = () => sent.find((x) => x.method === "POST" && x.url.endsWith("/v1/internal/templates"));
    await until(role);
    expect(role()?.body).toEqual({ session: "otae/k1" });
    // Its model, from the model menu its state there gives.
    const items = await open();
    await act(async () => item(items, t("composer.model")).click());
    const haikuRow = () => [...document.querySelectorAll<HTMLElement>("[role=menuitemradio]")].find((x) => x.textContent?.includes("Haiku"));
    await until(haikuRow);
    const haiku = haikuRow();
    await act(async () => haiku!.click());
    await until(() => sent.some((x) => x.url.endsWith("/model")));
    expect(sent.find((x) => x.url.endsWith("/model"))).toMatchObject({ method: "PUT", url: "/v1/internal/sessions/otae%2Fk1/model", body: { model: "haiku" } });
    expect(haiku!.isConnected).toBe(true);
    await act(async () => {
      haiku!.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    });
    // What wakes it: a person's words, set there.
    const again = await open();
    await act(async () => item(again, t("channel.recv")).click());
    const all = () => document.querySelector<HTMLElement>('[role=menuitem][data-wake="otae/u1"]');
    await until(all);
    await act(async () => all()!.click());
    await until(() => sent.some((x) => x.method === "PATCH"));
    const patch = sent.find((x) => x.method === "PATCH");
    expect(patch?.url).toBe("/v1/internal/channels/otae%2Fc1/members/otae%2Fagent%3Ak1");
    expect(JSON.stringify(patch?.body)).toContain('"from":["otae/u1"]');
    // Out and archived (移出并归档, as one here; whether it may, otae's to say): asked first, then done there.
    await act(async () => void document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
    await act(async () => void (document.activeElement ?? document.body).dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
    await press(t("channel.remove"));
    const choice = (label: string) => [...document.querySelectorAll<HTMLButtonElement>("[role=alertdialog] button")].find((b) => b.textContent === label);
    await until(() => choice(t("channel.removeArchive")));
    expect(choice(t("channel.removeOnly"))).toBeTruthy();
    await act(async () => choice(t("channel.removeArchive"))!.click());
    await until(() => sent.some((x) => x.method === "DELETE"));
    expect(sent.find((x) => x.method === "DELETE")).toMatchObject({ url: "/v1/internal/channels/otae%2Fc1/members/otae%2Fagent%3Ak1?archive=1" });
    // (otae/agent:k1 in its member's route is its node's, not this one's agent:k1.)
    expect(byK1().filter((u) => !u.includes("otae%2Fagent%3Ak1"))).toEqual([]);
  });
});

// A node's channel as one here (docs/link.md "对方 agent 的操作"; kumo, 2026-12-08: 远端和本地一样):
// its +, what it adds its node's (its kinds, its roles), its card's 编辑资料, its row's menu and
// colour, what wakes an agent of it by its apps too, each done there by "otae/c1".
describe("a node's channel", () => {
  let sent: { method: string; url: string; body?: unknown }[];
  const json = (v: unknown) => new Response(JSON.stringify(v), { headers: { "content-type": "application/json" } });
  beforeEach(() => {
    knowMe(ME);
    sent = [];
    globalThis.fetch = (async (u: RequestInfo | URL, init?: RequestInit) => {
      const url = String(u);
      asked.push(url);
      sent.push({ method: init?.method ?? "GET", url, ...(init?.body ? { body: JSON.parse(String(init.body)) } : {}) });
      if (url.startsWith("/v1/internal/agents?channel=otae%2Fc1")) return json([{ agent: "claude", name: "Claude Code" }]);
      if (url.startsWith("/v1/internal/templates?node=otae")) return json([{ id: "r1", name: "Sora", agent: "claude" }]);
      if (url.endsWith("/v1/internal/channels/otae%2Fc1/profile")) return json({ id: "otae/c1", kind: "channel", name: "room", mine: true });
      if (/\/members(\/|$)/.test(url)) return json({ channel: "otae/c1", joined: true, members: [] });
      return json({});
    }) as typeof fetch;
    client.setQueryData(["members", "otae/c1"], {
      channel: "otae/c1",
      joined: true,
      members: [
        { member: "otae/agent:k1", name: "Kaede", node: "otae", agent: "claude", on: [] },
        { member: "otae/bot:q1", name: "QQ", node: "otae" },
        { member: "otae/tg/a", name: "Ann", node: "otae" },
        { member: "otae/tg/b", name: "Bob", node: "otae" },
      ],
    });
  });

  test("its + and its card's inline edit, the card's profile and what is added asked of otae", async () => {
    const top = await draw(<TopRight id="otae/c1" />);
    expect(top.querySelector(`button[aria-label="${t("channel.invite")}"]`)).toBeTruthy();
    const kinds = await renderHook(() => useQuery(agentsAt("otae/c1")).data);
    const roles = await renderHook(() => useTemplates(farNode("otae/c1")));
    await until(() => kinds.value()?.length && roles.value().length);
    expect(kinds.value()?.map((k) => k.agent)).toEqual(["claude"]);
    expect(roles.value().map((r) => r.name)).toEqual(["Sora"]);
    const card = await draw(<ChannelCard id="otae/c1" agent={"" as never} asked={false} kidsAt={false} />);
    await until(() => card.querySelector(`button[aria-label="${t("menu.rename")}"]`));
    expect(card.textContent).not.toContain(t("profile.edit"));
    expect(card.querySelector(`button[aria-label="${t("profile.avatarChange")}"]`)).toBeTruthy();
    expect(asked).toContain("/v1/internal/channels/otae%2Fc1/profile");
    expect(asked).not.toContain("/v1/internal/agents");
  });

  // kumo, 2026-12-15: the members' list is its agents; a person is called by typing @.
  test("its members' list: its agents alone, none of its people or Bots", async () => {
    const top = await draw(<TopRight id="otae/c1" />);
    const key = top.querySelector<HTMLButtonElement>(`button[aria-label="${t("channel.ready")}"]`)!;
    expect(key).toBeTruthy();
    await act(async () => key.click());
    await until(() => document.body.querySelector('[role="menu"]'));
    const menu = document.body.querySelector<HTMLElement>('[role="menu"]')!;
    expect(menu.textContent).toContain(t("channel.agents"));
    expect(menu.textContent).toContain("Kaede");
    expect(menu.textContent).not.toContain(t("channel.members"));
    for (const name of ["QQ", "Ann", "Bob"]) expect(menu.textContent).not.toContain(name);
  });

  test("its row's menu and colour: channel.update of otae/c1", async () => {
    const row = { id: "otae/c1", title: "room", agent: "", cwd: "", status: "idle", hosted: false, live: false, updatedAt: 1, channel: true, node: "otae" } as unknown as Session;
    const tags = sessionTags(row);
    expect(tags).toBeTruthy();
    await act(async () => tags!.set("blue"));
    const pin = sessionActions(row, () => {}).find((x) => x.label === t("menu.pin"))!;
    await act(async () => pin.run());
    const updates = () => sent.filter((x) => x.url.endsWith("/channel.update")).map((x) => x.body);
    await until(() => updates().length === 2);
    expect(updates()).toEqual([
      { channel_id: "otae/c1", _data: { color: "blue" } },
      { channel_id: "otae/c1", _data: { pinned: true } },
    ]);
  });

  test("channel with need offers mark done and clears it via channel PATCH", async () => {
    const row = { id: "c1", title: "room", agent: "", cwd: "", status: "idle", hosted: false, live: false, updatedAt: 1, channel: true, needs: "confirm deploy" } as unknown as Session;
    const done = sessionActions(row, () => {}).find((x) => x.label === t("menu.markDone"));
    expect(done).toBeTruthy();
    await act(async () => done!.run());
    const cleared = () => sent.find((x) => x.url.endsWith("/internal/channels/c1"));
    await until(cleared);
    expect(cleared()?.body).toEqual({ need: "" });
  });

});

/** What hook f gives, drawn once and read as it changes. */
async function renderHook<T>(f: () => T): Promise<{ value: () => T }> {
  let last: T;
  const Probe = () => {
    last = f();
    return null;
  };
  await draw(<Probe />);
  return { value: () => last };
}

test("a channel preview follows the live reply until the list has its final text", async () => {
  const row: Session = { id: "otae/room", node: "otae", cwd: "", agent: "claude", status: "idle", channel: true, updatedAt: 10, hosted: false, live: false };
  const draft = { at: 10, role: "assistant", session: "k1", nick: "Kaede", text: "H", writing: true };
  const publish = (last: Session["last"]) => setCarried("noderows", { guilds: [], channels: [{ ...row, last }] });
  const update = (content: string, writing = true, id = "7") => {
    const message = { id, content, created_at: 10, _data: { session: "k1", kind: "progress", writing } };
    events.forEach((hear) => hear({ type: "message-updated", channel: { id: row.id }, message }));
  };
  function Preview() {
    const s = useCarried<NodeRows>("noderows")?.channels[0];
    return s && <SessionRow s={s} depth={0} flip={s.id} selected={false} onSelect={() => {}} chatCode={() => {}} />;
  }
  publish(draft);
  try {
    const host = await draw(<Preview />);
    const message = { id: "7", created_at: 10, content: "Hello", user: { id: kaede.member, name: kaede.nick }, _data: { kind: "progress", session: "k1", writing: true } };
    await act(async () => channelLog(row.id).log.takeLatest({ data: [message], start: 7, end: 7, more: false }, 0));
    await act(async () => opened.forEach((onOpen) => onOpen()));
    expect(host.textContent).toContain("Kaede: Hello");
    await act(async () => update("Hello &amp;\nwelcome"));
    expect(host.textContent).toContain("Kaede: Hello & welcome");
    await act(async () => update("older reply", true, "6"));
    expect(host.textContent).toContain("Hello & welcome");
    await act(async () => update("Hello &amp; welcome!", false));
    await act(async () => publish(draft));
    expect(host.textContent).toContain("Hello & welcome!");
    await act(async () => publish({ ...draft, text: "Edited", writing: false }));
    expect(host.textContent).toContain("Kaede: Edited");
  } finally {
    await act(async () => setCarried("noderows", undefined));
  }
});

test("a node's channel row: its agents' faces and lamps as its row gives them, none of this Iridium's sessions of the same ID", async () => {
  const first = "/v1/internal/nodes/otae/avatar?src=%2Fv1%2Finternal%2Fchannels%2Fk1%2Favatar%3Fv%3D1&v=1";
  const second = "/v1/internal/nodes/otae/avatar?src=%2Fv1%2Finternal%2Fchannels%2Fk2%2Favatar";
  const row = (status?: "running"): Session => ({
    id: "otae/room", node: "otae", cwd: "", agent: "claude", status: "idle", channel: true, updatedAt: 1, hosted: false, live: false,
    agents: [{ session: "k1", agent: "claude", avatar: first }, { session: "k2", agent: "codex", avatar: second, ...(status ? { status } : {}) }],
  });
  // One of this Iridium's own by the same ID, at work: neither its lamp nor its face.
  setCarried("list", [{ ...row(), id: "k1", node: "", channel: false, agents: undefined, status: "running" }]);
  const rowOf = (s: Session) => <SessionRow s={s} depth={0} flip="s:otae/room" selected={false} onSelect={() => {}} chatCode={() => {}} />;
  try {
    const host = await draw(rowOf(row()));
    expect([...host.querySelectorAll("img")].map((i) => i.getAttribute("src"))).toEqual(expect.arrayContaining([first, second]));
    expect(host.querySelector(`[role="img"][aria-label="${t("status.running")}"]`)).toBeNull();
    expect(byK1()).toEqual([]);
    // Its second agent at work there: the row lit.
    expect((await draw(rowOf(row("running")))).querySelector(`[role="img"][aria-label="${t("status.running")}"]`)).not.toBeNull();
  } finally {
    await act(async () => setCarried("list", undefined));
  }
});

test("a node's agent quota bars: right-click opens usage for its node session, popover shows 用量 button, and usePlaceName names its node", async () => {
  go({ name: "chat", id: "otae/c1" }, true);
  client.setQueryData(["quota"], { agents: [] });
  client.setQueryData(sessionQuotaQ("otae/k1").queryKey, {
    agent: "claude",
    at: Date.now(),
    windows: [{ name: "5h", percent: 33, resetsAt: Date.now() + 3_600_000 }],
  });
  const place = await renderHook(() => usePlaceName({ session: "otae/k1" }));
  expect(place.value()).toBe("otae");
  const usageAtRef = await renderHook(() => useUsageAt());
  const st = { id: "otae/k1", node: "otae", agent: "claude", status: "idle", live: false } as unknown as SessionState;
  const host = await draw(<AgentBars a={kaede} st={st} can={CAN_NODE} />);
  const btn = host.querySelector<HTMLButtonElement>("button[aria-label^=\"" + t("quota.title") + "\"]");
  expect(btn).not.toBeNull();
  // Left-click opens popover containing the 用量 button.
  await act(async () => btn!.click());
  await until(() => document.body.textContent?.includes(t("quota.stats")));
  // Right-click opens the usage window for otae/k1.
  await act(async () => btn!.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true })));
  expect(route().name).toBe("usage");
  expect(usageAtRef.value()).toEqual({ session: "otae/k1" });
  go({ name: "home" }, true);
});

const held: AgentRow = { ...kaede, member: "otae/agent:h1", session: "h1", avatar: "/v1/internal/channels/h1/avatar?v=3", local: true };
const remoteQuota = { agent: "claude", at: Date.now(), windows: [{ group: "session", percent: 33 }] };

test("a hosted Link agent keeps its own quota target before live state arrives", async () => {
  go({ name: "chat", id: "localRoom" }, true);
  // A slow local quota request must not hide the other node's bars.
  client.setQueryData(sessionQuotaQ(held.session).queryKey, remoteQuota);
  const usage = await renderHook(() => useUsageAt());
  const host = await draw(<AgentBars a={held} />);
  const key = host.querySelector<HTMLButtonElement>("button[aria-label^=\"" + t("quota.title") + "\"]");
  expect(key).not.toBeNull();
  await act(async () => key!.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true })));
  expect(usage.value()).toEqual({ session: held.session });
  expect(asked).not.toContain("/v1/internal/quota");
  go({ name: "home" }, true);
});

test("a hosted Link agent absent from the local list still names its usage window", async () => {
  setCarried("session:h1", { id: "h1", node: "otae" });
  try {
    const place = await renderHook(() => usePlaceName({ session: held.session }));
    expect(place.value()).toBe("otae");
  } finally {
    await act(async () => setCarried("session:h1", null));
  }
});

test("a hosted Link agent refreshes only once for a pointer, focus and press", async () => {
  client.setQueryData(["quota"], { agents: [] });
  client.setQueryData(sessionQuotaQ(held.session).queryKey, remoteQuota);
  const st = { id: "h1", node: "otae", agent: "claude", status: "idle", live: false } as SessionState;
  const host = await draw(<AgentBars a={held} st={st} />);
  const key = host.querySelector<HTMLButtonElement>("button[aria-label^=\"" + t("quota.title") + "\"]")!;
  await act(async () => {
    key.dispatchEvent(new PointerEvent("pointerover", { bubbles: true }));
    key.focus();
    key.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true }));
    key.dispatchEvent(new PointerEvent("pointerup", { bubbles: true }));
  });
  expect(asked.filter((x) => x.endsWith("/h1/quota?refresh=1"))).toHaveLength(1);
});

test("a guest cannot see cached session quota", async () => {
  client.setQueryData(["me"], { id: "home/g", web: true, guest: true });
  client.setQueryData(sessionQuotaQ(held.session).queryKey, remoteQuota);
  const host = await draw(<AgentBars a={held} />);
  expect(host.querySelector("button[aria-label^=\"" + t("quota.title") + "\"]")).toBeNull();
  expect(asked.filter((x) => x.includes("/quota"))).toEqual([]);
});

test("a Link agent keeps its face, node and lamp from the channel row through membership", async () => {
  const seed = { ...held, status: "running" as const };
  const early = agentRow(held.session, undefined, undefined, undefined, seed);
  expect(early).toMatchObject({ member: held.member, node: held.node, status: "running", avatar: held.avatar });
  const row = agentRow(held.session, held);
  const face = await draw(<AgentFace a={row} channel="localRoom" may />);
  const member = await draw(<MemberPic {...row} size={16} />);
  for (const host of [face, member]) expect(host.querySelector("img")?.getAttribute("src")).toBe(held.avatar);
});

test("the members menu names a remote agent's node, none for local agents", async () => {
  client.setQueryData(["members", "c1"], {
    channel: "c1",
    joined: true,
    members: [
      { member: "home/agent:s1", session: "s1", nick: "Sora", agent: "claude", on: [] },
      { member: "otae/agent:h1", session: "h1", nick: "Kaede", node: "otae", agent: "claude", on: [] },
    ],
  });
  client.setQueryData(["scripts", "c1"], []);
  client.setQueryData(["viewers", "c1"], []);
  const top = await draw(<TopRight id="c1" />);
  const key = top.querySelector<HTMLButtonElement>(`button[aria-label="${t("channel.ready")}"]`)!;
  expect(key).toBeTruthy();
  await act(async () => key.click());
  await act(async () => {});
  const items = [...document.body.querySelectorAll<HTMLElement>('[role="menuitem"]')];
  const localRow = items.find((el) => el.textContent?.includes("Sora"));
  const remoteRow = items.find((el) => el.textContent?.includes("Kaede"));
  expect(localRow).toBeTruthy();
  expect(remoteRow).toBeTruthy();
  expect(remoteRow!.textContent).toContain("otae");
  expect(localRow!.textContent).not.toContain("home");
  expect(localRow!.textContent).not.toContain("otae");
});
