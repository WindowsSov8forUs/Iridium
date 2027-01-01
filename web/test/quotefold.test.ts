// Quotes as QQ has them, merged forwards and folded messages (kumo, 2026-11-21): the pure parts
// (chat/channel/lib.ts insertWords, quoteAt; chat/boxed.ts members named; chat/forward.ts;
// chat/channel/folds.ts; chat/channel/jump.ts around).
import { describe, expect, test } from "vitest";
import type { ChannelMessage, ChannelPage } from "../src/api/client";
import { boxed, edited, MARK, wordsAt, wordsEnd } from "../src/chat/boxed";
import { atNamesKey, insertNick, insertWords, msgOf, quoteAt, startsAt, type Msg } from "../src/chat/channel/lib";
import { oldRead } from "../src/chat/channel/folds";
import { around } from "../src/chat/channel/jump";
import { ChannelLog } from "../src/chat/channel/log";
import { forwardContent, forwardPlain, msgWords, splitForwards, withForwards } from "../src/chat/forward";

// This Iridium's node (Me.node): its agents "home/agent:<session>".

describe("a mention put in", () => {
  test("one space before it unless at a line's start or after one, one after it", () => {
    expect(insertWords("", 0, 0, "@ann")).toEqual({ text: "@ann ", caret: 5 });
    expect(insertWords("hi", 2, 2, "@ann")).toEqual({ text: "hi @ann ", caret: 8 });
    expect(insertWords("hi there", 2, 2, "@ann")).toEqual({ text: "hi @ann there", caret: 8 });
    expect(insertWords("hi\nthere", 3, 3, "@ann")).toEqual({ text: "hi\n@ann there", caret: 8 });
    expect(insertWords("你好@a", 2, 4, "@ann")).toEqual({ text: "你好 @ann ", caret: 8 });
    expect(insertNick("say ", 4, 4, "pi")).toEqual({ text: "say @pi ", caret: 8 });
  });
  test("whom a quote names: an agent by its nick, another's message by its name, not one's own", () => {
    const agent: Msg = { n: 1, text: "", files: [], author: { kind: "agent", session: "s", nick: "pi", name: "Pi" } };
    const person: Msg = { n: 2, text: "", files: [], author: { kind: "person", id: "u", name: "Ann" } };
    expect(quoteAt(agent, false)).toBe("pi");
    expect(quoteAt(person, false)).toBe("Ann");
    expect(quoteAt(person, true)).toBeUndefined();
    expect(quoteAt({ author: { kind: "script", name: "x" } }, false)).toBeUndefined();
    expect(quoteAt({ author: { kind: "none" } }, false)).toBeUndefined();
    expect(quoteAt({ author: { kind: "agent", session: "s", nick: "", name: "Pi" } }, false)).toBeUndefined();
  });
  test("an agent with no nick, its name another's too: called by its user id, as <at id/> (docs/channels.md 称呼)", () => {
    const agent: Msg = { n: 1, text: "", files: [], author: { kind: "agent", session: "s1", nick: "Opus 5.5", name: "Opus 5.5 High" } };
    const rows = [{ member: "home/agent:s1", nick: "Opus 5.5", call: "home/agent:s1" }];
    expect(quoteAt(agent, false, rows)).toBe("home/agent:s1");
    expect(quoteAt(agent, false, [{ member: "home/agent:s1", nick: "Opus 5.5", call: "Opus 5.5" }])).toBe("Opus 5.5");
    expect(insertNick("look", 0, 0, "home/agent:s1").text).toBe('<at id="home/agent:s1"/> look');
    expect(startsAt('<at id="home/agent:s1"/> look', "home/agent:s1")).toBe(true);
    expect(insertNick("", 0, 0, "Opus 5.5").text).toBe("@Opus 5.5 ");
  });
});

