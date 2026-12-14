// 唤醒's list (wakelist.tsx, recv.tsx useRecvGroups) of a channel as it was when kumo #5108 was
// seen: a channel of another Iridium (otae) read from this one (kumo's), whose people are a few
// logins of otae's pages, a QQ Bot of two logins (kumo_QQ, otae_QQ), a Bot of one login (Koishi), a
// Bot taken whole (Webhook) and this Iridium itself, otae's Link, named "kumo" as a person there
// is; its agents otae's own and one this Iridium runs. The rows are those otae's own page draws
// for the same channel: 全体成员, the people, the agents (@), then each app once by its own name,
// QQ's logins folded under it, never a row titled by a login. Drawn from the members' answer in
// both, ids as the server gives them here (linknode.go nodeIDs.members).
import { Menu } from "@base-ui/react/menu";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, useState, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test } from "vitest";
import type { ChannelMembers, Login } from "../src/api/types.gen";
import { useRecvGroups, type RecvGroups } from "../src/chat/channel/recv";
import { APPROVE_DEFAULT_ENTRY, ApprovePick } from "../src/chat/channel/members";
import { WakeList } from "../src/chat/channel/wakelist";
import { t } from "../src/i18n";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

// This Iridium is the node "home" (named kumo at otae); otae the node "otae" here. Every member and
// login by its ID whole (docs/node.md "身份"), the same on both sides; each app by its ID at otae
// (bare: an app is not an identity).
const FAR = "otae/c1";
const APPS: ChannelMembers["apps"] = [
  { id: "otae", name: "ir_web", web: true, member: "otae/*", whole: true },
  { id: "home", name: "kumo", type: "iridium", member: "home/*", whole: true },
  { id: "qq", name: "QQ", type: "bot", member: "otae/qq/*", whole: true },
  { id: "koishi", name: "Koishi", type: "bot", member: "otae/koishi/*" },
  { id: "hook", name: "Webhook", type: "bot", member: "otae/hook/*", whole: true },
];
const far: ChannelMembers = {
  channel: FAR,
  joined: true,
  me: "home/me1",
  // guild.member.list of it (api.ts farMembers): otae's agents, the agent this Iridium runs there,
  // this Iridium's own logins (a person, its own QQ Bot's two: the rows that were drawn as apps).
  members: [
    { member: "otae/agent:a1", name: "Kaede", node: "otae", agent: "claude" },
    { member: "otae/agent:a2", name: "Mio", node: "otae", agent: "codex" },
    { member: "otae/agent:a3", name: "Rin", node: "otae", agent: "claude" },
    { member: "home/agent:s9", name: "Sora", agent: "claude" },
    { member: "home/me1", name: "kumo" },
    { member: "home/hereqq/7", name: "kumo_QQ" },
    { member: "home/hereqq/8", name: "otae_QQ" },
  ],
  apps: APPS,
  logins: [
    { app: "otae", id: "u1", name: "kumo", member: "otae/u1", node: "otae" },
    { app: "otae", id: "u2", name: "otae", member: "otae/u2", node: "otae" },
    { app: "otae", id: "u3", name: "WindowsSov8", member: "otae/u3", node: "otae" },
    { app: "home", id: "me1", name: "kumo", member: "home/me1" },
    { app: "home", id: "agent:s9", name: "Sora", member: "home/agent:s9" },
    { app: "qq", id: "1", name: "kumo_QQ", member: "otae/qq/1", node: "otae" },
    { app: "qq", id: "2", name: "otae_QQ", member: "otae/qq/2", node: "otae" },
    { app: "koishi", id: "k1", name: "Koishi", member: "otae/koishi/k1", node: "otae" },
  ],
};

// The same channel as otae's own page reads it: the rows of its own members' answer.
const LOCAL = "c1";
const local: ChannelMembers = {
  channel: LOCAL,
  joined: true,
  me: "otae/u2",
  members: [
    { member: "*" },
    { member: "otae/agent:a1", session: "a1", agent: "claude", name: "Claude Opus", nick: "Kaede", shown: "Kaede" },
    { member: "otae/agent:a2", session: "a2", agent: "codex", name: "GPT", nick: "Mio", shown: "Mio" },
    { member: "otae/agent:a3", session: "a3", agent: "claude", name: "Claude Opus", nick: "Rin", shown: "Rin" },
    // The agent kumo's Iridium runs: a row of otae's by otae's own id for it (the fixture's: only
    // where its row is and what it is called are compared, SEAT).
    { member: "otae/agent:x9", session: "x9", agent: "claude", name: "Sora", nick: "Sora", shown: "Sora" },
  ],
  apps: APPS,
  logins: [
    { app: "otae", id: "u1", name: "kumo", member: "otae/u1" },
    { app: "otae", id: "u2", name: "otae", member: "otae/u2" },
    { app: "otae", id: "u3", name: "WindowsSov8", member: "otae/u3" },
    { app: "home", id: "me1", name: "kumo", member: "home/me1" },
    { app: "home", id: "agent:s9", name: "Sora", member: "home/agent:s9" },
    { app: "qq", id: "1", name: "kumo_QQ", member: "otae/qq/1" },
    { app: "qq", id: "2", name: "otae_QQ", member: "otae/qq/2" },
    { app: "koishi", id: "k1", name: "Koishi", member: "otae/koishi/k1" },
  ],
};

