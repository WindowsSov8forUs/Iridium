// 添加服务器 on a phone (src/appwin/login.tsx): no rail beside it, so every server is listed there, and
// 返回 goes to the one used last.
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { Login } from "../src/appwin/login";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLElement;
let root: ReturnType<typeof createRoot>;
let said: string[];
const tell = (detail: unknown) => act(() => void dispatchEvent(new CustomEvent("ir-app", { detail })));
const button = (text: string) => [...host.querySelectorAll("button")].find((b) => b.textContent?.includes(text));
const servers = [
  { url: "https://a", host: "a", loggedIn: true },
  { url: "https://b", host: "b", loggedIn: true, title: "Bee" },
  { url: "https://c", host: "c", loggedIn: false },
];

beforeEach(() => {
  said = [];
  (window as { _wails?: unknown })._wails = { invoke: (m: string) => void said.push(m) };
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  act(() => root.render(<Login initialView="add" />));
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  delete (window as { _wails?: unknown })._wails;
});

test("a phone: all the servers, one pressed opened, 返回 to the one used last", async () => {
  tell({ os: "android", lang: "zh", servers, current: "https://b" });
  act(() => button("Bee")!.click());
  expect(said).toContain("ir:open:https://b");
  said = [];
  act(() => button("返回")!.click());
  expect(said).toEqual(["ir:open:https://b"]);
  act(() => button("c")!.click());
  // Its page comes once the list has faded out.
  await vi.waitFor(() => expect(button("申请连接")).toBeDefined(), 10_000);
  act(() => button("登录")!.click());
  expect(said).toContain("ir:login:https://c");
  act(() => button("申请连接")!.click());
  expect(button("发送申请")).toBeDefined();
  expect(button("共享本机")).toBeUndefined(); // a phone has no Iridium of its own to share
});

test("a phone with none logged in to has nothing to go back to", () => {
  tell({ os: "android", lang: "zh", servers: [servers[2]] });
  expect(button("返回")).toBeUndefined();
  expect(host.querySelector('[aria-label="添加此电脑"]')).toBeNull();
});

test("a computer: only those not logged in to; the others are in its rail", () => {
  tell({ os: "linux", lang: "zh", servers });
  expect(button("Bee")).toBeUndefined();
  expect(button("c")).toBeDefined();
  expect(host.querySelector('[aria-label="添加此电脑"]')).not.toBeNull();
  expect(button("返回")).toBeUndefined();
});

test("database-newer shows update guidance, hides beta note when beta is on, and opens updates", async () => {
  act(() => root.render(<Login key="db-newer" initialView="who" />));
  tell({ os: "linux", lang: "zh", servers: [], serverError: "database-newer", beta: false });
  expect(host.textContent).toContain("本机数据已由更新的版本升级，请更新应用");
  expect(host.textContent).toContain("若数据来自测试版，请打开 Beta 更新");
  act(() => button("检查更新")!.click());
  expect(said).toContain("ir:open-updates");

  tell({ os: "linux", lang: "zh", servers: [], serverError: "database-newer", beta: true });
  expect(host.textContent).toContain("本机数据已由更新的版本升级，请更新应用");
  expect(host.textContent).not.toContain("若数据来自测试版，请打开 Beta 更新");

  act(() => button("连接已有服务器")!.click());
  await vi.waitFor(() => expect(host.textContent).toContain("添加服务器"), 10_000);
});
