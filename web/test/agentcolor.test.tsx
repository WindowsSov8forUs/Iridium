// An agent's colour (kumo, 2026-12-08): its session's colour tag (colors.tsx), a highlighter's
// stroke over its name wherever a channel shows it (its card here), the six dots of a row's menu at
// the foot of its face's menu for one of the channel's people (a guest too), set as the sidebar
// sets a row's (pending.ts: drawn at once); a person none; a node's agent's as its node gave its
// state, set there (PATCH sessions/<node>/<session>), drawn at once.
import { Tooltip } from "@base-ui/react/tooltip";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test } from "vitest";
import type { App, Login, Me, Session, SessionState } from "../src/api/types.gen";
import type { AgentRow } from "../src/chat/channel/lib";
import { AgentCard, AgentFace } from "../src/chat/channel/members";
import { t } from "../src/i18n";
import { fromServer } from "../src/pending";
import { setCarried } from "../src/store";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const app = (id: string, more: Partial<App>): App => ({ id, name: id, online: true, usedToday: 0, ...more });
// This Iridium is "home" (Me.node): its agents "home/agent:<session>".
const APPS = [app("otae", { type: "iridium", name: "otae" }), app("home", { web: true })];
const ME: Me = { id: "home/o1", name: "kumo", app: "home", node: "home", login: "o1", local: true, public: false, admin: true, bash: true, usedToday: 0 };

const mio: AgentRow = { session: "s1", member: "home/agent:s1", agent: "claude", nick: "Mio", name: "Claude Opus", status: "idle", on: [] };
const kaede: AgentRow = { session: "k1", member: "otae/agent:k1", agent: "claude", nick: "Kaede", name: "Claude Opus", status: "idle", on: [], node: "otae" };
const row = (color?: Session["color"]): Session => ({ id: "s1", agent: "claude", cwd: "/w", status: "idle", updatedAt: 1, ...(color ? { color } : {}) }) as Session;

let client: QueryClient;
let sent: { url: string; method: string; body: string }[];
let fetched: typeof fetch;
const roots: ReturnType<typeof createRoot>[] = [];
beforeEach(() => {
  sent = [];
  fetched = globalThis.fetch;
  globalThis.fetch = (async (u: RequestInfo | URL, init?: RequestInit) => {
    sent.push({ url: String(u), method: init?.method ?? "GET", body: String(init?.body ?? "") });
    return init?.method === "PATCH" ? new Response(JSON.stringify({ ok: true }), { status: 200, headers: { "Content-Type": "application/json" } }) : new Response("{}", { status: 404 });
  }) as typeof fetch;
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  client.setQueryData(["apps"], { apps: APPS, logins: [] as Login[], invites: [] });
  // What its menu draws, there as it opens.
  client.setQueryData(["members", "c1"], { channel: "c1", joined: true, members: [{ member: "home/agent:s1", session: "s1", agent: "claude", nick: "Mio", on: [] }] });
  client.setQueryData(["members", "otae/c1"], { channel: "otae/c1", joined: true, members: [{ member: "otae/agent:k1", name: "Kaede", node: "otae", agent: "claude", on: [] }] });
  client.setQueryData(["agents"], []);
  client.setQueryData(["roles", 0], []);
  setCarried("list", fromServer([row("green")]));
});
afterEach(async () => {
  for (const r of roots.splice(0)) await act(async () => r.unmount());
  client.clear();
  globalThis.fetch = fetched;
  setCarried("list", fromServer([]));
  document.body.innerHTML = "";
});
async function draw(node: ReactNode, me: Me = ME): Promise<HTMLDivElement> {
  client.setQueryData(["me"], me);
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  roots.push(root);
  await act(async () =>
    root.render(
      <QueryClientProvider client={client}>
        <Tooltip.Provider>{node}</Tooltip.Provider>
      </QueryClientProvider>,
    ),
  );
  return host;
}
const settle = () => act(async () => new Promise((r) => setTimeout(r, 30)));
/** The stroke over name: its colour, "" none drawn. */
const stroke = (name: string) => {
  const m = [...document.querySelectorAll<HTMLElement>(".tag-mark")].find((x) => x.textContent === name);
  if (!m) return undefined;
  return m.hasAttribute("data-on") ? (/--tag-(\w+)/.exec(m.style.getPropertyValue("--mark"))?.[1] ?? "?") : "";
};
const menuOf = async (box: HTMLElement, nick: string) => {
  const face = box.querySelector<HTMLButtonElement>(`button[aria-label^='${nick}']`)!;
  await act(async () => face.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, clientX: 10, clientY: 10 })));
  await settle();
};
const dots = () => document.querySelector(`[role="group"][aria-label="${t("color.tags")}"]`);

