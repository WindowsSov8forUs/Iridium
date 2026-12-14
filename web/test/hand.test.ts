// The empty channel's hand (src/chat/channel/hand.tsx handOf; docs/前端设计规范.md "空频道"): the
// roles, the one this person used last first, then a card for each kind detected; at most eight; fewer
// than three, a kind again with another of its models.
import { expect, test } from "vitest";
import type { Agent, AgentChoices, Role, Session } from "../src/api/types.gen";
import { agentModelCards, fanOf, handOf, kindsUsed, serverRoleCards, wheelArc } from "../src/chat/channel/hand";

const role = (id: string, agent: Agent, used?: number, model?: string): Role => ({ id, name: id, agent, used, model });
const name = (k: Agent) => k;
const keys = (cards: { key: string }[]) => cards.map((c) => c.key);

test("fewer than three: a kind again with another model, the ones used first", () => {
  const claude: AgentChoices = {
    efforts: [],
    models: [{ value: "opus", name: "Opus", default: true }, { value: "sonnet", name: "Sonnet" }, { value: "haiku", name: "Haiku" }],
    ran: "opus",
    picked: { haiku: "low" },
  };
  const codex: AgentChoices = { efforts: [], models: [{ value: "gpt", name: "GPT", default: true }, { value: "mini", name: "Mini" }] };
  const asked = (k: Agent) => (k === "claude" ? claude : k === "codex" ? codex : undefined);
  const one = handOf([], ["claude"], asked, name);
  expect(keys(one)).toEqual(["kind:claude", "kind:claude:haiku", "kind:claude:sonnet"]);
  expect(one[1]!.body).toEqual({ agent: "claude", model: "haiku" });
  expect(one[1]!.model).toBe("Haiku");
  expect(keys(handOf([], ["claude", "codex"], asked, name))).toEqual(["kind:claude", "kind:codex", "kind:claude:haiku"]);
  // A role of it runs haiku: not shown again as a kind's.
  expect(keys(handOf([role("r", "claude", 0, "haiku")], ["claude"], asked, name))).toEqual(["role:r", "kind:claude", "kind:claude:sonnet"]);
  // No model known besides: as many as there are, never two alike.
  expect(keys(handOf([], ["pi"], asked, name))).toEqual(["kind:pi"]);
});

test("the kinds this person started, the last first; none of a channel, a subagent or another's", () => {
  const row = (id: string, agent: Agent, at: number, more: Partial<Session> = {}): Session => ({ id, agent, cwd: "/", status: "idle", hosted: true, live: false, updatedAt: at, opener: "me", ...more });
  const used = kindsUsed([row("a", "claude", 5), row("b", "codex", 9), row("c", "claude", 7, { createdAt: 3 }), row("d", "pi", 99, { opener: "you" }), row("e", "dsh", 99, { subagent: true }), row("f", "claude", 99, { channel: true })], "me");
  expect([...used]).toEqual([["claude", 5], ["codex", 9]]);
  expect(kindsUsed([row("a", "claude", 5)], undefined).size).toBe(0);
});

test("mixes local and linked node roles and kinds by recent use, then roles before kinds and local before linked", () => {
  const cards = handOf(
    [role("loc-old", "claude", 10), role("loc-new", "claude", 0)],
    ["claude", "codex"],
    () => undefined,
    name,
    8,
    {
      used: new Map([["codex", 30]]),
      far: [
        {
          id: "n1",
          name: "otae",
          roles: [role("far-hot", "claude", 50), role("far-unshared", "pi", 99), role("far-idle", "claude", 0)],
          kinds: ["claude", "dsh"],
        },
      ],
      farKindsUsed: { "n1/dsh": 20 },
    },
  );
  // Used descending: far-hot(50) -> local codex(30) -> far dsh(20) -> loc-old(10);
  // Unused: local role(loc-new) -> far role(far-idle) -> local kind(claude) -> far kind(claude).
  // far-unshared(pi) is excluded because n1 does not share pi.
  expect(keys(cards)).toEqual([
    "far:n1:role:far-hot",
    "kind:codex",
    "far:n1:kind:dsh",
    "role:loc-old",
    "role:loc-new",
    "far:n1:role:far-idle",
    "kind:claude",
    "far:n1:kind:claude",
  ]);
  expect(cards[0]!.body).toEqual({ node: "n1", agent: "claude", role: "far-hot" });
  expect(cards[0]!.node).toEqual({ id: "n1", name: "otae" });
  expect(cards[2]!.body).toEqual({ node: "n1", agent: "dsh" });
  expect(cards[2]!.node).toEqual({ id: "n1", name: "otae" });
});

