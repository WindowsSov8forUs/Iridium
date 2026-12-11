import { describe, expect, test } from "vitest";
import type { Usage, UsageRow } from "../src/api/types.gen";
import { byVia, groupOf, IRIDIUM, VIA } from "../src/usagevia";

// This Iridium "home": its people "home/<login>", their app its node's ID (UsageWho.app); what a
// row came by (via), an app's ID (bare).

const row = (terminal: string, via?: string): UsageRow => ({ day: "2026-12-03", terminal, ...(via ? { via } : {}), agent: "claude", model: "m", turns: 1, input: 1, output: 1, cacheRead: 0, cacheWrite: 0 });
const u: Usage = {
  days: ["2026-12-03"],
  rows: [row("home/kumo"), row("system"), row("home/kumo", "pc"), row("home/bot/u1", "bot"), row("bot"), row("")],
  terminals: {
    "home/kumo": { name: "kumo", app: "home" },
    system: { name: "Iridium", app: "system" },
    pc: { name: "Otae-1", app: "pc" },
    bot: { name: "koishi", app: "bot" },
    "home/bot/u1": { name: "Uno", app: "bot" },
  },
};

describe("usage by what it came by", () => {
  test("a row that came by an app is a source of its own, named as whose it was", () => {
    const v = byVia(u);
    expect(v.rows.map((r) => r.terminal)).toEqual(["home/kumo", "system", `pc${VIA}home/kumo`, `bot${VIA}home/bot/u1`, "bot", ""]);
    expect(v.terminals[`pc${VIA}home/kumo`]?.name).toBe("kumo");
    expect(v.terminals[`bot${VIA}home/bot/u1`]?.name).toBe("Uno");
    // Its group: Iridium's for this node's people and Iridium's own, else what it came by.
    expect(["home/kumo", "system", `pc${VIA}home/kumo`, `bot${VIA}home/bot/u1`, "bot"].map((k) => groupOf(v, k))).toEqual([IRIDIUM, IRIDIUM, "pc", "bot", "bot"]);
    // None came by one: as it was.
    const plain = { ...u, rows: [row("home/kumo")] };
    expect(byVia(plain)).toBe(plain);
  });
});
