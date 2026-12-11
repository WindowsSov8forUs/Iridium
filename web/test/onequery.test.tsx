// One path per thing asked and per thing drawn: what is asked ahead is asked under the key its
// readers read (a popover whole as it opens, docs/前端设计规范.md "弹窗、页面打开时就是完整的"), and a
// channel's agent is one row wherever it is listed (lib.ts agentRow), its light the same.
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { api, queryClient } from "../src/api/client";
import type { ChannelMember, Profile, Role, Session, SessionState } from "../src/api/types.gen";
import { cardAhead, cardQ, prefetchEdit } from "../src/chat/channel/gate";
import { agentRow } from "../src/chat/channel/lib";
import { useRoles } from "../src/roles";

// This Iridium's node (Me.node).

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const LOCAL_ME = { id: "home/o1", name: "kumo", app: "home", node: "home", login: "o1", local: true, public: false, usedToday: 0 };
const roles: Role[] = [{ id: "r1", name: "Tester", agent: "claude" }];

beforeEach(() => {
  queryClient.clear();
  queryClient.setQueryData(["me"], LOCAL_ME);
});
afterEach(() => {
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});

const flush = () => act(async () => void (await new Promise((r) => setTimeout(r, 0))));

test("编辑资料 asked ahead fills the roles under the key its role menu reads", async () => {
  const asked = vi.spyOn(api, "roles").mockResolvedValue(roles);
  vi.spyOn(api, "memberCard").mockResolvedValue({ name: "a" } as Profile);
  vi.spyOn(api, "memory").mockResolvedValue([]);
  vi.spyOn(api, "personas").mockResolvedValue([]);
  prefetchEdit(queryClient, "c1", "s1", true);
  await flush();
  expect(asked).toHaveBeenCalledTimes(1);

  const drawn: string[][] = [];
  function Menu() {
    const r = useRoles();
    drawn.push(r.map((x) => x.name));
    return null;
  }
  const root = createRoot(document.createElement("div"));
  act(() => root.render(<QueryClientProvider client={queryClient}><Menu /></QueryClientProvider>));
  await flush();
  // Whole on its first draw, and not asked again.
  expect(drawn[0]).toEqual(["Tester"]);
  expect(asked).toHaveBeenCalledTimes(1);
  act(() => root.unmount());
});

test("a card is one query: a node's member's is neither read nor asked ahead here", async () => {
  const asked = vi.spyOn(api, "memberCard").mockResolvedValue({ name: "x" } as Profile);
  // "far/…" is another node's, by its ID alone.
  expect(cardQ("far/alice").enabled).toBe(false);
  expect(cardQ("far/agent:k1").enabled).toBe(false);
  expect(cardQ("home/agent:s1").enabled).toBe(true);
  cardAhead(queryClient, "far/alice");
  cardAhead(queryClient, "far/agent:k1");
  cardAhead(queryClient, "home/agent:s1");
  await flush();
  expect(asked.mock.calls.map((c) => c[0])).toEqual(["home/agent:s1"]);
  expect(queryClient.getQueryData(cardQ("home/agent:s1").queryKey)).toEqual({ name: "x" });
});

test("an agent elsewhere that waits there has one light, the page's and the members' list's", () => {
  const m: ChannelMember = { member: "home/agent:s1", session: "s1", agent: "claude", nick: "a", status: "elsewhere" };
  const live = { id: "s1", agent: "claude", status: "elsewhere", needs: "permission" } as unknown as SessionState;
  const row = { id: "s1", agent: "claude", status: "elsewhere", needs: "permission" } as unknown as Session;
  // The page's header: seeded from the members, its live state; the members' list: the member row.
  const page = agentRow("s1", m, live, row, { agent: "claude", nick: "a" });
  const list = agentRow("s1", m, live, row);
  expect(page).toEqual(list);
  expect(list.status).toBe("waiting");
  // No carried state yet: the list row says it, not the member's bare status.
  expect(agentRow("s1", m, undefined, row).status).toBe("waiting");
  // Neither known: the member's.
  expect(agentRow("s1", m).status).toBe("elsewhere");
});

test("both views build an agent's row through agentRow", () => {
  const dir = join(import.meta.dirname, "../src/chat/channel");
  for (const f of ["page.tsx", "top.tsx"]) {
    const src = readFileSync(join(dir, f), "utf8");
    expect(src).toMatch(/\bagentRow\(/);
    expect(src).not.toMatch(/status: of \? lampOf|status: m\.status \?\?/);
  }
});