let client: QueryClient;
let fetched: typeof fetch;
const roots: ReturnType<typeof createRoot>[] = [];
beforeEach(() => {
  fetched = globalThis.fetch;
  globalThis.fetch = (async () => new Response("{}", { status: 404 })) as typeof fetch;
  client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
  client.setQueryData(["me"], { id: "home/me1", name: "kumo", app: "home", node: "home", login: "me1", local: true, public: false, admin: true, bash: true, usedToday: 0 });
  client.setQueryData(["apps"], { apps: [{ id: "otae", name: "otae", type: "iridium", online: true, usedToday: 0 }], logins: [] as Login[], invites: [] });
  client.setQueryData(["members", FAR], far);
  client.setQueryData(["members", LOCAL], local);
});
afterEach(async () => {
  for (const r of roots.splice(0)) await act(async () => r.unmount());
  client.clear();
  globalThis.fetch = fetched;
  document.body.innerHTML = "";
});
async function draw(node: ReactNode) {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  roots.push(root);
  await act(async () => root.render(<QueryClientProvider client={client}>{node}</QueryClientProvider>));
}

/** The groups of channel's 唤醒 in the menu of the agent whose member is skip. */
async function groupsOf(channel: string, skip: string): Promise<RecvGroups> {
  let got: RecvGroups | undefined;
  function Probe() {
    got = useRecvGroups(channel, skip);
    return null;
  }
  await draw(<Probe />);
  return got!;
}

type Shape = { main: string[]; apps: { name: string; direct?: string; all?: string; logins: string[] }[] };
/** The groups as rows: "<entry> <label>", each entry made by id (far's ids as otae's own). */
const shape = (g: RecvGroups, id: (entry: string) => string = (e) => e): Shape => ({
  main: g.main.map((o) => `${id(o.entry)} ${o.label}`),
  apps: g.apps.map((a) => ({ name: a.name, direct: a.direct && id(a.direct), all: a.all && id(a.all), logins: a.logins.map((l) => `${id(l.entry)} ${l.label}`) })),
});
/** A member of otae's channel by its ID here, as otae has it: the same ID (docs/node.md "身份"),
 *  but the agent this Iridium runs there, which has a row of otae's own. */
const SEAT: Record<string, string> = { "home/agent:s9": "otae/agent:x9" };
const there = (e: string) => SEAT[e] ?? e;

const EVERYONE = () => t("channel.recvEveryone");

