// The groups and channels another Iridium (a node) shares, in this one's sidebar and pages
// (docs/node.md "目标"): read by Satori's guild.list and channel.list, the rows with _data.node
// kept (noderows.ts); a group of a node after this one's own, keyed by its ID here, never one of
// this one's numbers (tree.ts withNodes); nothing made, moved or archived there; a channel opened
// by its ID "<node>/<ID>", its members by guild.member.list, its file links read through the node.
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { api, knowMe, queryClient } from "../src/api/client";
import type { Session, Workspace } from "../src/api/types.gen";
import { readNodeRows, type NodeRows } from "../src/noderows";
import { newChannelThere } from "../src/create";
import { buildTree, flat, nodeGroupKey, withNodes } from "../src/tree";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const S = (id: string, workspace: number, more: Partial<Session> = {}): Session => ({ id, agent: "claude", cwd: "/w", status: "idle", hosted: true, live: false, updatedAt: 1, title: id, workspace, channel: true, ...more });
const ws: Workspace[] = [
  { id: 1, name: "proj", path: "/w" },
  { id: 9, name: "临时", path: "/home/u/Iridium", scratch: true },
];
const local = [S("a", 1), S("tmp", 9, { cwd: "/home/u/Iridium" }), S("loose", 0, { cwd: "/elsewhere" })];
// A node's: group 1 there (the number this one's proj has too), its channels "<node>/<ID>".
const BEE: NodeRows = {
  guilds: [{ id: 1, name: "theirs", path: "", node: "bee" }],
  channels: [S("bee/c1", 1, { cwd: "", node: "bee", updatedAt: 5 }), S("bee/c2", 1, { cwd: "", node: "bee", updatedAt: 9 }), S("bee/c3", 2, { cwd: "", node: "bee" })],
};

const json = (v: unknown) => new Response(JSON.stringify(v), { status: 200, headers: { "content-type": "application/json" } });

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  vi.useRealTimers();
  queryClient.clear();
  document.body.innerHTML = "";
});

describe("the tree", () => {
  test("a node's group after this one's own, before 临时 and 未归类; keyed by its node, apart from this one's group of the same number", () => {
    const tr = withNodes(buildTree(local, ws, "未归类", 0, new Map()), BEE.guilds, BEE.channels);
    expect(tr.top.map((w) => w.key)).toEqual(["w1", nodeGroupKey("bee", 1), "w9", "w0"]);
    const far = tr.top[1]!;
    expect(far).toMatchObject({ key: "wbee/1", id: 1, name: "theirs", node: "bee" });
    // Its channels, the latest first; one of a group not shared is not drawn.
    expect(far.rows.map((r) => (r.kind === "session" ? r.s.id : ""))).toEqual(["bee/c2", "bee/c1"]);
    expect(tr.top[0]!.rows.map((r) => (r.kind === "session" ? r.s.id : ""))).toEqual(["a"]);
    expect(flat(tr).map((s) => s.id)).toEqual(["a", "bee/c2", "bee/c1", "tmp", "loose"]);
    expect(tr.top).toEqual(tr.workspaces);
  });
});

// The one looking: kumo, a person of this Iridium ("home").
const K1 = { id: "home/k1", app: "home", login: "k1", node: "home" };

describe("reading them", () => {
  beforeEach(() => knowMe(K1));

  test("every page of guild.list and channel.list; the nodes' rows alone", async () => {
    const asked: string[] = [];
    vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
      const body = JSON.parse(String(init.body ?? "{}")) as { next?: string };
      asked.push(`${url} ${body.next ?? ""}`);
      if (url.endsWith("/guild.list")) return json({ data: [{ id: "1", name: "proj", _data: { id: 1, name: "proj", path: "/w" } }, { id: "bee/1", name: "theirs", _data: { id: 1, name: "theirs", path: "", node: "bee", offline: true } }] });
      if (!body.next) return json({ data: [{ id: "a", type: 0, _data: S("a", 1) }], next: "100" });
      return json({ data: [{ id: "bee/c1", type: 0, _data: S("bee/c1", 1, { node: "bee", cwd: "" }) }] });
    });
    const got = await readNodeRows();
    expect(got.guilds).toEqual([{ id: 1, name: "theirs", path: "", node: "bee", offline: true }]);
    expect(got.channels.map((c) => c.id)).toEqual(["bee/c1"]);
    expect(asked.sort()).toEqual(["/v1/channel.list ", "/v1/channel.list 100", "/v1/guild.list "]);
  });

});

describe("a node's channel", () => {
  beforeEach(() => knowMe(K1));

  test("its members by guild.member.list (_data.channel_id), each a person with its node; the apps and logins among its people as its node gives them", async () => {
    let body: unknown;
    const apps = [{ id: "qq", name: "QQ", type: "bot", member: "bee/qq/*", whole: true }];
    const logins = [{ app: "qq", id: "1", name: "ann_QQ", member: "bee/qq/1", node: "bee" }];
    vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
      if (url === "/v1/internal/channels/bee%2Fc1/members") return json({ channel: "bee/c1", joined: true, members: [], apps, logins });
      expect(url).toBe("/v1/guild.member.list");
      body = JSON.parse(String(init.body));
      return json({ data: [{ user: { id: "bee/agent:s1", name: "Mio", avatar: "/v1/internal/nodes/bee/avatar?src=x", _data: { node: "bee" } }, nick: "mio" }, { user: { id: "bee/ann", name: "Ann", _data: { node: "bee" } } }, { user: { id: "home/k1", name: "kumo" } }] });
    });
    const ms = await api.members("bee/c1");
    expect(body).toEqual({ _data: { channel_id: "bee/c1" } });
    expect(ms).toEqual({
      channel: "bee/c1",
      joined: true,
      me: "home/k1",
      members: [
        { member: "bee/agent:s1", name: "mio", avatar: "/v1/internal/nodes/bee/avatar?src=x", node: "bee" },
        { member: "bee/ann", name: "Ann", node: "bee" },
        { member: "home/k1", name: "kumo" },
      ],
      apps,
      logins,
    });
    // How far each has read is the node's: none asked here.
    expect(await api.reads("bee/c1")).toEqual({ channel: "bee/c1", end: 0, readers: [] });
  });

});

describe("made and moved there (docs/link.md \"对方 agent 的操作\")", () => {
  test("a channel made in its group: channel.create of bee/1, its id bee/…, its rows read again", async () => {
    knowMe({ id: "home/me", app: "home", login: "me" });
    const sent: { url: string; body?: unknown }[] = [];
    const was = globalThis.fetch;
    globalThis.fetch = (async (u: RequestInfo | URL, init?: RequestInit) => {
      const url = String(u);
      sent.push({ url, ...(init?.body ? { body: JSON.parse(String(init.body)) } : {}) });
      const out = url.endsWith("/channel.create") ? { id: "bee/c9", name: "", type: 0 } : { data: [] };
      return new Response(JSON.stringify(out), { headers: { "content-type": "application/json" } });
    }) as typeof fetch;
    try {
      expect(await newChannelThere("bee", 1)).toBe("bee/c9");
    } finally {
      globalThis.fetch = was;
    }
    expect(sent.find((x) => x.url.endsWith("/channel.create"))?.body).toEqual({ guild_id: "bee/1" });
    expect(sent.some((x) => x.url.endsWith("/channel.list"))).toBe(true);
  });

});
