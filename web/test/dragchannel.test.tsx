// A channel's row dragged out of the sidebar onto another chat (kumo, 2026-12-08): its row carries
// the channel (SESSION_DRAG, its ID; another Iridium's by "<node>/<id>"), and the chat's composer
// names it as a session is named, [title](ir:session/<id>), a chip that opens it. Rows still move
// among those beside them; another Iridium's row and a search's go only to a chat (reorder.ts AWAY).
import { Tooltip } from "@base-ui/react/tooltip";
import { QueryClientProvider } from "@tanstack/react-query";
import { act, createRef } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { api, queryClient, knowMe } from "../src/api/client";
import type { App, Session, SessionState, Workspace } from "../src/api/types.gen";
import { Composer, type ComposerHandle } from "../src/chat/composer";
import { mentionOf } from "../src/chat/mention";
import { fromSatori, mentions, SESSION_DRAG } from "../src/chat/refs";
import { nodeRowOf, nodeRowsQ, type NodeRows } from "../src/noderows";
import { AWAY, dropTarget, endDrag, startDrag, touchDrag } from "../src/reorder";
import { Sidebar } from "../src/sidebar";
import { setCarried } from "../src/store";
import { buildTree, withNodes } from "../src/tree";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const S = (id: string, workspace: number, more: Partial<Session> = {}): Session => ({ id, agent: "claude", cwd: "/w", status: "idle", hosted: true, live: false, updatedAt: 1, title: id, workspace, channel: true, ...more });
const ws: Workspace[] = [{ id: 1, name: "proj", path: "/w" }];
const ACCESS = S("88baf9d5-0c1e-4a43-9d2e-6b0f6d1f2a11", 1, { title: "computer 接入条件", updatedAt: 3 });
const OTHER = S("632a2656-742d-4b79-89a5-80d2ec1828d8", 1, { title: "Target", updatedAt: 2 });
const BEE: NodeRows = { guilds: [{ id: 1, name: "theirs", path: "", node: "bee" }], channels: [S("bee/9f1c2d3e-77aa-4b1c-8d2e-0a1b2c3d4e5f", 1, { cwd: "", node: "bee", title: "远端频道" })] };
const BEE_APP = { id: "bee", name: "Bee", type: "iridium", online: true, usedToday: 0 } as App;

const drag = (type: string, el: Element, dt: DataTransfer) => {
  const e = new DragEvent(type, { bubbles: true, cancelable: true, clientX: 5, clientY: 5 });
  // happy-dom's DragEvent leaves out the init's dataTransfer.
  Object.defineProperty(e, "dataTransfer", { value: dt });
  el.dispatchEvent(e);
  return e;
};

afterEach(() => {
  endDrag();
  vi.restoreAllMocks();
  queryClient.clear();
  document.body.innerHTML = "";
});

beforeEach(() => {
  knowMe({ id: "home/k1", app: "home", login: "k1" });
  vi.spyOn(api, "favorites").mockResolvedValue({ channels: [] });
  vi.spyOn(api, "apps").mockResolvedValue({ apps: [BEE_APP], logins: [], invites: [] });
  vi.spyOn(api, "workspaces").mockResolvedValue([]);
  vi.spyOn(api, "settings").mockResolvedValue({} as never);
  queryClient.setQueryData(["me"], { id: "me", app: "home", login: "me", local: true, admin: true, bash: true });
  queryClient.setQueryData(["apps"], { apps: [BEE_APP], logins: [], invites: [] });
  queryClient.setQueryData(nodeRowsQ.queryKey, BEE);
  setCarried("list", [ACCESS, OTHER]);
});

async function sidebar() {
  const tree = withNodes(buildTree([ACCESS, OTHER], ws, "未归类", 0, new Map()), BEE.guilds, BEE.channels);
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  await act(async () =>
    root.render(
      <QueryClientProvider client={queryClient}>
        <Tooltip.Provider>
          <Sidebar tree={tree} expanded={() => true} toggle={() => {}} more={() => 0} showMore={() => {}} foldBack={() => {}} selected="" onSelect={() => {}} phone={false} searching={false} search={null} onSearch={() => {}} confirms={[]} onConfirm={() => {}} wsPlus={(_w, el) => el} me={null} chatCode={() => {}} panelsCode={() => {}} />
        </Tooltip.Provider>
      </QueryClientProvider>,
    ),
  );
  const row = (id: string) => host.querySelector<HTMLElement>(`[data-flip="s:${id}"]`)!;
  return { row, unmount: () => act(async () => root.unmount()) };
}

