// A session's record in a window over the page (chat/recordwindow.tsx, recordopen.ts; docs/relay.md
// "要改成的样子" 3): its keys (查看会话 on a card, in a member's menu, a subagent's row under 工作)
// open it in place, not the page of it; what it draws is fetched ahead, so its first frame has
// it: what its agent was given as given, what it wrote, its steps, and the line on what it cannot
// have.
import { QueryClientProvider } from "@tanstack/react-query";
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join, relative } from "node:path";
import { act, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { queryClient } from "../src/api/client";
import { LOCAL_ME } from "../src/data";
import { t } from "../src/i18n";
import { hideRecord, recordAhead, showRecord } from "../src/chat/recordopen";
import { RecordWindow } from "../src/chat/recordwindow";
import { SubCard } from "../src/chat/subwork";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const roots: ReturnType<typeof createRoot>[] = [];
function draw(node: ReactNode): HTMLDivElement {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  roots.push(root);
  act(() => root.render(<QueryClientProvider client={queryClient}>{node}</QueryClientProvider>));
  return host;
}

const GIVEN = "[kumo] #3: run the tests\n\n<channel-context>\nYou are claude in a channel.\n</channel-context>";
/** The server: session id's record (what it was given, what it wrote, a step) and what it was
 *  given as given; every ask kept. */
function serve(id: string) {
  const asked: string[] = [];
  const state = { id, agent: "claude", status: "idle", title: "Reproduce the bug", cwd: "/w", asks: [], tasks: [], queue: [], end: 40, proc: 0 };
  const page = [
    { id: "10.0", content: '<iridium:user id="in1" from="web"/>[kumo] #3: run the tests', created_at: 1 },
    { id: "20.0", content: '<iridium:tool name="Bash" id="t1"><iridium:input>{"command":"go test ./..."}</iridium:input><iridium:result at="21.0">ok</iridium:result></iridium:tool>', created_at: 2 },
    { id: "30.0", content: "All tests pass.", created_at: 3 },
  ];
  const injections = [{ id: 1, channel: "c", seq: 3, input: "in1", at: 1, record: { kind: "turn-prefix", text: GIVEN, parts: [] } }];
  vi.stubGlobal("fetch", async (url: string) => {
    asked.push(String(url));
    const body = String(url).includes("/first") ? { session: state, page: { data: page, _data: { start: 10, end: 40, more: false } } } : String(url).includes("/injections") ? injections : String(url).includes(`/sessions/${id}`) ? state : String(url).includes("/apps") ? { apps: [], logins: [], invites: [] } : {};
    return new Response(JSON.stringify(body), { headers: { "content-type": "application/json" } });
  });
  return asked;
}

const flush = () => act(async () => void (await new Promise((r) => setTimeout(r, 0))));

// What the page has from its start (app.tsx, the sidebar ask for them): who this is, the
// workspaces, the home folder.
beforeEach(() => (queryClient.setQueryData(["me"], LOCAL_ME), queryClient.setQueryData(["workspaces"], []), queryClient.setQueryData(["folders", "~"], { path: "/home/u" })));
afterEach(() => {
  act(() => hideRecord());
  for (const r of roots.splice(0)) act(() => r.unmount());
  vi.unstubAllGlobals();
  document.body.innerHTML = "";
});

test("a subagent's 查看会话 opens its record in the window: the page stays where it is", async () => {
  serve("sub1");
  const was = location.href;
  draw(
    <>
      <SubCard sub={{ name: "Reproduce the bug", agent: "claude", working: false, session: { id: "sub1", agent: "claude", status: "idle", subagent: true, title: "Reproduce the bug" } as never }} />
      <RecordWindow />
    </>,
  );
  const key = [...document.querySelectorAll("button")].find((b) => b.textContent === t("channel.session"))!;
  expect(key).toBeTruthy();
  act(() => key.click());
  // Not opened before what it draws came.
  expect(document.querySelector('[role="dialog"]')).toBeNull();
  for (let i = 0; i < 5; i++) await flush();
  const win = document.querySelector('[role="dialog"]')!;
  expect(win).toBeTruthy();
  expect(location.href).toBe(was);
  expect(win.textContent).toContain("Reproduce the bug");
  expect(win.textContent).toContain("All tests pass.");
  expect(win.textContent).toContain(t("channel.recordUnseen"));
});

test("fetched ahead: its first frame has what it was given, as given, what it wrote and its step", async () => {
  const asked = serve("s1");
  await act(() => recordAhead("s1"));
  const before = asked.length;
  expect(asked.some((u) => u.includes("/first?record=1"))).toBe(true);
  expect(asked.some((u) => u.includes("/injections"))).toBe(true);
  draw(<RecordWindow />);
  act(() => showRecord("s1", "claude"));
  // The press waits on nothing: what it draws is here; the window's first frame has it all.
  await act(async () => {});
  const win = document.querySelector('[role="dialog"]')!;
  expect(win).toBeTruthy();
  // Given verbatim: its head as written, its <channel-context> drawn under it.
  expect(win.textContent).toContain("[kumo] #3: run the tests");
  expect(win.textContent).toContain(t("channel.ctx"));
  expect(win.textContent).toContain("All tests pass.");
  expect(win.textContent).toContain("go test ./..."); // its step, by its command
  expect(win.textContent).toContain(t("channel.recordUnseen"));
  // Nothing asked for again as it opened.
  expect(asked.slice(before).filter((u) => u.includes("/first") || u.includes("/injections"))).toEqual([]);
});

test("every 查看会话 opens the window (showRecord), never the page of the session", () => {
  const src = join(import.meta.dirname, "../src");
  const files = (dir: string): string[] => readdirSync(dir).flatMap((f) => (statSync(join(dir, f)).isDirectory() ? files(join(dir, f)) : /\.tsx?$/.test(f) ? [join(dir, f)] : []));
  const lines = files(src).flatMap((f) =>
    readFileSync(f, "utf8")
      .split("\n")
      .filter((l) => l.includes('t("channel.session")'))
      .map((l) => [relative(src, f), l] as const),
  );
  expect(lines.length).toBeGreaterThanOrEqual(3);
  for (const [f, l] of lines) {
    expect(l, f).not.toMatch(/openChat|openRecord/);
    expect(l, f).toMatch(/showRecord|record\(|view/);
  }
  // The work panel's subagent rows too.
  const work = readFileSync(join(src, "chat/channel/workkey.tsx"), "utf8");
  expect(work).toContain("showRecord(");
  expect(work).not.toContain("openRecord");
});
