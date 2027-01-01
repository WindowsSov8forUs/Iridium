import { isCancelledError, useQueryClient } from "@tanstack/react-query";
import { CU_HOME, openCUScreenAt, usePhoneVideoFailed } from "./chat/channel/custream";
import { Check, ChevronRight, Monitor, RefreshCw, Smartphone } from "lucide-react";
import { type FormEvent, type ReactNode, useEffect, useId, useRef, useState } from "react";
import { useQueries, useQuery } from "./api/query";
import { useApi } from "./api/useapi";
import type { App, AttachedPhone, CUHostInfo, Phone, PhonePatch, Phones } from "./api/types.gen";
import { useFar } from "./at";
import { MainKey } from "./card";
import { useMasterOf } from "./credentials";
import { cuHostsQ, isTransientPhoneListError, phonesEntryQ, phonesQ, useHostAccess, useMe } from "./data";
import { faultOf } from "./faults";
import { t } from "./i18n";
import { AddItemRow, Disc, ItemRow } from "./itemrow";
import { ComputerFace } from "./machines";
import { accessQ, MachineMembers, rosterAhead } from "./machineroster";
import { ahead } from "./prefetch";
import { close, openHome, useUnder } from "./route";
import { Block, Field, KEY, SureFoot, Unfold } from "./rows";
import { errText, nameError, toast } from "./toast";
import { cn } from "./ui";

export type PhoneHeadFn = (props: { name: ReactNode; title?: string; figures?: ReactNode; avatar?: (size: number) => ReactNode; bleed?: boolean }) => ReactNode;
export type PhoneNameFn = (props: { id: string; name: string; fixed?: boolean; save?: (name: string) => Promise<unknown> }) => ReactNode;

export function phoneStateText(state?: string, reason?: string): string {
  if (state === "ready") return t("phones.state.ready");
  if (state === "computer_offline") return t("phones.state.computer_offline");
  if (state === "no_shell") return t("phones.state.no_shell");
  if (state === "unauthorized") return t("phones.state.unauthorized");
  if (state === "no_adb") return t("phones.state.no_adb");
  if (state === "too_old") {
    const base = t("phones.state.too_old");
    return reason ? `${base} ${reason}` : base;
  }
  if (reason === "no_usb_permission") return t("phones.state.no_usb_permission");
  if (reason === "offline") return t("phones.state.offline");
  if (reason === "command_failed") return t("phones.state.command_failed");
  return t("phones.state.disconnected");
}

function StateText({ state, reason }: { state?: string; reason?: string }) {
  if (!state) return null;
  const ready = state === "ready";
  return (
    <span className="inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap">
      <span className={cn("size-1.5 shrink-0 rounded-full", ready ? "bg-run" : "bg-ink-4")} aria-hidden="true" />
      <span>{phoneStateText(state, reason)}</span>
    </span>
  );
}

function suggestedName(d: AttachedPhone): string {
  const base = (d.model || d.serial).replace(/[\s]+/g, " ").trim();
  return Array.from(base).slice(0, 12).join("");
}

function mergePhoneCache(prev: Phones | undefined, next: Phone): Phones | undefined {
  if (!prev) return prev;
  return {
    phones: prev.phones.map((item) => {
      if (item.id !== next.id) return item;
      if (next.state) return next;
      return { ...next, state: item.state, reason: item.reason };
    }),
  };
}

function PhoneRow({ p, open }: { p: Phone; open: () => void }) {
  const qc = useQueryClient();
  const ready = p.state === "ready";
  return (
    <ItemRow
      id={`phone:${p.id}`}
      faded={!ready}
      face={
        <Disc faint={!ready}>
          <Smartphone size={17} aria-hidden="true" />
        </Disc>
      }
      name={<span className="truncate">{p.name}</span>}
      line={
        <>
          <StateText state={p.state} reason={p.reason} />
          <span className="shrink-0 truncate">{p.machineName}</span>
          {p.model && <span className="min-w-0 truncate">{p.model}</span>}
        </>
      }
      end={<ChevronRight size={15} className="shrink-0 text-ink-4" aria-hidden="true" />}
      onClick={open}
      extra={ahead(() => rosterAhead(qc, `phone:${p.id}`))}
    />
  );
}

export function usePhonesList(enabled = true) {
  const q = useQuery({ ...phonesQ, enabled });
  const phones = q.data?.phones ?? [];
  const loaded = q.data !== undefined;
  const error = q.isError ? (isTransientPhoneListError(q.error) && loaded ? t("phones.connLost") : errText(q.error)) : "";
  return { phones, loaded, loading: q.isFetching, error, onRetry: () => void q.refetch() };
}

