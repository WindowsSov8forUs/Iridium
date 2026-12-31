// The groups and channels another Iridium (a node) shares, in this one's sidebar and pages
// (docs/node.md "目标"): read by Satori's guild.list and channel.list, the rows with _data.node
// kept (noderows.ts); a group of a node after this one's own, keyed by its ID here, never one of
// this one's numbers (tree.ts withNodes); nothing made, moved or archived there; a channel opened
// by its ID "<node>/<ID>", its members by guild.member.list, its file links read through the node.
import { notifyManager, QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { api, knowMe, queryClient } from "../src/api/client";
import { farAgentRow } from "../src/chat/channel/lib";
import { keepQuery } from "../src/data";
import type { App, Session, Workspace } from "../src/api/types.gen";
import { t } from "../src/i18n";
import { NodeGroupState } from "../src/nodebadge";
import { nodeRowsQ, readNodeRows, useNodeRows, type NodeRows } from "../src/noderows";
import { fromServer, fromServerNodeRows, patchSessions, reset as resetPending } from "../src/pending";
import { setCarried } from "../src/store";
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

const roots: ReturnType<typeof createRoot>[] = [];
afterEach(() => {
  for (const r of roots.splice(0)) act(() => r.unmount());
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  notifyManager.setScheduler((cb) => setTimeout(cb, 0));
  vi.useRealTimers();
  queryClient.clear();
  resetPending();
  setCarried("channels", undefined);
  setCarried("noderows", undefined);
  setCarried("list", undefined);
  localStorage.clear();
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
    vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
      const body = JSON.parse(String(init.body ?? "{}")) as { next?: string };
      if (url.endsWith("/guild.list")) return json({ data: [{ id: "1", name: "proj", _data: { id: 1, name: "proj", path: "/w" } }, { id: "bee/1", name: "theirs", _data: { id: 1, name: "theirs", path: "", node: "bee", offline: true } }] });
      if (!body.next) return json({ data: [{ id: "a", type: 0, _data: S("a", 1) }], next: "100" });
      return json({ data: [{ id: "bee/c1", type: 0, _data: S("bee/c1", 1, { node: "bee", cwd: "" }) }] });
    });
    const got = await readNodeRows();
    expect(got.guilds).toEqual([{ id: 1, name: "theirs", path: "", node: "bee", offline: true }]);
    expect(got.channels.map((c) => c.id)).toEqual(["bee/c1"]);
  });

});

