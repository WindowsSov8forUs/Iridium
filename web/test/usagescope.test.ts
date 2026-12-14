import { describe, expect, test } from "vitest";
import type { Apps } from "../src/api/types.gen";
import { NODE_TYPE } from "../src/node";
import { scopeOf } from "../src/usage";

const withNode = { apps: [{ id: "peer", name: "peer", type: NODE_TYPE }] } as Apps;
const withoutNode = { apps: [{ id: "local", name: "Iridium" }] } as Apps;

describe("usage scopeOf", () => {
  test("defaults to used when another Iridium is linked", () => {
    expect(scopeOf({}, withNode, null)).toBe("used");
    expect(scopeOf({}, withNode, "used")).toBe("used");
    expect(scopeOf({}, withNode, "agents")).toBe("agents");
  });

  test("falls back to agents without linked nodes or when narrowed to a node/session", () => {
    expect(scopeOf({}, withoutNode, null)).toBe("agents");
    expect(scopeOf({}, withoutNode, "used")).toBe("agents");
    expect(scopeOf({ node: "peer" }, withNode, null)).toBe("agents");
    expect(scopeOf({ session: "s1" }, withNode, null)).toBe("agents");
  });
});
