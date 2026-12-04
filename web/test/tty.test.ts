// The terminal an ir sh step names, and how a terminal stands in a word (tty/open.ts).
import { expect, test } from "vitest";
import { termNamed, termState } from "../src/tty/open";

test("an ir sh step names the terminal it reads, types into, or left running", () => {
  expect(termNamed("ir sh t-3f9a")).toBe("t-3f9a");
  expect(termNamed("cd x && ir sh t-00ff -- yes")).toBe("t-00ff");
  expect(termNamed("ir sh mac -- npm init", "name: \n[still running: t-12ab. `ir sh t-12ab` reads its screen]")).toBe("t-12ab");
  expect(termNamed("ir sh mac -- ls", "a\nb")).toBeUndefined();
  expect(termNamed("ir sh t-xyz1")).toBeUndefined();
  expect(termNamed("echo t-3f9a")).toBeUndefined();
});

test("how a terminal stands", () => {
  const x = { id: "t-1", computer: "local", cols: 80, rows: 24, started: 1 };
  expect(termState(x)).toBe("Running");
  expect(termState({ ...x, ended: 2, exit: 0 })).toBe("Exit 0");
  expect(termState({ ...x, ended: 2, signal: "HUP" })).toBe("Ended (HUP)");
  expect(termState({ ...x, ended: 2 })).toBe("Ended");
});
