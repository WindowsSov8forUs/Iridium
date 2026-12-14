// The folder groups the pickers offer (guest.tsx shownGroups, folderGrants): those the sidebar
// lists, in its order; one given before and not listed now, still there to take off (kumo,
// 2026-12-07: not every group ever made).
import { describe, expect, test } from "vitest";
import type { Session } from "../src/api/types.gen";
import { folderGrants, shownGroups } from "../src/guest";

describe("groups offered", () => {
  test("one given and not listed: kept, marked gone", () => {
    const rows = folderGrants([{ id: 1, name: "Iridium" }], [], { guilds: [1, 2], channels: [] });
    expect(rows.map((r) => [r.id, !!r.gone])).toEqual([["g:1", false], ["g:2", true]]);
  });

  test("shownGroups carries custom avatar and folder colour from the sidebar model", () => {
    const list = [
      { id: "c1", title: "A", agent: "", cwd: "/w", status: "idle", hosted: false, live: false, updatedAt: 1, channel: true, workspace: 1 },
      { id: "c2", title: "B", agent: "", cwd: "/s", status: "idle", hosted: false, live: false, updatedAt: 1, channel: true, workspace: 2 },
    ] as unknown as Session[];
    const groups = shownGroups(
      list,
      [
        { id: 1, name: "Iridium", path: "/w", avatar: "/g1.png" },
        { id: 2, name: "Side", path: "/s" },
      ],
      { groups: [], order: {}, pinned: [] },
      { "/s": "green" },
    );
    expect(groups).toEqual([
      { id: 1, name: "Iridium", avatar: "/g1.png" },
      { id: 2, name: "Side", color: "green" },
    ]);
  });
});
