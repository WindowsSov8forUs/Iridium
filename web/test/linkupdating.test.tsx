// Link peer updating UI indicators (docs/link.md "对端更新中的重连与提示"):
// updating peers show 更新中 / 连接中（应用更新） in existing slots without masking true disconnects.
import { Tooltip } from "@base-ui/react/tooltip";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test } from "vitest";
import { knowMe } from "../src/api/client";
import type { App, Login, Session } from "../src/api/types.gen";
import { Where } from "../src/chat/away";
import { ChannelPage } from "../src/chat/channel/page";
import { WorkLine } from "../src/chat/work";
import { t } from "../src/i18n";
import { nodeIn } from "../src/node";
import { NodeGroupState } from "../src/nodebadge";
import { SessionRow } from "../src/sidebar";
import { setCarried } from "../src/store";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const app = (id: string, more: Partial<App>): App => ({ id, name: id, online: false, usedToday: 0, ...more });
const ME = { id: "home/o1", name: "kumo", app: "home", node: "home", login: "o1", local: true, public: false, admin: true, bash: true, usedToday: 0 };
knowMe(ME);

let client: QueryClient;
let fetched: typeof fetch;
const roots: ReturnType<typeof createRoot>[] = [];

beforeEach(() => {
  fetched = globalThis.fetch;
  globalThis.fetch = (async () => new Response("{}", { status: 404 })) as typeof fetch;
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  client.setQueryData(["me"], ME);
  client.setQueryData(["apps"], {
    apps: [
      app("otae", { type: "iridium", name: "otae", online: false, updating: true }),
      app("dead", { type: "iridium", name: "dead", online: false, updating: false }),
      app("live", { type: "iridium", name: "live", online: true, updating: true }),
      app("home", { web: true, online: true }),
    ],
    logins: [] as Login[],
    invites: [],
  });
});

afterEach(async () => {
  for (const r of roots.splice(0)) await act(async () => r.unmount());
  client.clear();
  globalThis.fetch = fetched;
  document.body.innerHTML = "";
});

async function draw(node: ReactNode): Promise<HTMLDivElement> {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  roots.push(root);
  await act(async () =>
    root.render(
      <QueryClientProvider client={client}>
        <Tooltip.Provider>{node}</Tooltip.Provider>
      </QueryClientProvider>,
    ),
  );
  return host;
}

describe("Link peer updating indicators", () => {
  test("nodeIn only marks updating when offline and updating, and prefers live noderows.nodes over stale apps", () => {
    const apps = (client.getQueryData(["apps"]) as { apps: App[] }).apps;
    expect(nodeIn("otae", apps)).toMatchObject({ online: false, updating: true });
    expect(nodeIn("dead", apps)).toMatchObject({ online: false, updating: false });
    expect(nodeIn("live", apps)).toMatchObject({ online: true, updating: false });
    // Before /apps refreshes (apps still says online: true), noderows.nodes immediately resolves updating/offline.
    expect(nodeIn("live", apps, { nodes: { live: "updating" } })).toMatchObject({ online: false, updating: true });
    expect(nodeIn("live", apps, { nodes: { live: "offline" } })).toMatchObject({ online: false, updating: false });
    expect(nodeIn("otae", apps, { nodes: { otae: "online" } })).toMatchObject({ online: true, updating: false });
    // Nodes absent from noderows.nodes fall back to apps cleanly.
    expect(nodeIn("otae", apps, { nodes: { live: "online" } })).toMatchObject({ online: false, updating: true });
  });

  test("NodeGroupState distinguishes updating from true disconnect", async () => {
    const el1 = await draw(<NodeGroupState node={{ id: "otae", name: "otae", online: false, updating: true }} />);
    expect(el1.textContent).toBe(t("top.updating"));

    const el2 = await draw(<NodeGroupState node={{ id: "dead", name: "dead", online: false, updating: false }} />);
    expect(el2.textContent).toBe(t("status.offline"));

    // True computer offline (off=true) is never masked by updating.
    const el3 = await draw(<NodeGroupState node={{ id: "otae", name: "otae", online: false, updating: true }} off />);
    expect(el3.textContent).toBe(t("status.offline"));
  });

  test("Where says 更新中 for a node updating and 已断开 for one away", async () => {
    const elUp = await draw(<Where place={{ node: "otae", path: "/repo" }} short />);
    expect(elUp.textContent).toContain(t("top.updating"));
    expect(elUp.textContent).not.toContain(t("status.offline"));

    const elOff = await draw(<Where place={{ node: "dead", path: "/repo" }} short />);
    expect(elOff.textContent).toContain(t("status.offline"));
    expect(elOff.textContent).not.toContain(t("top.updating"));
  });

  test("WorkLine shows 连接中（应用更新） while its node is updating", async () => {
    // Even after REACH ms has passed, updating node still shows status.connectingUpdate.
    const oldAt = Date.now() - 10_000;
    const elUp = await draw(
      <WorkLine channel="otae/ch1" n={1} session="far:otae/ch1:1" work={{ steps: 0, running: true, at: oldAt, from: 0 }} may away={{ node: "otae", path: "" }} />,
    );
    expect(elUp.textContent).toContain(t("status.connectingUpdate"));

    const elLive = await draw(
      <WorkLine channel="live/ch1" n={2} session="far:live/ch1:2" work={{ steps: 0, running: true, at: oldAt, from: 0 }} may away={{ node: "live", path: "" }} />,
    );
    expect(elLive.textContent).not.toContain(t("status.connectingUpdate"));
    expect(elLive.textContent).toContain(t("work.thinking"));
  });

  test("ChannelPage shows 连接中（应用更新） instead of chat.gone when far node is updating", async () => {
    setCarried("noderows", { channels: [], guilds: [] });
    const elUp = await draw(<ChannelPage id="otae/ch-missing" record={() => {}} />);
    expect(elUp.textContent).toContain(t("status.connectingUpdate"));
    expect(elUp.textContent).not.toContain(t("chat.gone"));

    const elDead = await draw(<ChannelPage id="dead/ch-missing" record={() => {}} />);
    expect(elDead.textContent).toContain(t("chat.gone"));
  });

  test("SessionRow's lamp says its node is updating, not away; one away has none of it", async () => {
    const farSession: Session = {
      id: "otae/ch1",
      agent: "claude",
      cwd: "",
      hosted: false,
      live: false,
      channel: true,
      name: "dev",
      status: "idle",
      node: "otae",
      offline: true,
      createdAt: 1,
      updatedAt: 1,
    };
    const elUp = await draw(<SessionRow s={farSession} depth={0} flip="f1" selected={false} onSelect={() => {}} chatCode={() => {}} />);
    expect(elUp.querySelector(`[role="img"][aria-label="${t("top.updating")}"]`)).not.toBeNull();
    expect(elUp.querySelector('[data-s="offline"]')).toBeNull();

    const deadSession: Session = { ...farSession, id: "dead/ch1", node: "dead" };
    const elDead = await draw(<SessionRow s={deadSession} depth={0} flip="f2" selected={false} onSelect={() => {}} chatCode={() => {}} />);
    expect(elDead.querySelector(`[role="img"][aria-label="${t("top.updating")}"]`)).toBeNull();
  });
});
