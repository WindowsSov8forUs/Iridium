// A channel of another Iridium (otae) read here, by the IDs that are the same everywhere (docs/node.md
// "身份", kumo, 2026-12-10): an <at id="otae/agent:k1"/> in its words is Kaede by her nick, never her
// raw ID (nick.tsx nickBy: by the whole member ID, among the agents and the people alike); its agents
// at work are in the top bar's work key, their states read where their node's are carried
// ("session:otae/<session>", chats.ts nodeStateAhead; gate.ts useFarAgents), never by a session of
// this one's of the same name.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, useEffect, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test } from "vitest";
import { knowMe, type ChannelMessage } from "../src/api/client";
import type { App, ChannelMembers, Login, SessionState } from "../src/api/types.gen";
import { useFarAgents } from "../src/chat/channel/gate";
import { msgOf, type AgentRow } from "../src/chat/channel/lib";
import { nickBy, Nicks, NickWords, SeqRefs, type Named } from "../src/chat/channel/nick";
import { GroupView } from "../src/chat/channel/page";
import { grouped, ordered } from "../src/chat/channel/rows";
import { lendWork, unlendWork, WorkKey } from "../src/chat/channel/workkey";
import { Assistant } from "../src/chat/said";
import { fromSatori } from "../src/chat/refs";
import { t } from "../src/i18n";
import { setCarried } from "../src/store";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

// This Iridium is "home" (Me.node); otae a node linked to it.
const APPS = [{ id: "otae", name: "otae", type: "iridium", online: true, usedToday: 0 }, { id: "home", name: "ir_web", web: true, online: true, usedToday: 0 }] as App[];
const ME = { id: "home/o1", name: "kumo", app: "home", node: "home", login: "o1", local: true, public: false, usedToday: 0 };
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
  for (const k of ["session:otae/k1", "session:otae/r1", "session:k1"]) setCarried(k, undefined);
  unlendWork(FAR);
  client.clear();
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
