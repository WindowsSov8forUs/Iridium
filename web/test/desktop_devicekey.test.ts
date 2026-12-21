import { readFileSync } from "node:fs";
import path from "node:path";
import vm from "node:vm";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { forgetKey, keepFresh, renewCookie, renewCookieState } from "../src/devicekey";

type AppCall = (method: string, ...args: unknown[]) => Promise<unknown>;

function setAppCall(fn: AppCall | undefined) {
  const w = window as unknown as { _irAppCall?: AppCall };
  if (fn) w._irAppCall = fn;
  else delete w._irAppCall;
}

function poisonWebCryptoAndIDB() {
  const idbOpen = vi.fn(() => {
    throw new Error("indexedDB must not be touched in desktop app mode");
  });
  const origIDB = Object.getOwnPropertyDescriptor(globalThis, "indexedDB");
  Object.defineProperty(globalThis, "indexedDB", {
    configurable: true,
    value: { open: idbOpen },
  });

  const subtle = {
    generateKey: vi.fn(() => {
      throw new Error("crypto.subtle.generateKey must not be touched in desktop app mode");
    }),
    exportKey: vi.fn(() => {
      throw new Error("crypto.subtle.exportKey must not be touched in desktop app mode");
    }),
    sign: vi.fn(() => {
      throw new Error("crypto.subtle.sign must not be touched in desktop app mode");
    }),
  };
  const origCrypto = Object.getOwnPropertyDescriptor(globalThis, "crypto");
  Object.defineProperty(globalThis, "crypto", {
    configurable: true,
    value: {
      subtle,
      getRandomValues: (arr: Uint8Array) => arr,
    },
  });

  return {
    idbOpen,
    subtle,
    restore() {
      if (origIDB) Object.defineProperty(globalThis, "indexedDB", origIDB);
      else delete (globalThis as { indexedDB?: unknown }).indexedDB;
      if (origCrypto) Object.defineProperty(globalThis, "crypto", origCrypto);
    },
  };
}

function jsonResp(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });
}