export function PhonesBlock({
  phones,
  loaded,
  loading,
  error,
  onRetry,
  canAdd,
  open,
  add,
}: {
  phones: Phone[];
  loaded: boolean;
  loading: boolean;
  error: string;
  onRetry: () => void;
  canAdd: boolean;
  open: (id: string) => void;
  add: () => void;
}) {
  const hasData = loaded;
  const showLoading = !hasData && (!error || loading);
  const showFatal = !hasData && !!error && !loading;
  const errRow = error && (
    <div role="alert" className="flex items-center justify-between gap-2 px-2.5 py-1.5">
      <span className="min-w-0 text-xs leading-5 text-err">{error}</span>
      <button type="button" disabled={hasData && loading} onClick={onRetry} className={KEY}>
          {t("msg.retry")}
      </button>
    </div>
  );
  return (
    <Block title={t("phones.title")}>
      {showLoading ? (
        <p className="m-0 px-2.5 py-2 text-xs leading-5 text-ink-3">{t("phones.loading")}</p>
      ) : showFatal ? (
        errRow
      ) : (
        <>
          {errRow}
          {phones.length > 0 ? (
            <div className="flex flex-col">
              {phones.map((p) => (
                <PhoneRow key={p.id} p={p} open={() => open(p.id)} />
              ))}
            </div>
          ) : (
            <p className="m-0 px-2.5 py-2 text-xs leading-5 text-ink-3">{t("phones.empty")}</p>
          )}
        </>
      )}
      {canAdd && <AddItemRow id="phone-add" label={t("phones.add")} onClick={add} />}
    </Block>
  );
}

export type PhoneComputerChoice = { id: string; name: string; online: boolean; host?: boolean; app: App };

export function useManageablePhoneComputers(
  computers: App[],
  me: { admin?: boolean; login?: string } | undefined,
  ownHostName: string,
  enabled: boolean,
): PhoneComputerChoice[] {
  const shared = computers.filter((a) => !a.host && a.owner?.id !== me?.login && !!a.computer);
  const rosters = useQueries({
    queries: shared.map((a) => ({ ...accessQ(a.id), enabled: enabled && !!me?.login })),
  });
  const sharedManage = new Set<string>();
  shared.forEach((a, idx) => {
    if (rosters[idx]?.data?.master) sharedManage.add(a.id);
  });
  const out: PhoneComputerChoice[] = [];
  for (const a of computers) {
    if (a.host) {
      if (me?.admin) out.push({ id: "host", name: ownHostName || "Iridium", online: true, host: true, app: a });
      continue;
    }
    if ((me?.login && a.owner?.id === me.login) || sharedManage.has(a.id)) {
      out.push({ id: a.id, name: a.name, online: !!a.online, app: a });
    }
  }
  return out;
}

function AttachedPhoneRow({
  d,
  machine,
  machineName,
  selected,
  taken,
  onSelect,
}: {
  d: AttachedPhone;
  machine: string;
  machineName?: string;
  selected: boolean;
  taken: boolean;
  onSelect: () => void;
}) {
  return (
    <ItemRow
      id={`attached:${machine}:${d.serial}`}
      option={`attached-opt:${machine}:${d.serial}`}
      faded={taken}
      selected={selected}
      face={
        <Disc faint={taken}>
          <Smartphone size={17} aria-hidden="true" />
        </Disc>
      }
      name={
        d.model && d.model !== d.serial ? (
          <>
            <span className="truncate">{d.model}</span>
            <span className="truncate font-mono text-[11.5px] font-normal text-ink-4">{d.serial}</span>
          </>
        ) : (
          <span className="truncate font-mono text-ink">{d.serial}</span>
        )
      }
      line={
        <>
          <StateText state={d.state} reason={d.reason} />
          {machineName && <span className="shrink-0 truncate">{machineName}</span>}
          {taken && <span>{t("phones.alreadyAdded")}</span>}
        </>
      }
      end={selected ? <Check size={16} className="mr-1 shrink-0 text-ink-2" aria-hidden="true" /> : undefined}
      onClick={taken ? undefined : onSelect}
      extra={{ tabIndex: taken ? -1 : 0, role: "option", "aria-selected": selected, "aria-disabled": taken || undefined }}
    />
  );
}