describe("members named in the composer's box", () => {
  const names = ["pi", "Ann Lee"];
  test("one piece each, with a trailing face slot unless in an IME plain range", () => {
    const b = boxed("hi @pi and @Ann Lee!", names);
    expect(b.value).toBe(`hi @pi${MARK} and @Ann Lee${MARK}!`);
    expect(b.refs).toMatchObject([
      { from: 3, to: 7, at: 3, end: 6, m: { kind: "nick", nick: "pi", mark: true } },
      { from: 12, to: 21, at: 11, end: 19, m: { kind: "nick", nick: "Ann Lee", mark: true } },
    ]);
    expect(wordsAt(b, 7)).toBe(6);
    expect(wordsEnd(b, 5)).toBe(6);
    // A plain IME range keeps only the nick it touches without MARK; earlier nicks keep theirs.
    const composing = boxed("hi @pi and @Ann Lee!", names, { from: 12, to: 19 });
    expect(composing.value).toBe(`hi @pi${MARK} and @Ann Lee!`);
    expect(composing.refs[0]!.m).toMatchObject({ kind: "nick", nick: "pi", mark: true });
    expect(composing.refs[1]!.m).toEqual({ kind: "nick", nick: "Ann Lee" });
    // Not named without the list of names, nor as part of a longer word.
    expect(boxed("hi @pi", []).refs).toEqual([]);
    expect(boxed("hi @pix", names).refs).toEqual([]);
  });
  test("an agent called by its id is shown by its name and face slot, the tag sent underneath", () => {
    const ids = [...names, { id: "home/agent:s1", shown: "Opus 5.5" }];
    const words = '<at id="home/agent:s1"/> look';
    const b = boxed(words, ids);
    expect(b.value).toBe(`@Opus 5.5${MARK} look`);
    expect(b.refs).toMatchObject([{ from: 0, to: 10, at: 0, end: 24, m: { kind: "nick", nick: "Opus 5.5", member: "home/agent:s1", mark: true } }]);
    expect(wordsAt(b, 11)).toBe(25);
    // One Backspace takes it whole; letters typed after it stay after the tag.
    expect(edited(words, "@Opus 5.5 look", 9, ids)).toEqual({ words: " look", caret: 0 });
    expect(edited(words, `@Opus 5.5${MARK} lookx`, 16, ids)).toEqual({ words: words + "x", caret: 16 });
  });
  test("an agent called by its id before it had a name is shown by the name it chose since", () => {
    const words = '<at id="home/agent:s1"/> look';
    expect(atNamesKey([{ member: "home/agent:s1", nick: "Nagi", call: "Nagi", name: "Opus 5.5" }], [{ member: "home/ann", nick: "Ann", name: "" }])).toBe("home/agent:s1\tNagi\nNagi\nAnn");
    expect(boxed(words, [{ id: "home/agent:s1", shown: "Nagi" }, "Nagi"]).value).toBe(`@Nagi${MARK} look`);
    // A node's channel's, among its people, with no name: by its ID, shown as its model.
    expect(atNamesKey([], [{ member: "otae/agent:g1", nick: "Gemini Neon", call: "otae/agent:g1", name: "" }])).toBe("otae/agent:g1\tGemini Neon");
  });
  test("an edit touching one takes it whole; a letter typed inside goes after it", () => {
    expect(edited("hi @pi x", "hi @pi x", 6, names)).toEqual({ words: "hi  x", caret: 3 });
    expect(edited("hi @pi x", `hi @pzi${MARK} x`, 5, names)).toEqual({ words: "hi @piz x", caret: 7 });
    expect(edited("hi @pi x", `hi @pi${MARK}! x`, 8, names)).toEqual({ words: "hi @pi! x", caret: 8 });
    expect(edited("hi @pi x", `hi @pi${MARK} x`, 7, names)).toEqual({ words: "hi @pi x", caret: 7 });
  });
});

