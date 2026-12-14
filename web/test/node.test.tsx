// Non-local members use "<node>/<name>" text prefixing (instead of a corner server badge on
// member avatars); remote folder groups keep NodeGroupMark in the sidebar/file browser.
import { Tooltip } from "@base-ui/react/tooltip";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, expect, test } from "vitest";
import type { App, Session, Workspace } from "../src/api/types.gen";
import { MemberFace } from "../src/chat/channel/face";
import { PersonCard } from "../src/chat/channel/person";
import { YouBubble } from "../src/chat/said";
import { nodeName, useNode, useNodeName } from "../src/nodebadge";
import type { Placed } from "../src/node";
import { buildTree } from "../src/tree";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const roots: ReturnType<typeof createRoot>[] = [];
afterEach(() => {
  for (const r of roots.splice(0)) act(() => r.unmount());
  document.body.innerHTML = "";
});

function renderWithApps(ui: ReactNode) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const app = (id: string, name: string): App => ({ id, name, type: "iridium", online: true, usedToday: 0 });
  client.setQueryData(["apps"], { apps: [app("otae", "Otae-1"), app("starfx", "StarFX")], logins: [], invites: [] });
  const box = document.createElement("div");
  document.body.append(box);
  const root = createRoot(box);
  roots.push(root);
  act(() =>
    root.render(
      <QueryClientProvider client={client}>
        <Tooltip.Provider>{ui}</Tooltip.Provider>
      </QueryClientProvider>,
    ),
  );
  return box;
}

function Probe({ of, name }: { of: Placed; name: string }) {
  const n = useNode(of);
  const label = useNodeName(of, name);
  return <span data-id={n?.id ?? ""} data-label={label}>{label}</span>;
}

test("a group the server says is another Iridium's is that node's in the sidebar's tree", () => {
  const ses = (id: string, workspace: number) => ({ id, cwd: "/w", updatedAt: 1, agent: "claude", status: "idle", hosted: true, live: false, channel: true, workspace }) as Session;
  const ws = [{ id: 1, name: "proj", path: "/w" }, { id: 2, name: "shared", path: "/w", _data: { node: "bee" } }] as Workspace[];
  const tree = buildTree([ses("a", 1), ses("b", 2)], ws, "-", 0);
  expect(tree.workspaces.map((w) => [w.key, w.node])).toEqual([
    ["w1", undefined],
    ["w2", "bee"],
  ]);
});

test("nodeName and useNodeName format non-local members as platform/name without double-prefixing", () => {
  expect(nodeName("kumo", undefined)).toBe("kumo");
  expect(nodeName("kumo", { name: "otae" })).toBe("otae/kumo");
  expect(nodeName("otae/kumo", { name: "otae" })).toBe("otae/kumo");

  // This Iridium is "home" (setup.ts <meta name="ir-node">).
  const onHome = renderWithApps(<Probe of={{ member: "otae/agent:s1", node: "home" }} name="Sora" />);
  expect(onHome.querySelector("[data-id]")?.getAttribute("data-id")).toBe("");
  expect(onHome.textContent).toBe("Sora");

  const onStar = renderWithApps(<Probe of={{ member: "otae/agent:s2", node: "starfx" }} name="Haru" />);
  expect(onStar.querySelector("[data-id]")?.getAttribute("data-id")).toBe("starfx");
  expect(onStar.textContent).toBe("StarFX/Haru");

  const onOtae = renderWithApps(<Probe of={{ member: "otae/agent:s3", node: "otae" }} name="Mio" />);
  expect(onOtae.querySelector("[data-id]")?.getAttribute("data-id")).toBe("otae");
  expect(onOtae.textContent).toBe("Otae-1/Mio");

  const bare = renderWithApps(<Probe of="otae/kumo" name="kumo" />);
  expect(bare.querySelector("[data-id]")?.getAttribute("data-id")).toBe("otae");
  expect(bare.textContent).toBe("Otae-1/kumo");
});

test("member faces omit corner node badges while sender headers and profile cards show platform/name", () => {
  const mf = renderWithApps(<MemberFace member="otae/agent:s3" name="Mio" agent="claude" node="otae" size={18} />);
  expect(mf.querySelector("[data-node]")).toBeNull();

  const bubble = renderWithApps(
    <YouBubble
      text="hello"
      who={{ kind: "you", name: "kumo", device: "laptop", node: "otae" }}
      left
    />,
  );
  expect(bubble.querySelector("[data-node]")).toBeNull();
  expect(bubble.textContent).toContain("Otae-1/kumo");

  const card = renderWithApps(<PersonCard user="otae/kumo" name="kumo" />);
  expect(card.querySelector("[data-node]")).toBeNull();
  expect(card.textContent).toContain("Otae-1/kumo");
});
