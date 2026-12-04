// The terminal an ir sh step names, and how a terminal stands in a word (tty/open.ts).
import { expect, test } from "vitest";
import type { App, Me } from "../src/api/types.gen";
import { mayShell, termNamed, termState } from "../src/tty/open";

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

test("who may open a shell where", () => {
  const me = (m: Partial<Me>) => m as Me;
  const pc = (os: string, more: Partial<App> = {}) => ({ id: "pc", name: "pc", online: true, owner: { id: "kumo" }, computer: { os, shell: true }, ...more }) as unknown as App;
  const host = { id: "local", name: "Iridium", host: true, online: true, computer: { os: "linux" } } as unknown as App;
  // Iridium's own: one who manages, never a guest.
  expect(mayShell(host, me({ host: true }))).toBe(true);
  expect(mayShell(host, me({ web: true, login: "kumo" }))).toBe(true);
  expect(mayShell(host, me({ web: true, login: "g", guest: true }))).toBe(false);
  expect(mayShell(host, undefined)).toBe(false);
  // Another computer: its owner, connected, command lines on, not Windows.
  expect(mayShell(pc("darwin"), me({ web: true, login: "kumo" }))).toBe(true);
  expect(mayShell(pc("darwin"), me({ web: true, login: "other" }))).toBe(false);
  expect(mayShell(pc("darwin", { online: false }), me({ web: true, login: "kumo" }))).toBe(false);
  expect(mayShell(pc("windows"), me({ web: true, login: "kumo" }))).toBe(false);
  expect(mayShell(pc("linux", { computer: { os: "linux", shell: false } } as Partial<App>), me({ web: true, login: "kumo" }))).toBe(false);
});
