// Folder groups shared over a Link (docs/link.md "共享"; src/offers.tsx, manage.tsx LinkDetail):
// the picker in a Link's 共享, none at first, changed at once and put back if refused; the same
// picker on another Iridium's pairing card, sent with the answer.
import { Tooltip } from "@base-ui/react/tooltip";
import { QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { api, queryClient } from "../src/api/client";
import type { App, Me, Need, ServerLink, Session } from "../src/api/types.gen";
import { ConfirmCard } from "../src/confirms";
import { t } from "../src/i18n";
import { LinkDetail } from "../src/manage";
import { setCarried } from "../src/store";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const FULL: Me = { id: "home/k1", name: "kumo", app: "home", node: "home", login: "k1", web: true, public: true, admin: true, bash: true, usedToday: 0 };
const LINK: ServerLink = { on: true, id: "l1", name: "Bee", url: "https://bee", app: "ir_bee", connected: true, offered: [{ login: "claude", agent: "claude", state: "ok" }], groups: [] };
const BEE: App = { id: "ir_bee", name: "Bee", type: "iridium", online: true } as App;

const roots: ReturnType<typeof createRoot>[] = [];
async function draw(node: ReactNode): Promise<HTMLDivElement> {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  roots.push(root);
  await act(async () =>
    root.render(
      <QueryClientProvider client={queryClient}>
        <Tooltip.Provider>{node}</Tooltip.Provider>
      </QueryClientProvider>,
    ),
  );
  return host;
}
const click = async (el: Element | null | undefined) => {
  expect(el).toBeTruthy();
  await act(async () => (el as HTMLElement).click());
};
const keyOf = (el: HTMLElement, words: string) => [...el.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === words);
// The groups' line (guest.tsx GrantPicker) and its popover's rows, in the page's portal.
const line = (el: HTMLElement) => [...el.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.startsWith(t("guest.folders")));
const linkLine = (el: HTMLElement) => [...el.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.getAttribute("aria-label") === t("link.groups"));
const rows = () => [...document.body.querySelectorAll<HTMLButtonElement>('[role="group"] button[role="checkbox"]')];
const rowOf = (name: string) => rows().find((b) => b.textContent?.includes(name));
const pick = async (el: HTMLElement, names: string[]) => {
  await click(line(el));
  for (const n of names) await click(rowOf(n));
  await click(keyOf(document.body, t("guest.pick")));
};

beforeEach(() => {
  queryClient.clear();
  localStorage.clear();
  queryClient.setQueryData(["me"], FULL);
  queryClient.setQueryData(["agents"], [{ agent: "claude", modes: [] }]);
  setCarried("list", [{ id: "c1", title: "Alpha", agent: "", cwd: "/w", status: "idle", hosted: false, live: false, updatedAt: 1, channel: true, workspace: 1 } as unknown as Session, { id: "c2", title: "Beta", agent: "", cwd: "/s", status: "idle", hosted: false, live: false, updatedAt: 1, channel: true, workspace: 2 } as unknown as Session]);
  // The folder groups, as the stream carries them: proj and side.
  setCarried("guilds", { guilds: [{ id: 1, name: "proj", path: "/w" }, { id: 2, name: "side", path: "/s" }], folders: [] });
  vi.stubGlobal("fetch", async () => new Response("{}", { status: 404, headers: { "content-type": "application/json" } }));
});
afterEach(() => {
  for (const r of roots.splice(0)) act(() => r.unmount());
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});

describe("a Link's 共享", () => {
  test("none shared at first: the groups' line under the kinds, All + every group offered unchecked; picked, sent at once", async () => {
    const patch = vi.spyOn(api, "patchLink").mockResolvedValue({ ...LINK, all: false, groups: [1] });
    const el = await draw(<LinkDetail l={LINK} peer={BEE} />);
    // Shown directly via unified single-row LinkGroupPicker.
    expect(linkLine(el)!.textContent).toBe(`${t("link.groups")}${t("link.groupsNone")}`);
    await click(linkLine(el));
    // All groups option first, followed by individual folder groups (no standalone channels).
    expect(rows().map((r) => [r.textContent, r.getAttribute("aria-checked")])).toEqual([[t("link.all"), "false"], ["proj", "false"], ["side", "false"]]);
    await click(rowOf("proj"));
    expect(patch).not.toHaveBeenCalled();
    await click(keyOf(document.body, t("guest.pick")));
    expect(patch).toHaveBeenLastCalledWith("l1", { all: false, groups: [1] });
    expect(linkLine(el)!.textContent).toBe(`${t("link.groups")}proj`);
  });

  test("group rows show custom group avatar and folder colour tags via FolderMark", async () => {
    setCarried("guilds", {
      guilds: [
        { id: 1, name: "proj", path: "/w", avatar: "/v1/internal/guilds/1/avatar?v=1" },
        { id: 2, name: "side", path: "/s" },
      ],
      folders: [{ path: "/s", color: "blue" }],
    });
    const el = await draw(<LinkDetail l={LINK} peer={BEE} />);
    await click(linkLine(el));

    const projRow = rowOf("proj")!;
    const sideRow = rowOf("side")!;
    expect(projRow.querySelector<HTMLImageElement>("img")?.getAttribute("src")).toBe("/v1/internal/guilds/1/avatar?v=1");
    expect(sideRow.querySelector("img")).toBeNull();
    expect(sideRow.querySelector<HTMLElement>(".g-swap")?.style.color).toBe("var(--tag-blue)");
    expect(sideRow.querySelector(".lucide-folder")).toBeTruthy();
  });

});

describe("another Iridium's pairing card", () => {
  const need: Need = { id: "n1", kind: "app_join", name: "east", code: "123456", createdAt: 1, expiresAt: 2, pair: { name: "east", type: "iridium", back: "https://east" } } as Need;

  test("the groups picked go with the answer; none picked, none", async () => {
    const answer = vi.spyOn(api, "answerConfirm").mockResolvedValue({ id: "n1", kind: "app_join", state: "allowed" } as never);
    const el = await draw(<ConfirmCard c={need} at="x" />);
    await pick(el, ["proj"]);
    await click(keyOf(el, t("confirm.allow")));
    expect(answer).toHaveBeenLastCalledWith("n1", true, { offered: [], groups: [1] });
  });
});

