// Who an id is (who.ts; docs/node.md "身份", kumo, 2026-12-10): one reading for every ID, by its
// form alone, so that another Iridium's agent in its channel here (Kaede at otae) is an agent as
// this one's are: its words under its own face and name, its turn's lines one run, its work on its
// lines, never a person's grey bubbles. Its node is its ID's first segment; this one's (Me.node,
// "home" here) is no other node's.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { describe, expect, test } from "vitest";
import { knowMe, type ChannelMessage } from "../src/api/client";
import type { App, Login } from "../src/api/types.gen";
import { betweenAgents, named } from "../src/chat/channel/folds";
import { msgOf, quoteAt, userOf, type Msg } from "../src/chat/channel/lib";
import { GroupView } from "../src/chat/channel/page";
import { doneBefore, grouped, openAsks, ordered, senderOf } from "../src/chat/channel/rows";
import { agentID, agentOfRecord, appPrefix, canOf, CAN_ALL, CAN_NODE, CAN_NONE, localSession, loginID, personPattern, recordOf, who } from "../src/who";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;


const app = (id: string, more: Partial<App>): App => ({ id, name: id, online: true, usedToday: 0, ...more });
const APPS = [app("otae", { type: "iridium", name: "otae" }), app("koishi", { type: "bot" }), app("home", { web: true })];

describe("who", () => {
  test("another Iridium's agent: its node its ID's first segment, its session there", () => {
    expect(who("otae/agent:k1")).toEqual({ kind: "agent", id: "otae/agent:k1", session: "k1", node: "otae" });
    // A row: by its ID alone, whatever its word.
    expect(who({ id: "otae/agent:k1", _data: { node: "elsewhere" } })).toMatchObject({ kind: "agent", node: "otae" });
    expect(who({ member: "otae/agent:k1" })).toMatchObject({ kind: "agent", node: "otae" });
    // No session of this Iridium's: no route here takes it.
    expect(localSession("otae/agent:k1")).toBeUndefined();
    expect(canOf("otae/agent:k1")).toBe(CAN_NODE);
  });
  test("this Iridium's: no node, its session here", () => {
    expect(who("home/agent:s1")).toEqual({ kind: "agent", id: "home/agent:s1", session: "s1" });
    expect(localSession({ member: "home/agent:s1" })).toBe("s1");
    expect(canOf("home/agent:s1")).toBe(CAN_ALL);
    expect(who("home/kumo")).toEqual({ kind: "person", id: "home/kumo", app: "home", login: "kumo" });
    expect(who("home/script:日报")).toMatchObject({ kind: "script", script: "日报" });
    expect(canOf("home/kumo")).toBe(CAN_NONE);
  });
  test("a bot's login: three segments; a node's people: its ID and *", () => {
    expect(who("home/koishi/alice")).toEqual({ kind: "app", id: "home/koishi/alice", app: "koishi", login: "alice" });
    expect(who("otae/koishi/alice")).toMatchObject({ kind: "app", node: "otae", app: "koishi", login: "alice" });
    // "agent:" after an app is a login's name, not an agent.
    expect(who("home/koishi/agent:x").kind).toBe("app");
    expect(who("otae/*")).toMatchObject({ kind: "app", node: "otae", app: "otae", login: "*" });
    expect(who("otae/mio")).toMatchObject({ kind: "person", node: "otae", app: "otae", login: "mio" });
    // Words, not IDs of a node: as before.
    expect(who("local")).toMatchObject({ kind: "person", login: "local" });
    expect(who("system").kind).toBe("system");
    // Default pattern face seed: canonical "<node>/<login>" for local and linked-node people alike; none for bots, agents, system, or bare words.
    expect(personPattern("home/kumo")).toBe("home/kumo");
    expect(personPattern("starfx/kumo")).toBe("starfx/kumo");
    expect(personPattern("home/koishi/alice")).toBeUndefined();
    expect(personPattern("otae/agent:k1")).toBeUndefined();
    expect(personPattern("otae/*")).toBeUndefined();
    expect(personPattern("local")).toBeUndefined();
    expect(personPattern("system")).toBeUndefined();
  });
  test("IDs made here: whole, the same as the server's", () => {
    expect(agentID({ session: "s1" })).toBe("home/agent:s1");
    expect(agentID({ session: "k1", node: "otae" })).toBe("otae/agent:k1");
    expect(agentOfRecord("otae/k1")).toBe("otae/agent:k1");
    expect(agentOfRecord("s1")).toBe("home/agent:s1");
    // What an app's logins' IDs begin with (the app itself bare: its ID in the list).
    expect(APPS.map(appPrefix)).toEqual(["otae", "home/koishi", "home"]);
    expect(loginID({ app: "home", id: "kumo" }, APPS)).toBe("home/kumo");
    expect(loginID({ app: "koishi", id: "alice" }, APPS)).toBe("home/koishi/alice");
    expect(loginID({ app: "otae", id: "mio" }, APPS)).toBe("otae/mio");
    // Its record here: a node's "<node>/<session>" (chats.ts nodeStateAhead), this one's its session.
    expect(recordOf({ member: "otae/agent:k1", session: "k1" })).toBe("otae/k1");
    expect(recordOf({ member: "home/agent:s1", session: "s1" })).toBe("s1");
    // Whose card a person's member opens: a login's its ID; an app's all its app's (bare ID).
    expect(["home/kumo", "home/koishi/alice", "home/*", "home/koishi/*", "otae/*", "otae/qq/*"].map(userOf)).toEqual(["home/kumo", "home/koishi/alice", "home", "koishi", "otae", "otae/qq/*"]);
  });
});