describe("a channel's row dragged", () => {
  test("carries the channel: its ID under SESSION_DRAG", async () => {
    const { row, unmount } = await sidebar();
    expect(row(ACCESS.id).getAttribute("draggable")).toBe("true");
    const dt = new DataTransfer();
    await act(async () => void drag("dragstart", row(ACCESS.id), dt));
    expect(dt.getData(SESSION_DRAG)).toBe(ACCESS.id);
    await act(async () => void drag("dragend", row(ACCESS.id), dt));
    await unmount();
  });

  test("reordering is as it was: a row over another of its group is taken there", async () => {
    const { row, unmount } = await sidebar();
    const dt = new DataTransfer();
    await act(async () => void drag("dragstart", row(OTHER.id), dt));
    expect(dt.getData(SESSION_DRAG)).toBe(OTHER.id);
    const over = drag("dragover", row(ACCESS.id), dt);
    expect(over.defaultPrevented).toBe(true);
    await act(async () => void drag("dragend", row(OTHER.id), dt));
    await unmount();
  });
});

describe("the lane no row takes (AWAY)", () => {
  test("a favourite's row takes a session from any lane, but not one dragged only to a chat", () => {
    const fav = dropTarget("s", "x", "fav", () => {}, undefined, true);
    const over = (lane: string) => {
      startDrag({ kind: "s", id: "y", lane });
      const e = { preventDefault: vi.fn(), dataTransfer: {}, currentTarget: { getBoundingClientRect: () => ({ top: 0, height: 10 }) }, clientY: 2 };
      fav.onDragOver(e as never);
      endDrag();
      return e.preventDefault.mock.calls.length > 0;
    };
    expect(over("w1")).toBe(true);
    expect(over(AWAY)).toBe(false);
  });

  test("a finger's drag of it let go over a chat: told to the chat, as a session's is", () => {
    const chat = document.createElement("div");
    document.body.append(chat);
    const got: string[] = [];
    chat.addEventListener("ir-session-drop", (e) => got.push((e as CustomEvent<string>).detail));
    document.elementFromPoint = () => chat;
    const row = document.createElement("div");
    document.body.append(row);
    touchDrag({ kind: "s", id: "bee/9f1c2d3e-77aa-4b1c-8d2e-0a1b2c3d4e5f", lane: AWAY }, row, { x: 1, y: 1 }, 7);
    dispatchEvent(new PointerEvent("pointerup", { pointerId: 7, clientX: 50, clientY: 50 }));
    expect(got).toEqual(["bee/9f1c2d3e-77aa-4b1c-8d2e-0a1b2c3d4e5f"]);
  });
});

describe("dropped on a chat", () => {
  const live = (s: Session) => ({ ...s, messages: [], live: true }) as unknown as SessionState;
  async function composer(at: Session) {
    const ref = createRef<ComposerHandle>();
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    await act(async () =>
      root.render(
        <QueryClientProvider client={queryClient}>
          <Tooltip.Provider>
            <Composer ref={ref} s={live(at)} turn={false} onSent={() => {}} onSentDone={() => {}} cycleMode={() => {}} openModel={() => {}} openMode={() => {}} openUsage={() => {}} openContext={() => false} />
          </Tooltip.Provider>
        </QueryClientProvider>,
      ),
    );
    return { ref, host, unmount: () => act(async () => root.unmount()) };
  }

  test("the composer names the channel, a chip of its name; another Iridium's by its whole ID; its own chat nothing", async () => {
    const { ref, host, unmount } = await composer(OTHER);
    await act(async () => ref.current!.name(ACCESS.id));
    await act(async () => ref.current!.name("bee/9f1c2d3e-77aa-4b1c-8d2e-0a1b2c3d4e5f"));
    await act(async () => ref.current!.name(OTHER.id));
    const words = localStorage.getItem(`draft:${OTHER.id}`) ?? "";
    const named = mentions(words).filter((p) => typeof p !== "string");
    expect(named).toMatchObject([
      { kind: "session", id: "88baf9d5", title: "computer 接入条件" },
      { kind: "session", id: "bee/9f1c2d3e-77aa-4b1c-8d2e-0a1b2c3d4e5f", title: "远端频道" },
    ]);
    // In the box, each one piece: its mark, its name.
    expect(host.textContent).toContain("computer 接入条件");
    expect(host.textContent).toContain("远端频道");
    await unmount();
  });

  test("the link as words write it, and as an app's <sharp> of a node's channel reads", () => {
    expect(mentionOf(BEE.channels[0]!, [ACCESS, OTHER])).toBe("[远端频道](ir:session/bee/9f1c2d3e-77aa-4b1c-8d2e-0a1b2c3d4e5f)");
    expect(mentionOf(ACCESS, [ACCESS, OTHER])).toBe("[computer 接入条件](ir:session/88baf9d5)");
    expect(fromSatori('<sharp id="bee/9f1c2d3e-77aa-4b1c-8d2e-0a1b2c3d4e5f" name="远端频道"/>')).toBe("[远端频道](ir:session/bee/9f1c2d3e-77aa-4b1c-8d2e-0a1b2c3d4e5f)");
    expect(nodeRowOf("bee/9f1c2d3e-77aa-4b1c-8d2e-0a1b2c3d4e5f")?.title).toBe("远端频道");
    expect(nodeRowOf(ACCESS.id)).toBeUndefined();
  });
});