function AttachedPhoneList({
  machine,
  adb,
  probeKey,
  selectedSerial,
  excludePhoneId,
  onSelect,
}: {
  machine: string;
  adb: string;
  probeKey: number;
  selectedSerial: string;
  excludePhoneId?: string;
  onSelect: (d: AttachedPhone) => void;
}) {
  const api = useApi();
  const reqSeq = useRef(0);
  const [probing, setProbing] = useState(false);
  const [probeState, setProbeState] = useState("");
  const [probeError, setProbeError] = useState("");
  const [devices, setDevices] = useState<AttachedPhone[]>([]);

  useEffect(() => {
    const seq = ++reqSeq.current;
    if (!machine) {
      setProbing(false);
      setProbeState("");
      setProbeError("");
      setDevices([]);
      return;
    }
    setProbing(true);
    setProbeError("");
    setProbeState("");
    setDevices([]);
    void api
      .phonesAttached(machine, adb)
      .then((res) => {
        if (seq !== reqSeq.current) return;
        setProbeState(res.state);
        setDevices(res.devices ?? []);
      })
      .catch((e) => {
        if (seq !== reqSeq.current) return;
        setProbeState("");
        setDevices([]);
        setProbeError(errText(e));
      })
      .finally(() => {
        if (seq === reqSeq.current) setProbing(false);
      });
    return () => {
      reqSeq.current++;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [machine, probeKey]);

  const statusText = probing
    ? t("phones.detecting")
    : probeError
      ? ""
      : probeState === "no_adb"
        ? t("phones.state.no_adb_hint")
        : probeState && probeState !== "ready"
          ? phoneStateText(probeState)
          : devices.length === 0
            ? t("phones.attachedEmpty")
            : "";

  return (
    <div className="flex flex-col gap-1">
      {probeError ? (
        <p role="alert" className="m-0 px-2.5 py-1 text-xs text-err">
          {probeError}
        </p>
      ) : (
        statusText && (
          <p role="status" aria-live="polite" className="m-0 px-2.5 py-1 text-xs text-ink-3">
            {statusText}
          </p>
        )
      )}
      {devices.length > 0 && (
        <div role="listbox" aria-label={t("phones.attached")} className="flex flex-col">
          {devices.map((d) => {
            const taken = !!d.phoneId && d.phoneId !== excludePhoneId;
            return (
              <AttachedPhoneRow
                key={d.serial}
                d={d}
                machine={machine}
                taken={taken}
                selected={d.serial === selectedSerial && !taken}
                onSelect={() => onSelect(d)}
              />
            );
          })}
        </div>
      )}
    </div>
  );
}

type ProbeEntry = { busy: boolean; done: boolean; state: string; error: string; devices: AttachedPhone[] };

export function AddPhonePage({
  Head,
  choices,
  onCreated,
  embedded = false,
}: {
  Head: PhoneHeadFn;
  choices: PhoneComputerChoice[];
  onCreated: (id: string) => void;
  embedded?: boolean;
}) {
  const api = useApi();
  const qc = useQueryClient();
  const formHeadingId = useId();
  const nameId = useId();
  const nameHintId = useId();
  const nameErrId = useId();
  const nameInputRef = useRef<HTMLInputElement>(null);
  const mountedRef = useRef(true);
  const seqRef = useRef<Record<string, number>>({});
  const probedRef = useRef<Set<string>>(new Set());
  const userPickedRef = useRef(false);
  const autoDoneRef = useRef(false);

  const [probes, setProbes] = useState<Record<string, ProbeEntry>>({});
  const [adbBy, setAdbBy] = useState<Record<string, string>>({});
  const [picked, setPicked] = useState<{ machine: string; serial: string } | null>(null);
  const [openPc, setOpenPc] = useState("");
  const [pcOpen, setPcOpen] = useState<boolean | null>(null);
  const [name, setName] = useState("");
  const [nameEdited, setNameEdited] = useState(false);
  const [serialError, setSerialError] = useState("");
  const [nameErrMsg, setNameErrMsg] = useState("");
  const [formError, setFormError] = useState("");
  const [submitting, setSubmitting] = useState(false);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const probeOne = (c: PhoneComputerChoice, adb?: string) => {
    const seq = (seqRef.current[c.id] = (seqRef.current[c.id] ?? 0) + 1);
    if (!c.online) {
      setProbes((prev) => ({ ...prev, [c.id]: { busy: false, done: true, state: "computer_offline", error: "", devices: [] } }));
      return;
    }
    const path = (adb ?? adbBy[c.id] ?? "").trim();
    setProbes((prev) => ({
      ...prev,
      [c.id]: { busy: true, done: prev[c.id]?.state === "computer_offline" ? false : (prev[c.id]?.done ?? false), state: prev[c.id]?.state ?? "", error: "", devices: prev[c.id]?.devices ?? [] },
    }));
    void api
      .phonesAttached(c.id, path)
      .then((res) => {
        if (!mountedRef.current || seqRef.current[c.id] !== seq) return;
        setProbes((prev) => ({ ...prev, [c.id]: { busy: false, done: true, state: res.state, error: "", devices: res.devices ?? [] } }));
      })
      .catch((e) => {
        if (!mountedRef.current || seqRef.current[c.id] !== seq) return;
        setProbes((prev) => ({ ...prev, [c.id]: { busy: false, done: true, state: "", error: errText(e), devices: [] } }));
      });
  };

  const choiceKey = choices.map((c) => `${c.id}:${c.online ? 1 : 0}`).join(",");
  useEffect(() => {
    for (const c of choices) {
      const key = `${c.id}:${c.online ? 1 : 0}`;
      if (!c.online) probedRef.current.delete(`${c.id}:1`);
      else if (probedRef.current.delete(`${c.id}:0`)) autoDoneRef.current = false;
      if (probedRef.current.has(key)) continue;
      probedRef.current.add(key);
      probeOne(c);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [choiceKey]);

  const found = choices.flatMap((c) => (probes[c.id]?.devices ?? []).map((d) => ({ c, d })));
  const addable = found.filter((x) => !x.d.phoneId);
  const noPhonePcs = choices.filter((c) => {
    const p = probes[c.id];
    return p?.done && p.devices.length === 0;
  });
  const anyBusy = choices.some((c) => c.online && (!probes[c.id] || probes[c.id]?.busy));
  const roundDone = choices.length > 0 && choices.every((c) => !c.online || probes[c.id]?.done);

  useEffect(() => {
    if (picked) {
      const p = probes[picked.machine];
      if (p?.done && !p.busy && !p.devices.some((d) => d.serial === picked.serial && !d.phoneId)) {
        setPicked(null);
      }
    }
    if (!autoDoneRef.current && roundDone && addable.length > 0) {
      autoDoneRef.current = true;
      if (!userPickedRef.current && addable.length === 1) {
        const only = addable[0]!;
        setPicked({ machine: only.c.id, serial: only.d.serial });
        if (!nameEdited) setName(suggestedName(only.d));
      }
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [probes, roundDone]);

  const pickDevice = (machine: string, d: AttachedPhone) => {
    userPickedRef.current = true;
    setPicked({ machine, serial: d.serial });
    setSerialError("");
    setFormError("");
    if (!nameEdited) {
      setName(suggestedName(d));
      setNameErrMsg("");
    }
  };

  const reDetectAll = () => {
    setFormError("");
    for (const c of choices) probeOne(c);
  };

  const onSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (submitting) return;
    setSerialError("");
    setNameErrMsg("");
    setFormError("");
    if (!picked) {
      setSerialError(t("phones.pickPhone"));
      return;
    }
    const trimmedName = name.trim();
    if (!trimmedName) {
      setNameErrMsg(t("phones.nameRequired"));
      nameInputRef.current?.focus();
      return;
    }
    const adb = (adbBy[picked.machine] ?? "").trim();
    setSubmitting(true);
    try {
      const created = await api.createPhone({
        machine: picked.machine,
        serial: picked.serial,
        name: trimmedName,
        ...(adb ? { adb } : {}),
      });
      await qc.cancelQueries({ queryKey: phonesQ.queryKey });
      qc.setQueryData<Phones>(phonesQ.queryKey, (prev) => ({
        ...prev,
        phones: [...(prev?.phones ?? []).filter((x) => x.id !== created.id), created],
      }));
      void qc.invalidateQueries({ queryKey: phonesQ.queryKey });
      void qc.invalidateQueries({ queryKey: cuHostsQ.queryKey });
      onCreated(created.id);
    } catch (err) {
      const code = faultOf(err);
      if (code === "name_taken" || code === "bad_name") {
        setNameErrMsg(nameError(err));
        nameInputRef.current?.focus();
      } else {
        setFormError(errText(err));
      }
    } finally {
      setSubmitting(false);
    }
  };

  const showNoPhoneOpen = pcOpen ?? (roundDone && addable.length === 0);
  const pcReason = (c: PhoneComputerChoice, p: ProbeEntry) =>
    p.busy
      ? t("phones.detecting")
      : p.error ||
        (p.state === "no_adb"
          ? t("phones.state.no_adb")
          : p.state === "no_shell"
            ? t("phones.state.no_shell")
            : !c.online || p.state === "computer_offline"
              ? t("phones.state.computer_offline")
              : p.state === "ready"
                ? t("phones.noPhoneOnPc")
                : t("phones.detectFailed"));

  return (
    <div className="flex flex-col">
      {!embedded && <Head name={<span id={formHeadingId}>{t("phones.add")}</span>} title={t("phones.add")} />}
      {choices.length === 0 ? (
        <p className="m-0 px-2.5 py-3 text-sm text-ink-3">{t("phones.noComputer")}</p>
      ) : (
        <form aria-labelledby={formHeadingId} noValidate onSubmit={(e) => void onSubmit(e)} className="flex flex-col gap-3 pb-6">
          <Block
            title={t("phones.attached")}
            end={
              <button
                type="button"
                disabled={anyBusy}
                onClick={reDetectAll}
                className="g-press inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-xs text-ink-3 hover:g-picked hover:text-ink disabled:opacity-50"
              >
                <RefreshCw size={12} className={cn(anyBusy && "animate-spin")} aria-hidden="true" />
                <span>{anyBusy ? t("phones.detecting") : t("phones.detect")}</span>
              </button>
            }
          >
            {found.length > 0 ? (
              <div role="listbox" aria-label={t("phones.attached")} className="flex flex-col">
                {found.map(({ c, d }) => {
                  const taken = !!d.phoneId;
                  return (
                    <AttachedPhoneRow
                      key={`${c.id}:${d.serial}`}
                      d={d}
                      machine={c.id}
                      machineName={c.name}
                      taken={taken}
                      selected={!taken && picked?.machine === c.id && picked.serial === d.serial}
                      onSelect={() => pickDevice(c.id, d)}
                    />
                  );
                })}
              </div>
            ) : (
              <p role="status" aria-live="polite" className="m-0 px-2.5 py-1.5 text-xs text-ink-3">
                {roundDone ? t("phones.attachedEmpty") : t("phones.detecting")}
              </p>
            )}
            {serialError && (
              <p role="alert" className="m-0 px-2.5 py-1 text-xs text-err">
                {serialError}
              </p>
            )}
          </Block>

          <div className="flex flex-col gap-1 px-1">
            <label htmlFor={nameId} className="text-xs font-medium text-ink-2">
              {t("phones.name")} <span aria-hidden="true">*</span>
            </label>
            <span id={nameHintId} className="text-xs text-ink-3">
              {t("phones.nameHint")}
            </span>
            <input
              ref={nameInputRef}
              id={nameId}
              name="name"
              type="text"
              required
              maxLength={12}
              value={name}
              aria-describedby={nameErrMsg ? `${nameHintId} ${nameErrId}` : nameHintId}
              aria-invalid={nameErrMsg ? true : undefined}
              onChange={(e) => {
                setNameEdited(true);
                setName(e.target.value);
                setNameErrMsg("");
                setFormError("");
              }}
              className="g-field no-ring min-h-10 w-full rounded-md px-2.5 text-[16px] sm:text-sm pointer-coarse:min-h-11"
            />
            {nameErrMsg && (
              <p id={nameErrId} role="alert" className="m-0 text-xs text-err">
                {nameErrMsg}
              </p>
            )}
          </div>

          {formError && (
            <p role="alert" className="m-0 px-1 text-xs text-err">
              {formError}
            </p>
          )}

          <p className="m-0 px-1 text-xs leading-5 text-ink-3">{t("phones.helperHint")}</p>

          <div className="flex justify-end px-1">
            <MainKey type="submit" busy={submitting} disabled={submitting}>
              {t("phones.submit")}
            </MainKey>
          </div>

          {noPhonePcs.length > 0 && (
            <Block>
              <Field label={t("phones.noPhoneComputers")} open={showNoPhoneOpen} onClick={() => setPcOpen(!showNoPhoneOpen)}>
                <span className="min-w-0 flex-1 text-right text-xs text-ink-3">{noPhonePcs.length}</span>
              </Field>
              <Unfold open={showNoPhoneOpen}>
                {showNoPhoneOpen && (
                  <div className="flex flex-col pb-1">
                    {noPhonePcs.map((c) => {
                      const p = probes[c.id]!;
                      const canEdit = c.online && p.state !== "no_shell";
                      const open = canEdit && openPc === c.id;
                      const draft = adbBy[c.id] ?? "";
                      return (
                        <div key={c.id} className="flex flex-col">
                          <ItemRow
                            id={`phone-pc-none:${c.id}`}
                            faded={!c.online}
                            face={<ComputerFace a={c.app} size={32} />}
                            name={<span className="truncate">{c.name}</span>}
                            line={<span className={cn(p.error && "text-err")}>{pcReason(c, p)}</span>}
                            end={
                              canEdit ? (
                                <span className="inline-flex shrink-0 items-center gap-1 text-xs text-ink-3">
                                  {p.state === "no_adb" && <span>{t("phones.enterAdb")}</span>}
                                  <ChevronRight size={14} className={cn("transition-transform", open && "rotate-90")} aria-hidden="true" />
                                </span>
                              ) : undefined
                            }
                            onClick={canEdit ? () => setOpenPc(open ? "" : c.id) : undefined}
                          />
                          {canEdit && (
                            <Unfold open={open}>
                              {open && (
                                <div className="flex items-center gap-2 px-2.5 pt-1 pb-2">
                                  <input
                                    type="text"
                                    aria-label={t("phones.adb")}
                                    value={draft}
                                    placeholder={t("phones.adbPlaceholder")}
                                    autoCorrect="off"
                                    autoCapitalize="none"
                                    spellCheck={false}
                                    onChange={(e) => setAdbBy((prev) => ({ ...prev, [c.id]: e.target.value }))}
                                    onKeyDown={(e) => { if (e.key === "Enter" && !e.nativeEvent.isComposing) { e.preventDefault(); if (!p.busy) probeOne(c, draft); } }}
                                    className="g-field no-ring min-h-9 min-w-0 flex-1 rounded-md px-2.5 font-mono text-[16px] sm:text-xs pointer-coarse:min-h-11"
                                  />
                                  <button
                                    type="button"
                                    disabled={p.busy}
                                    onClick={() => probeOne(c, draft)}
                                    className={cn(KEY, "min-h-9 pointer-coarse:min-h-11")}
                                  >
                                    {t("phones.detectOne")}
                                  </button>
                                </div>
                              )}
                            </Unfold>
                          )}
                        </div>
                      );
                    })}
                  </div>
                )}
              </Unfold>
            </Block>
          )}
        </form>
      )}
    </div>
  );
}

export function PhoneDetail({
  p,
  nodeName,
  Head,
  Name,
  onDeleted,
}: {
  p: Phone;
  nodeName?: string;
  Head: PhoneHeadFn;
  Name: PhoneNameFn;
  onDeleted: () => void;
}) {
  const api = useApi();
  const qc = useQueryClient();
  const far = useFar();
  const under = useUnder();
  const me = useMe().data;
  const full = useHostAccess();
  const master = useMasterOf(p.master);
  const adbInputId = useId();
  const roster = useQuery(accessQ(`phone:${p.id}`)).data;

  const [refreshing, setRefreshing] = useState(false);
  const [adbDraft, setAdbDraft] = useState(p.adb ?? "");
  const [adbOpen, setAdbOpen] = useState(false);
  const [savingAdb, setSavingAdb] = useState(false);
  const videoDecodeFailed = usePhoneVideoFailed(nodeName ? `${p.name}@${nodeName}` : "");
  const [adbMsg, setAdbMsg] = useState("");
  const [picking, setPicking] = useState(false);
  const [pickKey, setPickKey] = useState(0);

  useEffect(() => {
    setAdbDraft(p.adb ?? "");
  }, [p.id, p.adb]);

  const applyPatch = async (patch: PhonePatch) => {
    const updated = await api.patchPhone(p.id, patch);
    await qc.cancelQueries({ queryKey: phonesQ.queryKey });
    qc.setQueryData<Phones>(phonesQ.queryKey, (prev) => mergePhoneCache(prev, updated));
    void qc.invalidateQueries({ queryKey: cuHostsQ.queryKey });
    return updated;
  };

  const refresh = async () => {
    setRefreshing(true);
    try {
      await qc.cancelQueries({ queryKey: phonesQ.queryKey });
      await qc.fetchQuery({ queryKey: phonesQ.queryKey, queryFn: phonesQ.queryFn, staleTime: 0, retry: false });
    } catch (err) {
      if (!isCancelledError(err)) toast(t("phones.refresh"), { error: true, description: errText(err) });
    } finally {
      setRefreshing(false);
    }
  };

  const rename = async (next: string) => {
    await applyPatch({ name: next });
  };

  const saveAdb = async (e: FormEvent) => {
    e.preventDefault();
    if (savingAdb) return;
    setSavingAdb(true);
    setAdbMsg("");
    try {
      await applyPatch({ adb: adbDraft.trim() });
      setAdbOpen(false);
      toast(t("phones.adbSaved"));
    } catch (err) {
      setAdbMsg(errText(err));
    } finally {
      setSavingAdb(false);
    }
  };

  const togglePick = () => {
    const next = !picking;
    setPicking(next);
    if (next) setPickKey((k) => k + 1);
  };

  const chooseSerial = async (d: AttachedPhone) => {
    if (d.serial === p.serial) {
      setPicking(false);
      return;
    }
    try {
      await applyPatch({ serial: d.serial });
      setPicking(false);
      toast(t("phones.reselectDone"));
    } catch (err) {
      toast(errText(err), { error: true });
    }
  };

  const remove = async () => {
    try {
      await api.deletePhone(p.id);
      await qc.cancelQueries({ queryKey: phonesQ.queryKey });
      qc.setQueryData<Phones>(phonesQ.queryKey, (prev) => (prev ? { ...prev, phones: prev.phones.filter((x) => x.id !== p.id) } : prev));
      void qc.invalidateQueries({ queryKey: phonesQ.queryKey });
      void qc.invalidateQueries({ queryKey: cuHostsQ.queryKey });
      toast(t("phones.deleted", { name: p.name }));
      onDeleted();
    } catch (err) {
      toast(errText(err), { error: true });
    }
  };

  const ready = p.state === "ready";
  const hasCandidates = (roster?.eligible ?? []).some((id) => id !== roster?.master);
  const viewScreen = () => {
    const phoneHost = nodeName ? `${p.name}@${nodeName}` : p.name;
    if (full && !(qc.getQueryData<CUHostInfo[]>(cuHostsQ.queryKey) ?? []).some((h) => h.host === phoneHost)) {
      void qc.invalidateQueries({ queryKey: cuHostsQ.queryKey });
    } else if (!full && !(qc.getQueryData<Phones>(phonesEntryQ.queryKey)?.phones ?? []).some((x) => x.id === p.id && x.use)) {
      void qc.invalidateQueries({ queryKey: phonesEntryQ.queryKey });
    }
    if (under.name === "chat" && !under.record) {
      openCUScreenAt(under.id, phoneHost, "phone");
      close(under);
    } else {
      openCUScreenAt(CU_HOME, phoneHost, "phone");
      if (under.name === "home") close(under);
      else openHome();
    }
  };

  return (
    <div className="flex flex-1 flex-col">
      <Head
        avatar={(size) => (
          <span
            className={cn(
              "g-disc grid shrink-0 place-items-center rounded-full text-ink-2 transition-[opacity,filter] duration-(--dur-2)",
              !ready && "opacity-60 grayscale",
            )}
            style={{ width: size, height: size }}
          >
            <Smartphone size={Math.round(size * 0.48)} aria-hidden="true" />
          </span>
        )}
        title={p.name}
        name={<Name id={p.id} name={p.name} fixed={!p.manage} save={rename} />}
        figures={
          <>
            <StateText state={p.state} reason={p.reason} />
            <span>{p.machineName}</span>
            {p.model && <span>{p.model}</span>}
            {master && (
              <span>
                {t("access.owner")} {master.name}
              </span>
            )}
            <button
              type="button"
              disabled={refreshing}
              onClick={() => void refresh()}
              className="g-press inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-xs text-ink-3 hover:g-picked hover:text-ink disabled:opacity-40"
            >
              <RefreshCw size={12} className={cn(refreshing && "animate-spin")} aria-hidden="true" />
              <span>{t("phones.refresh")}</span>
            </button>
          </>
        }
      />

      {!far && p.use && (
        <div className="px-1 pb-2">
          <button type="button" disabled={!ready} onClick={viewScreen} className={KEY}>
            <Monitor size={14} aria-hidden="true" />
            <span>{t("phones.viewScreen")}</span>
          </button>
        </div>
      )}
      {!p.use && roster && me && (
        <p role="status" className="m-0 px-1 pb-2 text-xs leading-5 text-ink-3">
          {(roster.eligible ?? []).includes(me.id) ? t("phones.noUseRoster") : t("phones.noUseTerm", { machine: p.machineName })}
        </p>
      )}
      {p.helperFallback && (
        <p role="status" className="m-0 px-1 text-xs leading-5 text-ink-3">
          {t("phones.helperFallback", { reason: fallbackText(p.helperFallback) })}
        </p>
      )}
      {p.videoUnavailable && (
        <p role="status" className="m-0 px-1 text-xs leading-5 text-ink-3">
          {t("phones.videoUnavailable")}
        </p>
      )}
      {!p.helperFallback && !p.videoUnavailable && (typeof VideoDecoder !== "function" || videoDecodeFailed) && (
        <p role="status" className="m-0 px-1 text-xs leading-5 text-ink-3">
          {t("phones.videoUnsupported")}
        </p>
      )}

      <Block>
        <Field label={t("phones.serial")} onClick={p.manage ? togglePick : undefined} open={p.manage ? picking : undefined}>
          <span className="min-w-0 truncate text-right font-mono text-xs">{p.serial}</span>
          {p.manage && <span className="shrink-0 text-xs text-ink-3">{t("phones.reselect")}</span>}
        </Field>
        {p.manage && (
          <Unfold open={picking}>
            {picking && (
              <div className="px-1 pb-2">
                <AttachedPhoneList
                  machine={p.machine}
                  adb={adbDraft}
                  probeKey={pickKey}
                  selectedSerial={p.serial}
                  excludePhoneId={p.id}
                  onSelect={(d) => void chooseSerial(d)}
                />
              </div>
            )}
          </Unfold>
        )}
        {p.manage && (
          <>
            <Field label={t("phones.adbLabel")} open={adbOpen} onClick={() => setAdbOpen(!adbOpen)}>
              <span className={cn("min-w-0 truncate text-right text-xs", p.adb ? "font-mono" : "text-ink-3")}>
                {p.adb || t("phones.adbAuto")}
              </span>
            </Field>
            <Unfold open={adbOpen}>
              {adbOpen && (
                <form onSubmit={(e) => void saveAdb(e)} className="flex flex-col gap-1.5 px-2.5 pt-1 pb-2">
                  <div className="flex items-center gap-2">
                    <input
                      id={adbInputId}
                      aria-label={t("phones.adb")}
                      name="adb"
                      type="text"
                      value={adbDraft}
                      placeholder={t("phones.adbPlaceholder")}
                      autoCorrect="off"
                      autoCapitalize="none"
                      spellCheck={false}
                      onChange={(e) => { setAdbDraft(e.target.value); setAdbMsg(""); }}
                      className="g-field no-ring min-h-9 min-w-0 flex-1 rounded-md px-2.5 font-mono text-[16px] sm:text-xs pointer-coarse:min-h-11"
                    />
                    <button type="submit" disabled={savingAdb} className={cn(KEY, "min-h-9 pointer-coarse:min-h-11")}>{t("phones.adbSave")}</button>
                  </div>
                  {adbMsg && <p role="alert" className="m-0 text-xs text-err">{adbMsg}</p>}
                </form>
              )}
            </Unfold>
          </>
        )}
      </Block>

      <Block title={t("link.whoUses")}>
        <MachineMembers machine={`phone:${p.id}`} manage={!!p.manage} />
        {p.manage && roster && !hasCandidates && (
          <p className="m-0 px-2.5 py-1.5 text-xs text-ink-3">{t("phones.rosterEmptyHint")}</p>
        )}
      </Block>

      {p.manage && <SureFoot label={t("phones.delete")} sure={t("phones.deleteSure")} run={() => void remove()} />}
    </div>
  );
}

const FALLBACK_KEYS: Record<string, "phones.fallback.not_built" | "phones.fallback.unsupported_abi" | "phones.fallback.no_write_root" | "phones.fallback.exec_denied" | "phones.fallback.deploy_failed"> = {
  not_built: "phones.fallback.not_built",
  unsupported_abi: "phones.fallback.unsupported_abi",
  no_write_root: "phones.fallback.no_write_root",
  exec_denied: "phones.fallback.exec_denied",
  deploy_failed: "phones.fallback.deploy_failed",
};

function fallbackText(code: string): string {
  return t(FALLBACK_KEYS[code] ?? "phones.fallback.deploy_failed");
}
