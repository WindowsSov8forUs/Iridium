// The page kept who it was last (ME_KEY: a local login, otae-3) and the daemon now takes it for
// another (that local login gone: this machine's own way in, the host). Asked as the one kept,
// every request was refused, who it is too, and the page stayed no one, its 设置 empty, reload
// after reload (otae-c #551). Who it is is asked as no one in particular; once it says another,
// what was asked as the one kept is asked again.
import { QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, expect, test, vi } from "vitest";
import { queryClient } from "../src/api/client";
import type { Me } from "../src/api/types.gen";
import { useGuestFollow, useMe } from "../src/data";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const host: Me = { id: "local", name: "otae", app: "local", node: "home", local: true, admin: true, bash: true, usedToday: 0, public: false };
afterEach(() => (vi.unstubAllGlobals(), localStorage.clear(), queryClient.clear()));

function Page() {
  useMe();
  useGuestFollow();
  return null;
}

test("a who kept from before, refused as another: who it is now, and the rest again", async () => {
  localStorage.setItem("ir:me7", JSON.stringify({ id: "home/o3", name: "otae-3", app: "home", node: "home", login: "o3", local: true, admin: true, bash: true, usedToday: 0, public: false }));
  vi.stubGlobal("fetch", async (url: string, init?: RequestInit) => {
    const h = new Headers(init?.headers);
    // The daemon: Satori-Platform not the caller's (satori.go): 403.
    if (h.get("satori-platform") && h.get("satori-platform") !== "local")
      return new Response(JSON.stringify({ code: "no_such_login" }), { status: 403, headers: { "content-type": "application/json" } });
    if (String(url).endsWith("/v1/internal/me")) return new Response(JSON.stringify(host), { status: 200, headers: { "content-type": "application/json" } });
    return new Response("{}", { status: 200, headers: { "content-type": "application/json" } });
  });
  const el = document.createElement("div");
  await act(async () => createRoot(el).render(<QueryClientProvider client={queryClient}><Page /></QueryClientProvider>));
  queryClient.setQueryData(["apps"], { refused: true });
  await act(async () => void (await new Promise((r) => setTimeout(r, 30))));
  expect(queryClient.getQueryData<Me>(["me"])).toMatchObject({ app: "local", name: "otae" });
  expect(queryClient.getQueryState(["apps"])?.isInvalidated).toBe(true);
});
