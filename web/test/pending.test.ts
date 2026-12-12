// The list's changes made here (pending.ts; docs/前端设计规范.md "侧栏状态与变更"): drawn at once,
// kept over lists the stream brings till one has them, undone only when refused; a row being made
// stands in at once and gives way to the real one without a gap or a double.
import { beforeEach, describe, expect, test } from "vitest";
import type { Session } from "../src/api/types.gen";
import { change, fromServer, MAKING, making, reset } from "../src/pending";
import { getCarried, onCarried, setCarried, sharedRows } from "../src/store";

const row = (id: string, more: Partial<Session> = {}): Session => ({ id, agent: "claude", cwd: "/w", status: "idle", hosted: false, live: false, updatedAt: 1, role: "", ...more }) as Session;
const list = () => getCarried<Session[]>("list") ?? [];
/** What the stream does with a list it brings (stream.ts). */
const bring = (l: Session[]) => setCarried("list", fromServer(sharedRows(l)));
const later = () => new Promise((r) => setTimeout(r, 0));

/** Every list drawn while f runs. */
async function drawn(f: () => Promise<void>): Promise<Session[][]> {
  const out: Session[][] = [];
  const stop = onCarried((k) => k === "list" && out.push(list()));
  await f();
  stop();
  return out;
}

beforeEach(() => {
  reset();
  setCarried("list", null);
});

test("a member change replaces its channel's row and keeps the other rows even if they moved", () => {
  const channel = (id: string, nick: string) => row(id, { channel: true, agents: [{ session: "agent", nick }] });
  bring([channel("a", "one"), channel("b", "two")]);
  const [a, b] = list();
  bring([channel("b", "new"), channel("a", "one")]);
  expect(list()[0]).not.toBe(b);
  expect(list()[0]!.agents![0]!.nick).toBe("new");
  expect(list()[1]).toBe(a);
});

describe("pending", () => {
  test("refused: drawn back as it was, the error thrown on", async () => {
    bring([row("a", { name: "old" })]);
    await expect(change("a", { name: "new" }, () => Promise.reject(new Error("no")))).rejects.toThrow("no");
    expect(list()[0]!.name).toBe("old");
    // and lists after it are the server's
    bring([row("a", { name: "old" })]);
    expect(list()[0]!.name).toBe("old");
  });

  // kumo, 2026-11-26: the "+" pressed, nothing for a second or more.
  test("made: its row at once, under its id once made, one row when the list has it", async () => {
    bring([row("a", { updatedAt: 1 })]);
    let made!: (id: string) => void;
    const seen = await drawn(async () => {
      const p = making({ agent: "" as Session["agent"], cwd: "/w", status: "idle", hosted: false, live: false, updatedAt: 5 } as Omit<Session, "id">, () => new Promise((r) => (made = r)));
      await later();
      expect(list()[0]!.id.startsWith(MAKING)).toBe(true);
      made("n1");
      expect(await p).toBe("n1");
      bring([row("a", { updatedAt: 1 })]); // before the server listed it
      bring([row("n1", { updatedAt: 5 }), row("a", { updatedAt: 1 })]);
    });
    // Never gone between its stand-in and itself, never twice.
    for (const l of seen) expect(l.filter((s) => s.id === "n1" || s.id.startsWith(MAKING))).toHaveLength(1);
    expect(list().map((s) => s.id)).toEqual(["n1", "a"]);
  });

});
