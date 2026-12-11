// A channel of several agents, what the page reads of it (src/chat/channel/lib.ts, log.ts).
import { describe, expect, test } from "vitest";
import type { ChannelMessage, ChannelPage } from "../src/api/client";
import type { Session } from "../src/api/types.gen";
import { askQueue, givenTurn, isMulti, msgOf, nickSpans, type Msg } from "../src/chat/channel/lib";
import { ChannelLog } from "../src/chat/channel/log";
import { grouped, ordered, upsert } from "../src/chat/channel/rows";
import { buildTree, flat, standing } from "../src/tree";

const agent = (n: number, session: string, text = "hi"): ChannelMessage => ({ id: String(n), content: text, user: { id: `home/agent:${session}`, name: session, is_bot: true, _data: { runs: "pi Low" } }, created_at: n });
const person = (n: number, text = "hi"): ChannelMessage => ({ id: String(n), content: text, user: { id: "o1", name: "kumo" }, created_at: n });
const note = (n: number, text = "x"): ChannelMessage => ({ id: String(n), content: text, user: { id: "system", name: "Iridium", is_bot: true } });
const msgs = (...ms: ChannelMessage[]) => ms.map((m) => msgOf(m)!);
/** Groups of messages alone, none of them the one looking's. */
const groupMessages = (ms: Msg[]) => grouped(ordered(ms, new Map(), []), () => false).map((g) => ({ key: g.key, msgs: g.lines.map((l) => l.m!) }));

describe("a channel's messages", () => {
  test("read: the number, the words unescaped, who said it, the files", () => {
    const m = msgOf({ id: "12", content: 'a &lt;b&gt; <img src="internal:x/y/ref1" title="p.png" path="/tmp/p.png"/>', user: { id: "home/agent:s1", name: "Rin", is_bot: true, _data: { runs: "Claude Opus" } }, member: { nick: "cc" }, created_at: 5, _data: { kind: "reply" } })!;
    expect(m).toMatchObject({ n: 12, text: "a <b> ", time: 5, kind: "reply", author: { kind: "agent", session: "s1", nick: "cc", name: "Claude Opus" } });
    expect(m.files.map((f) => f.ref)).toEqual(["ref1"]);
    expect(msgOf(person(1))!.author).toEqual({ kind: "person", id: "o1", name: "kumo" });
    // A line of Iridium's of before 0.2.117 ("system"; "iridium" before 2026-12-06): no one's.
    expect(msgOf(note(2))!.author).toEqual({ kind: "none" });
    expect(msgOf({ id: "5", content: "x", user: { id: "iridium", name: "Iridium" } })!.author).toEqual({ kind: "none" });
    expect(msgOf({ id: "3", content: "hi", user: { id: "home/script:echo", name: "echo", is_bot: true } })!.author).toEqual({ kind: "script", name: "echo" });
    expect(msgOf({ id: "4", content: "hi", user: { id: "system", name: "echo" }, _data: { script: "echo" } })!.author).toEqual({ kind: "script", name: "echo" });
    expect(msgOf({ id: "ask:s1:r", content: "" })).toBeUndefined();
  });
  test("merged: each number once, in order, the later reading kept; nothing new, the same array", () => {
    const have = msgs(person(1), agent(3, "a"));
    expect(upsert(have, [])).toBe(have);
    expect(upsert(have, msgs(agent(3, "a")))).toBe(have);
    const next = upsert(have, msgs(agent(2, "b"), agent(3, "a", "changed"), agent(3, "a", "changed")));
    expect(next.map((m) => [m.n, m.text])).toEqual([[1, "hi"], [2, "hi"], [3, "changed"]]);
    // The kind an event said stays when the log, which says none, reads the message again.
    const said = upsert([{ ...msgs(agent(4, "a"))[0]!, kind: "reply" }], msgs(agent(4, "a", "more")));
    expect(said[0]).toMatchObject({ text: "more", kind: "reply" });
    // One heard as it was said, then read with where it is from in its agent's record: that kept.
    const heard = msgs(agent(5, "a"));
    const backed = upsert(heard, [msgOf({ ...agent(5, "a"), _data: { session: "a", block: "12.0" } })!]);
    expect(backed).not.toBe(heard);
    expect(backed[0]!.src).toEqual({ session: "a", block: "12.0" });
    expect(upsert(backed, [msgOf({ ...agent(5, "a"), _data: { session: "a", block: "12.0" } })!])).toBe(backed);
  });
});

