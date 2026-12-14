// The search opens empty (kumo, 2026-12-06): nothing drawn, nothing asked till something is
// typed; then the conversations by name and the messages by their words (POST internal/recall,
// all), the one asked before let go, a hit pressed opening its conversation at it.
import { QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { api, queryClient } from "../src/api/client";
import type { RecallHit, Session } from "../src/api/types.gen";
import { takeSeek } from "../src/chat/channel/seek";
import { t } from "../src/i18n";
import { Jump, PAGE, useSaid } from "../src/jump";
import { setCarried } from "../src/store";
import { buildTree } from "../src/tree";

/** This machine's own page, logged in as a person (docs/node.md "本机"). */
const LOCAL_ME = { id: "home/o1", name: "kumo", app: "home", node: "home", login: "o1", local: true, public: false, admin: true, bash: true, usedToday: 0 };

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const ses = (id: string, title: string) => ({ id, title, cwd: "/work", updatedAt: 100, agent: "claude", status: "idle", hosted: false, live: false, workspace: 1, channel: true }) as Session;
const hit = (channel: string, seq: number, head: string, key: number): RecallHit => ({ kind: "message", channel, seq, who: "claude", at: 50, head, key, get: "" });
const wait = (ms: number) => act(async () => void (await new Promise((r) => setTimeout(r, ms))));
/** The typing rested, the server asked, its answer drawn. */
const asked = async () => (await wait(200), await wait(30));

describe("Jump: empty till typed, the words said found", () => {
  let host: HTMLDivElement;
  let root: ReturnType<typeof createRoot>;
  let close: ReturnType<typeof vi.fn<() => void>>;
  const many = Array.from({ length: 300 }, (_, i) => ses(`c${i}`, `channel ${i}`));

  beforeEach(async () => {
    queryClient.clear();
    queryClient.setQueryData(["me"], LOCAL_ME);
    vi.spyOn(api, "apps").mockResolvedValue({ apps: [], logins: [], invites: [] });
    vi.spyOn(api, "searchExternal").mockResolvedValue([]);
    setCarried("list", many);
    close = vi.fn<() => void>();
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
    const tree = buildTree(many, [{ id: 1, name: "ir", path: "/work" }], "未归类", 0);
    await act(async () =>
      root.render(
        <QueryClientProvider client={queryClient}>
          <Jump close={close} tree={tree} open={null} chatCode={() => {}} />
        </QueryClientProvider>,
      ),
    );
  });
  afterEach(async () => {
    await act(async () => root.unmount());
    host.remove();
    vi.restoreAllMocks();
  });

  const type = (text: string) =>
    act(async () => {
      const input = host.querySelector<HTMLInputElement>("input")!;
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, text);
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
  const options = () => [...host.querySelectorAll('[role="option"]')].map((o) => o.id);

  test("windowed results retain the active option and wrap across conversations, external sessions and messages", async () => {
    vi.mocked(api.searchExternal).mockResolvedValue([{ id: "external", agent: "dsh", cwd: "/work", title: "channel external", updatedAt: 100 }]);
    vi.spyOn(api, "recall").mockResolvedValue([hit("c7", 1, "channel message", 20), hit("c8", 2, "channel reply", 10)]);
    const pane = host.querySelector<HTMLElement>('[role="listbox"]')!;
    const input = host.querySelector<HTMLInputElement>('[role="combobox"]')!;
    // Happy DOM does not lay out the listbox.
    Object.defineProperty(pane, "clientHeight", { value: 250 });
    const key = (key: string) => act(async () => void input.dispatchEvent(new KeyboardEvent("keydown", { key, bubbles: true })));
    const active = (id: string) => {
      expect(input.getAttribute("aria-activedescendant")).toBe(id);
      expect(pane.querySelector(`#${id}`)?.getAttribute("aria-selected")).toBe("true");
    };

    await type("channel");
    await asked();
    active("jump-c0");
    expect(options().length).toBeLessThan(50);
    expect(pane.querySelector("#jump-m-c8-2")).toBeNull();
    await key("ArrowUp");
    active("jump-m-c8-2");
    const bottom = pane.scrollTop;
    expect(bottom).toBeGreaterThan(pane.clientHeight);
    expect(pane.querySelector("#jump-c0")).toBeNull();
    await key("ArrowUp");
    active("jump-m-c7-1");
    await key("ArrowUp");
    active("jump-ext-external");
    await key("ArrowUp");
    active("jump-c299");
    for (let i = 0; i < 4; i++) await key("ArrowDown");
    active("jump-c0");
    expect(pane.scrollTop).toBe(0);

    await act(async () => {
      pane.scrollTop = bottom / 2;
      pane.dispatchEvent(new Event("scroll"));
      await new Promise<void>((done) => requestAnimationFrame(() => done()));
    });
    expect(pane.querySelector("#jump-c150")).not.toBeNull();
    expect(pane.querySelector("#jump-c1")).toBeNull();
    expect(options().length).toBeLessThan(50);
    active("jump-c0");

    await type("channel 231");
    active("jump-c231");
    expect(pane.scrollTop).toBe(0);
  });

  test("the messages found: their conversations' rows, the words marked; pressed, opened at it", async () => {
    vi.spyOn(api, "recall").mockResolvedValue([hit("c7", 12, "looking at the passkey store first", 900), hit("c8", 3, "deploy the passkey gate", 800)]);
    await type("passkey");
    expect(host.textContent).not.toContain(t("jump.none")); // not while it is still asked
    await asked();
    expect(options()).toEqual(["jump-m-c7-12", "jump-m-c8-3"]);
    const row = host.querySelector<HTMLElement>("#jump-m-c7-12")!;
    expect(row.textContent).toContain("channel 7");
    expect(row.textContent).toContain("claude: looking at the passkey store first");
    expect(row.querySelector("b")!.textContent).toBe("passkey");
    await act(async () => row.click());
    expect(close).toHaveBeenCalledTimes(1);
    expect(takeSeek("c7")).toBe(12);
    expect(location.hash).toBe("#/s/c7");
  });

  test("paged: the next asked before the last key, till a page short", async () => {
    const first = Array.from({ length: PAGE }, (_, i) => hit("c1", i + 1, `words ${i}`, 1000 - i));
    const recall = vi.spyOn(api, "recall").mockImplementation(async (_q, _n, before) => (before ? [hit("c2", 1, "older", 5)] : first));
    let got: ReturnType<typeof useSaid> | undefined;
    function Probe() {
      got = useSaid("words");
      return null;
    }
    const h = document.createElement("div");
    const r = createRoot(h);
    await act(async () => r.render(<QueryClientProvider client={queryClient}><Probe /></QueryClientProvider>));
    await wait(30);
    expect([got!.hits.length, got!.end]).toEqual([PAGE, false]);
    await act(async () => got!.next());
    await wait(30);
    expect(recall.mock.calls.at(-1)!.slice(0, 3)).toEqual(["words", PAGE, 1000 - PAGE + 1]);
    expect([got!.hits.length, got!.hits.at(-1)!.head, got!.end]).toEqual([PAGE + 1, "older", true]);
    await act(async () => r.unmount());
  });

});
