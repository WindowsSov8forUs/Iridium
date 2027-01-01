import { Tooltip } from "@base-ui/react/tooltip";
import { QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { api, queryClient, speakAs } from "../src/api/client";
import type { Profile } from "../src/api/types.gen";
import { ChannelCard } from "../src/chat/channel/channelcard";
import { AgentCard } from "../src/chat/channel/members";
import { PersonCard } from "../src/chat/channel/person";
import { t } from "../src/i18n";
import { setOwnNode } from "../src/places";
import { setCarried } from "../src/store";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const owner = { id: "home/me", node: "home", name: "Me", login: "me", app: "home", bash: true, avatar: "/me.png" };
const guest = { id: "home/guest", node: "home", name: "Guest", login: "guest", app: "home", bash: false };

let host: HTMLDivElement;
let root: ReturnType<typeof createRoot>;

async function draw(content: ReactNode) {
  await act(async () =>
    root.render(
      <QueryClientProvider client={queryClient}>
        <Tooltip.Provider>{content}</Tooltip.Provider>
      </QueryClientProvider>,
    ),
  );
}

const setInput = (el: HTMLInputElement, val: string) => {
  const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
  setter.call(el, val);
  el.dispatchEvent(new Event("input", { bubbles: true }));
};

beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  queryClient.clear();
  speakAs("home", "me");
  setOwnNode("Home");
  queryClient.setQueryData(["me"], owner);
  vi.spyOn(api, "me").mockResolvedValue(owner as never);
  vi.spyOn(api, "apps").mockResolvedValue({ apps: [], logins: [], invites: [] } as never);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.restoreAllMocks();
  setCarried("list", undefined);
  setCarried("faces", undefined);
  queryClient.clear();
  speakAs("", "");
});

test.each(["ch1", "east/ch1"])("AgentCard edits only the nickname in %s and clears it back to the fixed name", async (channel) => {
  const member = channel.includes("/") ? "east/agent:s1" : "home/agent:s1";
  const card: Profile = { id: member, kind: "agent", name: "Claude", agentName: "Haku", avatar: "/face.png", agent: "claude" };
  vi.spyOn(api, "memberCard").mockResolvedValue(card as never);
  const row = { session: "s1", member, agent: "claude" as const, agentName: "Haku", nick: "Haku", name: "Claude", status: "idle" as const, on: [], avatar: "/face.png" };
  let nick = row.nick;
  const roster = () => ({ channel, joined: true, apps: [], logins: [], members: [{ ...row, nick, shown: nick }] });
  queryClient.setQueryData(["members", channel], roster());
  vi.spyOn(api, "members").mockImplementation(async () => roster());
  const patch = vi.spyOn(api, "patchMember").mockImplementation(async (_id, _who, p) => {
    nick = p.nick || row.nick;
    return roster();
  });
  const render = () => draw(<AgentCard channel={channel} a={row} may call={vi.fn()} record={vi.fn()} done={vi.fn()} />);
  await render();
  expect(host.querySelector(`button[aria-label="${t("profile.avatarChange")}"]`)).toBeTruthy();
  const rename = async (from: string, value: string) => {
    await act(async () => host.querySelector<HTMLButtonElement>(`button[aria-label="${t("menu.rename")}"]`)!.click());
    const input = host.querySelector<HTMLInputElement>(`input[aria-label="${t("profile.nickname")}"]`)!;
    expect(input.value).toBe(from);
    expect(input.placeholder).toBe("Haku");
    await act(async () => setInput(input, value));
    await act(async () => void input.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true })));
    expect(patch).toHaveBeenLastCalledWith(channel, member, { nick: value });
  };
  await rename("Haku", "Shiro");
  await vi.waitFor(() => expect(host.textContent).toContain("Shiro"));
  expect(host.textContent).toContain("Haku · Claude");
  await rename("Shiro", "");
  await vi.waitFor(() => expect(host.textContent).not.toContain("Shiro"));
  expect(host.textContent).toContain("Haku");
  expect(host.textContent).not.toContain("Haku · Claude");

  queryClient.setQueryData(["me"], guest);
  vi.mocked(api.me).mockResolvedValue(guest as never);
  await render();
  expect(host.querySelector(`button[aria-label="${t("profile.avatarChange")}"]`)).toBeNull();
  expect(host.querySelector(`button[aria-label="${t("menu.rename")}"]`)).toBeNull();
});

