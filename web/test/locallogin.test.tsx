// This machine's own page logged in as no one (src/locallogin.tsx; docs/node.md "本机"): who it is
// first, one of the logins pressed or a new one by its name; nothing drawn till the logins are here.
import { QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, expect, test, vi } from "vitest";
import { api, queryClient } from "../src/api/client";
import type { Login, Me } from "../src/api/types.gen";
import { t } from "../src/i18n";
import { LocalLogin } from "../src/locallogin";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const NO_ONE: Me = { id: "local", name: "Iridium", app: "local", node: "home", local: true, public: false, admin: true, bash: true, usedToday: 0 };
// A person of this Iridium (its node "home", as /me says it).
const login = (id: string, name: string, more: Partial<Login> = {}) => ({ id, name, app: "home", approvedAt: 1, ...more }) as Login;

afterEach(() => {
  document.body.innerHTML = "";
  queryClient.clear();
  vi.restoreAllMocks();
});

async function draw(): Promise<HTMLDivElement> {
  const host = document.createElement("div");
  document.body.append(host);
  await act(async () =>
    createRoot(host).render(
      <QueryClientProvider client={queryClient}>
        <LocalLogin />
      </QueryClientProvider>,
    ),
  );
  return host;
}

test("a login pressed logs this page in as it; one not approved is not listed", async () => {
  queryClient.setQueryData(["me"], NO_ONE);
  queryClient.setQueryData(["apps"], { apps: [], logins: [login("k1", "kumo"), login("p1", "pending", { approvedAt: 0 })], invites: [] });
  const asked = vi.spyOn(api, "localLogin").mockReturnValue(new Promise(() => {}));
  const el = await draw();
  expect(el.textContent).toContain(t("local.title"));
  expect(el.textContent).not.toContain("pending");
  const kumo = [...el.querySelectorAll("button")].find((b) => b.textContent?.includes("kumo"))!;
  await act(async () => kumo.click());
  expect(asked).toHaveBeenLastCalledWith({ login: "k1" });
});
