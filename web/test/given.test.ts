// What an agent was given, as kept (docs/inputs.md "记账"): by input, its text whole, its size in
// characters and by part and section; one kept before 0.2.112 (fragments' names, no sizes) still
// read, its characters counted here.
import { describe, expect, test } from "vitest";
import type { Block } from "../src/api/types.gen";
import { charsOf, givenOf, inlineInjections, matchGiven, recOf } from "../src/chat/given";
import { givenName } from "../src/chat/said";
import { ctxParts } from "../src/chat/meters";
import { t } from "../src/i18n";

const TEXT =
  "<iridium>\n<todo>choose your nick</todo>\n</iridium>\n" +
  '<channel id="c1" name="room">\n<members>\n<member name="kumo" id="kumo"/>\n</members>\n<message id="3"><author name="kumo"/>看看</message>\n</channel>';

const NEW = {
  kind: "iridium",
  parts: [
    { kind: "iridium", sections: [{ name: "todo", chars: 30 }], chars: 52 },
    { kind: "channel", sections: [{ name: "members", chars: 50 }, { name: "messages", chars: 46 }], chars: 136 },
  ],
  chars: 189,
  text: TEXT,
};

const OLD = {
  kind: "turn-prefix",
  text: "[kumo] #11: look\n\n<channel-context>\nYou are codex.\n</channel-context>",
  parts: [{ source: "prompts:channel.context.line", values: { seq: "9", who: "claude", time: "01-01 01:00" } }],
};

describe("what a session was given", () => {
  test("by input, the latest for each; its system prompt, kept as a record of its own", () => {
    const list = [
      { id: 4, at: 4, input: "c", seq: 3, record: NEW },
      { id: 3, at: 3, input: "b", record: { kind: "message", text: "[网页] again", chars: 10, parts: [{ kind: "message", sections: [{ name: "tag", chars: 5 }, { name: "words", chars: 5 }], chars: 10 }] } },
      { id: 2, at: 2, input: "b", record: { kind: "message", text: "[网页] old" } },
      { id: 1, at: 1, record: { kind: "system", text: "SYS", chars: 3, parts: [{ kind: "system", sections: [{ name: "self", chars: 3 }], chars: 3 }] } },
    ];
    const g = givenOf(list);
    expect(g.system?.text).toBe("SYS");
    expect(g.byInput.get("b")?.text).toBe("[网页] again");
    expect(g.byInput.get("c")).toEqual({ kind: "iridium", text: TEXT, chars: 189, parts: NEW.parts });
  });

  test("one kept before 0.2.112: its text, its characters counted (runes), no parts", () => {
    expect(recOf(OLD)).toEqual({ kind: "turn-prefix", text: OLD.text, chars: charsOf(OLD.text), parts: [] });
    expect(charsOf("看👍a")).toBe(3);
    expect(recOf({ kind: "message", text: "" })).toBeUndefined();
  });

  test("tracks system prompt history, tool-result extras, and fallback matching for pi/dsh", () => {
    const list = [
      { id: 6, at: 600, record: { kind: "tool-result", text: "behind notice", chars: 13, parts: [{ kind: "tool-result", sections: [{ name: "behind", chars: 13 }], chars: 13 }] } },
      { id: 5, at: 500, record: { kind: "system", text: "SYS v2", chars: 6, parts: [{ kind: "system", sections: [{ name: "self", chars: 6 }], chars: 6 }] } },
      { id: 4, at: 400, input: "u2", record: { kind: "message", text: "[web] ping", chars: 10, parts: [{ kind: "message", sections: [{ name: "tag", chars: 6 }, { name: "words", chars: 4 }], chars: 10 }] } },
      { id: 3, at: 300, record: { kind: "system", text: "SYS v1", chars: 6, parts: [{ kind: "system", sections: [{ name: "self", chars: 6 }], chars: 6 }] } },
      { id: 2, at: 200, input: "u1", record: { kind: "message", text: "[web] ping", chars: 10, parts: [{ kind: "message", sections: [{ name: "tag", chars: 6 }, { name: "words", chars: 4 }], chars: 10 }] } },
      { id: 1, at: 100, record: { kind: "system", text: "SYS v1", chars: 6, parts: [{ kind: "system", sections: [{ name: "self", chars: 6 }], chars: 6 }] } },
    ];
    const g = givenOf(list);
    // Consecutive identical SYS v1 collapsed; SYS v2 preserved in chronological order.
    expect(g.systems.map((s) => s.rec.text)).toEqual(["SYS v1", "SYS v2"]);
    expect(g.system?.text).toBe("SYS v2");
    expect(g.extras.map((e) => e.rec.text)).toEqual(["behind notice"]);

    // pi/dsh blocks lack matching Iridium input UUIDs and have "[web] " stripped.
    const blocks: Block[] = [
      { at: "1.0", kind: "user", text: "ping", from: "web", time: 205 },
      { at: "2.0", kind: "user", text: "ping", from: "web", time: 405 },
      { at: "3.0", kind: "assistant", text: "pong", time: 550 },
    ];
    const matched = matchGiven(blocks, g);
    expect(matched.get("1.0")?.text).toBe("[web] ping");
    expect(matched.get("2.0")?.text).toBe("[web] ping");

    // Timeline interleaving: SYS v1 at top, SYS v2 before 3.0 (time 550 >= 500), behind notice after all.
    const inline = inlineInjections(blocks as never, g, true, false);
    expect(inline.topSystem?.rec.text).toBe("SYS v1");
    expect(inline.beforeRow.get("3.0")?.map((e) => e.rec.text)).toEqual(["SYS v2"]);
    expect(inline.afterAll.map((e) => e.rec.text)).toEqual(["behind notice"]);
  });

  test("localizes guild, prompt, denied, behind, work-channel and ctx skills", () => {
    for (const k of ["guild", "prompt", "denied", "behind", "work-channel"]) {
      expect(givenName(k)).toBeTruthy();
    }
    const parts = ctxParts({
      at: 1,
      used: 10000,
      max: 100000,
      categories: [
        { id: "skills", name: "Skills", tokens: 3000, kind: "used" },
        { id: "system_tools_deferred", name: "System tools (deferred)", tokens: 20000, kind: "deferred" },
        { id: "messages", name: "Messages", tokens: 7000, kind: "used" },
      ],
    });
    expect(parts.find((p) => p.key === "skills")?.name).toBe(t("ctx.skills"));
    expect(parts.find((p) => p.key === "system_tools_deferred")).toBeUndefined();
  });

});
