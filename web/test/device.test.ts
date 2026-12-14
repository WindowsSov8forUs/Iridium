// The device's own cache (docs/plan.md "本机缓存"): what a sweep lets go, what the worker keeps,
// and that the worker and the page have one database.
import { readFileSync } from "node:fs";
import { join } from "node:path";
import vm from "node:vm";
import { describe, expect, test, vi } from "vitest";
import type { Block, Session } from "../src/api/types.gen";
import { DB, DB_VERSION, DEFAULTS, IMAGES, plan, type Entry } from "../src/device/store";
import { KEY_DB } from "../src/devicekey";

const DAY = 86_400_000;
const MB = 1024 * 1024;
const now = 100 * DAY;
const e = (key: string, size: number, daysAgo: number, cat: Entry["cat"] = "image"): Entry => ({ key, cat, size, used: now - daysAgo * DAY });

describe("a sweep", () => {
  test("past the size, the least lately used first, till the rest is within it", () => {
    const es = [e("new", 60 * MB, 0), e("old", 60 * MB, 3), e("mid", 60 * MB, 1, "face"), e("chat", 30 * MB, 2, "chat")];
    // 210 MB over 200: the oldest alone.
    expect(plan(es, now, DEFAULTS)).toEqual(["old"]);
    // Within 100: old, chat, mid let go, new left.
    expect(plan(es, now, { ...DEFAULTS, capMB: 100 })).toEqual(["old", "chat", "mid"]);
    expect(plan(es, now, { ...DEFAULTS, capMB: 1000 })).toEqual([]);
  });
});

describe("a chat's copy", async () => {
  const { newestPage } = await import("../src/device/chats");
  const { ChannelLog } = await import("../src/chat/channel/log");
  const blk = (line: number, kind: Block["kind"], text?: string, sub = 0): Block => ({ at: `${line}.${sub}`, kind, text });

  test("keeps the newest page: back to 20 things said, from a line's first block", () => {
    const blocks: Block[] = [];
    for (let i = 0; i < 30; i++) blocks.push(blk(i * 2, "user", `q${i}`), blk(i * 2 + 1, "tool", undefined, 0), blk(i * 2 + 1, "assistant", `a${i}`, 1));
    const p = newestPage(blocks, 0, false);
    expect(p.blocks[0]!.at).toBe("40.0");
    expect(p.blocks.length).toBe(30);
    expect([p.start, p.end, p.more]).toEqual([40, 60, true]);
    // A short chat whole.
    const few = blocks.slice(0, 6);
    expect(newestPage(few, 0, false)).toEqual({ blocks: few, start: 0, end: 4, more: false });
  });

  test("the channel's copy: a message taken back since goes, a reaction since comes", async () => {
    const msg = (n: number, text: string, reactions?: { emoji: string; count: number; users: { id: string }[] }[]) => ({ id: String(n), content: text, user: { id: "u", name: "u" }, _data: { ...(reactions ? { reactions } : {}) } });
    const log = new ChannelLog("c", async () => ({ data: [], start: 0, end: 0, more: false }) as never);
    const { msgOf } = await import("../src/chat/channel/lib");
    log.restore([msgOf(msg(1, "a") as never)!, msgOf(msg(2, "b") as never)!, msgOf(msg(3, "c") as never)!], false);
    expect(log.msgs.map((m) => m.n)).toEqual([1, 2, 3]);
    log.take({ data: [msg(1, "a"), msg(3, "c"), msg(4, "d")], start: 1, end: 4, more: false } as never);
    expect(log.msgs.map((m) => m.n)).toEqual([1, 3, 4]);
    expect(log.restored).toBe(false);
    expect(log.late).toBe(1);
  });

});

