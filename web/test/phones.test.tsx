import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, test, vi } from "vitest";
import { api, ApiError } from "../src/api/client";
import type { App, AttachedPhones, Phone } from "../src/api/types.gen";
import { t } from "../src/i18n";
import { phonesQ } from "../src/data";
import { AddPhonePage, type PhoneComputerChoice, PhoneDetail, PhonesBlock, usePhonesList } from "../src/phones";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

function mkChoice(id: string, name: string, online = true): PhoneComputerChoice {
  return { id, name, online, host: id === "host", app: { id, name, type: "computer", online } as App };
}

function mountAdd(choices: PhoneComputerChoice[]) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const el = document.createElement("div");
  document.body.append(el);
  const root = createRoot(el);
  act(() => {
    root.render(
      <QueryClientProvider client={qc}>
        <AddPhonePage Head={({ name }) => <h1>{name}</h1>} choices={choices} onCreated={() => {}} />
      </QueryClientProvider>,
    );
  });
  return { el, root };
}

const flush = () => act(() => new Promise<void>((r) => setTimeout(r, 0)));

describe("AddPhonePage", () => {
  afterEach(() => {
    document.body.innerHTML = "";
    vi.restoreAllMocks();
  });

  test("slow computer does not block fast computer results", async () => {
    let resolveSlow!: (v: AttachedPhones) => void;
    vi.spyOn(api, "phonesAttached").mockImplementation((machine: string) =>
      machine === "pc-slow" ? new Promise<AttachedPhones>((r) => { resolveSlow = r; }) : Promise.resolve({ state: "ready", devices: [{ serial: "S1", state: "ready", model: "Pixel" }] }),
    );
    const { el, root } = mountAdd([mkChoice("pc-slow", "Slow"), mkChoice("pc-fast", "Fast")]);
    await flush();
    expect(el.textContent).toContain("Pixel");
    expect(el.textContent).toContain("Fast");
    resolveSlow({ state: "disconnected", devices: [] });
    await flush();
    await act(async () => { (el.querySelector('[data-settings-block]:last-of-type button') as HTMLElement)?.click(); });
    expect(el.textContent).toContain(t("phones.detectFailed"));
    expect(el.textContent).not.toContain(t("phones.noPhoneOnPc"));
    act(() => root.unmount());
  });

  test("same serial on two computers submits the second computer", async () => {
    vi.spyOn(api, "phonesAttached").mockImplementation(async (machine: string) => ({
      state: "ready",
      devices: [{ serial: "SAME-1", state: "ready", model: machine === "pc-a" ? "PhoneA" : "PhoneB" }],
    }));
    const createSpy = vi.spyOn(api, "createPhone").mockImplementation(async (body) => ({ id: "p2", ...body }) as Phone);
    const { el, root } = mountAdd([mkChoice("pc-a", "PCA"), mkChoice("pc-b", "PCB")]);
    await flush();
    const opts = el.querySelectorAll('[role="option"]');
    expect(opts.length).toBe(2);
    expect(opts[0]?.getAttribute("aria-selected")).toBe("false");
    expect(opts[1]?.getAttribute("aria-selected")).toBe("false");
    await act(async () => { (opts[1] as HTMLElement).click(); });
    await act(async () => { el.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })); });
    expect(createSpy).toHaveBeenCalledWith(expect.objectContaining({ machine: "pc-b", serial: "SAME-1", name: "PhoneB" }));
    act(() => root.unmount());
  });

  test("auto-selects only when one addable phone finishes round 1 and keeps manual pick", async () => {
    let resolveB!: (v: AttachedPhones) => void;
    vi.spyOn(api, "phonesAttached").mockImplementation((machine: string) =>
      machine === "pc-a"
        ? Promise.resolve({ state: "ready", devices: [{ serial: "ONLY", state: "ready", model: "A56" }] })
        : new Promise<AttachedPhones>((r) => { resolveB = r; }),
    );
    const { el, root } = mountAdd([mkChoice("pc-a", "PCA"), mkChoice("pc-b", "PCB")]);
    await flush();
    expect(el.querySelector('[role="option"]')?.getAttribute("aria-selected")).toBe("false");
    await act(async () => { (el.querySelector('[role="option"]') as HTMLElement).click(); });
    resolveB({ state: "ready", devices: [{ serial: "OLD", state: "ready", model: "Used", phoneId: "px" }] });
    await flush();
    expect(el.querySelectorAll('[role="option"]')[0]?.getAttribute("aria-selected")).toBe("true");
    expect((el.querySelector('input[name="name"]') as HTMLInputElement).value).toBe("A56");
    act(() => root.unmount());
  });
});

