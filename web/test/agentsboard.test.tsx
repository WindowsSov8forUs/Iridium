// Managed agents board (src/agentsboard.tsx): collapsible time groups, one-click older range
// cleanup without Shift, stripped noise labels, and bottom action bar hidden on empty selection.
import { Dialog } from "@base-ui/react/dialog";
import { QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactElement } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { AgentsBoard } from "../src/agentsboard";
import { chunkAgents } from "../src/agentslist";
import { managedQ } from "../src/agentsopen";
import { api, queryClient } from "../src/api/client";
import type { ManagedAgent, Me } from "../src/api/types.gen";
import { setLang, t } from "../src/i18n";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const ME: Me = { id: "u1", name: "kumo", app: "", node: "", admin: true, bash: true, usedToday: 0, public: false };
const roots: Root[] = [];

function draw(node: ReactElement) {
  const host = document.createElement("div");
  document.body.appendChild(host);
  const root = createRoot(host);
  roots.push(root);
  act(() => root.render(
    <QueryClientProvider client={queryClient}>
      <Dialog.Root open>{node}</Dialog.Root>
    </QueryClientProvider>,
  ));
  return host;
}

function makeRows(): ManagedAgent[] {
  const now = new Date();
  const baseToday = new Date(now.getFullYear(), now.getMonth(), now.getDate(), 12, 0).getTime();
  const hour = 3_600_000;
  const day = 86_400_000;
  return [
    { id: "w1", name: "Runner", status: "running", agent: "claude", updatedAt: baseToday - hour, in: [{ id: "c-work", name: "Dev" }] },
    { id: "t1", name: "TodayOne", status: "idle", agent: "claude", updatedAt: baseToday - 2 * hour, in: [{ id: "c-today", name: "General" }] },
    { id: "t2", name: "TodayTwo", status: "idle", agent: "codex", updatedAt: baseToday - 3 * hour },
    { id: "old1", name: "OldYear", status: "idle", agent: "claude", updatedAt: new Date("2024-06-01T10:00").getTime() },
    { id: "arch1", name: "ArchivedOne", status: "idle", agent: "claude", updatedAt: baseToday - 2 * day, archived: true },
  ];
}

function click(el: Element) {
  act(() => { el.dispatchEvent(new MouseEvent("click", { bubbles: true })); });
}

beforeEach(() => {
  setLang("zh");
  queryClient.clear();
  queryClient.setQueryData(["me"], ME);
  queryClient.setQueryData(["apps"], { apps: [] });
  queryClient.setQueryData(managedQ(ME).queryKey, makeRows());
  vi.spyOn(api, "apps").mockResolvedValue({ apps: [] } as never);
  vi.spyOn(api, "managedAgents").mockResolvedValue(makeRows());
});

afterEach(() => {
  vi.restoreAllMocks();
  for (const r of roots.splice(0)) act(() => r.unmount());
  document.body.innerHTML = "";
});

