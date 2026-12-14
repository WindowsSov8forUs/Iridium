// The terminal an ir sh step names, how a terminal stands in a word, the window's row of tabs (tty/open.ts).
import { expect, test, vi } from "vitest";
import { api, queryClient } from "../src/api/client";
import type { App, Me, Term } from "../src/api/types.gen";
import { closeTab, currentTab, hideTerm, isTab, mayShell, pickTerm, showTerm, tabFrom, termNamed } from "../src/tty/open";

test("an ir sh step names the terminal it reads, types into, or left running", () => {
  expect(termNamed("ir sh t-3f9a")).toBe("t-3f9a");
  expect(termNamed("cd x && ir sh t-00ff -- yes")).toBe("t-00ff");
  expect(termNamed("ir sh mac -- npm init", "name: \n[still running: t-12ab. `ir sh t-12ab` reads its screen]")).toBe("t-12ab");
  expect(termNamed("ir sh mac -- ls", "a\nb")).toBeUndefined();
  expect(termNamed("ir sh t-xyz1")).toBeUndefined();
  expect(termNamed("echo t-3f9a")).toBeUndefined();
});

test("who may open a shell where", () => {
  const me = (m: Partial<Me>) => m as Me;
  const pc = (os: string, more: Partial<App> = {}) => ({ id: "pc", name: "pc", online: true, owner: { id: "kumo" }, computer: { os, shell: true }, ...more }) as unknown as App;
  const host = { id: "local", name: "Iridium", host: true, online: true, computer: { os: "linux" } } as unknown as App;
  // Iridium's own: as the server says (Me.shell), whatever else me is.
  expect(mayShell(host, me({ local: true, login: "o1", shell: true }))).toBe(true);
  expect(mayShell(host, me({ web: true, login: "kumo", shell: true }))).toBe(true);
  expect(mayShell(host, me({ web: true, login: "kumo" }))).toBe(false);
  expect(mayShell(host, me({ web: true, login: "g", admin: false, bash: false }))).toBe(false);
  expect(mayShell(host, undefined)).toBe(false);
  // Another computer: its owner or one it is shared with, connected, command lines on, not Windows.
  expect(mayShell(pc("darwin"), me({ web: true, login: "kumo" }))).toBe(true);
  expect(mayShell(pc("darwin"), me({ web: true, login: "other" }))).toBe(false);
  expect(mayShell(pc("darwin", { users: ["visitor"] }), me({ web: true, admin: false, bash: false, login: "visitor" }))).toBe(true);
  expect(mayShell(pc("darwin", { online: false }), me({ web: true, login: "kumo" }))).toBe(false);
  expect(mayShell(pc("windows"), me({ web: true, login: "kumo" }))).toBe(false);
  expect(mayShell(pc("linux", { computer: { os: "linux", shell: false } } as Partial<App>), me({ web: true, login: "kumo" }))).toBe(false);
});

test("the window's tabs: the pinned, and an agent's other terminal only as it was opened on", async () => {
  const list: Term[] = [
    { id: "t-aa01", cols: 80, rows: 24, started: 1, pinned: true }, // a person's shell
    { id: "t-aa02", cols: 200, rows: 50, started: 2, line: "make", session: "s1", pinned: true }, // ir sh --pin
    { id: "t-aa03", cols: 200, rows: 50, started: 3, line: "ls", session: "s1" },
    { id: "t-aa04", cols: 200, rows: 50, started: 4, line: "pwd", session: "s1" },
  ];
  const tabs = () => list.filter((x) => isTab(x, tabFrom())).map((x) => x.id);
  expect(tabs()).toEqual(["t-aa01", "t-aa02"]);
  vi.spyOn(api, "terms").mockResolvedValue(list);
  // From an ir sh step's key: that one too, not the agent's others.
  await showTerm("t-aa03");
  expect(tabFrom()).toBe("t-aa03");
  expect(tabs()).toEqual(["t-aa01", "t-aa02", "t-aa03"]);
  pickTerm(list[0]!);
  expect(tabs()).toEqual(["t-aa01", "t-aa02", "t-aa03"]);
  // Its × or the window shut: gone from the row.
  closeTab(list[2]!);
  expect(tabs()).toEqual(["t-aa01", "t-aa02"]);
  await showTerm("t-aa04");
  expect(tabFrom()).toBe("t-aa04");
  hideTerm();
  expect(tabs()).toEqual(["t-aa01", "t-aa02"]);
  vi.restoreAllMocks();
});

test("a pinned tab's × unpins it", () => {
  const pin = vi.spyOn(api, "termPin").mockResolvedValue({ id: "t-aa01", cols: 80, rows: 24, started: 1 });
  closeTab({ id: "t-aa01", cols: 80, rows: 24, started: 1, pinned: true });
  expect(pin).toHaveBeenCalledWith("t-aa01", false);
  vi.restoreAllMocks();
});

test("a removed tab selects its right neighbour, then the left, and never restores a dead tab", () => {
  const [a, b, c] = [1, 2, 3].map((started) => ({ id: String(started), started, pinned: true, cols: 80, rows: 24 })) as [Term, Term, Term];
  const ended = { ...b, ended: 10 };
  expect(isTab(ended, null)).toBe(false);
  expect(isTab(ended, b.id)).toBe(false);
  expect(isTab(ended, null, b.id)).toBe(true);
  expect(currentTab([a, c], b.id, b)).toBe(c);
  expect(currentTab([a], b.id, b)).toBe(a);
  expect(currentTab([], b.id, b)).toBeUndefined();
  expect(currentTab([a, c], a.id, b)).toBe(a);
});

test("closing the final screen from an ir sh step removes it even after automatic unpin", async () => {
  const ended = { id: "t-aa05", cols: 80, rows: 24, started: 1, ended: 2, session: "s" };
  vi.spyOn(api, "terms").mockResolvedValue([ended]);
  const pin = vi.spyOn(api, "termPin").mockResolvedValue(ended);
  try {
    await showTerm(ended.id);
    expect(tabFrom()).toBe(ended.id);
    closeTab(ended);
    expect(tabFrom()).toBeNull();
    expect(pin).toHaveBeenCalledWith(ended.id, false);
    expect(queryClient.getQueryData(["terms"])).toEqual([]);
  } finally {
    hideTerm();
    vi.restoreAllMocks();
  }
});
