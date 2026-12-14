// Standalone mixed Inbox & Favorites window (web/src/appwin/hub.tsx).
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, test } from "vitest";
import { Hub } from "../src/appwin/hub";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

afterEach(() => {
  delete (window as unknown as { _wails?: unknown })._wails;
  window.location.hash = "";
  document.body.innerHTML = "";
});

const tell = (detail: unknown) => window.dispatchEvent(new CustomEvent("ir-app", { detail }));

describe("standalone Hub window (Inbox & Favorites)", () => {
  test("renders multi-server Inbox & Favorites, filters by server, and hides empty favorites", async () => {
    const calls: string[] = [];
    (window as unknown as { _wails: { invoke: (m: string) => void } })._wails = {
      invoke: (m) => calls.push(m),
    };
    window.location.hash = "#hub:inbox";

    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    await act(async () => root.render(<Hub />));

    expect(calls).toContain('ir:hub:{"op":"hello"}');

    await act(async () => {
      tell({
        os: "linux",
        lang: "zh",
        theme: "light",
        servers: [
          {
            url: "http://127.0.0.1:7810",
            title: "此电脑",
            local: true,
            up: true,
            side: {
              needs: [{ id: "c1", title: "本地审批", lamp: "waiting", asked: true, updatedAt: 200 }],
              done: [{ id: "c2", title: "已完成任务", lamp: "idle", unread: 2, updatedAt: 150 }],
              running: [{ id: "c3", title: "构建中", lamp: "running", updatedAt: 180 }],
              favs: [],
              asks: 0,
            },
          },
          {
            url: "https://beta.example",
            title: "Beta",
            up: true,
            side: {
              needs: [{ id: "r1", title: "远端提及", lamp: "idle", at: "me", unread: 1, updatedAt: 250 }],
              done: [],
              running: [],
              favs: [{ id: "f1", title: "常驻频道", lamp: "idle", updatedAt: 100 }],
              asks: 2,
            },
          },
        ],
      });
    });

    // Inbox tab shows needs, requests, done, and running across both servers.
    expect(host.textContent).toContain("需要你");
    expect(host.textContent).toContain("远端提及");
    expect(host.textContent).toContain("本地审批");
    expect(host.textContent).toContain("2 条请求");
    expect(host.textContent).toContain("已完成任务");
    expect(host.textContent).toContain("构建中");

    // Click a row -> asks desktop to open it in its server pane.
    const remoteNeed = host.querySelector<HTMLButtonElement>('[data-hub-row="inbox:https://beta.example#r1"] button')!;
    await act(async () => remoteNeed.click());
    expect(calls).toContain('ir:hub:{"op":"open","server":"https://beta.example","id":"r1"}');

    // Click mark all read -> sends read-all for unread done items.
    const readAll = host.querySelector<HTMLButtonElement>('button[aria-label="全部标为已读"]')!;
    await act(async () => readAll.click());
    expect(calls).toContain('ir:hub:{"op":"read-all","items":[{"server":"http://127.0.0.1:7810","id":"c2"}]}');

    // Switch to Favorites tab -> shows Beta's favorite.
    const favTab = Array.from(host.querySelectorAll<HTMLButtonElement>('[role="tab"]')).find((b) =>
      b.textContent?.includes("收藏"),
    )!;
    await act(async () => favTab.click());
    expect(host.textContent).toContain("常驻频道");

    // Filter to 此电脑 (which has 0 favorites) -> empty state, no empty section headers.
    const localFilter = Array.from(host.querySelectorAll<HTMLButtonElement>("button")).find(
      (b) => b.textContent?.trim() === "Ir此电脑" || b.textContent?.includes("此电脑"),
    )!;
    await act(async () => localFilter.click());
    expect(host.textContent).toContain("暂无收藏");
    expect(host.querySelector("[data-hub-row]")).toBeNull();

    await act(async () => root.unmount());
  });
});