describe("an agent's colour", () => {

  test("its face's menu ends with the six dots, its own checked; one pressed is its session's tag, drawn at once", async () => {
    const box = await draw(<AgentFace channel="c1" a={mio} call={() => {}} record={() => {}} may size={28} />);
    await menuOf(box, "Mio");
    const group = dots();
    expect(group).not.toBeNull();
    const keys = [...group!.querySelectorAll<HTMLElement>("[role='menuitem']")];
    expect(keys.length).toBe(6);
    expect(keys[3]!.getAttribute("aria-label")).toBe(t("color.off", { color: t("color.green") }));
    await act(async () => keys[4]!.click());
    await settle();
    const patch = sent.find((s) => s.method === "PATCH");
    expect(patch?.url).toContain("/v1/internal/sessions/s1");
    expect(JSON.parse(patch!.body)).toEqual({ color: "blue" });
    // The card drawn now: blue, before any list from the server has it.
    await draw(<AgentCard channel="c1" a={mio} may done={() => {}} />);
    expect(stroke("Mio")).toBe("blue");
  });

  test("a node's agent: its colour as its node gave its state; its dots set it there, drawn at once", async () => {
    setCarried("session:otae/k1", { id: "k1", agent: "claude", cwd: "/w", status: "idle", updatedAt: 1, color: "purple", asks: [], tasks: [], queue: [], end: 0, proc: 1, node: "otae" } as unknown as SessionState);
    await draw(<AgentCard channel="otae/c1" a={kaede} may done={() => {}} />);
    expect(stroke("otae/Kaede")).toBe("purple");
    const box = await draw(<AgentFace channel="otae/c1" a={kaede} call={() => {}} record={() => {}} may size={28} />);
    await menuOf(box, "otae/Kaede");
    const keys = [...dots()!.querySelectorAll<HTMLElement>("[role='menuitem']")];
    expect(keys[5]!.getAttribute("aria-label")).toBe(t("color.off", { color: t("color.purple") }));
    await act(async () => keys[1]!.click());
    await settle();
    const patch = sent.find((s) => s.method === "PATCH");
    expect(patch?.url).toContain("/v1/internal/sessions/otae%2Fk1");
    expect(JSON.parse(patch!.body)).toEqual({ color: "orange" });
    await draw(<AgentCard channel="otae/c1" a={kaede} may done={() => {}} />);
    expect(stroke("otae/Kaede")).toBe("orange");
  });

  test("a far: remote-driven session in this channel reads and updates its live session state", async () => {
    const farDriven: AgentRow = { session: "f1", member: "home/agent:f1", agent: "claude", nick: "Naimao", name: "Claude Opus", status: "idle", on: [] };
    client.setQueryData(["members", "c1"], { channel: "c1", joined: true, members: [{ member: "home/agent:f1", session: "f1", agent: "claude", nick: "Naimao", on: [] }] });
    setCarried("session:f1", { id: "f1", agent: "claude", cwd: "/w", status: "idle", updatedAt: 1, color: "orange", asks: [], tasks: [], queue: [], end: 0, proc: 1, node: "otae" } as unknown as SessionState);

    await draw(<AgentCard channel="c1" a={farDriven} may done={() => {}} />);
    expect(stroke("otae/Naimao")).toBe("orange");

    // Menu dots patch session:f1 and clear/update the brush immediately even without a list row.
    const box = await draw(<AgentFace channel="c1" a={farDriven} call={() => {}} record={() => {}} may size={28} />);
    await menuOf(box, "otae/Naimao");
    const keys = [...dots()!.querySelectorAll<HTMLElement>("[role='menuitem']")];
    expect(keys[1]!.getAttribute("aria-label")).toBe(t("color.off", { color: t("color.orange") }));
    await act(async () => keys[1]!.click());
    await settle();
    expect(stroke("otae/Naimao")).toBe("");
  });

  test("clearing a local session colour takes effect at once even while session:<id> still holds the old colour", async () => {
    setCarried("session:s1", { id: "s1", agent: "claude", cwd: "/w", status: "idle", updatedAt: 1, color: "green", asks: [], tasks: [], queue: [], end: 0, proc: 1 } as unknown as SessionState);
    const box = await draw(<AgentFace channel="c1" a={mio} call={() => {}} record={() => {}} may size={28} />);
    await menuOf(box, "Mio");
    const keys = [...dots()!.querySelectorAll<HTMLElement>("[role='menuitem']")];
    await act(async () => keys[3]!.click());
    await settle();
    await draw(<AgentCard channel="c1" a={mio} may done={() => {}} />);
    expect(stroke("Mio")).toBe("");
  });

  test("a far-channel agent running on a third node or this node still reads its colour from the channel host session", async () => {
    const onThird: AgentRow = { session: "h1", member: "otae/agent:h1", agent: "claude", nick: "Haru", name: "Claude Opus", status: "idle", on: [], node: "starfx" };
    const onSelf: AgentRow = { session: "s9", member: "otae/agent:s9", agent: "claude", nick: "Sora", name: "Claude Opus", status: "idle", on: [], node: "home" };
    setCarried("session:otae/h1", { id: "otae/h1", agent: "claude", cwd: "/w", status: "idle", updatedAt: 1, color: "green", asks: [], tasks: [], queue: [], end: 0, proc: 1, node: "starfx" } as unknown as SessionState);
    setCarried("session:otae/s9", { id: "otae/s9", agent: "claude", cwd: "/w", status: "idle", updatedAt: 1, color: "blue", asks: [], tasks: [], queue: [], end: 0, proc: 1, node: "home" } as unknown as SessionState);
    await draw(<AgentCard channel="otae/c1" a={onThird} may done={() => {}} />);
    expect(stroke("starfx/Haru")).toBe("green");
    await draw(<AgentCard channel="otae/c1" a={onSelf} may done={() => {}} />);
    expect(stroke("Sora")).toBe("blue");
  });
});