describe("merged forwards", () => {
  const fwd = `<message forward><message id="1"><author id="u1" name="Ann"/>hello<br/>a &lt; b</message><message><author id="u2" name="Bob"/><message forward><message><author name="Cy"/>inner</message></message></message></message>`;
  test("taken out of the words, a card each, one inside a message its own", () => {
    const { words, forwards } = splitForwards(`look at this\n${fwd}\nok`);
    expect(words).toBe("look at this\n\nok");
    expect(forwards).toHaveLength(1);
    expect(forwards[0]!.msgs).toMatchObject([
      { id: "1", who: "Ann", user: "u1", text: "hello\na < b", forwards: [] },
      { who: "Bob", text: "", forwards: [{ msgs: [{ who: "Cy", text: "inner" }] }] },
    ]);
    expect(forwardPlain(forwards[0]!)).toBe("Ann: hello\n  a < b\nBob:\n  Cy: inner");
    expect(withForwards("see", forwards)).toBe("see\n\nAnn: hello\n  a < b\nBob:\n  Cy: inner");
  });
  test("a channel's message read: its words apart from its forward", () => {
    const content = (fwd + " thanks").replaceAll("&", "&amp;").replaceAll("<", "&lt;").replaceAll(">", "&gt;").replaceAll('"', "&quot;");
    const m = msgOf({ id: "7", content, user: { id: "u", name: "Ann" } } as ChannelMessage)!;
    const w = msgWords(m);
    expect(w.words).toBe("thanks");
    expect(w.forwards[0]!.msgs.map((x) => x.who)).toEqual(["Ann", "Bob"]);
  });
});

describe("old words folded of themselves", () => {
  const long = "1\n2\n3\n4\n5\n6\n7";
  const msg = (n: number, kind: "person" | "agent", text = "short"): Msg => ({ n, text, files: [], author: kind === "person" ? { kind, id: "u", name: "Ann" } : { kind, session: "s", nick: "pi", name: "Pi" } });
  test("read, and before the latest five rounds (long or not is by the lines drawn)", () => {
    const ms: Msg[] = [msg(1, "person", long), msg(2, "agent", long), msg(3, "agent")];
    for (let r = 0; r < 5; r++) ms.push(msg(4 + 2 * r, "person"), msg(5 + 2 * r, "agent", long));
    expect([...oldRead(ms, 100)]).toEqual([1, 2, 3]);
    // Not read yet: not folded.
    expect([...oldRead(ms, 1)]).toEqual([1]);
    // Fewer rounds than five: none old.
    expect([...oldRead(ms.slice(0, 9), 100)]).toEqual([]);
  });
});

describe("a quote gone to", () => {
  const person = (n: number): ChannelMessage => ({ id: String(n), content: `m${n}`, user: { id: "o1", name: "kumo" }, created_at: n });
  test("the log around the message, and all between it and what is held", async () => {
    const all = Array.from({ length: 30 }, (_, i) => person(i + 1));
    const n = (m: ChannelMessage) => Number(m.id);
    const page = (data: ChannelMessage[], more: boolean): ChannelPage => ({ data, start: n(data[0] ?? { id: "0", content: "" }), end: n(data.at(-1) ?? { id: "0", content: "" }), more });
    const log = new ChannelLog("c", async (_, q) => page(all.filter((m) => (q.before === undefined || n(m) < q.before)).slice(-5), true));
    await log.newer();
    expect(log.msgs.map((m) => m.n)).toEqual([26, 27, 28, 29, 30]);
    const got = await around(log, 5, async (_, q) => {
      if (q.around !== undefined) return page(all.filter((m) => n(m) >= q.around! - 3 && n(m) <= q.around! + 3), true);
      return page(all.filter((m) => n(m) > q.after!).slice(0, 10), true);
    });
    expect(got).toBe(true);
    expect(log.msgs.map((m) => m.n)).toEqual(Array.from({ length: 29 }, (_, i) => i + 2));
    expect(log.more).toBe(true);
    // Held already: nothing to go for.
    expect(await around(log, 10, async () => page([], false))).toBe(false);
  });

  test("far back: that page alone, the newer read as scrolled to, or the newest again", async () => {
    const all = Array.from({ length: 2000 }, (_, i) => person(i + 1));
    const n = (m: ChannelMessage) => Number(m.id);
    const page = (data: ChannelMessage[], more: boolean, later = false): ChannelPage => ({ data, start: n(data[0]!), end: n(data.at(-1)!), more, later });
    const log = new ChannelLog("c", async (_, q) => {
      if (q.after !== undefined) {
        const rest = all.filter((m) => n(m) > q.after!);
        return page(rest.slice(0, 50), true, rest.length > 50);
      }
      return page(all.slice(-50), true);
    });
    await log.newer();
    expect(await around(log, 46, async (_, q) => page(all.filter((m) => Math.abs(n(m) - q.around!) <= 3), true, true))).toBe(true);
    expect(log.msgs.map((m) => m.n)).toEqual([43, 44, 45, 46, 47, 48, 49]);
    expect(log.behind).toBe(true);
    // Said meanwhile, past the stretch held: left for later.
    all.push(person(2001));
    log.heard(all.at(-1)!);
    await log.newer();
    expect(log.end).toBe(49);
    expect(await log.ahead()).toBe(true);
    expect(log.end).toBe(99);
    expect(log.msgs).toHaveLength(57);
    // Back to the newest at once.
    await log.latest();
    expect(log.behind).toBe(false);
    expect(log.msgs.at(-1)!.n).toBe(2001);
    expect(log.msgs).toHaveLength(50);
  });
});