// Kaede, an agent of otae, in otae's channel here: what message.list (and the events) bring.
const kaede = { id: "otae/agent:k1", name: "Kaede", is_bot: true, avatar: "/v1/internal/nodes/otae/avatar?src=%2Fv1%2Finternal%2Fchannels%2Fk1%2Favatar&v=3", _data: { node: "otae", runs: "Claude Opus", agent: "claude" } };
const cm = (n: number, user: ChannelMessage["user"], content: string, data: ChannelMessage["_data"] = {}): ChannelMessage => ({ id: String(n), content, user, created_at: 1_000_000 + n * 1000, _data: data });

describe("msgOf: another Iridium's agent", () => {
  test("an agent, of its node, its face as its node gave it; its work and what it did read; no record here", () => {
    const m = msgOf(cm(2, kaede, 'Let me read it.<iridium:work steps="3" from="10" to="40" ms="5000" tool="Read"/>', { kind: "progress", session: "k1", block: "10.0", from: 3, to: 9 }))!;
    expect(m.author).toEqual({ kind: "agent", session: "k1", nick: "Kaede", name: "Claude Opus", node: "otae", avatar: kaede.avatar, agent: "claude" });
    expect(m.text).toBe("Let me read it.");
    expect(m.work).toMatchObject({ steps: 3, from: 10, to: 40, ms: 5000 });
    // Where it is from in its record: that record is at otae.
    expect(m.src).toBeUndefined();
    const did = msgOf(cm(3, kaede, 'Done.<iridium:activity bash="2" read="1"/>', { kind: "reply", session: "k1" }))!;
    expect(did.did).toMatchObject({ bash: 2, read: 1 });
  });
  test("this Iridium's agent as it was: its record its own", () => {
    const m = msgOf(cm(2, { id: "home/agent:s1", name: "Mio", _data: { runs: "Codex" } }, "hi", { kind: "reply", session: "s1", block: "5.0" }))!;
    expect(m.author).toEqual({ kind: "agent", session: "s1", nick: "Mio", name: "Codex" });
    expect(m.src).toEqual({ session: "s1", block: "5.0" });
  });
});

