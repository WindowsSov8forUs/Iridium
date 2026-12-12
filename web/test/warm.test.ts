// Chats warmed ahead (src/warm.ts, src/chats.ts warmTo): which are picked, and how they are fetched.
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import type { Session } from "../src/api/types.gen";
import { api, knowMe } from "../src/api/client";
import { chatOf, peekChat, stateAhead, warmed, warmTo } from "../src/chats";
import { getCarried, setCarried } from "../src/store";
import { buildTree } from "../src/tree";
import { PER_WORKSPACE, pick, warmUp } from "../src/warm";

const NOW = 10_000_000;
const ses = (id: string, over: Partial<Session> = {}): Session => ({ id, agent: "claude", cwd: "/a", status: "idle", hosted: true, live: false, workspace: 1, updatedAt: NOW, channel: !over.subagent, ...over });
const wss = [
  { id: 1, name: "A", path: "/a" },
  { id: 2, name: "B", path: "/b" },
] as never;
const tree = (all: Session[]) => buildTree(all, wss, "none", NOW);

const A10 = Array.from({ length: 10 }, (_, i) => `a${i}`);

describe("pick", () => {
  test("ten a workspace, the latest first; the last workspace first, then the others by their latest", () => {
    const a = Array.from({ length: 13 }, (_, i) => ses(`a${i}`, { updatedAt: NOW - i }));
    const b = Array.from({ length: 3 }, (_, i) => ses(`b${i}`, { cwd: "/b", workspace: 2, updatedAt: NOW + 100 - i }));
    const all = [...a, ...b];
    const visible = new Set(all.map((s) => s.id));
    expect([...pick(all, tree(all), null, 1, visible, NOW).keys()]).toEqual([...A10, "b0", "b1", "b2"]);
    expect([...pick(all, tree(all), null, null, visible, NOW).keys()]).toEqual(["b0", "b1", "b2", ...A10]);
    expect(PER_WORKSPACE).toBe(10);
  });
});

describe("warmTo", () => {
  let asked: string[] = [];
  beforeEach(() => {
    asked = [];
    knowMe({ id: "home/u1", app: "home", login: "u1" });
    // message.list as "<url> <channel> [<direction> <next>]".
    vi.stubGlobal("fetch", async (url: string, init: RequestInit = {}) => {
      const b = typeof init.body === "string" ? JSON.parse(init.body) : undefined;
      asked.push(b ? [url, b.channel_id, b.direction, b.next].filter(Boolean).join(" ") : url);
      const page = { data: [], _data: { start: 10, end: 20, more: true } };
      // A first screen: its state and its record's newest page.
      const first = /\/sessions\/([^/]+)\/first/.exec(url);
      return new Response(JSON.stringify(first ? { session: { id: first[1], status: "idle" }, page } : page), { headers: { "content-type": "application/json" } });
    });
  });
  afterEach(() => {
    warmTo(new Map());
    vi.unstubAllGlobals();
    for (const id of ["w1", "w2", "v1", "v2"]) setCarried(`session:${id}`, null);
  });

  test("turns that finish in a hidden tab refresh visible chats only when the tab returns", async () => {
    const list = [ses("folded"), ses("background")];
    const turns = new Map(list.map((s) => [s.id, "running"]));
    const visible = new Set(["background"]);
    const hidden = vi.spyOn(document, "hidden", "get").mockReturnValue(true);
    const stop = warmUp(list, tree(list), null, visible, turns);
    try {
      expect(peekChat("background")).toBeUndefined();
      hidden.mockReturnValue(false);
      document.dispatchEvent(new Event("visibilitychange"));
      await peekChat("background")?.coming;
      expect(asked.filter((url) => url.endsWith("/first"))).toEqual(["/v1/internal/sessions/background/first"]);
    } finally {
      stop();
      hidden.mockRestore();
      setCarried("session:background", null);
    }
  });

  test("folding a linked group stops queued chats and the member lookups that follow a pending reply", async () => {
    const id = "node/channel";
    const members = vi.spyOn(api, "members").mockResolvedValue({ channel: id, members: [{ member: "node/agent:a" }], joined: true, apps: [], logins: [] });
    try {
      warmTo(new Map([[id, 1], ["node/next", 1]]));
      const pending = peekChat(id)?.coming;
      expect(members).toHaveBeenCalledWith(id);
      const stop = warmUp([], tree([]), null, new Set(), new Map());
      stop();
      await pending;
      expect(warmed()).toEqual([]);
      expect(members).toHaveBeenCalledTimes(1);
      expect(asked).toEqual(["/v1/message.list node/channel"]);
    } finally {
      members.mockRestore();
    }
  });

  test("a state the stream brought meanwhile is not put over; one asked for again only as it is not there", async () => {
    let answer: () => void = () => {};
    vi.stubGlobal("fetch", (url: string) => {
      asked.push(url);
      return new Promise<Response>((r) => (answer = () => r(new Response(JSON.stringify({ id: "z", status: "idle" }), { headers: { "content-type": "application/json" } }))));
    });
    const asking = stateAhead("z");
    expect(stateAhead("z")).toBe(asking);
    setCarried("session:z", { id: "z", status: "running" });
    answer();
    expect(await asking).toBe(true);
    expect(getCarried<{ status: string }>("session:z")?.status).toBe("running");
    setCarried("session:z", null);
    const again = stateAhead("z");
    answer();
    expect(await again).toBe(true);
    expect(getCarried<{ status: string }>("session:z")?.status).toBe("idle");
    expect(asked).toEqual(["/v1/internal/sessions/z", "/v1/internal/sessions/z"]);
    setCarried("session:z", null);
  });
  test("one not wanted goes; one visited is kept, and asks for the page before as you scroll", async () => {
    warmTo(new Map([["v1", 1], ["v2", 1]]));
    // Its first screen in: a fixed wait was too short on a loaded box (the device code loads
    // first, 200ms and more there).
    await vi.waitFor(() => expect(peekChat("v1")?.log.loaded).toBe(true), { timeout: 3000 });
    const it = peekChat("v1");
    expect(chatOf("v1")).toBe(it);
    warmTo(new Map([["v1", 1]]));
    expect(warmed()).toEqual([]);
    expect(peekChat("v2")).toBeUndefined();
    expect(peekChat("v1")).toBe(it);
    await it!.log.older();
    expect(asked.at(-1)).toBe("/v1/internal/block.list v1 before 10");
  });
});
