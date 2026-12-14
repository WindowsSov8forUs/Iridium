import { describe, expect, test } from "vitest";
import type { ManagedAgent } from "../src/api/types.gen";
import { affectedAgents, agentGroups, agentSections, olderFromGroup, olderFromRow, olderPickedSet, pickRange, toggleBatch } from "../src/agentslist";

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

  test("folded groups collapse their virtual body height to zero while shifting following offsets", () => {
    const now = new Date("2026-05-10T12:00");
    const groups = agentGroups([
      row("w1", "2026-05-10T11:00", { status: "running" }),
      row("t1", "2026-05-10T10:00"),
      row("t2", "2026-05-10T09:00"),
      row("y1", "2026-05-09T10:00"),
      row("m1", "2026-03-10T10:00"),
    ], false, "", now);

    const open = agentSections(groups, new Set(), 36, 74);
    expect(open.map((s) => [s.key, s.top, s.height, s.folded])).toEqual([
      ["working", 36, 74, false],
      ["today", 146, 148, false],
      ["yesterday", 330, 74, false],
      ["2026-03", 440, 74, false],
    ]);

    const folded = agentSections(groups, new Set(["today", "2026-03"]), 36, 74);
    expect(folded.map((s) => [s.key, s.top, s.height, s.folded])).toEqual([
      ["working", 36, 74, false],
      ["today", 146, 0, true],
      ["yesterday", 182, 74, false],
      ["2026-03", 292, 0, true],
    ]);
    // Total selection order still retains every row across folded groups.
    expect(folded.flatMap((s) => s.rows.map((a) => a.id))).toEqual(["w1", "t1", "t2", "y1", "m1"]);
  });

  test("older range helpers span all older groups, exclude working, and toggle cleanly", () => {
    const now = new Date("2026-05-10T12:00");
    const groups = agentGroups([
      row("w1", "2026-05-10T11:00", { status: "running" }),
      row("t1", "2026-05-10T10:00"),
      row("t2", "2026-05-10T09:00"),
      row("y1", "2026-05-09T10:00"),
      row("m1", "2026-03-10T10:00"),
      row("old", "2025-11-01T10:00"),
    ], false, "", now);

    expect(olderFromGroup(groups, "working")).toEqual([]);
    expect(olderFromGroup(groups, "today")).toEqual(["t1", "t2", "y1", "m1", "old"]);
    expect(olderFromGroup(groups, "yesterday")).toEqual(["y1", "m1", "old"]);
    expect(olderFromGroup(groups, "2025")).toEqual(["old"]);
    expect(olderFromGroup(groups, "missing")).toEqual([]);

    expect(olderFromRow(groups, "w1")).toEqual([]);
    expect(olderFromRow(groups, "t1")).toEqual(["t1", "t2", "y1", "m1", "old"]);
    expect(olderFromRow(groups, "t2")).toEqual(["t2", "y1", "m1", "old"]);
    expect(olderFromRow(groups, "m1")).toEqual(["m1", "old"]);
    expect(olderFromRow(groups, "missing")).toEqual([]);

    // Toggling a slice preserves manually picked rows outside the slice (such as working).
    const start = new Set(["w1", "m1"]);
    const selected = toggleBatch(start, olderFromRow(groups, "t2"));
    expect(selected).toEqual(new Set(["w1", "t2", "y1", "m1", "old"]));
    const cleared = toggleBatch(selected, olderFromRow(groups, "t2"));
    expect(cleared).toEqual(new Set(["w1"]));

    // olderPickedSet scans backward from tail, stops at the first unpicked row, and excludes working.
    expect(olderPickedSet(groups, new Set())).toEqual(new Set());
    expect(olderPickedSet(groups, new Set(["t1", "t2", "y1", "m1"]))).toEqual(new Set());
    expect(olderPickedSet(groups, new Set(["t2", "y1", "m1", "old"]))).toEqual(new Set(["t2", "y1", "m1", "old"]));
    expect(olderPickedSet(groups, new Set(["w1", "t1", "t2", "y1", "m1", "old"]))).toEqual(new Set(["t1", "t2", "y1", "m1", "old"]));
  });
});
