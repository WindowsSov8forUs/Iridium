// A node is a place (docs/node.md "目标"; src/filebrowser.tsx): its shared folders browse as a
// computer's, read only, no shell; 在此新建 there makes a channel here whose + opens on that
// node, its agents added in the folder shown (chat/channel/adding.ts addingAt).
import { Dialog } from "@base-ui/react/dialog";
import { QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, expect, test, vi } from "vitest";
import { api, queryClient } from "../src/api/client";
import type { DirListing } from "../src/api/types.gen";
import { addingAt } from "../src/chat/channel/adding";
import FileBrowser from "../src/filebrowser";
import { FileWindow } from "../src/file-window";
import { t } from "../src/i18n";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const LOCAL_ME = { id: "home/o1", name: "kumo", app: "home", node: "home", login: "o1", local: true, public: false, admin: true, bash: true, usedToday: 0 };
let host: HTMLDivElement;
let root: Root;

afterEach(() => {
  if (root) act(() => root.unmount());
  host?.remove();
  queryClient.clear();
  vi.restoreAllMocks();
});

function draw(online: boolean) {
  const listing: DirListing = { path: "/srv/g", open: true, readOnly: true, entries: [{ name: "a.txt", type: "file", size: 1, mtime: 1 }] };
  vi.spyOn(api, "browseFiles").mockResolvedValue(listing);
  queryClient.setQueryData(["me"], LOCAL_ME);
  queryClient.setQueryData(["apps"], { apps: [{ id: "otae1", name: "otae", type: "iridium", online }] });
  queryClient.setQueryData(["browse-files", "otae1", "/srv/g"], listing);
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  act(() => root.render(
    <QueryClientProvider client={queryClient}>
      <Dialog.Root open>
        <FileWindow>
          <FileBrowser machine="otae1" path="/srv/g" />
        </FileWindow>
      </Dialog.Root>
    </QueryClientProvider>,
  ));
}

const key = (label: string) => Array.from(document.querySelectorAll("button")).find((b) => (b.getAttribute("aria-label") ?? b.textContent?.trim()) === label);

test("a node's folder: read only, no shell; 在此新建 adds its agents there", async () => {
  draw(true);
  // Picked in the switcher: its name, its node's badge, no "Link".
  expect(document.querySelector('[data-node="otae1"]')).not.toBeNull();
  expect(document.body.textContent).not.toContain("Link");
  expect(key(t("pick.newFolder"))?.disabled).toBe(true);
  expect(key(t("tty.new"))).toBeUndefined();
  const create = vi.spyOn(api, "create").mockResolvedValue({ id: "c1" } as Awaited<ReturnType<typeof api.create>>);
  const here = key(t("browse.newHere"))!;
  expect(here.disabled).toBe(false);
  await act(async () => here.click());
  expect(create).toHaveBeenCalledWith(expect.objectContaining({ cwd: "" }));
  expect(addingAt("c1")).toEqual({ node: "otae1", cwd: "/srv/g" });
});
