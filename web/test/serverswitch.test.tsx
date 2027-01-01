// Cross-node API scoping (at.ts, server.tsx): what requests are routed to a peer Iridium and
// that no answer or change of one server leaks into another.
import { QueryClientProvider } from "@tanstack/react-query";
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { useApi } from "../src/api/useapi";
import { clientAt, queryClient } from "../src/api/client";
import type { App, Apps, Settings } from "../src/api/types.gen";
import { atURL } from "../src/at";
import { setLang } from "../src/i18n";
import { keepQuery, useApps } from "../src/data";
import { ServerScope } from "../src/server";
import { setCarried, useCarried } from "../src/store";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const NODE = "bezws27lqpb3rnkp";

describe("atURL", () => {
  test("every request of the internal API is that Iridium's, its query kept", () => {
    expect(atURL("/v1/internal/apps?all=1", NODE)).toBe(`/v1/internal/nodes/${NODE}/settings/apps?all=1`);
    expect(atURL("/v1/internal/apps", "")).toBe("/v1/internal/apps");
  });
  test("what is not of it is never sent to this one", () => {
    expect(() => atURL("/v1/message.create", NODE)).toThrow();
    expect(atURL("/v1/message.create", "")).toBe("/v1/message.create");
  });
});

const roots: Root[] = [];
async function draw(node: ReactNode) {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  roots.push(root);
  await act(async () => root.render(<QueryClientProvider client={queryClient}>{node}</QueryClientProvider>));
  return host;
}

const give = (apps: App[]) => {
  queryClient.setQueryData(["apps"], { apps, ownName: "Home", logins: [], invites: [] } as unknown as Apps);
  queryClient.setQueryData(["settings"], { linkOrder: [] } as unknown as Settings);
};

beforeEach(() => {
  setLang("zh");
  queryClient.clear();
  queryClient.setDefaultOptions({ queries: { staleTime: Infinity, retry: false } });
});
afterEach(() => {
  for (const r of roots.splice(0)) act(() => r.unmount());
  document.body.innerHTML = "";
  vi.useRealTimers();
});

describe("ServerScope", () => {
  test("what is in it reads and writes that server's alone, none of this one's copies", async () => {
    const asked: string[] = [];
    vi.stubGlobal("fetch", async (url: string, init?: RequestInit) => {
      asked.push(`${init?.method ?? "GET"} ${url}`);
      return new Response(JSON.stringify(url.endsWith("/apps") ? { apps: [], logins: [], invites: [], ownName: "There" } : url.endsWith("/me") ? { id: "x/kumo", name: "kumo", admin: true, bash: true } : url.endsWith("/settings/settings") ? {} : []), { status: 200 });
    });
    give([]);
    // This one's as this device kept it, and its stream's: neither is the other's first draw.
    keepQuery("apps", { apps: [], ownName: "Home" });
    setCarried("needs", { pending: [] });
    const drawn: (string | undefined)[] = [];
    let put: (() => Promise<unknown>) | undefined;
    function Name() {
      const api = useApi();
      put = () => api.putSettings({ beta: true });
      drawn.push(useApps().data?.ownName, useCarried("needs") ? "Home's needs" : undefined);
      return null;
    }
    await draw(<ServerScope node={NODE}><Name /></ServerScope>);
    await act(async () => void (await vi.waitFor(() => expect(drawn).toContain("There"))));
    expect(drawn).not.toContain("Home");
    expect(drawn[1]).toBeUndefined();
    await act(async () => void (await put!()));
    expect(asked.filter((x) => x.startsWith("PUT"))).toEqual([`PUT /v1/internal/nodes/${NODE}/settings/settings`]);
    // Who one is there goes by this one's name and face: the one thing asked here.
    expect(asked.filter((x) => !x.includes(`/nodes/${NODE}/settings/`))).toEqual(["GET /v1/internal/me"]);
    expect(queryClient.getQueryData<Apps>(["apps"])?.ownName).toBe("Home");
    expect(clientAt(NODE).getQueryData<Apps>(["apps"])?.ownName).toBe("There");
    vi.unstubAllGlobals();
  });

  // One of these asking by the page's own api would read, or change, this Iridium from another's settings.
  test("the settings' own files ask by their scope's server, never this one's api or client", () => {
    const files = import.meta.glob("../src/{actors,apps,confirms,credentials,devices,github,guest,linkorder,machineroster,manage,members,persona,programrow,programs,publicaccess,roleboard,storage,system,updateask}.{ts,tsx}", { query: "?raw", import: "default", eager: true }) as Record<string, string>;
    expect(Object.keys(files)).toHaveLength(19);
    for (const [f, text] of Object.entries(files)) {
      const names = /import \{([^}]*)\} from "\.\/api\/client"/.exec(text)?.[1]?.split(",").map((x) => x.trim()) ?? [];
      expect(names.filter((n) => ["api", "queryClient", "request", "get", "write", "writeAgain", "sat"].includes(n)), f).toEqual([]);
    }
  });
});