describe("the log held", () => {
  const pages = (all: ChannelMessage[]) => {
    const asked: { before?: number; after?: number }[] = [];
    const get = async (_: string, q: { before?: number; after?: number }): Promise<ChannelPage> => {
      asked.push(q);
      const n = (m: ChannelMessage) => Number(m.id);
      const data = q.after !== undefined ? all.filter((m) => n(m) > q.after!) : all.filter((m) => q.before === undefined || n(m) < q.before).slice(-2);
      return { data, start: n(data[0] ?? { id: "0", content: "" }), end: n(data.at(-1) ?? { id: "0", content: "" }), more: !!data.length && n(data[0]!) > Number(all[0]!.id) };
    };
    return { asked, get };
  };
  test("the newest page, the pages before, what came after; an event's message once", async () => {
    const all = [person(1), agent(2, "a"), person(3), agent(4, "a")];
    const { asked, get } = pages(all);
    const log = new ChannelLog("c", get);
    await log.newer();
    expect(log.msgs.map((m) => m.n)).toEqual([3, 4]);
    expect(log.more).toBe(true);
    expect(await log.older()).toBe(true);
    expect(log.msgs.map((m) => m.n)).toEqual([1, 2, 3, 4]);
    expect(await log.older()).toBe(false);
    // The next one by its event: put in, nothing fetched; the same again changes nothing.
    all.push(agent(5, "b"));
    const n = asked.length;
    log.heard(all[4]!);
    const v = log.version;
    log.heard(all[4]!);
    expect(log.msgs.map((m) => m.n)).toEqual([1, 2, 3, 4, 5]);
    expect(log.version).toBe(v);
    expect(asked).toHaveLength(n);
    // One further on: those between were missed, and are fetched.
    all.push(person(6), agent(7, "a"));
    log.heard(all[6]!);
    await log.newer();
    expect(log.msgs.map((m) => m.n)).toEqual([1, 2, 3, 4, 5, 6, 7]);
  });
});

describe("@nick", () => {
  const nicks = ["pi", "pi2", "cc"];
  test("found as the server finds it: by itself, outside code and quotes, any case", () => {
    const at = (t: string) => nickSpans(t, nicks).map((s) => s.nick);
    expect(at("@pi2 hello @PI, and @cc.")).toEqual(["pi2", "pi", "cc"]);
    expect(at("mail a@pi.dev, x/@pi, @@pi, @pi3, @pi-x")).toEqual([]);
    expect(at("`@pi` then @cc")).toEqual(["cc"]);
    expect(at("```\n@pi\n```\n> @pi2\n@cc")).toEqual(["cc"]);
    expect(at("（@pi）你好@cc")).toEqual(["pi"]);
    expect(nickSpans("a\n@pi b", nicks)).toEqual([{ from: 2, to: 5, nick: "pi" }]);
  });
});

describe("what an agent was given", () => {
  test("a channel's message: the last of its <channel>, its number, its words read back, who said it, the channel", () => {
    expect(givenTurn("plain words")).toBeNull();
    expect(givenTurn("<iridium>\n<todo>choose your nick</todo>\n</iridium>")).toBeNull();
    const text =
      "<iridium>\n<changed reason=\"your nick is Mio\"></changed>\n</iridium>\n" +
      '<channel id="88baf9d5-1" name="R &amp; D" named-by="kumo" ir="Otae">\n<members>\n<member name="kumo" id="kumo"/>\n<member name="Haku" id="home/agent:5f3c"/>\n</members>\n' +
      '<todo>name this channel: ir api channel.update channel_id=88baf9d5-1 data.name="<title>"</todo>\n<more count="12"/>\n' +
      '<message id="1500"><author name="Haku"/>the build &lt;b&gt; is red</message>\n' +
      '<message id="1546"><author name="Haku"/>words</message>\n' +
      '<message id="1549"><author name="kumo"/><quote id="1500"/><at name="Mio"/> look &amp; fix\nit</message>\n</channel>';
    expect(givenTurn(text)).toEqual({ seq: 1549, words: "@Mio look & fix\nit", who: "kumo", quote: 1500, quoted: "the build <b> is red", channel: { id: "88baf9d5-1", name: "R & D" } });
    // Two channels' words given at once: the last message's channel.
    expect(givenTurn('<channel id="a">\n<message id="1"><author name="x"/>one</message>\n</channel>\n<channel id="b" name="B">\n<message id="2"><author name="y"/><at type="all"/> two</message>\n</channel>')).toEqual({ seq: 2, words: "@全体成员 two", who: "y", channel: { id: "b", name: "B" } });
    // A reaction: a message with no number, answering one.
    expect(givenTurn('<channel id="c">\n<message><author name="kumo"/><quote id="7"/>👍</message>\n</channel>')).toEqual({ seq: 0, words: "👍", who: "kumo", quote: 7, channel: { id: "c", name: "" } });
  });

  test("given before 0.2.112: \"#n: words\" and a <channel-context> block", () => {
    expect(givenTurn("#4: hello\nthere\n\n<channel-context>\nYou are claude in a channel shared with people.\n</channel-context>")).toEqual({ seq: 4, words: "hello\nthere" });
    expect(givenTurn('#12: @pi look\n\n<channel-context>\nYou are pi, called in the channel "Room 1" (abc-123), which people and other agents share.\n</channel-context>')).toEqual({ seq: 12, words: "@pi look", channel: { id: "abc-123", name: "Room 1" } });
    expect(givenTurn('#2: x\n\n<channel-context>\nYou are pi, called in the channel "R", which people and other agents share.')?.channel).toEqual({ id: "", name: "R" });
  });

});

