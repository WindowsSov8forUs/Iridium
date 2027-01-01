// @vitest-environment happy-dom
// Going from one chat to another: the one gone to is drawn whole at once, each of several pressed
// one after another, and the page shown in the end is the last one pressed.
import { Tooltip } from "@base-ui/react/tooltip";
import { QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { flushSync } from "react-dom";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { knowMe, queryClient } from "../src/api/client";
import type { Session, SessionState } from "../src/api/types.gen";
import { ChatPage } from "../src/chat/chat";
import { ChannelCard } from "../src/chat/channel/channelcard";
import { channelLog } from "../src/chat/channel/log";
import { unlendWork } from "../src/chat/channel/workkey";
import { isWhole } from "../src/chats";
import { pageTurn } from "../src/motion";
import { Pane } from "../src/pane";
import type { Route } from "../src/route";
import { t } from "../src/i18n";
import { setCarried } from "../src/store";

let host: HTMLDivElement;
let root: Root;

const rowOf = (id: string, title: string, agentSession: string): Session =>
  ({
    id,
    title,
    agent: "claude",
    cwd: "/work",
    status: "running",
    hosted: true,
    live: true,
    updatedAt: 1000,
    channel: true,
    agents: [{ session: agentSession, agent: "claude", nick: `${title}-bot`, status: "running" }],
  }) as unknown as Session;

const stateOf = (id: string, title = id, channel = false): SessionState =>
  ({
    id,
    title,
    agent: "claude",
    cwd: "/work",
    status: "running",
    hosted: true,
    live: true,
    updatedAt: 1000,
    channel,
    asks: [],
    tasks: [],
    queue: [],
    end: 0,
    proc: 1,
  }) as unknown as SessionState;

beforeEach(() => {
  (globalThis as Record<string, unknown>).IS_REACT_ACT_ENVIRONMENT = true;
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  vi.stubGlobal(
    "fetch",
    vi.fn(async (u: RequestInfo | URL) => {
      const url = String(u);
      if (url.includes("/reads")) return new Response(JSON.stringify({ readers: [] }), { status: 200, headers: { "Content-Type": "application/json" } });
      return new Response(JSON.stringify({}), { status: 200, headers: { "Content-Type": "application/json" } });
    }),
  );
  queryClient.clear();
  queryClient.setQueryData(["me"], { id: "local/u1", name: "kumo", app: "", node: "local", public: false, usedToday: 0, bash: true, admin: true });
  queryClient.setQueryData(["agents"], []);
  queryClient.setQueryData(["apps"], { apps: [], logins: [] });
  queryClient.setQueryData(["workspaces"], []);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  unlendWork("sw-a");
  unlendWork("sw-b");
  setCarried("list", null);
  setCarried("session:sw-a", null);
  setCarried("session:sw-b", null);
  setCarried("session:ag-a", null);
  setCarried("session:ag-b", null);
  setCarried("reads:sw-a", null);
  setCarried("reads:sw-b", null);
  knowMe({ id: "", app: "", login: "" });
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

test("a chat gone to has its name and its agents at work in the first draw", () => {
  const rowA = rowOf("sw-a", "Alpha", "ag-a");
  const rowB = rowOf("sw-b", "Beta", "ag-b");
  setCarried("list", [rowA, rowB]);
  setCarried("session:sw-a", stateOf("sw-a", "Alpha", true));
  setCarried("session:sw-b", stateOf("sw-b", "Beta", true));
  setCarried("session:ag-a", stateOf("ag-a"));
  setCarried("session:ag-b", stateOf("ag-b"));
  setCarried("reads:sw-a", { readers: [] });
  setCarried("reads:sw-b", { readers: [] });
  queryClient.setQueryData(["members", "sw-a"], {
    channel: "sw-a",
    joined: true,
    me: "u1",
    members: [{ member: "agent:ag-a", session: "ag-a", agent: "claude", nick: "Alpha-bot" }],
  });
  queryClient.setQueryData(["members", "sw-b"], {
    channel: "sw-b",
    joined: true,
    me: "u1",
    members: [{ member: "agent:ag-b", session: "ag-b", agent: "claude", nick: "Beta-bot" }],
  });
  channelLog("sw-a").log.take({ data: [], start: 0, end: 0, more: false });
  channelLog("sw-b").log.take({ data: [], start: 0, end: 0, more: false });
  expect(isWhole("sw-a")).toBe(true);
  expect(isWhole("sw-b")).toBe(true);

  const renderChat = (id: string) =>
    act(() => {
      root.render(
        <QueryClientProvider client={queryClient}>
          <Tooltip.Provider>
            <ChatPage id={id} asked={false} kidsAt={false} />
          </Tooltip.Provider>
        </QueryClientProvider>,
      );
    });

  const workSelector = `header button[aria-label="${t("bar.label")} 1"]`;
  renderChat("sw-a");
  expect(host.querySelector("header h1")?.textContent).toBe("Alpha");
  expect(host.querySelector(workSelector)).toBeTruthy();

  renderChat("sw-b");
  expect(host.querySelector("header h1")?.textContent).toBe("Beta");
  expect(host.querySelector(workSelector)).toBeTruthy();
});

test("channel top-bar lamp and ChannelCard use live list status over stale session snapshot", () => {
  knowMe({ id: "local/u1", app: "", login: "u1" });
  const needsRow = {
    ...rowOf("sw-a", "Alpha", "ag-a"),
    status: "idle",
    needs: "confirm plan",
    needsFor: ["local/u1"],
    agents: [{ session: "ag-a", agent: "claude", nick: "Alpha-bot", status: "idle" }],
  } as unknown as Session;
  // Stale cached session:<id> snapshot without needs must not mask the live list row's amber lamp.
  const staleSession = { ...stateOf("sw-a", "Alpha", true), status: "idle" } as unknown as SessionState;
  setCarried("list", [needsRow]);
  setCarried("session:sw-a", staleSession);
  setCarried("reads:sw-a", { readers: [] });
  queryClient.setQueryData(["members", "sw-a"], {
    channel: "sw-a",
    joined: true,
    me: "u1",
    members: [{ member: "agent:ag-a", session: "ag-a", agent: "claude", nick: "Alpha-bot" }],
  });
  channelLog("sw-a").log.take({ data: [], start: 0, end: 0, more: false });

  act(() => {
    root.render(
      <QueryClientProvider client={queryClient}>
        <Tooltip.Provider>
          <ChatPage id="sw-a" asked={false} kidsAt={false} />
        </Tooltip.Provider>
      </QueryClientProvider>,
    );
  });
  expect(host.querySelector("header .lamp")?.getAttribute("data-s")).toBe("needs");

  // Clearing needs on the live list row clears the top-bar lamp; running member lights it green.
  const idleRow = { ...needsRow, needs: undefined, needsFor: undefined } as Session;
  act(() => setCarried("list", [idleRow]));
  expect(host.querySelector("header .lamp")).toBeNull();
  act(() => {
    setCarried("list", [{ ...idleRow, agents: [{ session: "ag-a", agent: "claude", nick: "Alpha-bot", status: "running" }] }]);
  });
  expect(host.querySelector("header .lamp")?.getAttribute("data-s")).toBe("running");

  // ChannelCard shares the same lamp/status path for targeted needs and pending confirmations.
  act(() => setCarried("list", [needsRow]));
  act(() => {
    root.render(
      <QueryClientProvider client={queryClient}>
        <Tooltip.Provider>
          <ChannelCard id="sw-a" agent="claude" asked={false} kidsAt={false} />
        </Tooltip.Provider>
      </QueryClientProvider>,
    );
  });
  expect(host.querySelector(".row-lamp")?.getAttribute("data-s")).toBe("needs");
  expect(host.textContent).not.toContain(t("status.idle"));

  act(() => setCarried("list", [idleRow]));
  act(() => {
    root.render(
      <QueryClientProvider client={queryClient}>
        <Tooltip.Provider>
          <ChannelCard id="sw-a" agent="claude" asked={true} kidsAt={false} />
        </Tooltip.Provider>
      </QueryClientProvider>,
    );
  });
  expect(host.querySelector(".row-lamp")?.getAttribute("data-s")).toBe("needs");
});

test("chats this page has, gone to and fro quickly: each drawn as it is pressed", () => {
  channelLog("sw-a").log.take({ data: [], start: 0, end: 0, more: false });
  channelLog("sw-b").log.take({ data: [], start: 0, end: 0, more: false });
  setCarried("session:sw-a", stateOf("sw-a", "Alpha", true));
  setCarried("session:sw-b", stateOf("sw-b", "Beta", true));

  // One that never draws: what waited for it would not come.
  const prevVt = Object.getOwnPropertyDescriptor(document, "startViewTransition");
  Object.defineProperty(document, "startViewTransition", { value: () => {}, configurable: true, writable: true });
  try {
    const turn = pageTurn(() => true);
    const drawn: string[] = [];
    turn({ name: "chat", id: "sw-a" }, { name: "chat", id: "sw-b" }, () => drawn.push("sw-b"));
    turn({ name: "chat", id: "sw-b" }, { name: "chat", id: "sw-a" }, () => drawn.push("sw-a"));
    turn({ name: "chat", id: "sw-a" }, { name: "chat", id: "sw-b" }, () => drawn.push("sw-b-2"));
    expect(drawn).toEqual(["sw-b", "sw-a", "sw-b-2"]);
  } finally {
    if (prevVt) Object.defineProperty(document, "startViewTransition", prevVt);
    else Reflect.deleteProperty(document, "startViewTransition");
  }
});

test("pages pressed one after another: the last one is shown; on a phone in the same draw", async () => {
  const at = (id: string): Route => ({ name: "chat", id });
  const draw = (under: Route, phone: boolean) =>
    root.render(
      <Pane under={under} phone={phone}>
        {(r) => <p>{r.name === "chat" ? r.id : ""}</p>}
      </Pane>,
    );
  await act(async () => draw(at("a"), false));
  (globalThis as Record<string, unknown>).IS_REACT_ACT_ENVIRONMENT = false;
  flushSync(() => draw(at("b"), false));
  flushSync(() => draw(at("c"), false));
  await vi.waitFor(() => expect(host.textContent).toBe("c"), { timeout: 10_000 });
  flushSync(() => draw(at("d"), true));
  expect(host.textContent).toBe("d");
  (globalThis as Record<string, unknown>).IS_REACT_ACT_ENVIRONMENT = true;
});