// The device's key had the cache's database too (2026-12-03..08): whichever page made "ir-device"
// first had its stores alone, and where the web app had run the login page kept no key: every
// login there unbound, the desktop app's gone at each restart. Each has its own now.
test("the device's key is kept apart from the cache", () => {
  const gate = readFileSync(join(__dirname, "../../internal/webapp/web/gate.js"), "utf8");
  const key = readFileSync(join(__dirname, "../src/devicekey.ts"), "utf8");
  expect(gate.match(/const KEY_DB = '([^']+)'/)?.[1]).toBe(KEY_DB);
  expect(KEY_DB).not.toBe(DB);
  expect(DB_VERSION).toBeGreaterThan(1); // the cache's stores made where only the key's were
  // "ir-device" opened by the key's code only without a version (the old key read): never made there.
  for (const src of [gate, key]) expect(src).not.toMatch(/indexedDB\.open\(["']ir-device["'],/);
});

describe("linked channels and unload", async () => {
  const { shouldUnload } = await import("../src/device/chats");
  const ses = (id: string, over: Partial<Session> = {}): Session =>
    ({ id, agent: "claude", cwd: "/a", status: "idle", hosted: true, live: false, updatedAt: 1, channel: true, ...over }) as Session;

  test("linked node channels are not dropped by local list updates unless their node is online and dropped or archived them", () => {
    const live = new Map([["local-ok", ses("local-ok")], ["local-arch", ses("local-arch", { archived: true })]]);
    expect(shouldUnload("local-ok", live)).toBe(false);
    expect(shouldUnload("local-arch", live)).toBe(true);
    expect(shouldUnload("local-gone", live)).toBe(true);

    // Before noderows is read, or while the node is offline, keep linked channels.
    expect(shouldUnload("otae/ch1", live)).toBe(false);
    expect(
      shouldUnload("otae/ch1", live, {
        read: true,
        onlineNodes: new Set(),
        channels: new Map(),
      }),
    ).toBe(false);

    // Online node: active channel stays, archived or removed channel unloads.
    const farChannels = new Map([
      ["otae/ch1", ses("otae/ch1", { node: "otae" })],
      ["otae/arch", ses("otae/arch", { node: "otae", archived: true })],
    ]);
    const online = { read: true, onlineNodes: new Set(["otae"]), channels: farChannels };
    expect(shouldUnload("otae/ch1", live, online)).toBe(false);
    expect(shouldUnload("otae/arch", live, online)).toBe(true);
    expect(shouldUnload("otae/deleted", live, online)).toBe(true);
  });
});

describe("service worker picture cache (sw.js)", () => {
  function bootWorker(opts: { onFetch: (url: string) => Response | Promise<Response>; renewOk?: boolean }) {
    const listeners = new Map<string, (e: any) => void>();
    const stored = new Map<string, Response>();
    let deletedCaches = 0;
    let clearedStores = 0;
    const entriesPut: { key: string; cat: string; size: number }[] = [];

    const cacheBox = {
      match: async (k: string) => stored.get(k)?.clone(),
      put: async (k: string, r: Response) => void stored.set(k, r),
    };
    const fakeIDB = {
      open: () => {
        const req: any = {};
        queueMicrotask(() => {
          req.result = {
            objectStoreNames: { contains: () => true },
            transaction: () => {
              const tx: any = {
                objectStore: () => ({
                  put: (v: any) => entriesPut.push(v),
                  get: () => {
                    const g: any = {};
                    queueMicrotask(() => g.onsuccess?.());
                    return g;
                  },
                  clear: () => clearedStores++,
                }),
              };
              queueMicrotask(() => tx.oncomplete?.());
              return tx;
            },
          };
          req.onsuccess?.();
        });
        return req;
      },
    };
    const ctx: any = {
      URL,
      Response,
      MessageChannel,
      setTimeout,
      clearTimeout,
      location: { origin: "https://ir.example" },
      indexedDB: fakeIDB,
      caches: {
        open: async (name: string) => (name === IMAGES ? cacheBox : null),
        delete: async () => (deletedCaches++, stored.clear(), true),
      },
      self: {
        skipWaiting: () => {},
        clients: {
          claim: async () => {},
          matchAll: async () =>
            opts.renewOk === undefined
              ? []
              : [
                  {
                    postMessage: (msg: any, ports: MessagePort[]) => {
                      if (msg?.type === "renew" && ports?.[0]) ports[0].postMessage({ ok: opts.renewOk });
                    },
                  },
                ],
        },
        addEventListener: (type: string, fn: (e: any) => void) => listeners.set(type, fn),
      },
      fetch: async (r: { url: string }) => opts.onFetch(r.url),
    };
    ctx.self.self = ctx.self;
    vm.runInNewContext(readFileSync(join(__dirname, "../public/sw.js"), "utf8"), ctx);
    return { ctx, listeners, stored, entriesPut, stats: () => ({ deletedCaches, clearedStores }) };
  }

  test("caches linked node faces, guild faces, and inline image files (GIFs), while skipping non-image downloads", async () => {
    const w = bootWorker({
      onFetch: (url) => {
        const mime = url.includes("doc") ? "application/pdf" : "image/gif";
        const res = new Response("GIF89a", { status: 200, headers: { "content-type": mime, "cache-control": "private, max-age=31536000, immutable" } });
        Object.defineProperty(res, "type", { value: "basic" });
        return res;
      },
    });
    expect(w.ctx.category("/v1/internal/nodes/otae/avatar", "?src=%2F_ir%2Favatar%2Fkumo&v=abc")).toBe("face");
    expect(w.ctx.category("/v1/internal/guilds/115/avatar", "?v=abc")).toBe("face");
    expect(w.ctx.category("/v1/internal/agents/claude/avatar", "?model=opus&v=abc")).toBe("face");
    expect(w.ctx.category("/v1/internal/sessions/otae%2Fch1/files/otae%2Fr1", "?v=123")).toBe("file-image");
    expect(w.ctx.category("/v1/internal/sessions/s1/files/r1", "?download&v=123")).toBeNull();
    expect(w.ctx.category("/v1/internal/sessions/s1/files/r1", "?preview=html")).toBeNull();

    const ask = async (path: string) => {
      let out: Promise<Response> | undefined;
      const waits: Promise<unknown>[] = [];
      w.listeners.get("fetch")!({
        request: { method: "GET", url: `https://ir.example${path}`, headers: new Headers() },
        respondWith: (p: Promise<Response>) => (out = p),
        waitUntil: (p: Promise<unknown>) => waits.push(p),
      });
      const res = await out;
      await Promise.all(waits);
      return res;
    };

    await ask("/v1/internal/sessions/otae%2Fch1/files/otae%2Fmeme?v=123");
    await ask("/v1/internal/sessions/s1/files/doc?v=123");
    expect([...w.stored.keys()]).toEqual(["/v1/internal/sessions/otae%2Fch1/files/otae%2Fmeme?v=123"]);
    expect(w.entriesPut[0]?.cat).toBe("image");
  });

  test("a transient 401 from an expired short-lived cookie renews and retries without wiping the cache", async () => {
    let authed = false;
    const w = bootWorker({
      renewOk: true,
      onFetch: () => {
        if (!authed) {
          authed = true;
          return new Response("unauthenticated", { status: 401 });
        }
        const res = new Response("PNG", { status: 200, headers: { "content-type": "image/png" } });
        Object.defineProperty(res, "type", { value: "basic" });
        return res;
      },
    });
    w.stored.set("/v1/internal/face?v=kept", new Response("KEPT"));

    let out!: Promise<Response>;
    const waits: Promise<unknown>[] = [];
    w.listeners.get("fetch")!({
      request: { method: "GET", url: "https://ir.example/v1/internal/nodes/otae/avatar?src=%2Fv1%2Finternal%2Fface", headers: new Headers() },
      respondWith: (p: Promise<Response>) => (out = p),
      waitUntil: (p: Promise<unknown>) => waits.push(p),
    });
    const res = await out;
    await Promise.all(waits);

    expect(res.status).toBe(200);
    expect(w.stats()).toEqual({ deletedCaches: 0, clearedStores: 0 });
    expect(w.stored.has("/v1/internal/face?v=kept")).toBe(true);
    expect(w.stored.has("/v1/internal/nodes/otae/avatar?src=%2Fv1%2Finternal%2Fface")).toBe(true);

    // Explicit logout {type: "clear"} still wipes everything.
    const clearWaits: Promise<unknown>[] = [];
    w.listeners.get("message")!({ data: { type: "clear" }, waitUntil: (p: Promise<unknown>) => clearWaits.push(p) });
    await Promise.all(clearWaits);
    expect(w.stats().deletedCaches).toBe(1);
    expect(w.stored.size).toBe(0);
  });
});

describe("first-screen sidebar snapshot (device/first.ts)", async () => {
  const { SAVE_DELAY, flushFirst, restore } = await import("../src/device/first");
  const { getCarried, setCarried } = await import("../src/store");

  test("persists within 2s budget, trims huge preview lines without mutating memory, and keeps faces on quota overflow", () => {
    expect(SAVE_DELAY).toBe(2_000);
    localStorage.clear();
    const huge = "x".repeat(2_000);
    const liveList = [{ id: "s1", last: { role: "assistant", text: huge } }];
    setCarried("faces", { s1: "v1234567890ab" });
    setCarried("guilds", { guilds: [{ id: 1, name: "G", path: "/g" }] });
    setCarried("list", liveList);

    flushFirst();
    expect(liveList[0]!.last.text.length).toBe(2_000);
    const saved = JSON.parse(localStorage.getItem("ir-first")!) as { faces: Record<string, string>; list: { last: { text: string } }[] };
    expect(saved.faces.s1).toBe("v1234567890ab");
    expect(saved.list[0]!.last.text.length).toBe(200);

    // Simulate localStorage quota overflow when list is included: faces and guilds still persist.
    const origSet = localStorage.setItem.bind(localStorage);
    let calls = 0;
    const spy = vi.spyOn(localStorage, "setItem").mockImplementation((k: string, v: string) => {
      calls++;
      if (k === "ir-first" && v.includes('"list"')) throw new DOMException("quota", "QuotaExceededError");
      origSet(k, v);
    });
    try {
      setCarried("faces", { s1: "v999999999999" });
      flushFirst();
      expect(calls).toBeGreaterThanOrEqual(2);
      const fallback = JSON.parse(localStorage.getItem("ir-first")!) as Record<string, unknown>;
      expect(fallback.faces).toEqual({ s1: "v999999999999" });
      expect(fallback.guilds).toBeDefined();
      expect(fallback.list).toBeUndefined();

      setCarried("faces", undefined);
      restore();
      expect(getCarried("faces")).toEqual({ s1: "v999999999999" });
    } finally {
      spy.mockRestore();
      localStorage.clear();
      setCarried("faces", undefined);
      setCarried("guilds", undefined);
      setCarried("list", undefined);
    }
  });
});