describe("the asks queue", () => {
  const ask = (id: string) => ({ requestId: id, card: { id: `ask:x:${id}` } }) as { requestId: string; card: { id: string } };
  test("one queue, oldest first: a later ask of the first agent after an earlier one of the second", () => {
    const seen = new Map<string, number>();
    expect(askQueue([{ session: "a", asks: [] }, { session: "b", asks: [ask("1")] }], seen, 10).map((q) => q.ask.requestId)).toEqual(["1"]);
    const q = askQueue([{ session: "a", asks: [ask("2")] }, { session: "b", asks: [ask("1")] }], seen, 20);
    expect(q.map((x) => `${x.session}${x.ask.requestId}@${x.at}`)).toEqual(["b1@10", "a2@20"]);
  });
});

describe("the list", () => {
  const s = (id: string, more: Partial<Session> = {}): Session => ({ id, agent: "pi", cwd: "/w", status: "idle", hosted: true, live: false, updatedAt: 1, ...more }) as Session;
  const list = [s("c", { agent: "" as Session["agent"], channel: true, agents: [{ session: "m", nick: "pi" }, { session: "n", nick: "pi2" }], own: true }), s("m", { in: ["c"], spawned: { channel: "c" }, own: true, live: true }), s("o", { own: true, live: true })];
  test("only a channel is a row; a session in a channel lights its row, one in none has no row, found by the jump box (kumo, 2026-12-06)", () => {
    expect(isMulti(list[0])).toBe(true);
    expect(isMulti(list[1])).toBe(false);
    const st = standing(list);
    expect([...st.rows].sort()).toEqual(["c", "m", "o"]);
    expect(st.hung.size).toBe(0);
    const tm = buildTree([...list, s("sub", { subagent: true, parent: "o", updatedAt: 100 })], [], "未归类", 100);
    expect(tm.workspaces.flatMap((w) => w.rows).flatMap((r) => (r.kind === "session" ? [r.s.id] : r.f.sessions.map((x) => x.id)))).toEqual(["c"]);
    // In c: no row, its lamp c's; still found by the jump box.
    expect(tm.member.get("m")).toBe("c");
    expect(tm.unlisted.has("m")).toBe(false);
    // In none: no row, not drawn among the rows (Alt+↑↓), still found by the jump box.
    expect(flat(tm).map((x) => x.id)).toEqual(["c"]);
    expect(tm.unlisted.has("o")).toBe(false);
    expect(tm.unlisted.has("sub")).toBe(false);
    // Taken out of c: the same; in it, not spawned for it, c's all the same.
    const out = buildTree([list[0]!, { ...list[1]!, in: [] }, list[2]!], [], "未归类", 100);
    expect(out.member.has("m")).toBe(false);
    expect(out.unlisted.has("m")).toBe(false);
    expect(buildTree([list[0]!, { ...list[1]!, spawned: undefined }, list[2]!], [], "未归类", 100).member.get("m")).toBe("c");
  });
});

import { didOf } from "../src/chat/channel/lib";

// This Iridium's node (Me.node): its agents "home/agent:<session>".

describe("didOf", () => {
  test("reads what the agent did from the element after the words", () => {
    const d = didOf('done<iridium:activity bash="3" failed="1" cmds="go 2, git 1" read="4" search="1" fetch="2" files="2" add="12" del="3" ms="900"><iridium:file path="/w/a &amp; b.go" add="10" del="3"/><iridium:file path="/w/c.go" add="2"/></iridium:activity>');
    expect(d).toEqual({ bash: 3, failed: 1, cmds: "go 2, git 1", read: 4, web: 3, agents: 0, other: 0, files: 2, add: 12, del: 3, paths: [{ path: "/w/a & b.go", add: 10, del: 3 }, { path: "/w/c.go", add: 2, del: 0 }] });
    expect(didOf("just words")).toBeUndefined();
  });
});

describe("a channel's events", () => {
  test("read from a message, and the events in a row grouped", () => {
    const line = (n: number): ChannelMessage => ({ id: String(n), content: "x", user: { id: "system" }, _data: { kind: "event", event: { type: "join", nick: "pi2" } } });
    expect(msgOf(line(3))!.event).toEqual({ type: "join", nick: "pi2" });
    expect(msgOf(line(3))!.kind).toBe("event");
    expect(groupMessages(msgs(person(1), line(2), line(3), agent(4, "a"), line(5))).map((g) => g.msgs.map((m) => m.n))).toEqual([[1], [2, 3], [4], [5]]);
  });
});