test("PhoneDetail shows view screen when usable and shows the right no-use reason", async () => {
  const mount = async (p: Phone, eligible: string[]) => {
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    qc.setQueryData(["me"], { id: "node/u", node: "node", admin: true, bash: false });
    qc.setQueryData(["machineAccess", `phone:${p.id}`], { master: "node/m", eligible, users: [] });
    const el = document.createElement("div");
    document.body.append(el);
    const root = createRoot(el);
    const node = <PhoneDetail p={p} nodeName="node" Head={({ name }) => <h1>{name}</h1>} Name={({ name }) => <span>{name}</span>} onDeleted={() => {}} />;
    await act(async () => { root.render(<QueryClientProvider client={qc}>{node}</QueryClientProvider>); });
    return { text: el.textContent ?? "", unmount: () => { act(() => root.unmount()); el.remove(); } };
  };
  const base = { id: "p1", name: "A56", machine: "pc1", machineName: "PC", serial: "S1", state: "ready", master: "node/m" } as Phone;
  const localView = await mount({ ...base, use: true }, ["node/u"]);
  expect(localView.text).toContain(t("phones.viewScreen"));
  localView.unmount();
  const noTerm = await mount({ ...base, use: false }, ["node/m"]);
  expect(noTerm.text).toContain(t("phones.noUseTerm", { machine: "PC" }));
  noTerm.unmount();
  const noRoster = await mount({ ...base, use: false }, ["node/m", "node/u"]);
  expect(noRoster.text).toContain(t("phones.noUseRoster"));
  noRoster.unmount();
});

function PhonesHarness() {
  const state = usePhonesList();
  return <PhonesBlock {...state} canAdd={false} open={() => {}} add={() => {}} />;
}

const mkPhone = { id: "p1", name: "SamplePhone", machine: "pc1", machineName: "SamplePC", serial: "S1", state: "ready", use: true } as Phone;

describe("PhonesBlock retry and stale preservation", () => {
  afterEach(() => {
    vi.useRealTimers();
    document.body.innerHTML = "";
    vi.restoreAllMocks();
  });

  test("recovers after transient failure, while 403 fails once with error and retry", async () => {
    vi.useFakeTimers();
    let n = 0;
    const spy = vi.spyOn(api, "phones").mockImplementation(async () => {
      n++;
      if (n === 1) throw new ApiError(502, "bad gateway");
      return { phones: [mkPhone] };
    });
    const el = document.createElement("div");
    document.body.append(el);
    const root = createRoot(el);
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    await act(async () => { root.render(<QueryClientProvider client={qc}><PhonesHarness /></QueryClientProvider>); });
    await act(async () => { await vi.runAllTimersAsync(); });
    expect(el.textContent).toContain("SamplePhone");
    act(() => root.unmount());

    spy.mockReset();
    spy.mockRejectedValue(new ApiError(403, "denied"));
    const el2 = document.createElement("div");
    document.body.append(el2);
    const root2 = createRoot(el2);
    const qc2 = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    await act(async () => { root2.render(<QueryClientProvider client={qc2}><PhonesHarness /></QueryClientProvider>); });
    await act(async () => { await vi.runAllTimersAsync(); });
    expect(spy).toHaveBeenCalledTimes(1);
    expect(el2.querySelector('[role="alert"]')?.textContent).toContain("denied");
    expect(el2.querySelector('[role="alert"] button')?.textContent).toBe(t("msg.retry"));
    act(() => root2.unmount());
  });

  test("keeps loaded phones on disconnect and adding does not wait for list retries", async () => {
    vi.useFakeTimers();
    let fail = false;
    vi.spyOn(api, "phones").mockImplementation(async () => {
      if (fail) throw new TypeError("offline");
      return { phones: [mkPhone] };
    });
    const el = document.createElement("div");
    document.body.append(el);
    const root = createRoot(el);
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    await act(async () => { root.render(<QueryClientProvider client={qc}><PhonesHarness /></QueryClientProvider>); });
    await act(async () => { await vi.runAllTimersAsync(); });
    expect(el.textContent).toContain("SamplePhone");
    fail = true;
    await act(async () => { void qc.refetchQueries({ queryKey: phonesQ.queryKey }); });
    await act(async () => { await vi.runAllTimersAsync(); });
    expect(el.textContent).toContain("SamplePhone");
    expect(el.querySelector('[role="alert"]')?.textContent).toContain(t("phones.connLost"));
    expect(el.querySelector('[role="alert"] button')?.textContent).toBe(t("msg.retry"));
    act(() => root.unmount());

    vi.useRealTimers();
    vi.spyOn(api, "phones").mockRejectedValue(new ApiError(503, "unavailable"));
    vi.spyOn(api, "phonesAttached").mockResolvedValue({ state: "ready", devices: [{ serial: "S1", state: "ready", model: "A56" }] });
    vi.spyOn(api, "createPhone").mockImplementation(async (body) => ({ id: "p-new", ...body, state: "ready", use: true, manage: true }) as Phone);
    const onCreated = vi.fn();
    const qc2 = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const addEl = document.createElement("div");
    document.body.append(addEl);
    const addRoot = createRoot(addEl);
    await act(async () => { addRoot.render(<QueryClientProvider client={qc2}><AddPhonePage Head={({ name }) => <h1>{name}</h1>} choices={[mkChoice("pc-a", "PCA")]} onCreated={onCreated} /></QueryClientProvider>); });
    await act(async () => { addEl.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })); });
    expect(onCreated).toHaveBeenCalledWith("p-new");
    act(() => addRoot.unmount());
  });
});