describe("唤醒 of a channel of another Iridium (kumo #5108)", () => {
  test("全体成员, the people, the agents, then each app once by its own name; QQ's logins under QQ", async () => {
    const g = await groupsOf(FAR, "otae/agent:a1");
    expect(shape(g)).toEqual({
      main: [`* ${EVERYONE()}`, "otae/u1 kumo", "otae/u2 otae", "otae/u3 WindowsSov8", "otae/agent:a2 @Mio", "otae/agent:a3 @Rin", "home/agent:s9 @Sora"],
      apps: [
        { name: "kumo", direct: "home/*", all: undefined, logins: [] },
        { name: "QQ", direct: undefined, all: "otae/qq/*", logins: ["otae/qq/1 kumo_QQ", "otae/qq/2 otae_QQ"] },
        { name: "Koishi", direct: "otae/koishi/k1", all: undefined, logins: [] },
        { name: "Webhook", direct: "otae/hook/*", all: undefined, logins: [] },
      ],
    });
    // No row titled by a login of QQ's, at either level of rows.
    const titles = [...g.main.map((o) => o.label), ...g.apps.map((a) => a.name)];
    expect(titles.filter((x) => /_QQ$/.test(x))).toEqual([]);
    // Nothing twice, and not the agent whose menu it is.
    const entries = [...g.main.map((o) => o.entry), ...g.apps.flatMap((a) => [a.direct, a.all, ...a.logins.map((l) => l.entry)].filter((x): x is string => !!x))];
    expect(new Set(entries).size).toBe(entries.length);
    expect(entries).not.toContain("otae/agent:a1");
    expect(g.main.filter((o) => o.label.startsWith("@")).map((o) => o.entry)).toEqual(["otae/agent:a2", "otae/agent:a3", "home/agent:s9"]);
  });

  test("the same rows as its own Iridium's page has for it", async () => {
    const here = shape(await groupsOf(FAR, "otae/agent:a1"), there);
    const home = shape(await groupsOf(LOCAL, "otae/agent:a1"));
    expect(here).toEqual(home);
    expect(home.apps.map((a) => a.name)).toEqual(["kumo", "QQ", "Koishi", "Webhook"]);
  });

  test("drawn: the rows in order, QQ one row that unfolds to its two logins", async () => {
    function List() {
      const { main, apps } = useRecvGroups(FAR, "otae/agent:a1");
      return (
        <Menu.Root open>
          <Menu.Portal>
            <Menu.Positioner>
              <Menu.Popup>
                <WakeList main={main} apps={apps} from={["otae/qq/2"]} flip={() => () => {}} />
              </Menu.Popup>
            </Menu.Positioner>
          </Menu.Portal>
        </Menu.Root>
      );
    }
    await draw(<List />);
    await act(async () => new Promise((r) => setTimeout(r, 20)));
    // The rows one sees: not those of a Bot's logins still folded (inert).
    // Each by its name (its face may be a letter).
    const label = (x: Element) => x.querySelector(":scope > span.truncate")?.textContent ?? "";
    const seen = () => [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')].filter((x) => !x.closest("[inert]")).map(label);
    const top = [t("on.at"), EVERYONE(), "otae/kumo", "otae/otae", "otae/WindowsSov8", "@otae/Mio", "@otae/Rin", "@Sora", "kumo", "QQ", "Koishi", "Webhook"];
    expect(seen()).toEqual(top);
    // Told apart by text prefix: the person of otae is "otae/kumo", the Link is "kumo", with no corner node badges on member faces.
    expect(document.querySelector(`[data-wake="otae/u1"] [data-node]`)).toBeNull();
    expect(document.querySelector(`[data-wake="home/*"] [data-node]`)).toBeNull();
    // QQ: one row, ticked as one of its logins is, its logins under it once pressed.
    const fold = document.querySelector<HTMLElement>('[data-fold="qq"]')!;
    const head = fold.querySelector<HTMLElement>("[aria-expanded]")!;
    expect(document.querySelectorAll("[data-fold]")).toHaveLength(1);
    expect(label(head)).toBe("QQ");
    expect(head.getAttribute("aria-expanded")).toBe("false");
    expect(head.dataset.on).toBeDefined();
    await act(async () => head.click());
    expect(head.getAttribute("aria-expanded")).toBe("true");
    expect(seen()).toEqual([...top.slice(0, 10), t("channel.everyone"), "kumo_QQ", "otae_QQ", ...top.slice(10)]);
    expect([...fold.querySelectorAll<HTMLElement>("[data-wake]")].map((x) => `${x.dataset.wake}${x.dataset.on !== undefined ? " on" : ""}`)).toEqual(["otae/qq/*", "otae/qq/1", "otae/qq/2 on"]);
  });
});

describe("审批 menu default routing item (#696)", () => {
  test("default item is ticked when empty, unticks on explicit selection, and resets on click or clearing last explicit item", async () => {
    const history: string[][] = [];
    function Harness() {
      const [approvers, setApprovers] = useState<string[]>([]);
      const set = (next: string[]) => {
        history.push(next);
        setApprovers(next);
      };
      const a = { session: "a1", member: "otae/agent:a1", agent: "claude" as const, nick: "Kaede", name: "Claude", status: "idle" as const, on: [], approvers };
      return (
        <Menu.Root open>
          <Menu.Portal>
            <Menu.Positioner>
              <Menu.Popup>
                <ApprovePick channel={FAR} a={a} set={set} i={0} />
              </Menu.Popup>
            </Menu.Positioner>
          </Menu.Portal>
        </Menu.Root>
      );
    }

    await draw(<Harness />);
    await act(async () => { await Promise.resolve(); });
    const note = () => document.querySelector<HTMLElement>("[data-approve-note]")?.textContent ?? "";
    expect(note()).toBe(t("channel.approveDefault"));

    // Open the 审批 submenu trigger.
    const trigger = [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')].find((el) => el.textContent?.includes(t("channel.approve")))!;
    await act(async () => trigger.click());
    await act(async () => { await Promise.resolve(); });

    const rowOf = (entry: string) => document.querySelector<HTMLElement>(`[data-wake="${entry}"]`);
    const defRow = () => rowOf(APPROVE_DEFAULT_ENTRY)!;
    const mioRow = () => rowOf("otae/agent:a2")!;

    // 1. Initially empty -> default item shown at top and ticked; explicit items unticked.
    expect(defRow().textContent).toContain(t("channel.approveOrigin"));
    expect(defRow().dataset.on).toBe("true");
    expect(mioRow().dataset.on).toBeUndefined();

    // 2. Selecting an explicit member switches away from default.
    await act(async () => mioRow().click());
    expect(history.at(-1)).toEqual(["otae/agent:a2"]);
    expect(defRow().dataset.on).toBeUndefined();
    expect(mioRow().dataset.on).toBe("true");

    // 3. Clicking the default item returns to empty (default ticked).
    await act(async () => defRow().click());
    expect(history.at(-1)).toEqual([]);
    expect(defRow().dataset.on).toBe("true");
    expect(mioRow().dataset.on).toBeUndefined();
    expect(note()).toBe(t("channel.approveDefault"));

    // 4. Selecting then unchecking the last explicit item also returns to default ticked.
    await act(async () => mioRow().click());
    expect(defRow().dataset.on).toBeUndefined();
    await act(async () => mioRow().click());
    expect(history.at(-1)).toEqual([]);
    expect(defRow().dataset.on).toBe("true");
    expect(mioRow().dataset.on).toBeUndefined();
  });
});