describe("its turn, as this one's agents' are", () => {
  const turn = [cm(1, { id: "otae/mio", name: "Mio", _data: { node: "otae" } }, '<at id="otae/agent:k1" name="Kaede"/> look'), cm(2, kaede, 'Let me read it.<iridium:work steps="2" from="10" to="20"/>', { kind: "progress" }), cm(3, kaede, 'Now the tests.<iridium:work steps="4" from="20" to="60"/>', { kind: "progress" }), cm(4, kaede, "All pass.", { kind: "reply" })];
  const msgs = turn.map((m) => msgOf(m)!);
  test("one run under one head, apart from an agent of the same session id here", () => {
    const groups = grouped(ordered(msgs, new Map(), []), () => false);
    expect(groups.map((g) => g.lines.length)).toEqual([1, 3]);
    expect(groups[1]!.author).toMatchObject({ kind: "agent", node: "otae" });
    const here: Msg = { n: 9, text: "x", files: [], author: { kind: "agent", session: "k1", nick: "Kaede", name: "" } };
    expect(senderOf(msgs[1]!, () => false)).not.toBe(senderOf(here, () => false));
    // What its words named: an agent, by its id there.
    expect(named(turn[0]!.content, new Set())).toEqual({ agents: 1, people: 0 });
    // What it did before a line is said on the line before it, as for this one's.
    expect([...doneBefore(msgs)]).toEqual([3, 4]);
  });
  test("its asks are not answered here; quoting it calls it by its nick", () => {
    const ask: Msg = { ...msgs[1]!, kind: "ask", ask: { requestId: "r1", kind: "permission", tool: "Bash" } as Msg["ask"] };
    expect(openAsks([ask], []).size).toBe(0);
    expect(quoteAt(msgs[1]!, false, [{ session: "k1", nick: "here", call: "here" }])).toBe("Kaede");
  });
  test("words between it and another agent of its node fold as between this one's", () => {
    const other = msgOf(cm(5, { id: "otae/agent:r1", name: "Ren", is_bot: true, _data: { node: "otae" } }, '<at id="otae/agent:k1"/> over to you', { kind: "reply" }))!;
    const back = msgOf(cm(6, kaede, "done", { kind: "reply" }))!;
    expect(betweenAgents(other, [...msgs, other], new Set())).toBe(true);
    expect(betweenAgents(back, [...msgs, other, back], new Set(["kaede"]))).toBe(true);
  });

  test("drawn: its face with its node's badge, its name, its lines one run with their work, no bubble; nothing asked of its session here", async () => {
    const asked: string[] = [];
    const fetched = globalThis.fetch;
    globalThis.fetch = (async (u: RequestInfo | URL) => {
      asked.push(String(u));
      return new Response("{}", { status: 404 });
    }) as typeof fetch;
    const client = new QueryClient({ defaultOptions: { queries: { enabled: false } } });
    client.setQueryData(["apps"], { apps: APPS, logins: [] as Login[], invites: [] });
    // One not a guest: its lines' records asked for, through otae; not given (an older otae),
    // each line what its message says.
    const me = { id: "home/o1", name: "kumo", app: "home", node: "home", login: "o1", local: true, public: false, admin: true, bash: true, usedToday: 0 };
    client.setQueryData(["me"], me);
    knowMe(me);
    const box = document.createElement("div");
    document.body.append(box);
    const root = createRoot(box);
    const g = grouped(ordered(msgs, new Map(), []), () => false)[1]!;
    try {
      await act(async () =>
        root.render(
          <QueryClientProvider client={client}>
            <GroupView g={g} channel="otae/c1" agents={[]} who={() => ({ mine: false, who: { kind: "you", name: "?", device: "none" } }) as never} record={() => {}} call={() => {}} may quoted={() => undefined} bars={() => null} />
          </QueryClientProvider>,
        ),
      );
      // No person's bubble: an agent's words.
      expect(box.querySelector("[data-bubble-bg]")).toBeNull();
      // One head, its name, what it runs as.
      expect(box.querySelectorAll(".chat-sender-name").length).toBe(1);
      expect(box.querySelector(".chat-sender-name")?.textContent).toBe("otae/Kaede");
      expect(box.textContent).toContain("Claude Opus");
      // Its face pressed opens its card: a button, its picture as otae gave it, otae's badge on it.
      const face = box.querySelector<HTMLButtonElement>('button[aria-label^="otae/Kaede"]');
      expect(face).not.toBeNull();
      expect(face!.querySelector("img")?.getAttribute("src")).toBe(kaede.avatar);
      expect(face!.querySelector("[data-node]")).toBeNull();
      // Its three lines, each with its words; the two in between with their work's line.
      expect([...box.querySelectorAll("[data-seq]")].map((x) => x.getAttribute("data-seq"))).toEqual(["2", "3", "4"]);
      expect(box.textContent).toContain("Let me read it.");
      expect(box.textContent).toContain("All pass.");
      await act(async () => new Promise((r) => setTimeout(r, 20)));
      expect(box.textContent).toMatch(/2.*4/s);
      // Nothing of a session here asked by its id there.
      expect(asked.filter((u) => /sessions\/k1|channels\/k1|agent%3Ak1/.test(u))).toEqual([]);
      // Pressed: its card, its node said.
      await act(async () => face!.click());
      const card = document.body.querySelector('[role="dialog"]') ?? document.body;
      expect(card.textContent).toContain("Kaede");
      expect(card.textContent).toContain("otae");
    } finally {
      await act(async () => root.unmount());
      box.remove();
      client.clear();
      globalThis.fetch = fetched;
    }
  });
});
