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
  queryClient.clear();
  speakAs("", "");
});

test("AgentCard edits avatar and name inline without 编辑资料 button and stays read-only for guests", async () => {
  const cardData: Profile = { id: "home/agent:s1", kind: "agent", name: "Claude", agentName: "Haku", avatar: "/face.png", agent: "claude" };
  vi.spyOn(api, "memberCard").mockResolvedValue(cardData as never);
  const patch = vi.spyOn(api, "patchMemberCard").mockResolvedValue({ ...cardData, agentName: "Shiro" } as never);
  const row = { session: "s1", member: "home/agent:s1", agent: "claude" as const, nick: "Haku", name: "Claude", status: "idle" as const, on: [], avatar: "/face.png" };

  await draw(<AgentCard channel="ch1" a={row} may call={vi.fn()} record={vi.fn()} done={vi.fn()} />);
  expect(host.textContent).not.toContain(t("profile.edit"));
  expect(host.querySelector(`button[aria-label="${t("profile.avatarChange")}"]`)).toBeTruthy();

  await act(async () => host.querySelector<HTMLButtonElement>(`button[aria-label="${t("menu.rename")}"]`)!.click());
  const input = host.querySelector<HTMLInputElement>(`input[aria-label="${t("profile.name")}"]`)!;
  await act(async () => setInput(input, "Shiro"));
  await act(async () => void input.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true })));
  expect(patch).toHaveBeenCalledWith("home/agent:s1", { name: "Shiro" }, "ch1");

  const removeBtn = [...host.querySelectorAll("button")].find((b) => b.textContent === t("group.removeFace"))!;
  expect(removeBtn).toBeTruthy();
  await act(async () => removeBtn.click());
  expect(patch).toHaveBeenLastCalledWith("home/agent:s1", { avatar: "" }, "ch1");

  // Guest user sees the agent card read-only.
  queryClient.setQueryData(["me"], guest);
  vi.spyOn(api, "me").mockResolvedValue(guest as never);
  await draw(<AgentCard channel="ch1" a={row} may call={vi.fn()} record={vi.fn()} done={vi.fn()} />);
  expect(host.querySelector(`button[aria-label="${t("profile.avatarChange")}"]`)).toBeNull();
  expect(host.querySelector(`button[aria-label="${t("menu.rename")}"]`)).toBeNull();
});

test("ChannelCard edits name and avatar inline without 编辑资料 button and stays read-only for non-members", async () => {
  const chProfile: Profile = { id: "ch1", kind: "channel", name: "Dev Room", avatar: "/ch.png" };
  vi.spyOn(api, "channelProfile").mockResolvedValue(chProfile as never);
  vi.spyOn(api, "members").mockResolvedValue({ channel: "ch1", joined: true, members: [] } as never);
  const patch = vi.spyOn(api, "patchChannel").mockResolvedValue({ ...chProfile, name: "Core Room" } as never);

  await draw(<ChannelCard id="ch1" agent={"" as never} />);
  await act(async () => await Promise.resolve());
  expect(host.textContent).not.toContain(t("profile.edit"));
  expect(host.querySelector(`button[aria-label="${t("profile.avatarChange")}"]`)).toBeTruthy();

  await act(async () => host.querySelector<HTMLButtonElement>(`button[aria-label="${t("menu.rename")}"]`)!.click());
  const input = host.querySelector<HTMLInputElement>(`input[aria-label="${t("profile.name")}"]`)!;
  await act(async () => setInput(input, "Core Room"));
  await act(async () => void input.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true })));
  expect(patch).toHaveBeenCalledWith("ch1", { name: "Core Room" });

  queryClient.setQueryData(["members", "ch1"], { channel: "ch1", joined: false, members: [] });
  await draw(<ChannelCard id="ch1" agent={"" as never} />);
  expect(host.querySelector(`button[aria-label="${t("profile.avatarChange")}"]`)).toBeNull();
  expect(host.querySelector(`button[aria-label="${t("menu.rename")}"]`)).toBeNull();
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
