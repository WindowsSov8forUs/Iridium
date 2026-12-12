import { describe, expect, test } from "vitest";
import type { ManagedAgent } from "../src/api/types.gen";
import { affectedAgents, agentGroups, pickRange } from "../src/agentslist";

const row = (id: string, date: string, more: Partial<ManagedAgent> = {}): ManagedAgent => ({
  id, name: id, status: "idle", agent: "claude", updatedAt: new Date(date).getTime(), ...more,
});

describe("managed agents", () => {
  test("recent calendar days take precedence across New Year, each row appears once", () => {
    const rows = [
      row("old", "2024-01-01T12:00"),
      row("today", "2026-01-03T05:00"),
      row("yesterday", "2026-01-02T23:58"),
      row("last day", "2025-12-28T00:01"),
      row("earlier", "2025-12-27T23:59"),
      row("waiting", "2025-12-02T12:34", { status: "waiting" }),
      row("running", "2026-01-03T02:34", { status: "running" }),
      row("archived", "2026-01-03T04:03", { archived: true }),
    ];
    const now = new Date("2026-01-03T05:00");
    const groups = agentGroups(rows, false, "", now);
    expect(groups.map((g) => [g.key, g.rows.map((a) => a.id)])).toEqual([
      ["working", ["running", "waiting"]], ["today", ["today"]], ["yesterday", ["yesterday"]],
      ["2025-12-28", ["last day"]], ["2025", ["earlier"]], ["2024", ["old"]],
    ]);
    expect(agentGroups(rows, true, "", now).flatMap((g) => g.rows.map((a) => a.id))).toEqual(["archived"]);
  });

  test("searchable channels and reverse Shift ranges follow the displayed order", () => {
    const rows = [row("a", "2026-05-08T12:00"), row("b", "2026-03-12T10:00"), row("c", "2026-05-10T00:00")];
    rows[1]!.in = [{ id: "support", name: "Help Desk" }];
    const now = new Date("2026-05-10T01:00");
    expect(agentGroups(rows, false, "desk", now)[0]?.key).toBe("2026-03");
    const order = agentGroups(rows, false, "", now).flatMap((g) => g.rows.map((a) => a.id));
    expect(order).toEqual(["c", "a", "b"]);
    const picked = pickRange(order, new Set(["b"]), "c", "b");
    expect(picked).toEqual(new Set(order));
    expect(pickRange(order, picked, "a", "b")).toEqual(new Set(["c"]));
  });

  test("the preview counts hidden descendants once, leaving detached sessions alone", () => {
    const when = "2026-01-01T00:00";
    const rows = [row("top", when), row("child", when, { launcher: "top" }), row("grand", when, { launcher: "child" }), row("other", when)];
    expect(affectedAgents(rows, new Set(["top","child"]), false).map((a) => a.id)).toEqual(["top","child","grand"]);
  });
});
