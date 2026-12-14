// File browser list (src/filebrowser.tsx): large folders draw only rows near the viewport in
// natural order with folders first, keep keyboard focus across scrolling and repeated .. climbs,
// and shut an open row menu on scroll or when a refresh removes its row.
import { Dialog } from "@base-ui/react/dialog";
import { QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, expect, test, vi } from "vitest";
import { api, queryClient } from "../src/api/client";
import type { DirEntry, DirListing } from "../src/api/types.gen";
import FileBrowser from "../src/filebrowser";
import { FileWindow } from "../src/file-window";
import { t } from "../src/i18n";

/** This machine's own page, logged in as a person (docs/node.md "本机"). */
const LOCAL_ME = { id: "home/o1", name: "kumo", app: "home", node: "home", login: "o1", local: true, shell: true, public: false, admin: true, bash: true, usedToday: 0 };

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const entry = (name: string, type = "file"): DirEntry => ({ name, type, size: 1, mtime: 1 });
const largeFolder = [
  ...Array.from({ length: 144 }, (_, i) => entry(`file ${144 - i}.png`)),
  ...Array.from({ length: 12 }, (_, i) => entry(`folder ${12 - i}`, "dir")),
];
const folderKey = (path: string) => ["browse-files", "", path];
let host: HTMLDivElement;
let root: Root;

function draw(path: string, directories: Record<string, DirEntry[]>, apps: unknown[] = []) {
  const listing = (path: string): DirListing => ({ path, open: true, entries: directories[path] ?? [] });
  vi.spyOn(api, "browseFiles").mockImplementation(async (path) => listing(path));
  vi.spyOn(api, "browseFileURL").mockReturnValue("data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7");
  queryClient.setQueryData(["me"], LOCAL_ME);
  queryClient.setQueryData(["apps"], { apps });
  for (const dir of Object.keys(directories)) queryClient.setQueryData(folderKey(dir), listing(dir));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  act(() => root.render(
    <QueryClientProvider client={queryClient}>
      <Dialog.Root open>
        <FileWindow>
          <FileBrowser machine="" path={path} />
        </FileWindow>
      </Dialog.Root>
    </QueryClientProvider>,
  ));
  const list = document.querySelector<HTMLUListElement>("ul[role=list]")!;
  const pane = list.parentElement!;
  // Happy DOM doesn't lay out the dialog. Give its scroll pane ten rows' worth of room.
  Object.defineProperty(pane, "clientHeight", { value: 360 });
  return { list, pane };
}

function button(scope: ParentNode, label: string) {
  const key = Array.from(scope.querySelectorAll("button")).find((key) =>
    (key.getAttribute("aria-label") ?? key.textContent?.trim()) === label,
  );
  if (!key) throw new Error(`No button named "${label}"`);
  return key;
}

async function scrollTo(pane: HTMLElement, top: number) {
  await act(async () => {
    pane.scrollTop = top;
    pane.dispatchEvent(new Event("scroll"));
    await new Promise<void>((done) => requestAnimationFrame(() => done()));
  });
}

afterEach(() => {
  if (root) act(() => root.unmount());
  host?.remove();
  queryClient.clear();
  vi.restoreAllMocks();
});

test("a long folder draws just the nearby rows, in natural order with folders first", async () => {
  const { list, pane } = draw("/top", { "/top": largeFolder });
  const labels = () => Array.from(list.querySelectorAll("button"), (row) => row.textContent);
  expect(list.children.length).toBeLessThan(50);
  expect(labels().slice(1, 23)).toEqual([
    ...Array.from({ length: 12 }, (_, i) => `folder ${i + 1}`),
    ...Array.from({ length: 10 }, (_, i) => `file ${i + 1}.png`),
  ]);
  await scrollTo(pane, 82 * 36);
  expect(list.children.length).toBeLessThan(50);
  expect(labels()).not.toContain("folder 1");
  const later = button(list, "file 70.png").closest("li");
  expect(later?.getAttribute("aria-setsize")).toBe(String(largeFolder.length + 1));
  expect(later?.getAttribute("aria-posinset")).toBe("83");
});

