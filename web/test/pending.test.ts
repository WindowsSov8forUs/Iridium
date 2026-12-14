// The list's changes made here (pending.ts; docs/前端设计规范.md "侧栏状态与变更"): drawn at once,
// kept over lists the stream brings till one has them, undone only when refused; a row being made
// stands in at once and gives way to the real one without a gap or a double.
import { beforeEach, describe, expect, test } from "vitest";
import { knowMe } from "../src/api/client";
import type { Session, Side } from "../src/api/types.gen";
import { change, clearChannelNeed, fromServer, fromServerSide, MAKING, making, reset } from "../src/pending";
import { lampOf, needForMe } from "../src/ui";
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

  test("the guild identifies a pending channel before the server chooses its scratch directory", async () => {
    bring([]);
    let finish!: (id: string) => void;
    const pending = making({ ...row(""), channel: true, workspace: 7, cwd: "" }, () => new Promise((resolve) => (finish = resolve)));
    const other = row("other", { channel: true, workspace: 8 });
    bring([other]);
    expect(list()).toHaveLength(2);
    bring([other, row("room", { channel: true, workspace: 7, cwd: "/home/me/Iridium" })]);
    expect(list().map((s) => s.id)).toEqual(["other", "room"]);
    finish("room");
    await pending;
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

  test("clearChannelNeed clears list and side optimistically and holds over stale side snapshots", async () => {
    const c1 = row("c1", { channel: true, needs: "confirm deploy", needsFor: ["n1/kumo"], needsNames: ["kumo"] });
    bring([c1]);
    const side0: Side = {
      needs: [{ id: "c1", title: "c1", agent: "claude", lamp: "waiting", asked: true, mine: true, needs: "confirm deploy", needsNames: ["kumo"], updatedAt: 1 }],
      done: [],
      running: [],
      favs: [{ id: "c1", title: "c1", agent: "claude", lamp: "waiting", needs: "confirm deploy", needsNames: ["kumo"], updatedAt: 1 }],
    };
    setCarried("side", fromServerSide(side0));

    let resolvePatch!: (v: Response) => void;
    const origFetch = globalThis.fetch;
    globalThis.fetch = (() => new Promise((r) => (resolvePatch = r))) as typeof fetch;
    try {
      const p = clearChannelNeed("c1");
      // Immediate 0ms optimistic update on both list and side before fetch settles.
      expect(list()[0]!.needs).toBe("");
      const sideNow = getCarried<Side>("side")!;
      expect(sideNow.needs).toHaveLength(0);
      expect(sideNow.favs[0]!.needs).toBeUndefined();
      expect(sideNow.favs[0]!.lamp).toBe("idle");

      // Stale server side snapshot arriving before settlement stays cleared.
      setCarried("side", fromServerSide(side0));
      expect(getCarried<Side>("side")!.needs).toHaveLength(0);

      resolvePatch(new Response(JSON.stringify({ id: "c1", kind: "channel", need: "" }), { status: 200, headers: { "content-type": "application/json" } }));
      await p;

      // Once both server list and side reflect the cleared need, change settles cleanly.
      bring([row("c1", { channel: true })]);
      setCarried("side", fromServerSide({ needs: [], done: [], running: [], favs: [{ id: "c1", title: "c1", agent: "claude", lamp: "idle", updatedAt: 1 }] }));
      expect(getCarried<Side>("side")!.needs).toHaveLength(0);
    } finally {
      globalThis.fetch = origFetch;
    }
  });

  test("lampOf and needForMe scope channel amber lamp to targeted viewers", () => {
    knowMe({ id: "n1/kumo", app: "n1", login: "kumo" });
    const scoped = { status: "idle" as const, channel: true, needs: "confirm", needsFor: ["n1/kumo", "n1/bob"] };
    expect(needForMe(scoped)).toBe(true);
    expect(lampOf(scoped)).toBe("waiting");
    expect(needForMe(scoped, "n1/otae")).toBe(false);
    expect(lampOf(scoped, "n1/otae")).toBe("idle");
    const unscoped = { status: "idle" as const, channel: true, needs: "legacy" };
    expect(needForMe(unscoped, "n1/otae")).toBe(true);
    expect(lampOf(unscoped, "n1/otae")).toBe("waiting");
  });

});