describe("from far back, a newer message gone to", () => {
  const n = (m: ChannelMessage) => Number(m.id);
  const all = Array.from({ length: 2000 }, (_, i): ChannelMessage => ({ id: String(i + 1), content: `m${i + 1}`, user: { id: "o1", name: "kumo" }, created_at: i + 1 }));
  const get = async (_: string, q: { before?: number; after?: number; around?: number; limit?: number }): Promise<ChannelPage> => {
    // As the server: around has so many on each side.
    const size = (q.limit ?? 50) * (q.around !== undefined ? 2 : 1);
    const at = q.around ?? q.after;
    const from = q.around !== undefined ? Math.max(1, q.around - size / 2) : q.after !== undefined ? q.after + 1 : 2001 - size;
    const data = all.filter((m) => n(m) >= from && n(m) < from + size);
    return { data, start: from, end: n(data.at(-1) ?? { id: "0", content: "" }), more: from > 1, ...(at !== undefined && from + size <= 2000 ? { later: true } : {}) };
  };
  const back = async () => {
    const log = new ChannelLog("c", get);
    await log.newer();
    await around(log, 46, get);
    expect([log.msgs[0]!.n, log.end, log.behind]).toEqual([26, 65, true]);
    return log;
  };
  const whole = (log: ChannelLog) => log.msgs.every((m, i) => i === 0 || m.n === log.msgs[i - 1]!.n + 1);

  test("near: all between, in one stretch", async () => {
    const log = await back();
    expect(await around(log, 150, get)).toBe(true);
    expect([log.msgs[0]!.n, log.end, log.behind, whole(log)]).toEqual([26, 175, true, true]);
  });

  test("far: its page alone, and back again", async () => {
    const log = await back();
    expect(await around(log, 1000, get)).toBe(true);
    expect([log.msgs[0]!.n, log.end, log.behind]).toEqual([980, 1019, true]);
    expect(await around(log, 46, get)).toBe(true);
    expect([log.msgs[0]!.n, log.end, log.behind]).toEqual([26, 65, true]);
  });

  test("a page that reaches the newest: no longer behind", async () => {
    const log = await back();
    expect(await around(log, 1990, get)).toBe(true);
    expect([log.end, log.behind]).toEqual([2000, false]);
    // Past the newest: nothing to go to.
    expect(await around(log, 2001, get)).toBe(false);
  });

  test("gone back to the newest while it was asked for: that stays", async () => {
    const log = await back();
    await around(log, 1000, async (id, q) => {
      const p = await get(id, q);
      await log.latest();
      return p;
    });
    expect([log.end, log.behind]).toEqual([2000, false]);
  });
});

describe("messages picked and forwarded", () => {
  test("one merged forward, read back as it was: who, words, a forward inside", () => {
    const inner = { msgs: [{ id: "", who: "Bob", user: "b", text: "deep", forwards: [] }] };
    const msgs = [
      { id: "3", who: "kumo", user: "o1", text: "a < b & \"c\"\nline two", forwards: [] },
      { id: "4", who: "pi", user: "home/agent:s1", text: "ok", forwards: [inner] },
    ];
    const { words, forwards } = splitForwards(forwardContent(msgs));
    expect(words).toBe("");
    expect(forwards).toHaveLength(1);
    expect(forwards[0]!.msgs.map((m) => [m.id, m.who, m.user, m.text])).toEqual([
      ["3", "kumo", "o1", 'a < b & "c"\nline two'],
      ["4", "pi", "home/agent:s1", "ok"],
    ]);
    expect(forwards[0]!.msgs[1]!.forwards[0]!.msgs[0]!.text).toBe("deep");
  });
});
