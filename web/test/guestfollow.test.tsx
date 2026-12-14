// A login's 访客模式 changed while its page is open (data.ts useGuestFollow; kumo, 2026-12-02: made
// a guest and not again, its page drew as a guest's till reloaded): who this is is asked again as
// the stream's count of app changes moves and as the stream opens again; once it turns, every
// other query is asked again.
import { QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { queryClient } from "../src/api/client";
import type { Me } from "../src/api/types.gen";
import { useGuestFollow, useMe } from "../src/data";
import { setCarried } from "../src/store";
import { opened } from "../src/stream";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let me: Me = { id: "home/o1", name: "otae", app: "home", node: "home", login: "o1", web: true, admin: true, bash: true, public: true, usedToday: 0 };
let asked = 0;
beforeEach(() => {
  queryClient.clear();
  localStorage.clear();
  asked = 0;
  vi.stubGlobal("fetch", async (url: string) => {
    if (String(url).endsWith("/v1/internal/me")) {
      asked++;
      return new Response(JSON.stringify(me), { status: 200, headers: { "content-type": "application/json" } });
    }
    return new Response("{}", { status: 404, headers: { "content-type": "application/json" } });
  });
});
afterEach(() => {
  vi.unstubAllGlobals();
  setCarried("terminals", undefined);
});

function Page() {
  useMe();
  useGuestFollow();
  return null;
}

const settle = () => act(async () => void (await new Promise((r) => setTimeout(r, 20))));

test("访客模式 changed: me asked again, and the rest once it turns", async () => {
  me = { ...me, admin: true, bash: true };
  setCarried("terminals", 1);
  const host = document.createElement("div");
  const root = createRoot(host);
  await act(async () => root.render(<QueryClientProvider client={queryClient}><Page /></QueryClientProvider>));
  await settle();
  expect(asked).toBe(1);
  expect(queryClient.getQueryData<Me>(["me"])?.bash).toBe(true);
  queryClient.setQueryData(["settings"], { kept: 1 });
  // Made a guest: the count moves; me says so; the rest asked again.
  me = { ...me, admin: false, bash: false };
  await act(async () => setCarried("terminals", 2));
  await settle();
  expect(asked).toBe(2);
  expect(queryClient.getQueryData<Me>(["me"])?.bash).toBe(false);
  expect(queryClient.getQueryState(["settings"])?.isInvalidated).toBe(true);
  // Not a guest again, told as the stream opens again.
  queryClient.setQueryData(["settings"], { kept: 2 });
  me = { ...me, admin: true, bash: true };
  await act(async () => opened.forEach((f) => f()));
  await settle();
  expect(asked).toBe(3);
  expect(queryClient.getQueryData<Me>(["me"])?.bash).toBe(true);
  expect(queryClient.getQueryState(["settings"])?.isInvalidated).toBe(true);
  // Nothing changed: me asked, the rest left as it is.
  queryClient.setQueryData(["settings"], { kept: 3 });
  await act(async () => setCarried("terminals", 3));
  await settle();
  expect(asked).toBe(4);
  expect(queryClient.getQueryState(["settings"])?.isInvalidated).toBe(false);
  act(() => root.unmount());
});
