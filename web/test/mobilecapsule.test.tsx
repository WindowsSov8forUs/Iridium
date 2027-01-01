// The phone's fixed dock: what its keys open and put away, what a swipe over it closes, how it
// folds over a terminal or a file.
import { Dialog } from "@base-ui/react/dialog";
import { QueryClientProvider } from "@tanstack/react-query";
import { act, useState, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { queryClient } from "../src/api/client";
import type { Me } from "../src/api/types.gen";
import { FileWindow, useDockFold } from "../src/file-window";
import { setLang, t } from "../src/i18n";
import { ChangelogMount, closeChangelog } from "../src/home/version";
import { compactQuotaBars, pagesOf, quotaByAgent } from "../src/mobiledock";
import { QuotaGroups } from "../src/home/home";
import { MobileCapsule } from "../src/mobilecapsule";
import { RoleBoard } from "../src/roleboard";
import { showRole } from "../src/rolesopen";
import { setCarried } from "../src/store";
import { PHONE } from "../src/ui";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

/** Waits for what f says, the page's own timers and promises let through meanwhile. */
const until = (f: () => void) =>
  vi.waitFor(async () => {
    await act(async () => new Promise((r) => setTimeout(r)));
    f();
  }, 10_000);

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

function pointer(target: EventTarget, type: string, clientX: number, clientY: number, pointerId = 1) {
  const ev = new PointerEvent(type, {
    bubbles: true,
    cancelable: true,
    clientX,
    clientY,
    pointerId,
    pointerType: "mouse",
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
  showRole("");
});

afterEach(() => {
  vi.restoreAllMocks();
  for (const r of roots.splice(0)) act(() => r.unmount());
  vi.unstubAllGlobals();
  setCarried("list", null);
  setCarried("needs", null);
  showRole("");
  document.documentElement.removeAttribute("data-dock-swap");
  document.body.innerHTML = "";
});

describe("the phone's dock", () => {
  test("the template editor goes back to the library", () => {
    stubMedia({ phone: true });
    queryClient.setQueryData(["templates", 0, "", ""], [{ id: "r1", name: "设计角色", persona: "UI" }]);
    queryClient.setQueryData(["agents"], [{ agent: "claude", name: "Claude", modes: [] }]);
    queryClient.setQueryData(["personas"], []);
    showRole("templates:r1");

    draw(
      <Dialog.Root open>
        <FileWindow size="l">
          <RoleBoard />
        </FileWindow>
      </Dialog.Root>,
    );

    const backBtn = document.querySelector<HTMLButtonElement>(`button[aria-label="${t("cards.back")}"]`)!;
    act(() => backBtn.click());
    expect(document.querySelector('[data-library-card="r1"]')).not.toBeNull();
  });

  test.each([false, true])("a swipe up over the dock closes the window over the page, one cut short does not (less motion: %s)", (reduced) => {
    stubMedia({ phone: true, reduced });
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

    const cap = document.querySelector<HTMLElement>("[data-mobile-capsule]")!;
    pointer(cap, "pointerdown", 180, 800);
    pointer(window, "pointermove", 180, 790);
    pointer(window, "pointerup", 180, 790);
    expect(closed).toBe(0);

    pointer(cap, "pointerdown", 180, 800);
    pointer(window, "pointermove", 180, 600);
    pointer(window, "pointerup", 180, 600);
    expect(closed).toBe(1);
  });

  test("with the sheet out, its round key, a key that opens something and a swipe down each put it away", () => {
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
    act(() => cap.querySelector<HTMLButtonElement>(`button[aria-label="${t("nav.sheetDown")}"]`)!.click());
    expect(sheetCloses).toBe(1);

    act(() => cap.querySelector<HTMLButtonElement>(`button[aria-label="${t("home.files")}"]`)!.click());
    expect(openedFiles).toBe(1);
    expect(sheetCloses).toBe(2);

    pointer(cap, "pointerdown", 180, 600);
    pointer(window, "pointermove", 180, 800);
    pointer(window, "pointerup", 180, 800);
    expect(sheetCloses).toBe(3);
  });

  test("a window kept mounted keeps what is in it once closed, and holds the dock no more", async () => {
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
    expect(document.querySelector("[data-mobile-capsule]")).not.toBeNull();

    act(() => toggle(false));
    await until(() => expect(document.querySelector("[data-mobile-capsule][data-in-window]")).toBeNull());
    expect(document.querySelector<HTMLElement>("[data-mobile-capsule]")!.inert).toBe(true);
    expect(document.querySelector("[data-kept-body]")?.textContent).toBe("ready");
  });

  test("the dock's two quota bars: the short window and the week, each the fullest of the agents'", () => {
    expect(compactQuotaBars(undefined)).toEqual([null, null]);
    const go = [
      { agent: "opencode", provider: "opencode-go", group: "session", percent: 12 },
      { agent: "opencode", provider: "opencode-go", group: "weekly", percent: 82 },
      { agent: "opencode", provider: "opencode-go", group: "monthly", percent: 49 },
    ] as const;
    expect(compactQuotaBars(go)).toEqual([12, 82]);
    expect(compactQuotaBars(go.slice(1))).toEqual([null, 82]);
    expect(
      compactQuotaBars([
        { agent: "claude", group: "session", percent: 18 },
        { agent: "claude", group: "weekly", percent: 51 },
        { agent: "codex", group: "five_hour", percent: 64 },
        { agent: "codex", group: "seven_day", percent: 30 },
      ]),
    ).toEqual([64, 51]);
    expect(compactQuotaBars([{ agent: "codex", group: "weekly", percent: 42 }])).toEqual([null, 42]);
  });

  test("历史 in the version key's menu opens the changelog and puts the sheet away", () => {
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
    act(() => verBtn.click());
    const histBtn = [...document.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === t("home.history"))!;
    act(() => histBtn.click());

    expect(sheetCloses).toBe(1);
    expect(document.querySelector("[role='dialog']")?.textContent).toContain("统一底栏");
    act(() => closeChangelog());
  });

  test("the dock's keys to a page: as many as fit, one set to end the first page there, one set for later never on it", () => {
    expect(pagesOf([46, 46, 46, 62, 46, 46, 46, 64], -1, 300)).toEqual([[0, 1, 2, 3, 4, 5], [6, 7]]);
    // 最近/群组 (last) at page one's right end however narrow, the quota (62) on to the next first.
    expect(pagesOf([46, 46, 46, 46, 62, 46, 46], 5, 270)).toEqual([[0, 1, 2, 3, 5], [4, 6]]);
    expect(pagesOf([46, 46, 46, 46, 62, 46, 46], 5, 150)).toEqual([[0, 1, 5], [2, 3], [4, 6]]);
    // 导览 (later) never on page one, even with room there (kumo #560).
    expect(pagesOf([46, 46, 46], -1, 300, [1])).toEqual([[0, 2], [1]]);
  });

  test("search looks through the sheet, which stays; the settings and a new group put it away", () => {
    stubMedia({ phone: true });
    const did: string[] = [];
    draw(
      <MobileCapsule
        under={{ name: "chat", id: "ch1" }}
        onConfirm={() => {}}
        sheetOpen
        onSheet={() => { did.push("sheet"); }}
        dockExtras={{
          onNewGroup: () => { did.push("new group"); },
          searching: false,
          onSearch: () => { did.push("search"); },
          onSettings: () => { did.push("settings"); },
        }}
      />,
    );
    const press = (key: string) => act(() => document.querySelector<HTMLButtonElement>(`[data-mobile-capsule] [data-dock-key='${key}']`)!.click());
    press("search");
    expect(did.splice(0)).toEqual(["search"]);
    press("new-group");
    expect(did.splice(0).sort()).toEqual(["new group", "sheet"]);
    press("settings");
    expect(did.splice(0).sort()).toEqual(["settings", "sheet"]);
  });

  test("in a chat the + has 选择文件: the chat's file chooser, the sheet put away", () => {
    stubMedia({ phone: true });
    let picked = 0;
    let sheetCloses = 0;
    draw(<MobileCapsule under={{ name: "chat", id: "ch1" }} onConfirm={() => {}} sheetOpen onSheet={() => {}} onCloseSheet={() => { sheetCloses++; }} dockExtras={{ onAttach: () => { picked++; } }} />);
    const plus = document.querySelector<HTMLButtonElement>("[data-mobile-capsule] [data-dock-key='new-group']")!;
    expect(plus.getAttribute("aria-label")).toBe(t("composer.pick"));
    act(() => plus.click());
    expect([picked, sheetCloses]).toEqual([1, 1]);
  });

  test("in search mode the dock is a search box: sent once something is typed, and a way back", () => {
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

  test("with a window over a chat, pressing its lit dock key again or swiping up goes to the list of conversations", () => {
    stubMedia({ phone: true });
    let closedWin = 0;
    let openedList = 0;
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
            onCloseSheet={() => {}}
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

  test("over a terminal the dock is folded to its menu key, which spreads and folds it; over a file it is away whole; over a list it shuts (kumo, 2026-12-23)", () => {
    stubMedia({ phone: true });
    let shut = 0;
    let setFold!: (fold: "key" | "away" | undefined) => void;
    const Body = () => {
      const [fold, set] = useState<"key" | "away" | undefined>("key");
      setFold = set;
      useDockFold(fold);
      return <Dialog.Title>文件</Dialog.Title>;
    };
    function Harness() {
      const [open, setOpen] = useState(true);
      return (
        <>
          <Dialog.Root open={open} onOpenChange={(o) => { setOpen(o); if (!o) shut++; }}>
            <FileWindow>
              <Body />
            </FileWindow>
          </Dialog.Root>
          <MobileCapsule under={{ name: "home" }} onConfirm={() => {}} />
        </>
      );
    }
    draw(<Harness />);
    const cap = document.querySelector<HTMLElement>("[data-mobile-capsule]")!;
    const press = (name: string) => act(() => cap.querySelector<HTMLButtonElement>(`button[aria-label="${name}"]`)!.click());
    /** Whether the dock's own keys can be pressed. */
    const spread = () => !cap.querySelector(`button[aria-label="${t("home.quota")}"]`)!.closest("[inert]");
    expect(spread()).toBe(false);
    press(t("nav.dockOut"));
    expect(spread()).toBe(true);
    press(t("nav.dockIn"));
    expect(spread()).toBe(false);
    expect(shut).toBe(0);
    // A file: not even the menu key.
    act(() => setFold("away"));
    expect(cap.hasAttribute("inert")).toBe(true);
    // Back to the list: spread, its round key shuts the window.
    act(() => setFold(undefined));
    expect(cap.hasAttribute("inert")).toBe(false);
    expect(spread()).toBe(true);
    press(t("nav.sheetDown"));
    expect(shut).toBe(1);
  });

  test("on a computer, two fingers pushed up or pulled down over the dock while the sheet is out do what a finger's swipe does; not the gesture that brought it out (kumo #277)", () => {
    stubMedia({ phone: true });
    let t = 200_000;
    const now = vi.spyOn(performance, "now").mockReturnValue(t + 1060);
    let toggles = 0;
    let closes = 0;
    const spin = (el: EventTarget, dy: number, gap = 16) =>
      act(() => {
        const e = new WheelEvent("wheel", { deltaY: dy, bubbles: true });
        Object.defineProperties(e, { timeStamp: { value: (t += gap) }, clientX: { value: 180 }, clientY: { value: 800 } });
        el.dispatchEvent(e);
      });
    // The composer's gesture that brought the sheet out, begun before it was out.
    spin(document.body, 30, 1000);
    draw(
      <MobileCapsule
        under={{ name: "chat", id: "ch1" }}
        onConfirm={() => {}}
        sheetOpen
        sheetView="sessions"
        onSheet={() => { toggles++; }}
        onCloseSheet={() => { closes++; }}
      />,
    );
    const cap = document.querySelector<HTMLElement>("[data-mobile-capsule]")!;
    // Its momentum over the dock, now in the composer's place: nothing.
    for (let i = 0; i < 10; i++) spin(cap, 20);
    expect(toggles + closes).toBe(0);
    // Pushed up again, a new gesture: as a finger's swipe up, the list goes away; once.
    spin(cap, 20, 400);
    spin(cap, 20);
    for (let i = 0; i < 5; i++) spin(cap, 20);
    expect(toggles).toBe(1);
    // Pulled down: away.
    spin(cap, -20, 400);
    spin(cap, -20);
    expect(closes).toBe(1);
    now.mockRestore();
  });

  test("in list mode (Sheet open, no FileWindow), swiping UP again or DOWN closes the list sheet", () => {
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
    pointer(window, "pointerup", 180, 750);
    expect(listToggles).toBe(1);

    // Swiping DOWN in list mode also closes via onCloseSheet.
    pointer(listCap, "pointerdown", 180, 760);
    pointer(window, "pointermove", 180, 810);
    pointer(window, "pointerup", 180, 810);
    expect(closedSheet).toBe(1);
  });

  test("quotaByAgent separates quotas by server node and QuotaGroups labels servers and providers", () => {
    const wins = [
      { agent: "claude", node: "", group: "session", percent: 15 },
      { agent: "pi", node: "", provider: "opencode-go", group: "session", percent: 12 },
      { agent: "pi", node: "", provider: "minimax", group: "session", percent: 0 },
      { agent: "pi", node: "n-otae", provider: "opencode-go", group: "session", percent: 40 },
      { agent: "agy", node: "n-starfx", group: "weekly", percent: 95 },
    ] as const;
    const grouped = quotaByAgent(wins);
    expect(grouped.map((g) => `${g.node || "local"}:${g.agent}:${g.provider ?? ""}`)).toEqual([
      "local:claude:",
      "local:pi:minimax",
      "local:pi:opencode-go",
      "n-otae:pi:opencode-go",
      "n-starfx:agy:",
    ]);

    queryClient.setQueryData(["apps"], {
      ownName: "Kumo-2",
      apps: [
        { id: "self", name: "Kumo-2", host: true, online: true },
        { id: "n-otae", name: "otae", type: "iridium", online: true },
        { id: "n-starfx", name: "starfx", type: "iridium", online: true },
      ],
    });
    // Full mode: local host is unlabelled per spec; remote servers use NodeChip.
    draw(<QuotaGroups wins={[...wins]} big />);
    const chips = [...document.querySelectorAll("[data-node-chip]")].map((e) => e.getAttribute("aria-label"));
    expect(chips).toEqual(["otae", "starfx"]);
    expect(document.querySelector('[data-quota-node="local"] [data-node-chip]')).toBeNull();
    const text = document.body.textContent ?? "";
    expect(text).toContain("OpenCode Go");
    expect(text).toContain("minimax");

    // Compact mode: remote servers show circular PeerFace avatar (name in Tip), local still unlabelled.
    draw(<QuotaGroups wins={[...wins]} big compact />);
    const badges = [...document.querySelectorAll("[data-quota-node-badge]")].map((e) => e.getAttribute("aria-label"));
    expect(badges).toEqual(["otae", "starfx"]);
  });
});