test("ChannelCard edits name and avatar inline and stays read-only for non-members", async () => {
  const chProfile: Profile = { id: "ch1", kind: "channel", name: "Dev Room", avatar: "/ch.png" };
  vi.spyOn(api, "channelProfile").mockResolvedValue(chProfile as never);
  vi.spyOn(api, "members").mockResolvedValue({ channel: "ch1", joined: true, members: [] } as never);
  const patch = vi.spyOn(api, "patchChannel").mockResolvedValue({ ...chProfile, name: "Core Room" } as never);

  await draw(<ChannelCard id="ch1" agent={"" as never} asked={false} kidsAt={false} />);
  await act(async () => await Promise.resolve());
  expect(host.querySelector(`button[aria-label="${t("profile.avatarChange")}"]`)).toBeTruthy();

  await act(async () => host.querySelector<HTMLButtonElement>(`button[aria-label="${t("menu.rename")}"]`)!.click());
  const input = host.querySelector<HTMLInputElement>(`input[aria-label="${t("profile.name")}"]`)!;
  await act(async () => setInput(input, "Core Room"));
  await act(async () => void input.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true })));
  expect(patch).toHaveBeenCalledWith("ch1", { name: "Core Room" });

  queryClient.setQueryData(["members", "ch1"], { channel: "ch1", joined: false, members: [] });
  await draw(<ChannelCard id="ch1" agent={"" as never} asked={false} kidsAt={false} />);
  expect(host.querySelector(`button[aria-label="${t("profile.avatarChange")}"]`)).toBeNull();
  expect(host.querySelector(`button[aria-label="${t("menu.rename")}"]`)).toBeNull();
});

test("a channel with no picture of its own has its one agent's", async () => {
  const chProfile: Profile = { id: "ch-sole", kind: "channel", name: "PR 合并审查" };
  vi.spyOn(api, "channelProfile").mockResolvedValue(chProfile as never);
  queryClient.setQueryData(["members", "ch-sole"], {
    channel: "ch-sole",
    joined: true,
    members: [{ member: "home/agent:s-agy", session: "s-agy", agent: "agy", nick: "Hiroki", name: "Antigravity" }],
  });
  setCarried("faces", { "c:ch-sole": "", "s-agy": "v1" });

  await draw(<ChannelCard id="ch-sole" agent={"agy" as never} asked={false} kidsAt={false} />);
  await act(async () => await Promise.resolve());
  const face = host.querySelector(`button[aria-label="${t("profile.avatarChange")}"]`)!;
  expect(face.querySelector('img[src*="/v1/internal/channels/s-agy/avatar?v=v1"]')).not.toBeNull();
});

test("PersonCard allows inline editing only on the current user's own card", async () => {
  vi.spyOn(api, "memberCard").mockResolvedValue({ id: "home/me", kind: "person", name: "Me", avatar: "/me.png" } as never);
  const saveProfile = vi.spyOn(api, "profile").mockResolvedValue({ name: "Kumo", avatar: "/me.png" } as never);

  await draw(<PersonCard user="home/me" name="Me" avatar="/me.png" />);
  expect(host.querySelector(`button[aria-label="${t("profile.avatarChange")}"]`)).toBeTruthy();
  await act(async () => host.querySelector<HTMLButtonElement>(`button[aria-label="${t("menu.rename")}"]`)!.click());
  const input = host.querySelector<HTMLInputElement>(`input[aria-label="${t("profile.name")}"]`)!;
  await act(async () => setInput(input, "Kumo"));
  await act(async () => void input.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true })));
  expect(saveProfile).toHaveBeenCalledWith({ name: "Kumo" });

  await draw(<PersonCard user="home/other" name="Other" />);
  expect(host.querySelector(`button[aria-label="${t("profile.avatarChange")}"]`)).toBeNull();
  expect(host.querySelector(`button[aria-label="${t("menu.rename")}"]`)).toBeNull();
});
