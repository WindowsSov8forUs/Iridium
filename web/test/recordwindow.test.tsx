// A session's record in a window over the page (chat/recordwindow.tsx, recordopen.ts; docs/route.md
// "网页"): its keys (查看会话 on a card, in a member's menu, a subagent's row under 工作)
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
import { t } from "../src/i18n";
import { hideRecord, recordAhead, showRecord } from "../src/chat/recordopen";
import { RecordWindow } from "../src/chat/recordwindow";
import { foldersQ } from "../src/data";

/** This machine's own page, logged in as a person (docs/node.md "本机"). */
const LOCAL_ME = { id: "home/o1", name: "kumo", app: "home", node: "home", login: "o1", local: true, public: false, admin: true, bash: true, usedToday: 0 };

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

const GIVEN = '<channel id="c" name="room">\n<members>\n<member name="kumo" id="kumo"/>\n</members>\n<message id="3"><author name="kumo"/>run the tests</message>\n</channel>';
/** What it was kept as (internal/ctx/assemble Record): its size, by part and section. */
const RECORD = { kind: "channel", parts: [{ kind: "channel", sections: [{ name: "members", chars: 1234 }, { name: "messages", chars: 70 }], chars: 1340 }], chars: 1340, text: GIVEN };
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
  const injections = [{ id: 1, channel: "c", seq: 3, input: "in1", at: 1, record: RECORD }, { id: 0, at: 0, record: { kind: "system", text: "<self/>\n<rules>be kind</rules>", parts: [{ kind: "system", sections: [{ name: "self", chars: 7 }, { name: "rules", chars: 22 }], chars: 30 }], chars: 30 } }];
  vi.stubGlobal("fetch", async (url: string) => {
    asked.push(String(url));
    const body = String(url).includes("/first") ? { session: state, page: { data: page, _data: { start: 10, end: 40, more: false } } } : String(url).includes("/injections") ? injections : String(url).includes(`/sessions/${id}`) ? state : String(url).includes("/apps") ? { apps: [], logins: [], invites: [] } : {};
    return new Response(JSON.stringify(body), { headers: { "content-type": "application/json" } });
  });
  return asked;
}

// What the page has from its start (app.tsx, the sidebar ask for them): who this is, the
// workspaces, the home folder.
beforeEach(() => (queryClient.setQueryData(["me"], LOCAL_ME), queryClient.setQueryData(["workspaces"], []), queryClient.setQueryData(foldersQ("~").queryKey, { path: "/home/u" })));
afterEach(() => {
  act(() => hideRecord());
  for (const r of roots.splice(0)) act(() => r.unmount());
  vi.unstubAllGlobals();
  document.body.innerHTML = "";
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
  // Given verbatim, a block of text (kumo, 2026-12-06): its <channel> as given, not drawn as
  // sections of its own; its size under it (docs/inputs.md "记账").
  expect(win.textContent).toContain('<message id="3"><author name="kumo"/>run the tests</message>');
  expect(win.textContent).toContain(t("given.chars", { n: "1,340" }));
  expect(win.textContent).toContain("All tests pass.");
  expect(win.textContent).toContain("go test ./..."); // its step, by its command
  // Nothing asked for again as it opened.
  expect(asked.slice(before).filter((u) => u.includes("/first") || u.includes("/injections"))).toEqual([]);
});

test("every 上下文 opens the window (showRecord), never the page of the session", () => {
  const src = join(import.meta.dirname, "../src");
  const files = (dir: string): string[] => readdirSync(dir).flatMap((f) => (statSync(join(dir, f)).isDirectory() ? files(join(dir, f)) : /\.tsx?$/.test(f) ? [join(dir, f)] : []));
  const lines = files(src).flatMap((f) =>
    readFileSync(f, "utf8")
      .split("\n")
      // With the lines over it: a menu item's press is said on its opening tag (members.tsx).
      .flatMap((l, i, all) => (l.includes('t("channel.session")') ? [[relative(src, f), all.slice(Math.max(0, i - 4), i + 1).join("\n")] as const] : [])),
  );
  expect(lines.length).toBeGreaterThanOrEqual(3);
  for (const [f, l] of lines) {
    expect(l, f).not.toMatch(/openChat|openRecord/);
    // The context ring's popover: its key's whole() is showRecord (meters.tsx ContextRing).
    expect(l, f).toMatch(f.endsWith("meters.tsx") ? /channel\.session/ : /showRecord|record\(|view/);
  }
  expect(readFileSync(join(src, "chat/meters.tsx"), "utf8")).toContain("const whole = () => (setShown(false), showRecord(session));");
  // The work panel's subagent rows too.
  const work = readFileSync(join(src, "chat/channel/workkey.tsx"), "utf8");
  expect(work).toContain("showRecord(");
  expect(work).not.toContain("openRecord");
});

test("shows collapsible system prompt when more=true, plus iridium system blocks and tool-result injections", async () => {
  const id = "s-more";
  const state = { id, agent: "claude", status: "idle", title: "Long session", cwd: "/w", asks: [], tasks: [], queue: [], end: 40, proc: 0 };
  const page = [
    { id: "10.0", content: '<iridium:system event="iridium"/>fallback', _data: { id: "ir1" }, created_at: 10 },
    { id: "20.0", content: "Done.", created_at: 20 },
  ];
  const injections = [
    { id: 3, at: 25, channel: "c", record: { kind: "tool-result", text: "behind unread notice", chars: 20, parts: [{ kind: "tool-result", sections: [{ name: "behind", chars: 20 }], chars: 20 }] } },
    { id: 2, at: 10, input: "ir1", record: { kind: "iridium", text: "<iridium>\nquota back\n</iridium>", chars: 31, parts: [{ kind: "iridium", sections: [{ name: "events", chars: 10 }], chars: 31 }] } },
    { id: 1, at: 1, record: { kind: "system", text: "<self/>\n<rules>stay sharp</rules>", chars: 33, parts: [{ kind: "system", sections: [{ name: "self", chars: 7 }, { name: "rules", chars: 25 }], chars: 33 }] } },
  ];
  vi.stubGlobal("fetch", async (url: string) => {
    const body = String(url).includes("/first") ? { session: state, page: { data: page, _data: { start: 10, end: 40, more: true } } } : String(url).includes("/injections") ? injections : String(url).includes(`/sessions/${id}`) ? state : String(url).includes("/apps") ? { apps: [], logins: [], invites: [] } : {};
    return new Response(JSON.stringify(body), { headers: { "content-type": "application/json" } });
  });
  await act(() => recordAhead(id));
  draw(<RecordWindow />);
  act(() => showRecord(id, "claude"));
  await act(async () => {});
  const win = document.querySelector('[role="dialog"]')!;
  expect(win).toBeTruthy();
  // Collapsible system prompt trigger is visible even while more=true.
  const sysBtn = [...win.querySelectorAll("button")].find((b) => b.textContent?.includes(t("channel.systemPrompt")));
  expect(sysBtn).toBeTruthy();
  act(() => sysBtn!.click());
  expect(win.textContent).toContain("<rules>stay sharp</rules>");
  // Tool-result injection (no input id) is rendered in the window.
  expect(win.textContent).toContain("behind unread notice");
});
