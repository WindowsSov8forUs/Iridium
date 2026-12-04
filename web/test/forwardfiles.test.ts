// A forward's messages' files (forward.ts; kumo, 2026-12-04: a picture forwarded was only its
// name): written with the forward by ref and session, read back from the forward as kept.
import { describe, expect, it } from "vitest";
import { fileOwners, forwardContent, forwardPlain, fwdFileRefs, fwdMsgOf, splitForwards } from "../src/chat/forward";
import type { Msg } from "../src/chat/channel/lib";

const file = (ref: string, name: string, path = `/w/${name}`) => ({ ref, name, path, size: 1, mime: "image/png", kind: "image" as const, mtime: 1 });

describe("a forward's files", () => {
  const content = `look<img src="internal:ir_web/kumo/files/room-a/r1" title="a.png"/><img src="internal:ir_web/kumo/files/agent-s/r2" title="b.png" path="ir:abcdefghij"/>`;
  const m: Msg = { n: 7, text: "look", files: [file("r1", "a.png"), file("r2", "b.png", "ir:abcdefghij")], author: { kind: "person", id: "kumo", name: "kumo" } };

  it("go with a message by ref and session, a linked one with its link", () => {
    expect([...fileOwners(content)]).toEqual([["r1", "room-a"], ["r2", "agent-s"]]);
    const f = fwdMsgOf(m, undefined, fileOwners(content));
    expect(f.text).toBe("look");
    expect(f.files).toEqual([
      { ref: "r1", name: "a.png", type: "img", of: "room-a" },
      { ref: "r2", name: "b.png", type: "img", of: "agent-s", link: "abcdefghij" },
    ]);
    expect(forwardContent([f])).toBe(`<message forward><message id="7"><author id="kumo" name="kumo"/>look<img ref="r1" of="room-a" title="a.png"/><img ref="r2" of="agent-s" title="b.png" link="abcdefghij"/></message></message>`);
  });

  it("are their names where no session is known (a preview)", () => {
    const f = fwdMsgOf(m);
    expect(f.text).toBe("look\n[a.png]\n[b.png]");
    expect(f.files).toBeUndefined();
  });

  it("are read from the forward as kept, not as words; one with no ref is its name", () => {
    const kept = `see <message forward><message id="7"><author id="kumo" name="kumo"/>look<img ref="n1" title="a.png"/>[gone.png]<message forward><message><author name="Ann"/><file ref="n2" title="x.zip"/></message></message></message></message>`;
    const w = splitForwards(kept);
    expect(w.words).toBe("see");
    const one = w.forwards[0]!.msgs[0]!;
    expect(one.text).toBe("look[gone.png]");
    expect(one.files).toEqual([{ ref: "n1", name: "a.png", type: "img" }]);
    expect(one.forwards[0]!.msgs[0]!.files).toEqual([{ ref: "n2", name: "x.zip", type: "file" }]);
    expect([...fwdFileRefs(w.forwards)]).toEqual(["n1", "n2"]);
    expect(forwardPlain(w.forwards[0]!)).toBe("kumo: look[gone.png]\n  [a.png]\n  Ann: [x.zip]");
  });

  it("of a forward inside a message forwarded again are that message's files: sent with its session", () => {
    const outer: Msg = { n: 9, text: `<message forward><message id="7"><author id="kumo" name="kumo"/>look<img ref="n1" title="a.png"/></message></message>`, files: [file("n1", "a.png")], author: { kind: "person", id: "kumo", name: "kumo" } };
    const f = fwdMsgOf(outer, undefined, new Map([["n1", "room-b"]]));
    expect(f.files).toBeUndefined();
    expect(f.forwards[0]!.msgs[0]!.files).toEqual([{ ref: "n1", name: "a.png", type: "img", of: "room-b" }]);
  });
});