describe("desktop native device keys (devicekey.ts)", () => {
  let poison: ReturnType<typeof poisonWebCryptoAndIDB>;
  const origFetch = globalThis.fetch;

  beforeEach(() => {
    poison = poisonWebCryptoAndIDB();
  });

  afterEach(() => {
    setAppCall(undefined);
    globalThis.fetch = origFetch;
    poison.restore();
    vi.restoreAllMocks();
  });

  it("renews cookie via native bridge without touching indexedDB or crypto.subtle", async () => {
    const calls: Array<[string, ...unknown[]]> = [];
    setAppCall(async (method, ...args) => {
      calls.push([method, ...args]);
      if (method === "DeviceKeyGet") return "dev-1";
      if (method === "DeviceKeySign") return "sig-p1363";
      throw new Error(`unexpected method ${method}`);
    });

    const fetches: Array<{ url: string; body: unknown }> = [];
    globalThis.fetch = vi.fn(async (input, init) => {
      const url = String(input);
      const body = init?.body ? JSON.parse(String(init.body)) : null;
      fetches.push({ url, body });
      if (url === "/_ir/api/device/challenge") return jsonResp({ nonce: "nonce-42" });
      if (url === "/_ir/api/device/renew") return jsonResp({ ok: true, until: Date.now() + 600_000 });
      return jsonResp({}, 404);
    }) as typeof fetch;

    const ok = await renewCookie();
    expect(ok).toBe(true);
    expect(calls).toEqual([
      ["DeviceKeyGet"],
      ["DeviceKeySign", "dev-1", "nonce-42"],
    ]);
    expect(fetches).toEqual([
      { url: "/_ir/api/device/challenge", body: { device: "dev-1" } },
      { url: "/_ir/api/device/renew", body: { device: "dev-1", nonce: "nonce-42", signature: "sig-p1363" } },
    ]);
    expect(poison.idbOpen).not.toHaveBeenCalled();
    expect(poison.subtle.generateKey).not.toHaveBeenCalled();
    expect(poison.subtle.exportKey).not.toHaveBeenCalled();
    expect(poison.subtle.sign).not.toHaveBeenCalled();
  });

  it("returns false cleanly without falling back to indexedDB when no native key exists", async () => {
    const appCall = vi.fn(async (method: string) => {
      if (method === "DeviceKeyGet") return "";
      throw new Error(`unexpected method ${method}`);
    });
    setAppCall(appCall);
    const fetchSpy = vi.fn();
    globalThis.fetch = fetchSpy as unknown as typeof fetch;

    expect(await renewCookie()).toBe(false);
    expect(appCall).toHaveBeenCalledWith("DeviceKeyGet");
    expect(fetchSpy).not.toHaveBeenCalled();
    expect(poison.idbOpen).not.toHaveBeenCalled();
    expect(poison.subtle.sign).not.toHaveBeenCalled();
  });

  it("renews after a network failure and stops after an explicit rejection", async () => {
    setAppCall(async (method) => method === "DeviceKeyGet" ? "dev" : "proof");
    vi.useFakeTimers();
    try {
      const fetches = vi.fn<typeof fetch>()
        .mockRejectedValueOnce(new TypeError("offline"))
        .mockResolvedValueOnce(jsonResp({ nonce: "n" }))
        .mockResolvedValueOnce(jsonResp({ ok: true, until: Date.now() + 610_000 }))
        .mockResolvedValueOnce(jsonResp({ nonce: "n2" }))
        .mockResolvedValueOnce(jsonResp({ code: "bad_proof" }, 403))
        .mockResolvedValueOnce(jsonResp({ nonce: "n3" }))
        .mockResolvedValueOnce(jsonResp({ code: "bad_proof" }, 403));
      globalThis.fetch = fetches;
      expect(await renewCookieState()).toBe("transient");
      expect(await renewCookieState()).toBe("transient");
      expect(fetches).toHaveBeenCalledTimes(1);
      await vi.advanceTimersByTimeAsync(5000);
      expect(fetches).toHaveBeenCalledTimes(3);
      expect(await renewCookieState()).toBe("denied");
      window.dispatchEvent(new Event("online"));
      await vi.advanceTimersByTimeAsync(600_000);
      expect(fetches).toHaveBeenCalledTimes(7);
    } finally {
      await forgetKey();
      vi.useRealTimers();
    }
  });

  it("recovers on a real 401 after a network failure without waiting for the online event", async () => {
    const { request } = await import("../src/api/client");
    setAppCall(async (method) => method === "DeviceKeyGet" ? "dev" : "proof");
    vi.useFakeTimers();
    try {
      const fetches = vi.fn<typeof fetch>()
        .mockRejectedValueOnce(new TypeError("offline"))
        .mockResolvedValueOnce(jsonResp({}, 401))
        .mockResolvedValueOnce(jsonResp({ nonce: "stale" }))
        .mockResolvedValueOnce(jsonResp({ code: "bad_proof" }, 403))
        .mockResolvedValueOnce(jsonResp({ nonce: "fresh" }))
        .mockResolvedValueOnce(jsonResp({ ok: true, until: Date.now() + 600_000 }))
        .mockResolvedValueOnce(jsonResp({ ok: true }));
      globalThis.fetch = fetches;
      expect(await renewCookieState()).toBe("transient");
      await vi.advanceTimersByTimeAsync(1500);
      expect((await request("/v1/internal/me")).status).toBe(200);
      expect(fetches.mock.calls.map(([url]) => url)).toEqual([
        "/_ir/api/device/challenge", "/v1/internal/me",
        "/_ir/api/device/challenge", "/_ir/api/device/renew",
        "/_ir/api/device/challenge", "/_ir/api/device/renew", "/v1/internal/me",
      ]);
      expect(JSON.parse(String(fetches.mock.calls[5]![1]?.body)).nonce).toBe("fresh");
    } finally {
      await forgetKey();
      vi.useRealTimers();
    }
  });

  it.each([429, 503, 200])("respects the challenge retry delay after HTTP %s without a nonce", async (status) => {
    setAppCall(async () => "dev");
    vi.useFakeTimers();
    try {
      const fetches = vi.fn<typeof fetch>().mockResolvedValueOnce(jsonResp({}, status));
      globalThis.fetch = fetches;
      expect(await renewCookieState()).toBe("transient");
      await vi.advanceTimersByTimeAsync(3000);
      expect(await renewCookieState()).toBe("transient");
      expect(fetches).toHaveBeenCalledTimes(1);
    } finally {
      await forgetKey();
      vi.useRealTimers();
    }
  });

  it("rechecks the session on reconnect and resumes renewal without duplicate listeners", async () => {
    setAppCall(async (method) => method === "DeviceKeyGet" ? "dev" : "proof");
    const fetches = vi.fn<typeof fetch>()
      .mockResolvedValueOnce(jsonResp({}, 503))
      .mockResolvedValueOnce(jsonResp({ authenticated: true, device: { bound: true, until: Date.now() + 10_000 } }))
      .mockResolvedValueOnce(jsonResp({ nonce: "online" }))
      .mockResolvedValueOnce(jsonResp({ ok: true, until: Date.now() + 600_000 }));
    globalThis.fetch = fetches;
    vi.useFakeTimers();
    try {
      await keepFresh();
      window.dispatchEvent(new Event("online"));
      await vi.advanceTimersByTimeAsync(10_000);
      expect(fetches.mock.calls.map(([url]) => url)).toEqual(["/_ir/api/session", "/_ir/api/session", "/_ir/api/device/challenge", "/_ir/api/device/renew"]);
    } finally {
      await forgetKey();
      vi.useRealTimers();
    }
  });

  it("binds a legacy session via native bridge without touching indexedDB or crypto.subtle", async () => {
    const calls: Array<[string, ...unknown[]]> = [];
    setAppCall(async (method, ...args) => {
      calls.push([method, ...args]);
      if (method === "DeviceKeyNew") return "spki-pub-1";
      if (method === "DeviceKeySave") return undefined;
      throw new Error(`unexpected method ${method}`);
    });

    const fetches: Array<{ url: string; body: unknown }> = [];
    globalThis.fetch = vi.fn(async (input, init) => {
      const url = String(input);
      const body = init?.body ? JSON.parse(String(init.body)) : null;
      fetches.push({ url, body });
      if (url === "/_ir/api/session") {
        return jsonResp({ authenticated: true, device: { id: "legacy-1", bound: false, legacy: true, until: 0 } });
      }
      if (url === "/_ir/api/device/bind") {
        return jsonResp({ device: "dev-bound", until: Date.now() + 600_000 });
      }
      return jsonResp({}, 404);
    }) as typeof fetch;

    await keepFresh();
    await vi.waitFor(() => {
      expect(calls).toEqual([
        ["DeviceKeyNew"],
        ["DeviceKeySave", "dev-bound"],
      ]);
    });
    expect(fetches).toContainEqual({ url: "/_ir/api/device/bind", body: { key: "spki-pub-1" } });
    expect(poison.idbOpen).not.toHaveBeenCalled();
    expect(poison.subtle.generateKey).not.toHaveBeenCalled();
    expect(poison.subtle.exportKey).not.toHaveBeenCalled();
  });

  it("forgets key via native bridge without touching indexedDB", async () => {
    const appCall = vi.fn(async () => undefined);
    setAppCall(appCall);

    await forgetKey();
    expect(appCall).toHaveBeenCalledWith("DeviceKeyForget");
    expect(poison.idbOpen).not.toHaveBeenCalled();
  });
});

