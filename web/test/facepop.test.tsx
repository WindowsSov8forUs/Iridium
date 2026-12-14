// A face's card and its menu, one open at a time (chat/facepop.ts; kumo, 2026-12-08: a command's
// face had both open at once): an agent's, a person's and a command's face. Opening the menu shuts
// the card; opening the card shuts the menu.
import { Tooltip } from "@base-ui/react/tooltip";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test } from "vitest";
import type { App, Login, Script } from "../src/api/types.gen";
import { msgOf } from "../src/chat/channel/lib";
import { GroupView, personWho } from "../src/chat/channel/page";
import { grouped, ordered } from "../src/chat/channel/rows";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

// This Iridium "home": its people "home/<login>".
const APPS: App[] = [{ id: "home", name: "ir_web", online: true, usedToday: 0, web: true }];
const ME = { id: "home/o1", name: "kumo", app: "home", node: "home", login: "o1", local: true, public: false, admin: true, bash: true, usedToday: 0 };

let client: QueryClient;
let fetched: typeof fetch;
const roots: ReturnType<typeof createRoot>[] = [];
beforeEach(() => {
  fetched = globalThis.fetch;
  // A command's runs, asked for ahead as its face is pressed (script.tsx runsAhead): none yet.
  globalThis.fetch = (async (u: RequestInfo | URL) => (String(u).endsWith("/runs") ? Response.json([]) : new Response("{}", { status: 404 }))) as typeof fetch;
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  client.setQueryData(["me"], ME);
  client.setQueryData(["apps"], { apps: APPS, logins: [] as Login[], invites: [] });
  // What the page has asked for ahead (its members, their cards): the cards and menus whole as they open.
  client.setQueryData(["members", "c1"], { members: [], joined: true });
  client.setQueryData(["card", "home/o2"], { name: "Ann" });
  const by = { member: "home/o1", name: "kumo", at: 1 };
  client.setQueryData(["scripts", "c1"], [{ channel: "c1", name: "daily", enabled: true, on: [], run: "echo hi", made: by, changed: by } satisfies Script]);
});
afterEach(async () => {
  for (const r of roots.splice(0)) await act(async () => r.unmount());
  client.clear();
  globalThis.fetch = fetched;
  document.body.innerHTML = "";
});

async function draw(node: ReactNode): Promise<HTMLDivElement> {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  roots.push(root);
  await act(async () =>
    root.render(
      <QueryClientProvider client={client}>
        <Tooltip.Provider>{node}</Tooltip.Provider>
      </QueryClientProvider>,
    ),
  );
  return host;
}

const settle = () => act(async () => new Promise((r) => setTimeout(r, 30)));
/** Whether a card (a popover) or a menu is open now: drawn and not on its way out. */
const shown = (role: "dialog" | "menu") => [...document.querySelectorAll(`[role="${role}"]`)].some((e) => !e.hasAttribute("data-closed") && !e.hasAttribute("data-ending-style"));

/** A press as a mouse makes it: down, then its click. */
const press = (face: HTMLButtonElement) =>
  act(async () => {
    face.dispatchEvent(new MouseEvent("pointerdown", { bubbles: true, cancelable: true }));
    await new Promise((r) => setTimeout(r, 0));
    face.click();
  });

async function oneAtATime(face: HTMLButtonElement) {
  // Pressed: its card.
  await press(face);
  await settle();
  expect(shown("dialog")).toBe(true);
  expect(shown("menu")).toBe(false);
  // Its menu, the card open: the card shut.
  await act(async () => void face.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 10, clientY: 10 })));
  await settle();
  expect(shown("menu")).toBe(true);
  expect(shown("dialog")).toBe(false);
  // Its card, the menu open: the menu shut.
  await press(face);
  await settle();
  expect(shown("dialog")).toBe(true);
  expect(shown("menu")).toBe(false);
}

describe("a face's card and menu, one open at a time", () => {

  test("a command's", async () => {
    const m = msgOf({ id: "1", content: "done", user: { id: "iridium", name: "daily" }, created_at: 1, _data: { script: "daily" } } as never)!;
    expect(m.author).toEqual({ kind: "script", name: "daily" });
    const g = grouped(ordered([m], new Map(), []), () => false)[0]!;
    const who = personWho({ id: "home/o1", name: "kumo" } as never, [], [], []);
    const box = await draw(<GroupView g={g} channel="c1" agents={[]} who={who} record={() => {}} call={() => {}} may quoted={() => undefined} bars={() => null} />);
    await oneAtATime(box.querySelector<HTMLButtonElement>("button[aria-label='daily']")!);
  });
});