describe("a node's channel", () => {
  beforeEach(() => knowMe(K1));

  test("its members by guild.member.list (_data.channel_id), each a person with its node; the apps and logins among its people as its node gives them", async () => {
    let body: unknown;
    const apps = [{ id: "bot:q1", name: "QQ", type: "bot", member: "bee/bot:q1/*" }];
    const logins = [
      { app: "qq", id: "1", name: "ann_QQ", member: "bee/qq/1", node: "bee" },
      { app: "bee", id: "ann", name: "Ann", member: "bee/ann", node: "bee" },
      { app: "home", id: "k1", name: "kumo", member: "home/k1" },
    ];
    vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
      if (url === "/v1/internal/channels/bee%2Fc1/members") return json({ channel: "bee/c1", joined: true, members: [{ member: "bee/agent:s1", node: "home" }, { member: "bee/agent:s2", shown: "Gemini Neon" }], apps, logins });
      expect(url).toBe("/v1/guild.member.list");
      body = JSON.parse(String(init.body));
      return json({ data: [{ user: { id: "bee/agent:s1", name: "Mio", avatar: "/v1/internal/nodes/bee/avatar?src=x", _data: { node: "bee" } }, nick: "mio" }, { user: { id: "bee/agent:s2", _data: { node: "bee", runs: "Gemini Neon High" } } }, { user: { id: "bee/ann", name: "Ann", _data: { node: "bee" } } }, { user: { id: "home/k1", name: "kumo" } }, { user: { id: "home/codex", name: "codex" } }, { user: { id: "home/agent:other", name: "Other" } }] });
    });
    const ms = await api.members("bee/c1");
    expect(body).toEqual({ _data: { channel_id: "bee/c1" } });
    expect(ms).toEqual({
      channel: "bee/c1",
      joined: true,
      me: "home/k1",
      members: [
        { member: "bee/agent:s1", name: "mio", nick: "mio", avatar: "/v1/internal/nodes/bee/avatar?src=x", node: "home" },
        { member: "bee/agent:s2", name: "Gemini Neon", node: "bee" },
        { member: "bee/ann", name: "Ann", node: "bee" },
        { member: "home/k1", name: "kumo" },
      ],
      apps,
      logins,
    });
    // One that has chosen no name is shown as its node shows it, called by its ID.
    expect(farAgentRow(ms.members[1]!, undefined, "bee")).toMatchObject({ member: "bee/agent:s2", nick: "Gemini Neon", call: "bee/agent:s2" });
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

describe("online node with offline snapshot", () => {
  const app = (id: string, online: boolean): App => ({ id, name: id, type: "iridium", online, usedToday: 0, linkGrant: { guilds: [1] } });

  function mountProbe() {
    function Probe() {
      const rows = useNodeRows();
      return <div data-off={rows.channels.some((c) => !!c.offline) ? "1" : "0"}>{rows.channels.map((c) => c.id).join(",")}</div>;
    }
    const box = document.createElement("div");
    document.body.append(box);
    const root = createRoot(box);
    roots.push(root);
    act(() =>
      root.render(
        <QueryClientProvider client={queryClient}>
          <Probe />
        </QueryClientProvider>,
      ),
    );
    return box;
  }

  /** Whether the one drawn is shown not connected. */
  const off = (box: HTMLElement) => box.firstElementChild?.getAttribute("data-off") === "1";
  /** Lets time go on till it is so. */
  const until = async (so: () => boolean) => {
    for (let i = 0; i < 1_000 && !so(); i++) await act(async () => void (await vi.advanceTimersToNextTimerAsync()));
    expect(so()).toBe(true);
  };

  test("the server says the rows changed while they are being read: read again after", async () => {
    vi.useFakeTimers();
    notifyManager.setScheduler((cb) => queueMicrotask(cb));
    knowMe(K1);
    queryClient.setQueryData(["me"], K1);
    queryClient.setQueryData(["apps"], { apps: [app("bee", true)], logins: [], invites: [] });
    keepQuery("noderows", {
      guilds: [{ id: 1, name: "theirs", path: "", node: "bee" }],
      channels: [S("bee/c1", 1, { cwd: "", node: "bee", offline: true })],
    });

    let asked = false;
    let releaseFirst!: () => void;
    const firstGate = new Promise<void>((resolve) => {
      releaseFirst = resolve;
    });
    vi.stubGlobal("fetch", async (url: string) => {
      if (url.endsWith("/guild.list")) return json({ data: [{ id: "bee/1", name: "theirs", _data: { id: 1, name: "theirs", path: "", node: "bee" } }] });
      if (url.endsWith("/channel.list")) {
        if (!asked) {
          asked = true;
          await firstGate;
          return json({ data: [{ id: "bee/c1", type: 0, _data: S("bee/c1", 1, { cwd: "", node: "bee", offline: true }) }] });
        }
        return json({ data: [{ id: "bee/c1", type: 0, _data: S("bee/c1", 1, { cwd: "", node: "bee" }) }] });
      }
      throw new Error(`unexpected fetch: ${url}`);
    });

    const box = mountProbe();
    await until(() => asked);
    act(() => setCarried("channels", 1));
    // The first reading's rows are from before the change.
    releaseFirst();
    await until(() => !off(box));
  });

  test("the server says the rows changed: read again", async () => {
    vi.useFakeTimers();
    notifyManager.setScheduler((cb) => queueMicrotask(cb));
    knowMe(K1);
    setCarried("channels", 1);
    queryClient.setQueryData(["me"], K1);
    queryClient.setQueryData(["apps"], { apps: [app("bee", true)], logins: [], invites: [] });
    queryClient.setQueryData(nodeRowsQ.queryKey, {
      guilds: [{ id: 1, name: "theirs", path: "", node: "bee" }],
      channels: [S("bee/c1", 1, { cwd: "", node: "bee", offline: true })],
    });

    vi.stubGlobal("fetch", async (url: string) => {
      if (url.endsWith("/guild.list")) return json({ data: [{ id: "bee/1", name: "theirs", _data: { id: 1, name: "theirs", path: "", node: "bee" } }] });
      if (url.endsWith("/channel.list")) return json({ data: [{ id: "bee/c1", type: 0, _data: S("bee/c1", 1, { cwd: "", node: "bee" }) }] });
      throw new Error(`unexpected fetch: ${url}`);
    });

    const box = mountProbe();
    expect(off(box)).toBe(true);
    act(() => setCarried("channels", 2));
    await until(() => !off(box));
  });

  test("a node's group: its rows of before it came back are being brought up to date, not disconnected", () => {
    const renderState = (node: { id: string; name: string; online: boolean }, syncing: boolean) => {
      const box = document.createElement("div");
      document.body.append(box);
      const root = createRoot(box);
      roots.push(root);
      act(() => root.render(<NodeGroupState node={node} syncing={syncing} />));
      return box;
    };

    const syncingBox = renderState({ id: "bee", name: "Bee", online: true }, true);
    expect(syncingBox.textContent).toBe(t("status.syncing"));

    const offlineBox = renderState({ id: "bee", name: "Bee", online: false }, true);
    expect(offlineBox.textContent).toBe(t("status.offline"));

    const readyBox = renderState({ id: "bee", name: "Bee", online: true }, false);
    expect(readyBox.textContent).toBe("");
  });

  test("one of its channels archived is gone at once, and back if the node refuses", async () => {
    knowMe(K1);
    queryClient.setQueryData(["me"], K1);
    queryClient.setQueryData(["apps"], { apps: [app("bee", true)], logins: [], invites: [] });
    setCarried("list", local);
    setCarried("noderows", fromServerNodeRows(BEE));

    let resolvePatch!: () => void;
    let rejectPatch!: (e: Error) => void;
    const told: unknown[] = [];
    vi.stubGlobal("fetch", async (url: string, init?: RequestInit) => {
      if (url.endsWith("/channel.update")) {
        told.push(JSON.parse(String(init?.body)));
        await new Promise<void>((res, rej) => {
          resolvePatch = res;
          rejectPatch = rej;
        });
        return json({});
      }
      throw new Error(`unexpected fetch: ${url}`);
    });

    function ListProbe() {
      const nr = useNodeRows();
      const tr = withNodes(buildTree(local, ws, "未归类", 0, new Map()), nr.guilds, nr.channels);
      const ids = tr.top.find((w) => w.key === nodeGroupKey("bee", 1))?.rows.map((r) => (r.kind === "session" ? r.s.id : "")) ?? [];
      return <div data-ids={ids.join(",")} />;
    }

    const box = document.createElement("div");
    document.body.append(box);
    const root = createRoot(box);
    roots.push(root);
    act(() => root.render(<QueryClientProvider client={queryClient}><ListProbe /></QueryClientProvider>));

    expect(box.firstElementChild?.getAttribute("data-ids")).toBe("bee/c2,bee/c1");

    // Archiving bee/c1 removes it from the sidebar synchronously before channel.update resolves.
    let pending!: Promise<unknown>;
    act(() => {
      pending = patchSessions("bee/c1", { archived: true });
    });
    expect(box.firstElementChild?.getAttribute("data-ids")).toBe("bee/c2");
    await act(async () => {
      await Promise.resolve();
    });
    expect(told).toEqual([{ channel_id: "bee/c1", _data: { archived: true } }]);

    // Unrelated local list updates must not drop the pending remote archive overlay.
    act(() => {
      setCarried("list", fromServer(local));
    });
    expect(box.firstElementChild?.getAttribute("data-ids")).toBe("bee/c2");

    // Once channel.update resolves and SSE delivers the updated noderows without bee/c1, it stays gone.
    resolvePatch();
    await act(async () => {
      await pending;
      setCarried("noderows", fromServerNodeRows({ guilds: BEE.guilds, channels: BEE.channels.filter((c) => c.id !== "bee/c1") }));
    });
    expect(box.firstElementChild?.getAttribute("data-ids")).toBe("bee/c2");

    // A rejected remote archive rolls back immediately.
    let failed!: Promise<unknown>;
    act(() => {
      failed = patchSessions("bee/c2", { archived: true });
    });
    expect(box.firstElementChild?.getAttribute("data-ids")).toBe("");
    await act(async () => {
      await Promise.resolve();
    });
    rejectPatch(new Error("forbidden"));
    await act(async () => {
      await failed.catch(() => {});
    });
    expect(box.firstElementChild?.getAttribute("data-ids")).toBe("bee/c2");
  });
});
