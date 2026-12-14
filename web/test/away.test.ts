import { expect, test } from "vitest";
import { awayOf } from "../src/chat/awayof";

test("away: detects different folder, computer, or linked node", () => {
  const home = { cwd: "/home/k/ir" };
  expect(awayOf(home, { cwd: "/home/k/ir" })).toBeUndefined();
  expect(awayOf(home, { cwd: "/home/k/ir/" })).toBeUndefined();
  expect(awayOf(home, { cwd: "/home/k/ir/web" })).toEqual({ path: "/home/k/ir/web" });
  expect(awayOf(home, { cwd: "/home/k/ir", machine: "m1" })).toEqual({ machine: "m1", path: "/home/k/ir" });
  expect(awayOf(home, { cwd: "/home/k/ir", computer: "mac1" })).toEqual({ machine: "mac1", path: "/home/k/ir" });
  expect(awayOf({ cwd: "C:\\Code\\x", computer: "m1" }, { cwd: "C:/Code/x/", computer: "m1" })).toBeUndefined();
  // Different linked node (even with same or empty cwd) returns node prefix.
  expect(awayOf(home, { cwd: "/home/k/ir", node: "otae" })).toEqual({ node: "otae", path: "/home/k/ir" });
  expect(awayOf(home, { cwd: "", node: "otae", computer: "Mac" })).toEqual({ node: "otae", machine: "Mac", path: "" });
  expect(awayOf({ cwd: "/w", node: "otae" }, { cwd: "/w", node: "otae" })).toBeUndefined();
  // Not known yet: not away.
  expect(awayOf(undefined, { cwd: "/x" })).toBeUndefined();
  expect(awayOf(home, undefined)).toBeUndefined();
  expect(awayOf({ cwd: "/" }, { cwd: "/" })).toBeUndefined();
});
