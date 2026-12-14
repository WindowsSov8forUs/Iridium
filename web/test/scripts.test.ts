// A channel's subscriptions and commands, what the page reads and writes of them (src/chat/channel/scripts.ts).
import { describe, expect, test } from "vitest";
import { blankTrigger, draftOf, fromOf, triggerOf, wakesFor } from "../src/chat/channel/scripts";

describe("a trigger in words", () => {
  test("as the editor holds it, and back: the kind's fields alone", () => {
    const d = draftOf({ message: { from: ["*"], words: ["a", "b"] } });
    expect(d).toMatchObject({ kind: "message", from: ["*"], words: "a b" });
    expect(triggerOf({ ...d, words: "a，b、c" })).toEqual({ message: { from: ["*"], words: ["a", "b", "c"] } });
    expect(triggerOf({ ...blankTrigger("message") })).toEqual({ message: {} });
    expect(triggerOf({ ...blankTrigger("command"), command: "/echo " })).toEqual({ command: "echo" });
    expect(triggerOf({ ...blankTrigger("cron"), cron: " 0  9 * * * " })).toEqual({ cron: "0 9 * * *" });
    expect(triggerOf({ ...draftOf({ event: ["join"] }), from: ["*"] })).toEqual({ event: ["join"] });
    expect(triggerOf(draftOf({ event: ["people"], text: " hi " }))).toEqual({ event: ["join"], text: "hi" });
  });

  test("wakesFor matches self, wildcard *, and peer-node wildcards", () => {
    const me = "nodeA/kumo";
    expect(wakesFor([], me)).toBe(false);
    expect(wakesFor(["*"], me)).toBe(true);
    expect(wakesFor(["*"], undefined)).toBe(true);
    expect(wakesFor(["nodeA/kumo"], me)).toBe(true);
    expect(wakesFor(["nodeA/other"], me)).toBe(false);
    expect(wakesFor(["nodeA/*"], me)).toBe(true);
    expect(wakesFor(["nodeB/*"], me)).toBe(false);
    expect(wakesFor(fromOf([{ message: { from: [me] } }]), me)).toBe(true);
    expect(wakesFor(fromOf([{ message: { from: [me], words: ["ping"] } }]), me)).toBe(false);
  });
});
