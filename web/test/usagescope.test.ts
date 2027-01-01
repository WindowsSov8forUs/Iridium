import { describe, expect, test } from "vitest";
import type { Apps } from "../src/api/types.gen";
import { NODE_TYPE } from "../src/node";
import { scopeOf, usageQ } from "../src/usage";

const withNode = { apps: [{ id: "peer", name: "peer", type: NODE_TYPE }] } as Apps;
const withoutNode = { apps: [{ id: "local", name: "Iridium" }] } as Apps;

describe("usage scopeOf", () => {
  test("defaults to used when another Iridium is linked", () => {
    expect(scopeOf({}, withNode, null)).toBe("used");
    expect(scopeOf({}, withNode, "used")).toBe("used");
    expect(scopeOf({}, withNode, "agents")).toBe("agents");
  });

  test("falls back to agents without linked nodes or when narrowed to a node/session/peer", () => {
    expect(scopeOf({}, withoutNode, null)).toBe("agents");
    expect(scopeOf({}, withoutNode, "used")).toBe("agents");
    expect(scopeOf({ node: "peer" }, withNode, null)).toBe("agents");
    expect(scopeOf({ session: "s1" }, withNode, null)).toBe("agents");
    expect(scopeOf({ peer: "peer" }, withNode, null)).toBe("agents");
  });

  test("a linked node whose whole usage is read has both", () => {
    const all = { apps: [{ id: "peer", name: "peer", type: NODE_TYPE, usage: "all" }] } as Apps;
    expect(scopeOf({ peer: "peer" }, all, null)).toBe("used");
    expect(scopeOf({ peer: "peer" }, all, "agents")).toBe("agents");
  });

  test("keeps peer queries apart in query keys", () => {
    const a = usageQ(7, { peer: "peer-a" }, "agents");
    const b = usageQ(7, { peer: "peer-b" }, "agents");
    const local = usageQ(7, {}, "agents");
    expect(a.queryKey).not.toEqual(local.queryKey);
    expect(a.queryKey).not.toEqual(b.queryKey);
  });
});
