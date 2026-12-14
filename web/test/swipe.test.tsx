// Mobile session row swipe-to-reveal actions (swipe.tsx, sidebar.tsx): contextual action priority
// (mark done > mark read > pin/unpin) + archive/restore, native CSS Scroll Snap state sync,
// single-open-row coordination, tap-to-dismiss, and Inbox sheet click isolation.
import { Tooltip } from "@base-ui/react/tooltip";
import { QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { api, queryClient } from "../src/api/client";
import type { Session, Side, SideRow } from "../src/api/types.gen";
import { t } from "../src/i18n";
import { reset as resetPending } from "../src/pending";
import { InboxList, Sidebar, sessionSwipeActions } from "../src/sidebar";
import { setCarried } from "../src/store";
import { resetSwipe } from "../src/swipe";
import { buildTree } from "../src/tree";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const LOCAL_ME = { id: "home/o1", name: "kumo", app: "home", node: "home", login: "o1", local: true, public: false, admin: true, bash: true, usedToday: 0 };

const ses = (id: string, extra: Partial<Session> = {}): Session =>
  ({
    id,
    cwd: "/w",
    updatedAt: 1000,
    agent: "claude",
    status: "idle",
    hosted: false,
    live: false,
    workspace: 1,
    channel: true,
    name: `Chat ${id}`,
    ...extra,
  }) as Session;

const sideRow = (id: string, extra: Partial<SideRow> = {}): SideRow => ({
  id,
  title: `Chat ${id}`,
  agent: "claude",
  lamp: "idle",
  updatedAt: 1000,
  ...extra,
});

const side = (extra: Partial<Side> = {}): Side => ({ needs: [], running: [], done: [], favs: [], ...extra });

function mount(node: React.ReactElement) {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  act(() => root.render(node));
  return {
    host,
    unmount: () => {
      act(() => root.unmount());
      host.remove();
    },
  };
}

describe("sessionSwipeActions", () => {
  beforeEach(() => {
    resetPending();
    vi.restoreAllMocks();
  });

  test("prioritizes mark done > mark read > pin/unpin alongside archive", () => {
    const needBoth = sessionSwipeActions(ses("a", { needs: "confirm plan" }), { full: true, unread: 3, at: true });
    expect(needBoth.map((x) => [x.key, x.label, x.tone])).toEqual([
      ["done", t("menu.markDone"), "done"],
      ["archive", t("menu.archive"), "archive"],
    ]);

    const unreadOnly = sessionSwipeActions(ses("b"), { full: true, unread: 2, at: false });
    expect(unreadOnly.map((x) => [x.key, x.label, x.tone])).toEqual([
      ["read", t("menu.markRead"), "read"],
      ["archive", t("menu.archive"), "archive"],
    ]);

    const atOnly = sessionSwipeActions(ses("c"), { full: true, unread: 0, at: true });
    expect(atOnly.map((x) => [x.key, x.label, x.tone])).toEqual([
      ["read", t("menu.markRead"), "read"],
      ["archive", t("menu.archive"), "archive"],
    ]);

    const idle = sessionSwipeActions(ses("d"), { full: true, unread: 0, at: false });
    expect(idle.map((x) => [x.key, x.label, x.tone])).toEqual([
      ["pin", t("menu.pin"), "pin"],
      ["archive", t("menu.archive"), "archive"],
    ]);

    const pinned = sessionSwipeActions(ses("e", { pinned: true }), { full: true, unread: 0, at: false });
    expect(pinned.map((x) => [x.key, x.label, x.tone])).toEqual([
      ["unpin", t("menu.unpin"), "pin"],
      ["archive", t("menu.archive"), "archive"],
    ]);
  });

  test("handles archived, gone, guest, and far-node sessions", () => {
    expect(sessionSwipeActions(ses("a", { archived: true }), { full: true, unread: 0, at: false }).map((x) => x.key)).toEqual(["unarchive"]);
    expect(sessionSwipeActions(ses("b", { archived: true, gone: true }), { full: true, unread: 0, at: false }).map((x) => x.key)).toEqual(["recheck"]);
    expect(sessionSwipeActions(ses("c"), { full: false, unread: 0, at: false }).map((x) => x.key)).toEqual(["pin"]);
    expect(sessionSwipeActions(ses("d", { archived: true }), { full: false, unread: 0, at: false })).toEqual([]);
    expect(sessionSwipeActions(ses("peer/ch1"), { full: false, unread: 1, at: false }).map((x) => x.key)).toEqual(["read", "archive"]);
  });

  test("runs the same API mutations as sessionActions", async () => {
    const patchChannel = vi.spyOn(api, "patchChannel").mockResolvedValue(undefined as never);
    const patch = vi.spyOn(api, "patch").mockResolvedValue(undefined as never);
    const read = vi.spyOn(api, "read").mockResolvedValue(undefined as never);

    const sNeed = ses("s1", { needs: "review" });
    setCarried("list", [sNeed]);
    const actsNeed = sessionSwipeActions(sNeed, { full: true, unread: 0, at: false });
    actsNeed[0]!.run();
    actsNeed[1]!.run();
    await Promise.resolve();
    expect(patchChannel).toHaveBeenCalledWith("s1", { need: "" });
    expect(patch).toHaveBeenCalledWith("s1", { archived: true }, true);

    const sUnread = ses("s2");
    setCarried("list", [sUnread]);
    sessionSwipeActions(sUnread, { full: true, unread: 4, at: false })[0]!.run();
    await Promise.resolve();
    expect(read).toHaveBeenCalledWith("s2", expect.any(Number));

    const sPin = ses("s3");
    setCarried("list", [sPin]);
    sessionSwipeActions(sPin, { full: true, unread: 0, at: false })[0]!.run();
    await Promise.resolve();
    expect(patch).toHaveBeenCalledWith("s3", { pinned: true }, true);
  });
});

describe("mobile SwipeRow integration", () => {
  beforeEach(() => {
    resetPending();
    resetSwipe();
    vi.restoreAllMocks();
    setCarried("side", undefined);
    setCarried("unread", {});
    setCarried("ats", {});
    vi.spyOn(api, "favorites").mockResolvedValue({ channels: [] });
    vi.spyOn(api, "apps").mockResolvedValue({ apps: [], logins: [], invites: [] });
    vi.spyOn(api, "me").mockResolvedValue(LOCAL_ME as never);
    vi.spyOn(api, "workspaces").mockResolvedValue([]);
    vi.spyOn(api, "settings").mockResolvedValue({} as never);
    queryClient.setQueryData(["me"], LOCAL_ME);
  });

  afterEach(() => {
    resetSwipe();
  });

  function renderSidebar(phone: boolean, sessions: Session[], onSelect = vi.fn()) {
    setCarried("list", sessions);
    const tree = buildTree(sessions, [{ id: 1, name: "proj", path: "/w" }], "未归类", 0);
    return mount(
      <QueryClientProvider client={queryClient}>
        <Tooltip.Provider>
          <Sidebar
            tree={tree}
            expanded={() => true}
            toggle={() => {}}
            more={() => 0}
            showMore={() => {}}
            foldBack={() => {}}
            selected=""
            onSelect={onSelect}
            phone={phone}
            searching={false}
            search={null}
            onSearch={() => {}}
            confirms={[]}
            onConfirm={() => {}}
            wsPlus={(_w, el) => el}
            me={null}
            chatCode={() => {}}
            panelsCode={() => {}}
          />
        </Tooltip.Provider>
      </QueryClientProvider>,
    );
  }

  test("renders swipe rows on mobile layout only, never on desktop", () => {
    const sessions = [ses("s1"), ses("s2", { needs: "check" })];
    const desktop = renderSidebar(false, sessions);
    expect(desktop.host.querySelectorAll("[data-swipe-row]").length).toBe(0);
    desktop.unmount();

    const mobile = renderSidebar(true, sessions);
    const rows = mobile.host.querySelectorAll<HTMLElement>("[data-swipe-row]");
    expect(rows.length).toBe(2);
    // At rest, revealed action buttons are removed from keyboard tab order.
    const buttons = mobile.host.querySelectorAll<HTMLButtonElement>("[data-swipe-action]");
    expect(buttons.length).toBe(4);
    for (const b of buttons) expect(b.tabIndex).toBe(-1);
    mobile.unmount();
  });

  test("swipe open toggles tabIndex, closes other open row, dismisses on content tap, and runs actions", async () => {
    const patch = vi.spyOn(api, "patch").mockResolvedValue(undefined as never);
    const onSelect = vi.fn();
    const sessions = [ses("s1", { updatedAt: 2000 }), ses("s2", { updatedAt: 1000 })];
    const { host, unmount } = renderSidebar(true, sessions, onSelect);

    const [row1, row2] = [...host.querySelectorAll<HTMLElement>("[data-swipe-row]")];
    expect(row1).toBeTruthy();
    expect(row2).toBeTruthy();
    // happy-dom's scrollTo stub does not mutate scrollLeft; simulate native scrollTo completion.
    const wireScrollTo = (el: HTMLElement) =>
      vi.spyOn(el, "scrollTo").mockImplementation((arg?: ScrollToOptions | number) => {
        el.scrollLeft = typeof arg === "number" ? arg : (arg?.left ?? 0);
      });
    const scrollTo1 = wireScrollTo(row1!);
    wireScrollTo(row2!);

    // Simulate swiping row1 open past half of the action panel.
    act(() => {
      row1!.scrollLeft = 140;
      row1!.dispatchEvent(new Event("scrollend"));
    });
    expect(row1!.hasAttribute("data-swipe-open")).toBe(true);
    for (const b of row1!.querySelectorAll<HTMLButtonElement>("[data-swipe-action]")) {
      expect(b.tabIndex).toBe(0);
    }

    // Tapping row1's content while open closes it without opening the session.
    const row1Item = row1!.querySelector<HTMLElement>('[role="treeitem"]')!;
    act(() => {
      row1Item.click();
    });
    expect(onSelect).not.toHaveBeenCalled();
    expect(row1!.hasAttribute("data-swipe-open")).toBe(false);
    expect(scrollTo1).toHaveBeenCalledWith({ left: 0, behavior: "smooth" });
    expect(row1!.scrollLeft).toBe(0);

    // Re-open row1, then open row2 -> row1 closes automatically.
    act(() => {
      row1!.dispatchEvent(new Event("pointerdown"));
      row1!.scrollLeft = 140;
      row1!.dispatchEvent(new Event("scrollend"));
    });
    expect(row1!.hasAttribute("data-swipe-open")).toBe(true);
    act(() => {
      row2!.dispatchEvent(new Event("pointerdown"));
      row2!.scrollLeft = 140;
      row2!.dispatchEvent(new Event("scrollend"));
    });
    expect(row1!.hasAttribute("data-swipe-open")).toBe(false);
    expect(row1!.scrollLeft).toBe(0);
    expect(row2!.hasAttribute("data-swipe-open")).toBe(true);

    // Clicking Archive on row2 runs the archive patch without selecting the row.
    const archiveBtn = row2!.querySelector<HTMLButtonElement>('[data-swipe-action="archive"]')!;
    await act(async () => {
      archiveBtn.click();
      await Promise.resolve();
    });
    expect(patch).toHaveBeenCalledWith("s2", { archived: true }, true);
    expect(onSelect).not.toHaveBeenCalled();

    unmount();
  });

  test("mobile Inbox sheet supports swipe actions without closing the sheet", async () => {
    const patchChannel = vi.spyOn(api, "patchChannel").mockResolvedValue(undefined as never);
    const sNeed = ses("n1", { needs: "reply needed" });
    const sDone = ses("d1");
    setCarried("list", [sNeed, sDone]);
    setCarried("side", side({ needs: [sideRow("n1", { needs: "reply needed", mine: true })], done: [sideRow("d1")] }));

    const close = vi.fn();
    const onSelect = vi.fn();
    const { host, unmount } = mount(
      <QueryClientProvider client={queryClient}>
        <Tooltip.Provider>
          <InboxList sheet selected="" onSelect={onSelect} onConfirm={() => {}} chatCode={() => {}} close={close} />
        </Tooltip.Provider>
      </QueryClientProvider>,
    );

    const swipeRows = [...host.querySelectorAll<HTMLElement>("[data-swipe-row]")];
    expect(swipeRows.length).toBe(2);
    const needRow = swipeRows[0]!;
    vi.spyOn(needRow, "scrollTo").mockImplementation((arg?: ScrollToOptions | number) => {
      needRow.scrollLeft = typeof arg === "number" ? arg : (arg?.left ?? 0);
    });
    const doneBtn = needRow.querySelector<HTMLButtonElement>('[data-swipe-action="done"]')!;
    expect(doneBtn).toBeTruthy();

    act(() => {
      needRow.scrollLeft = 140;
      needRow.dispatchEvent(new Event("scrollend"));
    });
    await act(async () => {
      doneBtn.click();
      await Promise.resolve();
    });

    expect(patchChannel).toHaveBeenCalledWith("n1", { need: "" });
    expect(close).not.toHaveBeenCalled();
    expect(onSelect).not.toHaveBeenCalled();
    // Optimistically cleared from Inbox needs while keeping the remaining done row interactive.
    expect(host.querySelectorAll("[data-swipe-row]").length).toBe(1);

    // Clicking the remaining closed row in Inbox still selects it and closes the sheet.
    const item = host.querySelector<HTMLElement>('[data-swipe-row] [role="treeitem"]')!;
    act(() => {
      item.click();
    });
    expect(onSelect).toHaveBeenCalledWith("d1");
    expect(close).toHaveBeenCalledTimes(1);

    unmount();
  });
});