test("fanOf keeps >80% of every card uncovered, overflows right from rest=0, and rotates along a wheel on scroll", () => {
  const phone = fanOf(6, 390, 140);
  expect(phone.pitch / 140).toBeGreaterThanOrEqual(0.86);
  expect(phone.overflow).toBe(true);
  expect(phone.rest).toBe(0);
  expect(phone.track).toBeGreaterThan(390);
  // First card starts near the left edge; later cards overflow past the right edge.
  expect(phone.slot(0, 0).x).toBe(20);
  expect(phone.slot(5, 0).x + 140).toBeGreaterThan(390);
  // Rotating the wheel by scrolling brings card 3 upright to the center of the arc.
  const c3Center = phone.slot(3, 0).x + 70;
  const scrollToC3 = c3Center - 390 / 2;
  const before = phone.slot(3, 0);
  const centered = phone.slot(3, scrollToC3);
  expect(before.r).toBeGreaterThan(8);
  expect(Math.abs(centered.r)).toBeLessThan(0.01);
  expect(centered.y).toBeCloseTo(0, 5);

  // When all cards fit on a wide screen, the fan stays centered and symmetric.
  const desk = fanOf(4, 1200, 164);
  expect(desk.overflow).toBe(false);
  expect(desk.pitch / 164).toBeGreaterThanOrEqual(0.86);
  expect(desk.slot(0).r).toBeCloseTo(-desk.slot(3).r, 4);
  expect(desk.slot(0).y).toBeCloseTo(desk.slot(3).y, 4);

  // wheelArc clamps extreme angles gracefully.
  expect(wheelArc(10000, 0, 1100, 11).r).toBe(11);
  expect(wheelArc(-10000, 0, 1100, 11).r).toBe(-11);
});

test("serverRoleCards lists all shared roles sorted by recent use and falls back to kinds when empty", () => {
  const farRoles = serverRoleCards(
    {
      id: "n1",
      name: "starfx",
      kinds: ["agy"],
      roles: [role("r-old", "agy", 10), role("r-hot", "agy", 50), role("r-unshared", "claude", 99)],
    },
    name,
  );
  expect(keys(farRoles)).toEqual(["far:n1:role:r-hot", "far:n1:role:r-old"]);
  expect(farRoles[0]!.body).toEqual({ node: "n1", agent: "agy", role: "r-hot" });

  const fallback = serverRoleCards({ id: "", name: "Kumo-2", kinds: ["claude", "codex"], roles: [] }, name);
  expect(keys(fallback)).toEqual(["kind:claude", "kind:codex"]);
});

test("agentModelCards expands all known models into cards with preset/attach overrides", () => {
  const choices: AgentChoices = {
    efforts: ["low", "high"],
    models: [
      { value: "hydrogen", name: "Gemini 4 Hydrogen", default: true },
      { value: "neon", name: "Gemini 4 Neon" },
      { value: "carbon", name: "Carbon" },
    ],
  };
  const cards = agentModelCards("agy", choices, name, { id: "n1", name: "starfx" }, { preset: "ptc" });
  expect(cards.map((c) => c.name)).toEqual(["Gemini 4 Hydrogen", "Gemini 4 Neon", "Carbon"]);
  expect(cards.map((c) => c.key)).toEqual(["far:n1:kind:agy", "far:n1:kind:agy:neon", "far:n1:kind:agy:carbon"]);
  expect(cards[0]!.body).toEqual({ node: "n1", agent: "agy", model: "hydrogen", preset: "ptc" });
  expect(cards[2]!.body).toEqual({ node: "n1", agent: "agy", model: "carbon", preset: "ptc" });
});

test("handOf restores recent non-role model, effort, preset and avatar ahead of bare default kind", () => {
  const cards = handOf(
    [role("r1", "claude", 10)],
    ["claude"],
    () => undefined,
    name,
    8,
    {
      far: [{ id: "n1", name: "starfx", roles: [], kinds: ["agy"] }],
      farKindsUsed: { "n1/agy": 80 },
      recent: [
        {
          node: "n1",
          agent: "agy",
          model: "carbon",
          effort: "high",
          avatar: "/v1/internal/agents/agy/avatar?model=carbon&node=n1",
          used: 90,
        },
      ],
    },
  );
  // Restored carbon card ranks first with exact model, effort and avatar; bare far:n1:kind:agy
  // is demoted to the unused tail instead of showing default Gemini 4 Hydrogen ahead of r1.
  expect(cards[0]!.key).toBe("far:n1:kind:agy:carbon");
  expect(cards[0]!.avatar).toBe("/v1/internal/agents/agy/avatar?model=carbon&node=n1");
  expect(cards[0]!.body).toEqual({ node: "n1", agent: "agy", model: "carbon", effort: "high" });
  expect(cards[1]!.key).toBe("role:r1");
  expect(cards.at(-1)!.key).toBe("far:n1:kind:agy");
});
