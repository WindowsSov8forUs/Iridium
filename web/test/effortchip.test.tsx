// The effort's chip on a role card (src/chat/meters.tsx EffortBars; docs/前端设计规范.md "空频道",
// "角色页"): a slider of its own. Dragged or tapped, it snaps to a level, its name after it the
// level's as it moves, the card never picked by it; the hand's card then starts at that level (a
// kind's also kept as the level last picked for its model); the board's saves it as the role's,
// put back if refused.
import { QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { api, queryClient } from "../src/api/client";
import type { AgentChoices, AgentInfo, Role } from "../src/api/types.gen";
import { Hand } from "../src/chat/channel/hand";
import { takePicks } from "../src/chat/channel/picks";
import { setLang, t } from "../src/i18n";
import { RoleBoard } from "../src/roleboard";
import { showRole } from "../src/rolesopen";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const LOCAL_ME = { id: "home/o1", name: "kumo", app: "home", node: "home", login: "o1", local: true, public: false, admin: true, bash: true, usedToday: 0 };
const roles: Role[] = [{ id: "r1", name: "Tester", agent: "claude", model: "opus" }];
const claude: AgentChoices = {
  models: [{ value: "opus", name: "Opus", default: true, efforts: ["low", "medium", "high"] }],
  efforts: ["low", "medium", "high"],
};

const roots: ReturnType<typeof createRoot>[] = [];
function draw(node: ReactNode): HTMLDivElement {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  roots.push(root);
  act(() => root.render(<QueryClientProvider client={queryClient}>{node}</QueryClientProvider>));
  return host;
}

beforeEach(() => {
  setLang("zh");
  queryClient.clear();
  queryClient.setQueryData(["me"], LOCAL_ME);
  queryClient.setQueryData(["roles", 0], roles);
  queryClient.setQueryData(["agents"], [{ agent: "claude", name: "Claude" }] as AgentInfo[]);
  queryClient.setQueryData(["agent-choices", "claude", ""], claude);
  vi.spyOn(api, "agentChoices").mockResolvedValue(claude as never);
  vi.stubGlobal("ResizeObserver", class { observe() {} disconnect() {} });
  // The chip's track: 44px from x 0 (its knob's middle runs from 6.5 to 37.5).
  vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockReturnValue({ left: 0, top: 0, width: 44, height: 13, right: 44, bottom: 13, x: 0, y: 0, toJSON() {} } as DOMRect);
  showRole("");
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  for (const r of roots.splice(0)) act(() => r.unmount());
  document.body.innerHTML = "";
  showRole("");
});

const fire = (el: Element, type: string, x: number) => act(() => void el.dispatchEvent(new MouseEvent(type, { bubbles: true, cancelable: true, clientX: x, button: 0 })));
/** A pointer pressed at from, dragged to each of along, let go at the last, as a browser tells it. */
function drag(el: Element, from: number, ...along: number[]) {
  fire(el, "pointerdown", from);
  fire(el, "mousedown", from);
  for (const x of along) fire(el, "pointermove", x);
  const end = along.at(-1) ?? from;
  fire(el, "pointerup", end);
  fire(el, "mouseup", end);
  fire(el, "click", end);
}
/** The queries' news let reach the page (TanStack tells it after a timer). */
const settle = () => act(() => new Promise((ok) => setTimeout(ok, 5)));
const chipOf = (card: Element) => card.querySelector<HTMLElement>('[role="slider"]')!;
const cardOf = (host: Element, name: string) => host.querySelector(`button[aria-label="${name}"]`)!.parentElement!;

test("the hand: a tap on the chip sets the level there; a picked card is picked at it; the keys move it", () => {
  const host = draw(<Hand channel="c2" show />);
  const card = cardOf(host, "Claude");
  const key = card.querySelector("button")!;
  act(() => key.dispatchEvent(new MouseEvent("click", { bubbles: true, detail: 1 })));
  expect(key.getAttribute("aria-pressed")).toBe("true");
  drag(chipOf(card), 22);
  // Still picked (the tap not the card's), now at medium.
  expect(key.getAttribute("aria-pressed")).toBe("true");
  expect(card.textContent).toContain(t("effort.medium"));
  // A kind's: kept as the level last picked for its model, as the + panel keeps it.
  expect(queryClient.getQueryData<AgentChoices>(["agent-choices", "claude", ""])!.picked).toEqual({ opus: "medium" });
  act(() => void chipOf(card).dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowRight", bubbles: true })));
  expect(chipOf(card).getAttribute("aria-valuetext")).toBe(t("effort.high"));
  expect(takePicks("c2").map((c) => c.body)).toEqual([{ agent: "claude", model: "opus", effort: "high" }]);
});

test("the board: a card's chip dragged saves the role's effort at once, put back if refused", async () => {
  let answer: (r: Role) => void = () => {};
  const patched = vi.spyOn(api, "patchRole").mockImplementation((id, p) => new Promise((ok) => (answer = (r) => ok({ ...r, ...p, id }))));
  const host = draw(<RoleBoard />);
  const card = host.querySelector("section")!.querySelector("button")!.parentElement!;
  drag(chipOf(card), 6, 40);
  await settle();
  expect(patched).toHaveBeenCalledTimes(1);
  expect(patched).toHaveBeenCalledWith("r1", { effort: "high" });
  // Shown before the answer; the card not opened.
  expect(card.textContent).toContain(t("effort.high"));
  expect(host.querySelector("section")).not.toBeNull();
  await act(async () => answer(roles[0]!));
  await settle();
  expect(queryClient.getQueryData<Role[]>(["roles", 0])![0]!.effort).toBe("high");

  patched.mockRejectedValueOnce(new Error("no"));
  drag(chipOf(card), 6);
  await settle();
  expect(patched).toHaveBeenLastCalledWith("r1", { effort: "low" });
  expect(queryClient.getQueryData<Role[]>(["roles", 0])![0]!.effort).toBe("high");
  expect(chipOf(card).getAttribute("aria-valuetext")).toBe(t("effort.high"));
});