describe("AgentsBoard UX", () => {
  test("removes tab counts, idle status text, no-channel placeholders, and hides bottom bar when empty", () => {
    const host = draw(<AgentsBoard me={ME} close={() => {}} />);

    const activeTab = [...host.querySelectorAll("button")].find((b) => b.textContent?.includes(t("managed.active")))!;
    const archivedTab = [...host.querySelectorAll("button")].find((b) => b.textContent?.includes(t("managed.archived")))!;
    expect(activeTab.textContent?.trim()).toBe(t("managed.active"));
    expect(archivedTab.textContent?.trim()).toBe(t("managed.archived"));

    // Running row keeps working status text; idle rows do not render "空闲".
    const workingGroup = host.querySelector(`[data-agent-group="working"]`)!;
    const todayGroup = host.querySelector(`[data-agent-group="today"]`)!;
    expect(workingGroup.textContent).toContain(t("status.running"));
    expect(todayGroup.textContent).not.toContain(t("status.idle"));

    // Channel pill renders when present; empty-channel row omits placeholder text and channel bar.
    const rows = [...todayGroup.querySelectorAll("li")];
    expect(rows).toHaveLength(2);
    expect(rows[0]!.textContent).toContain("General");
    expect(rows[1]!.textContent).not.toContain("未加入频道");
    // Row with channels renders 2 children in its text column (title label + channel bar); empty row renders only the title label.
    expect(rows[0]!.querySelector("div.flex-col")!.children).toHaveLength(2);
    expect(rows[1]!.querySelector("div.flex-col")!.children).toHaveLength(1);

    // Bottom action bar is absent when nothing is selected.
    expect(host.querySelector("[data-agent-actions]")).toBeNull();
  });

  test("folding an older group collapses its rows while group and row pick-older still sweep folded items and never touch working", () => {
    const host = draw(<AgentsBoard me={ME} close={() => {}} />);

    // Working group has "选本组", never "选此及更早" on header or rows.
    const workingSection = host.querySelector(`[data-agent-group="working"]`)!;
    expect(workingSection.querySelector(`button[aria-label="${t("managed.pickGroup")} ${t("managed.working")}"]`)).not.toBeNull();
    expect(workingSection.querySelector(`button[aria-label^="${t("managed.pickOlder")}"]`)).toBeNull();

    // Fold the 2024 group: its disclosure button flips aria-expanded and its <ul> unmounts.
    const oldSection = host.querySelector(`[data-agent-group="2024"]`)!;
    const oldToggle = oldSection.querySelector<HTMLButtonElement>("button[aria-expanded]")!;
    expect(oldToggle.getAttribute("aria-expanded")).toBe("true");
    expect(oldSection.querySelector("ul")).not.toBeNull();
    click(oldToggle);
    expect(oldToggle.getAttribute("aria-expanded")).toBe("false");
    expect(oldSection.querySelector("ul")).toBeNull();

    // Row-level "选此及更早" on TodayTwo sweeps TodayTwo + folded OldYear (2 items), leaving TodayOne & Runner untouched.
    const rowOlderBtn = host.querySelector<HTMLButtonElement>(`button[aria-label="${t("managed.pickOlder")} TodayTwo"]`)!;
    click(rowOlderBtn);
    const bar = host.querySelector("[data-agent-actions]")!;
    expect(bar).not.toBeNull();
    expect(bar.textContent).toContain(t("managed.picked", { n: 2 }));
    expect(host.querySelector<HTMLInputElement>(`input[aria-label*="Runner"]`)!.checked).toBe(false);
    expect(host.querySelector<HTMLInputElement>(`input[aria-label*="TodayOne"]`)!.checked).toBe(false);
    expect(host.querySelector<HTMLInputElement>(`input[aria-label*="TodayTwo"]`)!.checked).toBe(true);

    // Clicking the same row button again toggles that slice back off and hides the bottom bar.
    click(rowOlderBtn);
    expect(host.querySelector("[data-agent-actions]")).toBeNull();

    // Group-level "选此及更早" on today sweeps TodayOne + TodayTwo + folded OldYear (3 items), never working.
    const groupOlderBtn = host.querySelector<HTMLButtonElement>(`button[aria-label="${t("managed.pickOlder")} ${t("channel.mark.today")}"]`)!;
    click(groupOlderBtn);
    expect(host.querySelector("[data-agent-actions]")!.textContent).toContain(t("managed.picked", { n: 3 }));
    expect(host.querySelector<HTMLInputElement>(`input[aria-label*="Runner"]`)!.checked).toBe(false);

    // Bottom bar "取消" clears selection and hides the bottom bar again.
    const cancelBtn = [...host.querySelectorAll("[data-agent-actions] button")].find((b) => b.textContent === t("me.cancel"))!;
    click(cancelBtn);
    expect(host.querySelector("[data-agent-actions]")).toBeNull();

    // Group-level "选本组" on today picks only the 2 rows in today.
    const groupPickBtn = host.querySelector<HTMLButtonElement>(`button[aria-label="${t("managed.pickGroup")} ${t("channel.mark.today")}"]`)!;
    click(groupPickBtn);
    expect(host.querySelector("[data-agent-actions]")!.textContent).toContain(t("managed.picked", { n: 2 }));
    click(groupPickBtn);
    expect(host.querySelector("[data-agent-actions]")).toBeNull();
  });

  test("two-step archive submits folded older rows swept by pick-older and hides bar afterwards", async () => {
    const archiveSpy = vi.spyOn(api, "archiveAgents").mockResolvedValue({ ids: ["t2", "old1"] } as never);
    const host = draw(<AgentsBoard me={ME} close={() => {}} />);

    // Fold 2024, then pick TodayTwo & older.
    click(host.querySelector(`[data-agent-group="2024"] button[aria-expanded]`)!);
    click(host.querySelector(`button[aria-label="${t("managed.pickOlder")} TodayTwo"]`)!);

    const actionBtn = () => [...host.querySelectorAll<HTMLButtonElement>("[data-agent-actions] button")].at(-1)!;
    // First click arms inline confirmation; second click executes archiveAgents.
    click(actionBtn());
    expect(archiveSpy).not.toHaveBeenCalled();
    expect(actionBtn().textContent).toContain(t("managed.confirm", { n: 2 }));
    await act(async () => { actionBtn().click(); });
    expect(archiveSpy).toHaveBeenCalledWith(["t2", "old1"], true);
    expect(host.querySelector("[data-agent-actions]")).toBeNull();
  });

  test("phone mode hides selection controls until multi-select is entered and keeps row pick-older clickable", () => {
    const origMatchMedia = window.matchMedia;
    vi.spyOn(window, "matchMedia").mockImplementation((query: string) => ({
      matches: query.includes("max-width"),
      media: query,
      onchange: null,
      addEventListener: () => {},
      removeEventListener: () => {},
      addListener: () => {},
      removeListener: () => {},
      dispatchEvent: () => false,
    }) as MediaQueryList);
    try {
      const host = draw(<AgentsBoard me={ME} close={() => {}} />);
      expect(host.querySelector(`button[aria-label^="${t("managed.pickOlder")}"]`)).toBeNull();
      expect(host.querySelector("[data-agent-actions]")).toBeNull();

      const pickModeBtn = [...host.querySelectorAll("button")].find((b) => b.textContent === t("msg.pick"))!;
      click(pickModeBtn);

      const rowOlderBtn = host.querySelector<HTMLButtonElement>(`button[aria-label="${t("managed.pickOlder")} TodayTwo"]`)!;
      expect(rowOlderBtn).not.toBeNull();
      click(rowOlderBtn);
      expect(host.querySelector("[data-agent-actions]")!.textContent).toContain(t("managed.picked", { n: 2 }));
    } finally {
      window.matchMedia = origMatchMedia;
    }
  });

  test("coarse pointer on tablet (!phone) sizes sticky group headers to 44px to fit touch controls", () => {
    const origMatchMedia = window.matchMedia;
    vi.spyOn(window, "matchMedia").mockImplementation((query: string) => ({
      matches: query.includes("pointer: coarse"),
      media: query,
      onchange: null,
      addEventListener: () => {},
      removeEventListener: () => {},
      addListener: () => {},
      removeListener: () => {},
      dispatchEvent: () => false,
    }) as MediaQueryList);
    try {
      const host = draw(<AgentsBoard me={ME} close={() => {}} />);
      const stickyHead = host.querySelector<HTMLElement>(`[data-agent-group="today"] > div`)!;
      expect(stickyHead.style.height).toBe("44px");
      expect(stickyHead.querySelector("h3 span")?.className).not.toContain("truncate");
    } finally {
      window.matchMedia = origMatchMedia;
    }
  });

  test("shows progress bar while batch archiving agents and keeps shared-channel agents in the same chunk", async () => {
    const sharedRows: ManagedAgent[] = [
      { id: "a1", name: "A1", status: "idle", agent: "claude", updatedAt: 10, in: [{ id: "ch-shared", name: "Shared" }] },
      { id: "a2", name: "A2", status: "idle", agent: "claude", updatedAt: 9, in: [{ id: "ch-shared", name: "Shared" }] },
      { id: "a3", name: "A3", status: "idle", agent: "claude", updatedAt: 8, in: [{ id: "ch-solo", name: "Solo" }] },
    ];
    const chunks = chunkAgents(["a1", "a2", "a3"], sharedRows, 2);
    expect(chunks).toEqual([["a1", "a2"], ["a3"]]);

    let resolveArchive!: () => void;
    vi.spyOn(api, "archiveAgents").mockImplementation(() => new Promise((r) => { resolveArchive = () => r({ ok: true }); }));
    const host = draw(<AgentsBoard me={ME} close={() => {}} />);
    click(host.querySelector(`button[aria-label="${t("managed.pickOlder")} TodayTwo"]`)!);
    const actionBtn = () => [...host.querySelectorAll<HTMLButtonElement>("[data-agent-actions] button")].at(-1)!;
    click(actionBtn());
    click(actionBtn());

    const bar = host.querySelector(`[role="progressbar"]`);
    expect(bar).not.toBeNull();
    expect(bar?.getAttribute("aria-valuemax")).toBe("2");
    expect(bar?.getAttribute("aria-valuenow")).toBe("0");

    await act(async () => { resolveArchive(); });
    expect(host.querySelector("[data-agent-actions]")).toBeNull();
  });
});
