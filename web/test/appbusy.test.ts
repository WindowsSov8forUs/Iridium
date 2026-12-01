// The app's add-server wait (src/appwin/busy.ts): ended by a list that has it done, or by its time.
import { expect, test } from "vitest";
import { busyAfter, ranOut, waitFor } from "../src/appwin/busy";

const a = "https://a.example";
test("a list ends the wait where what it waited for is there", () => {
  expect(busyAfter(a, [{ url: a, loggedIn: false }])).toBe(a);
  // Logged in by now (its done lost): over.
  expect(busyAfter(a, [{ url: a, loggedIn: true }])).toBe("");
  // Removed meanwhile: over.
  expect(busyAfter(a, [])).toBe("");
  // One typed and not answered yet, and none: as they were.
  expect(busyAfter("+", [{ url: a, loggedIn: true }])).toBe("+");
  expect(busyAfter("", [])).toBe("");
  // This computer's own: over once it runs.
  expect(busyAfter("local", [{ url: "http://127.0.0.1:1", loggedIn: true, local: true, status: "启动中" }])).toBe("local");
  expect(busyAfter("local", [{ url: "http://127.0.0.1:1", loggedIn: true, local: true, status: "运行中" }])).toBe("");
});

test("a wait unanswered ends by its time, as a state", () => {
  expect(waitFor("+", "asked")).toBe(30_000);
  expect(waitFor("local", "asked")).toBe(90_000);
  expect(waitFor(a, "code")).toBeGreaterThan(11 * 60_000);
  expect([ranOut("asked"), ranOut("code")]).toEqual(["无应答", "已过期"]);
});