test("Back from a preview returns focus to its file after the list scrolls away", async () => {
  const { list, pane } = draw("/top", { "/top": largeFolder });
  const file = button(list, "file 1.png");
  act(() => file.click());
  const back = button(document, t("browse.toFolder"));
  act(() => back.focus());
  await scrollTo(pane, 82 * 36);
  act(() => back.click());
  expect(document.activeElement).toBe(file);
});

test("no shell key where none may be opened", () => {
  draw("/top", { "/top": [] });
  expect(() => button(document, t("tty.new"))).toThrow();
  button(document, t("browse.newHere"));
});

test("pick mode locks computer switcher, replaces New here with Choose this folder, and invokes onPick", () => {
  const picked: { machine: string; path: string }[] = [];
  const listing: DirListing = { path: "/top", open: true, entries: [] };
  vi.spyOn(api, "browseFiles").mockResolvedValue(listing);
  queryClient.setQueryData(["me"], LOCAL_ME);
  queryClient.setQueryData(["apps"], { apps: [] });
  queryClient.setQueryData(folderKey("/top"), listing);
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  act(() =>
    root.render(
      <QueryClientProvider client={queryClient}>
        <Dialog.Root open>
          <FileWindow>
            <FileBrowser machine="" path="/top" pick={{ lockMachine: true, onPick: (p) => void picked.push(p) }} />
          </FileWindow>
        </Dialog.Root>
      </QueryClientProvider>,
    ),
  );
  expect(() => button(document, t("browse.newHere"))).toThrow();
  expect(() => button(document, t("device.computer"))).toThrow();
  act(() => button(document, t("browse.chooseHere")).click());
  expect(picked).toEqual([{ machine: "", path: "/top" }]);
});

test("directory menu offers New group only on this host, not on another computer", async () => {
  const mac = { id: "mac1", name: "kumo-mac", type: "computer", online: true, usedToday: 0, computer: { os: "darwin", home: "/Users/kumo", sep: "/", agents: [], seenAt: 0 } };
  const local = draw("/top", { "/top": [entry("proj", "dir")] }, [mac]);
  await act(async () => void button(local.list, "proj").dispatchEvent(new MouseEvent("contextmenu", { button: 2, bubbles: true, cancelable: true })));
  expect([...document.querySelectorAll('[role="menuitem"]')].map((m) => m.textContent?.trim())).toContain(t("group.make"));

  act(() => root.unmount());
  host.remove();
  queryClient.clear();

  const listing: DirListing = { path: "/Users/kumo", open: true, entries: [entry("proj", "dir")] };
  vi.spyOn(api, "browseFiles").mockResolvedValue(listing);
  queryClient.setQueryData(["me"], LOCAL_ME);
  queryClient.setQueryData(["apps"], { apps: [mac] });
  queryClient.setQueryData(["browse-files", "mac1", "/Users/kumo"], listing);
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  act(() =>
    root.render(
      <QueryClientProvider client={queryClient}>
        <Dialog.Root open>
          <FileWindow>
            <FileBrowser machine="mac1" path="/Users/kumo" />
          </FileWindow>
        </Dialog.Root>
      </QueryClientProvider>,
    ),
  );
  const remoteList = document.querySelector<HTMLUListElement>("ul[role=list]")!;
  Object.defineProperty(remoteList.parentElement!, "clientHeight", { value: 360 });
  await act(async () => void button(remoteList, "proj").dispatchEvent(new MouseEvent("contextmenu", { button: 2, bubbles: true, cancelable: true })));
  const items = [...document.querySelectorAll('[role="menuitem"]')].map((m) => m.textContent?.trim());
  expect(items).not.toContain(t("group.make"));
  expect(items).toContain(t("browse.copyChatLink"));
});