describe("desktop native device keys (gate.js & preload shim)", () => {
  const gatePath = path.resolve(import.meta.dirname, "../../internal/webapp/web/gate.js");
  const bridgePath = path.resolve(import.meta.dirname, "../../internal/desktop/bridge.go");

  function runGate(opts: {
    url: string;
    appCall: AppCall;
    fetch: (url: string, init?: RequestInit) => Promise<Response>;
    wailsInvoke?: (msg: string) => void;
  }) {
    const src = readFileSync(gatePath, "utf8");
    const u = new URL(opts.url);
    const replace = vi.fn();
    const idbOpen = vi.fn(() => {
      throw new Error("indexedDB forbidden in desktop app");
    });
    const subtle = {
      generateKey: vi.fn(() => {
        throw new Error("crypto.subtle.generateKey forbidden in desktop app");
      }),
      exportKey: vi.fn(() => {
        throw new Error("crypto.subtle.exportKey forbidden in desktop app");
      }),
      sign: vi.fn(() => {
        throw new Error("crypto.subtle.sign forbidden in desktop app");
      }),
    };

    const doc = document.implementation.createHTMLDocument("gate");
    doc.body.innerHTML = `
      <div class="spinner"></div>
      <div id="v-wait" class="view"></div>
      <div id="v-login" class="view" hidden></div>
      <div id="v-renew" class="view" hidden></div>
      <div id="v-join" class="view" hidden></div>
      <div id="v-app" class="view" hidden></div>
      <div id="v-code" class="view" hidden></div>
      <div id="v-bad" class="view" hidden><p class="note"></p></div>
      <div id="v-done" class="view" hidden></div>
      <div id="status"></div>
    `;

    let domReady: (() => void) | null = null;
    const origAdd = doc.addEventListener.bind(doc);
    doc.addEventListener = ((type: string, fn: EventListenerOrEventListenerObject) => {
      if (type === "DOMContentLoaded" && typeof fn === "function") {
        domReady = fn as () => void;
        return;
      }
      origAdd(type, fn);
    }) as typeof doc.addEventListener;

    const sandbox: Record<string, unknown> = {
      document: doc,
      navigator: { language: "zh-CN" },
      location: {
        href: u.href,
        origin: u.origin,
        pathname: u.pathname,
        search: u.search,
        hash: u.hash,
        replace,
        assign: vi.fn(),
      },
      history: { replaceState: vi.fn() },
      fetch: opts.fetch,
      indexedDB: { open: idbOpen },
      crypto: { subtle, getRandomValues: (a: Uint8Array) => a },
      TextEncoder,
      URL,
      URLSearchParams,
      btoa,
      atob,
      setTimeout,
      clearTimeout,
      sessionStorage: { getItem: () => null, setItem: () => {}, removeItem: () => {} },
      addEventListener: () => {},
      _irAppCall: opts.appCall,
      _wails: opts.wailsInvoke ? { invoke: opts.wailsInvoke } : undefined,
    };
    sandbox.window = sandbox;

    vm.runInNewContext(src, sandbox, { filename: "gate.js" });
    expect(domReady).not.toBeNull();
    domReady!();
    return { replace, idbOpen, subtle };
  }

  it("gate.js /_ir/app/finish creates and saves native key without touching indexedDB or crypto.subtle", async () => {
    const calls: Array<[string, ...unknown[]]> = [];
    const posted: Array<{ url: string; body: unknown }> = [];
    const { replace, idbOpen, subtle } = runGate({
      url: "https://ir.example.com/_ir/app/finish?ticket=tk-1",
      appCall: async (m, ...args) => {
        calls.push([m, ...args]);
        if (m === "DeviceKeyNew") return "pub-finish";
        if (m === "DeviceKeySave") return undefined;
        throw new Error(`unexpected ${m}`);
      },
      fetch: async (url, init) => {
        posted.push({ url, body: init?.body ? JSON.parse(String(init.body)) : null });
        if (url === "/_ir/api/app/finish") return jsonResp({ device: "dev-finish" });
        return jsonResp({}, 404);
      },
    });

    await vi.waitFor(() => {
      expect(replace).toHaveBeenCalledWith("/");
    });
    expect(calls).toEqual([
      ["DeviceKeyNew"],
      ["DeviceKeySave", "dev-finish"],
    ]);
    expect(posted).toEqual([
      { url: "/_ir/api/app/finish", body: { ticket: "tk-1", key: "pub-finish" } },
    ]);
    expect(idbOpen).not.toHaveBeenCalled();
    expect(subtle.generateKey).not.toHaveBeenCalled();
    expect(subtle.exportKey).not.toHaveBeenCalled();
  });

  it("gate.js /_ir/login renews via native key without touching indexedDB or crypto.subtle", async () => {
    const calls: Array<[string, ...unknown[]]> = [];
    const { replace, idbOpen, subtle } = runGate({
      url: "https://ir.example.com/_ir/login?next=%2Fchat",
      appCall: async (m, ...args) => {
        calls.push([m, ...args]);
        if (m === "DeviceKeyGet") return "dev-login";
        if (m === "DeviceKeySign") return "sig-login";
        throw new Error(`unexpected ${m}`);
      },
      fetch: async (url) => {
        if (url === "/_ir/api/session") return jsonResp({ authenticated: false });
        if (url === "/_ir/api/device/challenge") return jsonResp({ nonce: "n-login" });
        if (url === "/_ir/api/device/renew") return jsonResp({ ok: true });
        return jsonResp({}, 404);
      },
    });

    await vi.waitFor(() => {
      expect(replace).toHaveBeenCalledWith("/chat");
    });
    expect(calls).toEqual([
      ["DeviceKeyGet"],
      ["DeviceKeySign", "dev-login", "n-login"],
    ]);
    expect(idbOpen).not.toHaveBeenCalled();
    expect(subtle.sign).not.toHaveBeenCalled();
  });

  it("keeps the desktop login through a proxy outage and retries with a new challenge", async () => {
    vi.useFakeTimers();
    try {
      const invoke = vi.fn();
      let tries = 0;
      const { replace } = runGate({
        url: "https://ir.example.com/_ir/login",
        wailsInvoke: invoke,
        appCall: async (m) => m === "DeviceKeyGet" ? "dev" : "proof",
        fetch: async (url) => {
          if (url.endsWith("/session")) return jsonResp({ authenticated: false });
          if (url.endsWith("/challenge")) return ++tries === 1 ? jsonResp({}, 503) : jsonResp({ nonce: String(tries) });
          if (tries === 2) return jsonResp({ code: "bad_proof" }, 403);
          return jsonResp({ ok: true });
        },
      });
      await vi.advanceTimersByTimeAsync(3000);
      expect(replace).toHaveBeenCalledOnce();
      expect(invoke).not.toHaveBeenCalled();
    } finally {
      vi.useRealTimers();
    }
  });

  it.each(["bad_proof", "expired"])("asks for login after a definitive %s denial", async (code) => {
    const invoke = vi.fn();
    runGate({
      url: "https://ir.example.com/_ir/login",
      wailsInvoke: invoke,
      appCall: async (m) => m === "DeviceKeyGet" ? "dev" : "proof",
      fetch: async (url) => {
        if (url.endsWith("/session")) return jsonResp({ authenticated: false });
        if (url.endsWith("/challenge")) return jsonResp({ nonce: "fresh" });
        return jsonResp({ code }, 403);
      },
    });
    await vi.waitFor(() => expect(invoke).toHaveBeenCalledWith("ir:needlogin"));
  });

  it("gate.js /_ir/login falls through to ir:needlogin without touching indexedDB when no native key exists", async () => {
    const invoke = vi.fn();
    const { idbOpen, subtle } = runGate({
      url: "https://ir.example.com/_ir/login",
      wailsInvoke: invoke,
      appCall: async (m) => {
        if (m === "DeviceKeyGet") return "";
        throw new Error(`unexpected ${m}`);
      },
      fetch: async (url) => {
        if (url === "/_ir/api/session") return jsonResp({ authenticated: false });
        return jsonResp({}, 404);
      },
    });

    await vi.waitFor(() => {
      expect(invoke).toHaveBeenCalledWith("ir:needlogin");
    });
    expect(idbOpen).not.toHaveBeenCalled();
    expect(subtle.sign).not.toHaveBeenCalled();
  });

  it("preload shim exposes _irAppCall synchronously and queues calls until window.mygo attaches", async () => {
    const goSrc = readFileSync(bridgePath, "utf8");
    const match = goSrc.match(/var shim = `([\s\S]*?)` \+ css/);
    expect(match).not.toBeNull();
    const shimJS = match![1];

    const timers: Array<() => void> = [];
    const sandbox: Record<string, unknown> = {
      document: { readyState: "complete", addEventListener: () => {} },
      dispatchEvent: () => {},
      Event,
      setTimeout: (fn: () => void) => {
        timers.push(fn);
        return timers.length;
      },
    };
    sandbox.window = sandbox;

    vm.runInNewContext(shimJS, sandbox, { filename: "shim.js" });
    expect(typeof sandbox._irAppCall).toBe("function");

    const call = sandbox._irAppCall as AppCall;
    const p1 = call("DeviceKeyGet");
    const p2 = call("DeviceKeySign", "dev-1", "nonce-1");

    const mygoCall = vi.fn(async (method: string, ...args: unknown[]) => {
      if (method === "IRApp.DeviceKeyGet") return "dev-1";
      if (method === "IRApp.DeviceKeySign") return `signed:${args.join(":")}`;
      throw new Error(`unexpected ${method}`);
    });
    sandbox.mygo = { call: mygoCall };
    while (timers.length) timers.shift()!();

    expect(await p1).toBe("dev-1");
    expect(await p2).toBe("signed:dev-1:nonce-1");
    expect(mygoCall).toHaveBeenCalledWith("IRApp.DeviceKeyGet");
    expect(mygoCall).toHaveBeenCalledWith("IRApp.DeviceKeySign", "dev-1", "nonce-1");
  });
});
