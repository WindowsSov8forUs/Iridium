// A device's cookie lasts minutes (docs/web.md "设备的钥匙"): a request that finds it over gets the
// next one by the device's key and goes again, unseen; only a definitive denial sends it to the login page.
import { afterEach, beforeEach, expect, test, vi } from "vitest";

const renewCookieState = vi.fn<() => Promise<"ok" | "denied" | "transient">>();
vi.mock("../src/devicekey", () => ({ renewCookieState: () => renewCookieState() }));
vi.mock("../src/device/forget", () => ({ forget: async () => {} }));

let seen: string[] = [];
let expired = true;

beforeEach(() => {
  seen = [];
  expired = true;
  renewCookieState.mockReset();
  vi.stubGlobal("fetch", async (url: string) => {
    seen.push(url);
    return new Response(JSON.stringify({ ok: true }), { status: expired ? 401 : 200, headers: { "content-type": "application/json" } });
  });
});
afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

test("an expired cookie is renewed by the key and the request goes again", async () => {
  const { request } = await import("../src/api/client");
  renewCookieState.mockImplementation(async () => ((expired = false), "ok" as const));
  const assign = vi.spyOn(window.location, "assign").mockImplementation(() => {});
  const r = await request("/v1/internal/me");
  expect(r.status).toBe(200);
  expect(seen).toEqual(["/v1/internal/me", "/v1/internal/me"]);
  expect(renewCookieState).toHaveBeenCalledTimes(1);
  expect(assign).not.toHaveBeenCalled();
});

test("a temporary renewal failure leaves the app on the current page", async () => {
  const { request } = await import("../src/api/client");
  renewCookieState.mockResolvedValue("transient");
  const assign = vi.spyOn(window.location, "assign").mockImplementation(() => {});
  expect((await request("/v1/internal/me")).status).toBe(401);
  expect(seen).toEqual(["/v1/internal/me"]);
  expect(assign).not.toHaveBeenCalled();
});

test("no key to renew with: the login page, the request not sent again", async () => {
  const { request } = await import("../src/api/client");
  renewCookieState.mockResolvedValue("denied");
  const assign = vi.spyOn(window.location, "assign").mockImplementation(() => {});
  const r = await request("/v1/internal/apps");
  expect(r.status).toBe(401);
  expect(seen).toEqual(["/v1/internal/apps"]);
  await vi.waitFor(() => expect(assign).toHaveBeenCalledWith(expect.stringContaining("/_ir/login?next=")));
});
