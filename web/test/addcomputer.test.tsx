import { Tooltip } from "@base-ui/react/tooltip";
import { QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { queryClient } from "../src/api/client";
import { AddComputer, connectLine } from "../src/apps";
import { t } from "../src/i18n";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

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

beforeEach(() => {
  queryClient.clear();
  queryClient.setQueryData(["apps"], { apps: [], logins: [], invites: [] });
  queryClient.setQueryData(["joincode"], { code: "ABCD-1234" });
  vi.stubGlobal("fetch", async () => new Response("{}", { status: 404, headers: { "content-type": "application/json" } }));
});

afterEach(() => {
  for (const r of roots.splice(0)) act(() => r.unmount());
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("AddComputer", () => {
  test("renders options card and both OS connect script cards on one page without an OS switcher", async () => {
    const el = await draw(<AddComputer />);
    const at = location.origin;
    const unix = connectLine("unix", at, "ABCD-1234");
    const win = connectLine("win", at, "ABCD-1234");

    expect(el.querySelector('[role="radiogroup"]')).toBeNull();
    expect(el.querySelectorAll(".settings-group").length).toBe(3);
    expect(el.textContent).toContain("macOS / Linux");
    expect(el.textContent).toContain("Windows");
    expect([...el.querySelectorAll("pre")].map((p) => p.textContent)).toEqual([unix, win]);
    expect(el.textContent).toContain(t("apps.connectHint"));

    const serviceSw = el.querySelector<HTMLButtonElement>(`button[role="switch"][aria-label="${t("apps.registerService")}"]`);
    const shellSw = el.querySelector<HTMLButtonElement>(`button[role="switch"][aria-label="${t("apps.shell")}"]`);
    const nameInput = el.querySelector<HTMLInputElement>(`input[aria-label="${t("term.name")}"]`);
    expect(serviceSw).not.toBeNull();
    expect(shellSw).not.toBeNull();
    expect(nameInput).not.toBeNull();

    await act(async () => serviceSw!.click());
    await act(async () => shellSw!.click());
    await act(async () => {
      const setValue = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
      setValue.call(nameInput!, "Studio");
      nameInput!.dispatchEvent(new Event("input", { bubbles: true }));
    });
    expect([...el.querySelectorAll("pre")].map((p) => p.textContent)).toEqual([
      connectLine("unix", at, "ABCD-1234", { service: false, shell: false, name: "Studio" }),
      connectLine("win", at, "ABCD-1234", { service: false, shell: false, name: "Studio" }),
    ]);
  });
});
