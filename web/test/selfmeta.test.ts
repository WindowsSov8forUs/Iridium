// The page knows its own node from index.html (<meta name="ir-node">; test/setup.ts here), not
// from /me: this Iridium's agent is its own, every control on, from the first draw (Mr_Tetsu,
// 2026-12-10).
import { expect, test } from "vitest";
import { canOf, CAN_ALL, CAN_NODE, selfNode, who } from "../src/who";

test("this node from the page's meta, no /me asked", () => {
  expect(selfNode()).toBe("home");
  expect(who("home/agent:s1")).toEqual({ kind: "agent", id: "home/agent:s1", session: "s1" });
  expect(canOf("home/agent:s1")).toBe(CAN_ALL);
  expect(canOf("otae/agent:k1")).toBe(CAN_NODE);
});
