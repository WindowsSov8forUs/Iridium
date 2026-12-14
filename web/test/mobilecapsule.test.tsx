// Mobile FileWindow explicit top-right × close button and MobileCapsule three-state behavior:
//   - PHONE FileWindow shows explicit top-right × (no blind-spot data-window-top); desktop .win
//     and PopSurface keep zero × close keys.
//   - State A: live channel pulse (stage + steps), pending approval jump, and idle return.
//   - State B: AgentsBoard phone multi-select takeover with SureKey-parity two-step confirmation.
//   - State C: damped 1:1 vertical swipe-up (>= 36px) dismisses active FileWindow; < 36px cancels;
//              prefers-reduced-motion skips spatial drag transforms while preserving dismissal.
import { Dialog } from "@base-ui/react/dialog";
import { Popover } from "@base-ui/react/popover";
import { QueryClientProvider } from "@tanstack/react-query";
import { act, useRef, useState, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { AgentsBoard } from "../src/agentsboard";
import { managedQ } from "../src/agentsopen";
import { api, queryClient } from "../src/api/client";
import type { ManagedAgent, Me, Need } from "../src/api/types.gen";
import { FileWindow } from "../src/file-window";
import { setLang, t } from "../src/i18n";
import { ChangelogMount, closeChangelog } from "../src/home/version";
import { Home } from "../src/home/home";
import { CompactQuota, compactQuotaBars, pagesOf } from "../src/mobiledock";
import { GroupEdit } from "../src/groupedit";
import { MobileCapsule, setCapsuleBatch, setCapsulePulse } from "../src/mobilecapsule";
import { PhoneDragHandle, usePhonePanelDrag } from "../src/sheet";
import { RoleBoard } from "../src/roleboard";
import { showRole } from "../src/rolesopen";
import { setCarried } from "../src/store";
import { PHONE, PopSurface } from "../src/ui";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const ME: Me = { id: "u1", name: "kumo", app: "", node: "", admin: true, bash: true, usedToday: 0, public: false };
const roots: Root[] = [];

function stubMedia({ phone, reduced = false }: { phone: boolean; reduced?: boolean }) {
  vi.stubGlobal("matchMedia", (q: string) => ({
    matches: (q === PHONE && phone) || (q.includes("prefers-reduced-motion") && reduced),
    media: q,
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
    dispatchEvent: () => false,
  }));
}

function draw(node: ReactNode) {
  const host = document.createElement("div");
  document.body.appendChild(host);
  const root = createRoot(host);
  roots.push(root);
  act(() => {
    root.render(<QueryClientProvider client={queryClient}>{node}</QueryClientProvider>);
  });
  return host;
}

function makeAgents(): ManagedAgent[] {
  const now = new Date();
  const baseToday = new Date(now.getFullYear(), now.getMonth(), now.getDate(), 12, 0).getTime();
  const hour = 3_600_000;
  return [
    { id: "w1", name: "Runner", status: "running", agent: "claude", updatedAt: baseToday - hour, in: [{ id: "c1", name: "Dev" }] },
    { id: "t1", name: "TodayOne", status: "idle", agent: "claude", updatedAt: baseToday - 2 * hour, in: [{ id: "c2", name: "General" }] },
    { id: "t2", name: "TodayTwo", status: "idle", agent: "codex", updatedAt: baseToday - 3 * hour, in: [{ id: "c2", name: "General" }] },
    { id: "old1", name: "OldYear", status: "idle", agent: "claude", updatedAt: new Date("2024-06-01T10:00").getTime() },
  ];
}

function pointer(target: EventTarget, type: string, clientX: number, clientY: number, pointerId = 1) {
  const ev = new PointerEvent(type, {
    bubbles: true,
    cancelable: true,
    clientX,
    clientY,
    pointerId,
    pointerType: "touch",
    button: 0,
  });
  act(() => {
    target.dispatchEvent(ev);
  });
}

beforeEach(() => {
  setLang("zh");
  queryClient.clear();
  queryClient.setQueryData(["me"], ME);
  queryClient.setQueryData(["apps"], { apps: [] });
  setCarried("list", [
    { id: "ch1", name: "Link 单向与名单 0.3.0", agent: "claude", status: "idle", createdAt: 1, updatedAt: 2, channel: true },
  ]);
  setCarried("needs", null);
  setCapsulePulse("ch1", null);
  setCapsuleBatch(null);
  showRole("");
});

afterEach(() => {
  vi.restoreAllMocks();
  for (const r of roots.splice(0)) act(() => r.unmount());
  vi.unstubAllGlobals();
  setCarried("list", null);
  setCarried("needs", null);
  setCapsulePulse("ch1", null);
  setCapsuleBatch(null);
  showRole("");
  document.documentElement.removeAttribute("data-dock-swap");
  document.body.innerHTML = "";
});

describe("FileWindow × close rule and subpage back navigation", () => {
  test("PHONE FileWindow renders explicit top-right × without data-window-top and closes on click", () => {
    stubMedia({ phone: true });
    let closed = 0;
    function Harness() {
      const [open, setOpen] = useState(true);
      return (
        <Dialog.Root open={open} onOpenChange={(o) => { setOpen(o); if (!o) closed++; }}>
          <FileWindow>
            <Dialog.Title>测试窗口</Dialog.Title>
          </FileWindow>
        </Dialog.Root>
      );
    }
    draw(<Harness />);

    expect(document.querySelector("[data-window-top]")).toBeNull();
    const closeBtn = document.querySelector<HTMLButtonElement>("[data-window-close]")!;
    expect(closeBtn).not.toBeNull();
    expect(closeBtn.getAttribute("aria-label")).toBe(t("nav.close"));

    act(() => closeBtn.click());
    expect(closed).toBe(1);
  });

  test("desktop FileWindow renders top-right × while PopSurface keeps zero × close buttons", () => {
    stubMedia({ phone: false });
    draw(
      <>
        <Dialog.Root open>
          <FileWindow>
            <Dialog.Title>桌面窗口</Dialog.Title>
          </FileWindow>
        </Dialog.Root>
        <Popover.Root open>
          <Popover.Trigger>锚点</Popover.Trigger>
          <PopSurface>小菜单内容</PopSurface>
        </Popover.Root>
      </>,
    );

    expect(document.querySelectorAll("[data-window-close]")).toHaveLength(1);
    expect(document.querySelector("[data-window-top]")).toBeNull();
    expect(document.querySelectorAll(`button[aria-label="${t("nav.close")}"]`)).toHaveLength(1);
  });

  test("PHONE PopSurface also keeps zero × close buttons, while RoleBoard child detail keeps top-left ‹ back", () => {
    stubMedia({ phone: true });
    queryClient.setQueryData(["roles", 0], [{ id: "r1", name: "设计角色", agent: "claude", persona: "UI" }]);
    queryClient.setQueryData(["agents"], [{ agent: "claude", name: "Claude", modes: [] }]);
    queryClient.setQueryData(["choices", "claude", "roles"], { models: [], efforts: [] });
    queryClient.setQueryData(["choices", "claude", ""], { models: [], efforts: [] });
    queryClient.setQueryData(["personas"], []);
    showRole("r1");

    draw(
      <>
        <Popover.Root open>
          <Popover.Trigger>锚点</Popover.Trigger>
          <PopSurface>手机小弹层</PopSurface>
        </Popover.Root>
        <Dialog.Root open>
          <FileWindow size="l">
            <RoleBoard />
          </FileWindow>
        </Dialog.Root>
      </>,
    );

    // Only FileWindow has ×, never PopSurface.
    expect(document.querySelectorAll("[data-window-close]")).toHaveLength(1);
    const backBtn = [...document.querySelectorAll("button")].find((b) => b.textContent?.trim() === t("role.title"))!;
    expect(backBtn).not.toBeUndefined();
    act(() => backBtn.click());
    expect(document.querySelector("h2")?.textContent).toContain(t("role.title"));
  });
});

describe("MobileCapsule States A, B, and C", () => {
  test("fixed dock stays unchanged across FileWindow, live channel work, and pending approvals", () => {
    stubMedia({ phone: true });
    function Harness() {
      const [open, setOpen] = useState(true);
      return (
        <>
          <Dialog.Root open={false}>
            <FileWindow>
              <Dialog.Title>未打开的前置窗口</Dialog.Title>
            </FileWindow>
          </Dialog.Root>
          <Dialog.Root open={open} onOpenChange={setOpen}>
            <FileWindow>
              <Dialog.Title>用量</Dialog.Title>
            </FileWindow>
          </Dialog.Root>
          <Dialog.Root open={false}>
            <FileWindow>
              <Dialog.Title>未打开的后置窗口</Dialog.Title>
            </FileWindow>
          </Dialog.Root>
          <MobileCapsule under={{ name: "chat", id: "ch1" }} onConfirm={() => {}} />
        </>
      );
    }
    draw(<Harness />);

    const cap = document.querySelector<HTMLElement>("[data-mobile-capsule]")!;
    expect(cap).not.toBeNull();
    expect(cap.querySelector("[data-capsule-state='idle']")).not.toBeNull();
    expect(cap.querySelector("[data-dock-key='quota']")).not.toBeNull();
    expect(cap.querySelector("[data-dock-key='game']")).not.toBeNull();
    expect(cap.querySelector("[data-dock-key='version']")).not.toBeNull();
    expect(cap.querySelector("[data-dock-key='return']")).toBeNull();

    // Channel pulse and pending approvals never hijack the fixed bottom dock.
    act(() => {
      setCapsulePulse("ch1", {
        work: { status: "running", who: "主程_Riku", stage: "思考中", steps: 3 },
      });
    });
    expect(cap.querySelector("[data-capsule-state='pulse']")).toBeNull();
    expect(cap.querySelector("[data-capsule-state='idle']")).not.toBeNull();

    const need: Need = { id: "n1", kind: "app_join", name: "Otae-1 请求接入", asker: "Otae-1", createdAt: 1, expiresAt: 999999 };
    act(() => {
      setCarried("needs", { pending: [need] });
    });
    expect(cap.querySelector("[data-capsule-state='approval']")).toBeNull();
    expect(cap.querySelector("[data-capsule-state='idle']")).not.toBeNull();
  });

  test("AgentsBoard keeps inline multi-select footer with SureKey confirmation while MobileCapsule stays fixed", async () => {
    stubMedia({ phone: true });
    queryClient.setQueryData(managedQ(ME).queryKey, makeAgents());
    vi.spyOn(api, "managedAgents").mockResolvedValue(makeAgents());
    const archiveSpy = vi.spyOn(api, "archiveAgents").mockResolvedValue({ ids: ["t2", "old1"] } as never);

    draw(
      <>
        <Dialog.Root open>
          <FileWindow size="s">
            <AgentsBoard me={ME} close={() => {}} />
          </FileWindow>
        </Dialog.Root>
        <MobileCapsule under={{ name: "chat", id: "ch1" }} onConfirm={() => {}} />
      </>,
    );

    const dialog = document.querySelector<HTMLElement>("[role='dialog']")!;
    const cap = document.querySelector<HTMLElement>("[data-mobile-capsule]")!;

    // Enter multi-select and pick TodayTwo + older (2 rows across 1 channel).
    const multiBtn = [...dialog.querySelectorAll("button")].find((b) => b.textContent === t("msg.pick"))!;
    act(() => multiBtn.click());
    const olderBtn = dialog.querySelector<HTMLButtonElement>(`button[aria-label="${t("managed.pickOlder")} TodayTwo"]`)!;
    act(() => olderBtn.click());

    // MobileCapsule stays on the fixed dock; AgentsBoard renders its own inline [data-agent-actions].
    expect(cap.querySelector("[data-agent-actions]")).toBeNull();
    expect(cap.querySelector("[data-capsule-state='idle']")).not.toBeNull();
    const actions = dialog.querySelector<HTMLElement>("[data-agent-actions]")!;
    expect(actions).not.toBeNull();
    expect(actions.textContent).toContain(t("managed.picked", { n: 2 }));

    const archiveBtn = () => [...dialog.querySelectorAll<HTMLButtonElement>("[data-agent-actions] button")].at(-1)!;
    expect(archiveBtn().textContent).toContain(t("managed.archive"));

    // First click arms confirmation in place without calling API.
    act(() => {
      archiveBtn().focus();
      archiveBtn().click();
    });
    expect(archiveSpy).not.toHaveBeenCalled();
    expect(archiveBtn().textContent).toContain(t("managed.confirm", { n: 2 }));

    // Blurring the armed button disarms it back to the initial action label.
    act(() => {
      archiveBtn().blur();
    });
    expect(archiveBtn().textContent).toContain(t("managed.archive"));

    // Re-arm and confirm on second press -> executes archiveAgents cleanly.
    act(() => archiveBtn().click());
    expect(archiveBtn().textContent).toContain(t("managed.confirm", { n: 2 }));
    await act(async () => {
      archiveBtn().click();
    });
    expect(archiveSpy).toHaveBeenCalledWith(["t2", "old1"], true);
    expect(cap.querySelector("[data-capsule-state='idle']")).not.toBeNull();
  });

  test("State C damped 1:1 swipe-up cancels under 36px and dismisses at >= 36px", () => {
    stubMedia({ phone: true, reduced: false });
    let closed = 0;
    function Harness() {
      const [open, setOpen] = useState(true);
      return (
        <>
          <Dialog.Root open={open} onOpenChange={(o) => { setOpen(o); if (!o) closed++; }}>
            <FileWindow>
              <Dialog.Title>设置</Dialog.Title>
            </FileWindow>
          </Dialog.Root>
          <MobileCapsule under={{ name: "chat", id: "ch1" }} onConfirm={() => {}} />
        </>
      );
    }
    draw(<Harness />);

    const popup = document.querySelector<HTMLElement>("[role='dialog']")!;
    const cap = document.querySelector<HTMLElement>("[data-mobile-capsule]")!;

    // 1. Sub-threshold upward drag (24px < 36px) tracks 1:1 on popup while keeping dock stationary.
    pointer(cap, "pointerdown", 180, 800);
    pointer(window, "pointermove", 180, 776);
    expect(popup.style.transform).toContain("translateY(-24px)");
    expect(cap.style.transform).toBe("");
    pointer(window, "pointerup", 180, 776);
    expect(closed).toBe(0);
    expect(popup.style.transform).toBe("");
    expect(cap.style.transform).toBe("");

    // 2. Threshold upward drag (40px >= 36px) dismisses the active FileWindow without moving dock.
    pointer(cap, "pointerdown", 180, 800);
    pointer(window, "pointermove", 180, 760);
    expect(cap.style.transform).toBe("");
    pointer(window, "pointerup", 180, 760);
    expect(closed).toBe(1);
  });

  test("State C under prefers-reduced-motion omits spatial transform while still dismissing at >= 36px", () => {
    stubMedia({ phone: true, reduced: true });
    let closed = 0;
    function Harness() {
      const [open, setOpen] = useState(true);
      return (
        <>
          <Dialog.Root open={open} onOpenChange={(o) => { setOpen(o); if (!o) closed++; }}>
            <FileWindow>
              <Dialog.Title>设置</Dialog.Title>
            </FileWindow>
          </Dialog.Root>
          <MobileCapsule under={{ name: "home" }} onConfirm={() => {}} />
        </>
      );
    }
    draw(<Harness />);

    const popup = document.querySelector<HTMLElement>("[role='dialog']")!;
    const cap = document.querySelector<HTMLElement>("[data-mobile-capsule]")!;

    pointer(cap, "pointerdown", 180, 800);
    pointer(window, "pointermove", 180, 756);
    expect(popup.style.transform).toBe("");
    expect(Number(popup.style.opacity)).toBeLessThan(1);
    pointer(window, "pointerup", 180, 756);
    expect(closed).toBe(1);
  });

  test("renders permanent useful dock controls while Sheet is open and supports swipe-down dismissal", () => {
    stubMedia({ phone: true });
    queryClient.setQueryData(["me"], { ...ME, local: true, shell: true });
    queryClient.setQueryData(["apps"], { apps: [{ id: "h1", name: "host", host: true, online: true, usedToday: 0 }], logins: [], invites: [] });
    let sheetCloses = 0;
    let openedFiles = 0;
    draw(
      <MobileCapsule
        under={{ name: "home" }}
        onConfirm={() => {}}
        sheetOpen
        onSheet={() => { sheetCloses++; }}
        onOpenFiles={() => { openedFiles++; }}
      />,
    );

    const cap = document.querySelector<HTMLElement>("[data-mobile-capsule]")!;
    expect(cap).not.toBeNull();
    // Flush Sheet owns a full paper floor to bottom:0, so no stage veil may paint over Home's dock.
    expect(document.querySelector(".phone-stage-veil")).toBeNull();
    expect(cap.hasAttribute("data-dock-steady")).toBe(true);
    const sheetBtn = cap.querySelector<HTMLButtonElement>("[data-dock-key='sheet']")!;
    expect(sheetBtn.getAttribute("aria-pressed")).toBe("true");
    expect(cap.querySelector("[data-dock-key='quota']")).not.toBeNull();
    expect(cap.querySelector("[data-dock-key='term']")).not.toBeNull();
    expect(cap.querySelector("[data-dock-key='game']")).not.toBeNull();
    expect(cap.querySelector("[data-dock-key='version']")).not.toBeNull();
    const filesBtn = cap.querySelector<HTMLButtonElement>("[data-dock-key='files']")!;
    expect(filesBtn.getAttribute("aria-label")).toBe(t("home.files"));

    act(() => filesBtn.click());
    expect(openedFiles).toBe(1);
    expect(sheetCloses).toBe(1);
    expect(document.documentElement.hasAttribute("data-dock-swap")).toBe(true);

    pointer(cap, "pointerdown", 180, 760);
    pointer(window, "pointermove", 180, 804);
    pointer(window, "pointerup", 180, 804);
    expect(sheetCloses).toBe(2);
  });

  test("FileWindow keepMounted preserves panel DOM while hidden and excludes it from active dock host", async () => {
    stubMedia({ phone: true });
    let toggle!: (v: boolean) => void;
    function Harness() {
      const [open, setOpen] = useState(true);
      toggle = setOpen;
      return (
        <>
          <Dialog.Root open={open} onOpenChange={setOpen}>
            <FileWindow keepMounted>
              <Dialog.Title>常驻窗口</Dialog.Title>
              <div data-kept-body="">ready</div>
            </FileWindow>
          </Dialog.Root>
          <MobileCapsule under={{ name: "home" }} onConfirm={() => {}} />
        </>
      );
    }
    draw(<Harness />);

    expect(document.querySelector("[data-kept-body]")?.textContent).toBe("ready");
    expect(document.querySelector(".phone-stage-veil")).toBeNull();
    expect(document.querySelector("[data-mobile-capsule]")?.hasAttribute("data-dock-steady")).toBe(true);

    await act(async () => {
      toggle(false);
      await new Promise((r) => setTimeout(r, 30));
    });
    // Panel DOM stays mounted (closed/hidden) for instant reopen without remount flash.
    expect(document.querySelector("[data-kept-body]")?.textContent).toBe("ready");
    const popup = document.querySelector<HTMLElement>("[role='dialog']")!;
    expect(popup.hasAttribute("data-closed") || popup.hidden).toBe(true);
    expect(document.querySelector("[data-mobile-capsule]")).toBeNull();
  });

  test("compactQuotaBars merges multi-agent windows into two rows via barRows", () => {
    expect(compactQuotaBars(undefined)).toEqual([null, null]);
    expect(
      compactQuotaBars([
        { agent: "claude", group: "session", percent: 18 },
        { agent: "claude", group: "weekly", percent: 51 },
        { agent: "codex", group: "five_hour", percent: 64 },
        { agent: "codex", group: "seven_day", percent: 30 },
      ]),
    ).toEqual([64, 51]);
  });

  test("clicking 历史 in MobileCapsule VersionKey opens the shared ChangelogMount window", () => {
    stubMedia({ phone: true });
    closeChangelog();
    queryClient.setQueryData(["changelog"], [{ version: "0.3.0", zh: [{ kind: "added", text: "统一底栏" }], en: [{ kind: "added", text: "Unified dock" }] }]);
    queryClient.setQueryData(["home"], { version: "0.3.0", days: [], online: [], quota: [] });
    let sheetCloses = 0;

    draw(
      <>
        <ChangelogMount />
        <MobileCapsule under={{ name: "home" }} onConfirm={() => {}} sheetOpen onSheet={() => { sheetCloses++; }} />
      </>,
    );

    const verBtn = document.querySelector<HTMLButtonElement>("[data-mobile-capsule] [data-dock-key='version']")!;
    expect(verBtn).not.toBeNull();
    act(() => verBtn.click());
    const histBtn = [...document.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === t("home.history"))!;
    expect(histBtn).not.toBeNull();
    act(() => histBtn.click());

    expect(sheetCloses).toBe(1);
    expect(document.querySelector("[role='dialog']")?.textContent).toContain("统一底栏");
    act(() => closeChangelog());
  });

  test("horizontally scrollable bottom dock prioritizes Inbox, Terminal, Settings, Quota ahead of Search, Files, Game, Version without Plus", () => {
    stubMedia({ phone: true });
    queryClient.setQueryData(["me"], { ...ME, local: true, shell: true });
    queryClient.setQueryData(["apps"], { apps: [{ id: "h1", name: "host", host: true, online: true, usedToday: 0 }], logins: [], invites: [] });
    let searched = 0;
    let openedSettings = 0;
    let sheetCloses = 0;
    draw(
      <MobileCapsule
        under={{ name: "home" }}
        onConfirm={() => {}}
        sheetOpen
        onSheet={() => { sheetCloses++; }}
        dockExtras={{
          inbox: <button type="button" data-dock-key="inbox">inbox</button>,
          searching: false,
          onSearch: () => { searched++; },
          onSettings: () => { openedSettings++; },
        }}
      />,
    );

    const cap = document.querySelector<HTMLElement>("[data-mobile-capsule]")!;
    const rail = cap.querySelector<HTMLElement>("[data-dock-rail]")!;
    expect(rail).not.toBeNull();
    expect(rail.className).toContain("snap-x");
    expect(rail.className).toContain("overflow-x-auto");
    // [≡] stays pinned outside the horizontal snap pager.
    expect(rail.querySelector("[data-dock-key='sheet']")).toBeNull();
    expect(cap.querySelector("[data-dock-key='sheet']")).not.toBeNull();
    expect(pagesOf([46, 46, 46, 62, 46, 46, 46, 64], -1, 300)).toEqual([[0, 1, 2, 3, 4, 5], [6, 7]]);

    const keys = [...rail.querySelectorAll<HTMLElement>("[data-dock-key]")].map((el) => el.getAttribute("data-dock-key"));
    expect(keys).toEqual(["inbox", "term", "settings", "quota", "search", "files", "game", "version"]);
    expect(cap.querySelector<HTMLElement>("[data-dock-key='sheet']")?.className).toContain("var(--wave-deep)");
    expect(cap.querySelector("[data-dock-seam]")).not.toBeNull();

    act(() => rail.querySelector<HTMLButtonElement>("[data-dock-key='search']")!.click());
    expect(searched).toBe(1);

    act(() => rail.querySelector<HTMLButtonElement>("[data-dock-key='settings']")!.click());
    expect(openedSettings).toBe(1);
    expect(sheetCloses).toBe(1);
  });

  test("pulled up from a Chat, bottom dock pins gradient Settings on the left, drops sheet bars, and puts + new group first", () => {
    stubMedia({ phone: true });
    queryClient.setQueryData(["me"], { ...ME, local: true, shell: true });
    queryClient.setQueryData(["apps"], { apps: [{ id: "h1", name: "host", host: true, online: true, usedToday: 0 }], logins: [], invites: [] });
    let openedSettings = 0;
    let openedNewGroup = 0;
    let sheetCloses = 0;
    draw(
      <MobileCapsule
        under={{ name: "chat", id: "ch1" }}
        onConfirm={() => {}}
        sheetOpen
        onSheet={() => { sheetCloses++; }}
        dockExtras={{
          inbox: <button type="button" data-dock-key="inbox">inbox</button>,
          onNewGroup: () => { openedNewGroup++; },
          onSearch: () => {},
          onSettings: () => { openedSettings++; },
        }}
      />,
    );

    const cap = document.querySelector<HTMLElement>("[data-mobile-capsule]")!;
    const rail = cap.querySelector<HTMLElement>("[data-dock-rail]")!;
    // Settings is pinned outside the rail with the same wave gradient as Home.
    expect(rail.querySelector("[data-dock-key='settings']")).toBeNull();
    expect(rail.querySelector("[data-dock-key='sheet']")).toBeNull();
    const pinnedSettings = cap.querySelector<HTMLButtonElement>("[data-dock-key='settings']")!;
    expect(pinnedSettings).not.toBeNull();
    expect(pinnedSettings.className).toContain("var(--wave-deep)");
    expect(cap.querySelector("[data-dock-seam]")).not.toBeNull();

    const keys = [...rail.querySelectorAll<HTMLElement>("[data-dock-key]")].map((el) => el.getAttribute("data-dock-key"));
    expect(keys).toEqual(["new-group", "inbox", "term", "quota", "search", "files", "game", "version"]);

    act(() => rail.querySelector<HTMLButtonElement>("[data-dock-key='new-group']")!.click());
    expect(openedNewGroup).toBe(1);
    expect(sheetCloses).toBe(1);

    act(() => pinnedSettings.click());
    expect(openedSettings).toBe(1);
    expect(sheetCloses).toBe(2);
  });

  test("renders folder icon (never a fallback character) as default group avatar on desktop and mobile", () => {
    draw(<GroupEdit done={() => {}} />);
    const desktopFace = document.querySelector<HTMLButtonElement>('[data-group-face="folder"]')!;
    expect(desktopFace).not.toBeNull();
    expect(desktopFace.textContent).toBe("");
    expect(desktopFace.querySelector("svg")).not.toBeNull();

    draw(<GroupEdit mobile done={() => {}} />);
    const mobileForm = document.querySelector<HTMLElement>("[data-group-mobile]")!;
    expect(mobileForm).not.toBeNull();
    const mobileFace = mobileForm.querySelector<HTMLButtonElement>('[data-group-face="folder"]')!;
    expect(mobileFace).not.toBeNull();
    expect(mobileFace.textContent).toBe("");
    expect(mobileFace.querySelector("svg")).not.toBeNull();
  });

  test("in search mode, MobileCapsule transforms into a composer-style search bar with back and send keys", () => {
    stubMedia({ phone: true });
    let backed = 0;
    let submitted = 0;
    function Harness() {
      const [q, setQ] = useState("");
      return (
        <MobileCapsule
          under={{ name: "chat", id: "ch1" }}
          onConfirm={() => {}}
          sheetOpen
          onSheet={() => {}}
          dockExtras={{
            searching: true,
            searchState: {
              query: q,
              onChange: setQ,
              onBack: () => { backed++; },
              onSubmit: () => { submitted++; },
              onKeyDown: () => {},
            },
            onSearch: () => {},
            onSettings: () => {},
          }}
        />
      );
    }
    draw(<Harness />);

    const bar = document.querySelector<HTMLElement>("[data-dock-search]")!;
    expect(bar).not.toBeNull();
    expect(document.querySelector("[data-dock-rail]")).toBeNull();

    const backBtn = bar.querySelector<HTMLButtonElement>(`button[aria-label="${t("nav.back")}"]`)!;
    const sendBtn = bar.querySelector<HTMLButtonElement>(`button[aria-label="${t("nav.search")}"]`)!;
    const input = bar.querySelector<HTMLInputElement>("input")!;
    expect(sendBtn.disabled).toBe(true);

    act(() => {
      const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
      setter.call(input, "iridium");
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    expect(sendBtn.disabled).toBe(false);

    act(() => sendBtn.click());
    expect(submitted).toBe(1);

    act(() => backBtn.click());
    expect(backed).toBe(1);
  });

  test("swipe-up and re-tapping active dock key return to Sessions list; swipe-up again in list mode closes Sheet", () => {
    stubMedia({ phone: true });
    let closedWin = 0;
    let openedList = 0;
    let closedSheet = 0;
    function WinHarness() {
      const [open, setOpen] = useState(true);
      return (
        <>
          <Dialog.Root open={open} onOpenChange={(o) => { setOpen(o); if (!o) closedWin++; }}>
            <FileWindow>
              <Dialog.Title>新建群组</Dialog.Title>
            </FileWindow>
          </Dialog.Root>
          <MobileCapsule
            under={{ name: "chat", id: "ch1" }}
            onConfirm={() => {}}
            sheetOpen={false}
            onSheet={() => { openedList++; }}
            onCloseSheet={() => { closedSheet++; }}
            dockExtras={{ newGroupOpen: open, onNewGroup: () => {}, onSettings: () => {} }}
          />
        </>
      );
    }
    draw(<WinHarness />);
    const winCap = document.querySelector<HTMLElement>("[data-mobile-capsule]")!;
    // Re-tapping active + New Group key falls back to Sessions list instead of closing to Chat.
    act(() => winCap.querySelector<HTMLButtonElement>("[data-dock-key='new-group']")!.click());
    expect(openedList).toBe(1);
    expect(closedWin).toBe(1);

    // Swipe-up from an active FileWindow also falls back to Sessions list.
    draw(<WinHarness />);
    const winCap2 = [...document.querySelectorAll<HTMLElement>("[data-mobile-capsule]")].at(-1)!;
    pointer(winCap2, "pointerdown", 180, 800);
    pointer(window, "pointermove", 180, 750);
    pointer(window, "pointerup", 180, 750);
    expect(openedList).toBe(2);
    expect(closedWin).toBe(2);
  });

  test("in list mode (Sheet open, no FileWindow), swiping UP again or DOWN closes the list sheet without ever moving the bottom dock", () => {
    stubMedia({ phone: true });
    let listToggles = 0;
    let closedSheet = 0;
    draw(
      <MobileCapsule
        under={{ name: "chat", id: "ch1" }}
        onConfirm={() => {}}
        sheetOpen
        sheetView="sessions"
        onSheet={() => { listToggles++; }}
        onCloseSheet={() => { closedSheet++; }}
      />,
    );
    const listCap = document.querySelector<HTMLElement>("[data-mobile-capsule]")!;
    pointer(listCap, "pointerdown", 180, 800);
    pointer(window, "pointermove", 180, 750);
    expect(listCap.style.transform).toBe("");
    pointer(window, "pointerup", 180, 750);
    expect(listCap.style.transform).toBe("");
    expect(listToggles).toBe(1);

    // Swiping DOWN in list mode also closes via onCloseSheet while keeping the dock stationary.
    pointer(listCap, "pointerdown", 180, 760);
    pointer(window, "pointermove", 180, 810);
    expect(listCap.style.transform).toBe("");
    pointer(window, "pointerup", 180, 810);
    expect(listCap.style.transform).toBe("");
    expect(closedSheet).toBe(1);
  });

  test("Home portrait bottom dock sits above Sheet (z-41 opaque) and shares CompactQuota agent without mount fade", () => {
    stubMedia({ phone: true });
    const wins = [
      { agent: "claude" as const, group: "session", percent: 25 },
      { agent: "codex" as const, group: "five_hour", percent: 60 },
    ];
    queryClient.setQueryData(["home"], { version: "0.3.0", days: [], online: [], quota: wins });

    draw(
      <>
        <Home onList={() => {}} />
        <CompactQuota wins={wins} small />
      </>,
    );

    const pull = document.querySelector<HTMLElement>("[data-sheet-pull]")!;
    expect(pull).not.toBeNull();
    expect(pull.className).toContain("z-41");
    expect(pull.firstElementChild?.firstElementChild?.className).toContain("bg-paper");

    const quotas = [...document.querySelectorAll<HTMLElement>("[data-quota-agent]")];
    expect(quotas.length).toBe(2);
    expect(quotas[0]!.getAttribute("data-quota-agent")).toBe(quotas[1]!.getAttribute("data-quota-agent"));
    expect(quotas[0]!.className).not.toContain("g-fade");
    expect(quotas[1]!.className).not.toContain("g-fade");
  });

  test("flushes layout synchronously while transition:none is active on phone panel drag release", () => {
    function Panel() {
      const ref = useRef<HTMLDivElement | null>(null);
      usePhonePanelDrag(ref, true);
      return (
        <div ref={ref} data-testid="win" className="win g-unfold">
          <PhoneDragHandle />
          <div>settings</div>
        </div>
      );
    }
    draw(<Panel />);

    const popup = document.querySelector<HTMLDivElement>("[data-testid='win']")!;
    const handle = popup.querySelector<HTMLDivElement>("[data-phone-handle]")!;
    popup.getBoundingClientRect = () =>
      ({ top: 280, bottom: 800, left: 0, right: 390, width: 390, height: 520, x: 0, y: 280, toJSON() {} }) as DOMRect;

    const rafSpy = vi.spyOn(window, "requestAnimationFrame").mockImplementation((cb) => {
      cb(16);
      return 1;
    });
    const order: string[] = [];
    const origRemoveProp = popup.style.removeProperty.bind(popup.style);
    const removeSpy = vi.spyOn(popup.style, "removeProperty").mockImplementation((prop: string) => {
      if (prop === "transition") {
        order.push(`removeTransition:transform=${popup.style.transform || "none"}:sizing=${popup.hasAttribute("data-sizing")}`);
      }
      return origRemoveProp(prop);
    });
    let flushSeen = false;
    Object.defineProperty(popup, "offsetHeight", {
      configurable: true,
      get() {
        if (popup.style.getPropertyValue("transition") === "none" && popup.style.transform === "") {
          flushSeen = true;
          order.push("flushWithTransitionNone");
        }
        return 520;
      },
    });

    const pEvt = (type: string, clientY: number) =>
      Object.assign(new Event(type, { bubbles: true, cancelable: true }), {
        pointerType: "mouse",
        button: 0,
        clientX: 180,
        clientY,
      });

    try {
      act(() => {
        handle.dispatchEvent(pEvt("pointerdown", 290));
        window.dispatchEvent(pEvt("pointermove", 190));
      });
      expect(popup.hasAttribute("data-sizing")).toBe(true);
      expect(popup.style.getPropertyValue("transition")).toBe("none");
      expect(popup.style.transform).toContain("translate3d(");

      act(() => {
        window.dispatchEvent(pEvt("pointerup", 190));
      });
      expect(flushSeen).toBe(true);
      expect(popup.hasAttribute("data-sizing")).toBe(false);
      expect(popup.style.transform).toBe("");
      expect(popup.style.height).toBe("");
      expect(popup.style.getPropertyValue("transition")).toBe("");
      expect(order[0]).toBe("flushWithTransitionNone");
      expect(order[1]).toBe("removeTransition:transform=none:sizing=false");
      expect(document.documentElement.style.getPropertyValue("--phone-panel-h")).toContain("dvh");
    } finally {
      rafSpy.mockRestore();
      removeSpy.mockRestore();
      document.documentElement.style.removeProperty("--phone-panel-h");
      localStorage.removeItem("sheetH.phone");
    }
  });
});
