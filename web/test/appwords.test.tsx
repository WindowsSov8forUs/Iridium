// The app's own pages in the app's language (ask, who, add, hub): they follow app.json lang
// without importing the main-app i18n bundle.
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, test } from "vitest";
import { Login } from "../src/appwin/login";
import { useWords, w } from "../src/appwin/words";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

function Row() {
  useWords();
  return <p>{w("添加服务器")} · {w("{n} 条请求", { n: 3 })} · {w("QGI IR")}</p>;
}

test("the app's pages follow the app's language", async () => {
  const host = document.createElement("div");
  document.body.append(host);
  const tell = (detail: unknown) => window.dispatchEvent(new CustomEvent("ir-app", { detail }));
  await act(async () => tell({ lang: "zh" }));
  await act(async () => createRoot(host).render(<Row />));
  expect(host.textContent).toBe("添加服务器 · 3 条请求 · QGI IR");
  await act(async () => tell({ lang: "en" }));
  expect(host.textContent).toBe("Add server · 3 requests · QGI IR");
  expect(localStorage.getItem("ir-app-lang")).toBe("en");
  host.remove();
});

test("login window keys follow appwin words without main-app i18n", async () => {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  const tell = (detail: unknown) => window.dispatchEvent(new CustomEvent("ir-app", { detail }));
  await act(async () => root.render(<Login />));
  await act(async () => tell({ lang: "zh", os: "linux", servers: [] }));
  expect(host.querySelector("[data-win-keys] button")?.getAttribute("aria-label")).toBe("最小化");
  await act(async () => tell({ lang: "en" }));
  expect(host.querySelector("[data-win-keys] button")?.getAttribute("aria-label")).toBe("Minimize");
  await act(async () => root.unmount());
  host.remove();
});
