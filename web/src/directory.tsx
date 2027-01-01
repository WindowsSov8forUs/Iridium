import { ChevronRight, Folder, FolderOpen, House, Unlink } from "lucide-react";
import { useContext, useId, useState } from "react";
import { api, queryClient } from "./api/client";
import { useQuery } from "./api/query";
import { foldersQ, useApps, useHostAccess } from "./data";
import { FileBrowserHandle, warmFileBrowser } from "./filebrowser-trigger";
import { t } from "./i18n";
import { isFar } from "./node";
import { isDrive } from "./places";
import { change } from "./pending";
import { ahead } from "./prefetch";
import { useListRow, useSession } from "./store";
import { errText } from "./toast";
import { cn, IconKey, tilde } from "./ui";

const key = "g-press flex min-h-8 min-w-0 items-center gap-1.5 rounded-md text-sm hover:g-picked pointer-coarse:min-h-11";
const warm = (path: string) => void queryClient.prefetchQuery(foldersQ(path || "~"));

/** Split a stored group/folder place key ("<id>:<path>" or local "<path>") into machine/node ID and path. */
export function splitDirKey(raw: string): { machine: string; path: string } {
  if (!raw) return { machine: "", path: "" };
  const i = raw.indexOf(":");
  if (i > 1 && !isDrive(raw)) return { machine: raw.slice(0, i), path: raw.slice(i + 1) };
  return { machine: "", path: raw };
}

/** Split a resolved path into clickable breadcrumb segments (collapsing ~ when shown). */
function trailOf(raw: string): { label: string; path: string }[] {
  const norm = raw.replaceAll("\\", "/").replace(/\/+$/, "");
  if (!norm || norm === "/") return [{ label: "/", path: "/" }];
  const shown = isDrive(norm) || /^\/[a-z](?:\/|$)/i.test(norm) ? norm : tilde(norm);
  if (shown === "~") return [{ label: "~", path: norm }];
  if (shown.startsWith("~/")) {
    const home = norm.slice(0, norm.length - (shown.length - 1));
    const parts = shown.slice(2).split("/").filter(Boolean);
    const out = [{ label: "~", path: home }];
    let acc = home.replace(/\/+$/, "");
    for (const part of parts) {
      acc += "/" + part;
      out.push({ label: part, path: acc });
    }
    return out;
  }
  const parts = norm.split("/").filter(Boolean);
  const out = norm.startsWith("/") || isDrive(norm) ? [{ label: "/", path: "/" }] : [];
  let acc = "";
  for (const part of parts) {
    acc = acc ? `${acc}/${part}` : norm.startsWith("/") ? `/${part}` : part;
    out.push({ label: part, path: /^[a-z]:$/i.test(acc) ? acc + "/" : acc });
  }
  return out;
}

/** Browse locally. Navigation is a draft until the person picks a folder. */
export function DirectoryPicker({
  path,
  pick,
  tall = false,
}: {
  path: string;
  pick: (path: string) => Promise<void>;
  tall?: boolean;
}) {
  const [dir, visit] = useState(path || "~");
  const [typed, setTyped] = useState(dir);
  const [error, fail] = useState("");
  const [busy, setBusy] = useState(false);
  const q = useQuery({ ...foldersQ(dir), meta: { inside: true } });
  const f = q.data;
  const prefix = f?.path.replace(/\/?$/, "/") ?? "";
  const crumbs = f?.path ? trailOf(f.path) : [];
  const go = (next: string) => {
    fail("");
    setTyped(next);
    visit(next);
  };
  const choose = async () => {
    const value = typed.trim();
    if (busy || !value) return;
    setBusy(true);
    try {
      const folder = await queryClient.fetchQuery(foldersQ(value));
      if (folder.navigationOnly) go(folder.path);
      else await pick(folder.path);
    } catch (e) {
      fail(errText(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <div className="g-slide flex min-w-0 flex-col gap-2 pt-2 pb-1">
      <div className="flex items-center gap-1.5">
        <IconKey
          label={t("pick.home")}
          disabled={busy}
          onClick={() => go("~")}
          className="size-9 shrink-0 rounded-lg pointer-coarse:size-10"
        >
          <House size={15} />
        </IconKey>
        <input
          aria-label={t("pick.typePath")}
          autoCorrect="off"
          autoCapitalize="none"
          spellCheck={false}
          className="g-field no-ring h-9 min-w-0 flex-1 rounded-lg px-2.5 font-mono text-xs text-ink placeholder:text-ink-4 pointer-coarse:h-10 pointer-coarse:text-sm"
          disabled={busy}
          value={typed}
          onChange={(e) => (setTyped(e.target.value), fail(""))}
          onKeyDown={(e) => {
            if (e.key === "Enter" && !e.nativeEvent.isComposing) {
              e.preventDefault();
              e.stopPropagation();
              if (typed.trim()) go(typed.trim());
            }
          }}
        />
        <button
          type="button"
          className="g-press h-9 shrink-0 cursor-pointer rounded-lg bg-ink px-3 text-sm font-medium text-on-ink transition-opacity duration-(--dur-1) hover:bg-ink/85 disabled:opacity-40 pointer-coarse:h-10"
          disabled={busy || !typed.trim() || (f?.navigationOnly && typed.trim() === dir)}
          onClick={() => void choose()}
        >
          {t("pick.choose")}
        </button>
      </div>

      {crumbs.length > 0 && (
        <nav aria-label={t("pick.path")} className="no-bar flex items-center gap-0.5 overflow-x-auto px-0.5 text-xs">
          {crumbs.map((c, i) => {
            const last = i === crumbs.length - 1;
            return (
              <span key={c.path} className="flex shrink-0 items-center gap-0.5">
                {i > 0 && <ChevronRight size={12} aria-hidden className="text-ink-4" />}
                <button
                  type="button"
                  disabled={busy || last}
                  onClick={() => go(c.path)}
                  className={cn(
                    "g-press max-w-36 truncate rounded-md px-1.5 py-0.5 outline-none",
                    last ? "font-medium text-ink" : "cursor-pointer text-ink-3 hover:g-picked hover:text-ink",
                  )}
                >
                  {c.label}
                </button>
              </span>
            );
          })}
        </nav>
      )}

      <div
        className={cn(
          "no-bar flex flex-col gap-0.5 overflow-y-auto rounded-[13px] bg-paper p-1 shadow-[inset_0_0_0_0.5px_var(--edge)]",
          tall ? "max-h-[min(320px,42dvh)] min-h-36" : "max-h-56 min-h-24",
        )}
      >
        {f?.parent && (
          <button
            type="button"
            disabled={busy}
            onClick={() => go(f.parent!)}
            className="g-press flex min-h-8 cursor-pointer items-center gap-2 rounded-md px-2 text-left text-sm text-ink-2 hover:g-picked pointer-coarse:min-h-10"
          >
            <FolderOpen size={15} aria-hidden className="shrink-0 text-ink-3" />
            <span className="truncate">{t("group.up")}</span>
          </button>
        )}
        {(f?.folders ?? []).map((name) => {
          const next = prefix + name;
          return (
            <button
              key={next}
              type="button"
              disabled={busy}
              onClick={() => go(next)}
              className="g-press flex min-h-8 cursor-pointer items-center gap-2 rounded-md px-2 text-left text-sm text-ink hover:g-picked pointer-coarse:min-h-10"
            >
              <Folder size={15} aria-hidden className="shrink-0 text-ink-3" />
              <span className="min-w-0 flex-1 truncate">{name}</span>
              <ChevronRight size={14} aria-hidden className="shrink-0 text-ink-4" />
            </button>
          );
        })}
        {!q.isPending && !f?.parent && !(f?.folders?.length) && (
          <p className="m-0 px-2.5 py-2 text-xs text-ink-3">{tilde(f?.path ?? dir)}</p>
        )}
      </div>
      {(error || q.error) && (
        <p role="alert" className="m-0 text-xs text-err [overflow-wrap:anywhere]">
          {error || errText(q.error)}
        </p>
      )}
    </div>
  );
}

/** A group can drop the binding. A channel or agent always has a working directory. */
export function DirectoryRow({
  path,
  save,
  unbind,
  defaultOpen = false,
  card = false,
}: {
  path: string;
  save: (dir: string) => Promise<void>;
  unbind?: () => void;
  defaultOpen?: boolean;
  card?: boolean;
}) {
  const filesHandle = useContext(FileBrowserHandle);
  const apps = useApps().data?.apps ?? [];
  const useGlobal = !!unbind && !!filesHandle;
  const [open, setOpen] = useState(useGlobal ? false : defaultOpen);
  const id = useId();
  const label = unbind ? t(path ? "group.rebind" : "group.bind") : t("group.cwd");
  const cur = splitDirKey(path);
  const targetName = cur.machine
    ? (apps.find((a) => a.id === cur.machine)?.name ?? cur.machine)
    : "";
  const shownDir = path ? (targetName ? `${targetName}:${tilde(cur.path)}` : tilde(cur.path)) : "";
  const openGlobal = () => {
    if (!filesHandle) return;
    filesHandle.openWithPayload({
      machine: cur.machine,
      path: cur.path,
      pick: {
        label,
        onPick: async ({ machine, path: nextPath }) => {
          await save(machine ? `${machine}:${nextPath}` : nextPath);
        },
      },
    });
  };
  const pick = async (next: string) => {
    await save(next);
    setOpen(false);
  };

  if (card) {
    return (
      <div className="flex flex-col rounded-[13px] bg-paper px-3 py-2 shadow-[inset_0_0_0_0.5px_var(--edge)]">
        <div className="flex min-h-11 items-center gap-2">
          <button
            type="button"
            aria-label={shownDir ? `${label} · ${shownDir}` : label}
            aria-expanded={useGlobal ? undefined : open}
            aria-controls={useGlobal ? undefined : id}
            {...ahead(() => (useGlobal ? warmFileBrowser({ machine: cur.machine, path: cur.path }) : warm(path)))}
            onClick={() => (useGlobal ? openGlobal() : setOpen((v) => !v))}
            className="g-press -mx-1.5 flex min-w-0 flex-1 cursor-pointer items-center gap-2.5 rounded-lg px-1.5 py-1 text-left outline-none hover:g-picked"
          >
            <span className="g-disc grid size-8 shrink-0 place-items-center rounded-lg text-ink-2">
              {open ? <FolderOpen size={15} aria-hidden /> : <Folder size={15} aria-hidden />}
            </span>
            <span className="flex min-w-0 flex-1 flex-col">
              <span className="text-sm font-medium text-ink">{label}</span>
              <span dir="auto" className="truncate font-mono text-xs text-ink-3">
                {shownDir || t(unbind ? "manage.unbound" : "space.defaultFolder")}
              </span>
            </span>
            <ChevronRight
              size={15}
              aria-hidden
              className={cn("shrink-0 text-ink-4 transition-transform duration-(--dur-1)", !useGlobal && open && "rotate-z-90")}
            />
          </button>
          {unbind && path && (
            <IconKey label={t("group.unbind")} className="size-9 shrink-0" onClick={() => (setOpen(false), unbind())}>
              <Unlink size={15} />
            </IconKey>
          )}
        </div>
        {!useGlobal && <div id={id}>{open && <DirectoryPicker path={path} pick={pick} tall />}</div>}
      </div>
    );
  }

  const trigger = (
    <button
      type="button"
      aria-label={shownDir ? label + " · " + shownDir : label}
      className={cn(key, "-mx-1.5 flex-1 cursor-pointer px-1.5 text-ink-2", !useGlobal && open && "g-picked")}
      {...ahead(() => (useGlobal ? warmFileBrowser({ machine: cur.machine, path: cur.path }) : warm(path)))}
      aria-expanded={useGlobal ? undefined : open}
      aria-controls={useGlobal ? undefined : id}
      onClick={() => (useGlobal ? openGlobal() : setOpen(!open))}
    >
      {open ? <FolderOpen aria-hidden size={15} /> : <Folder aria-hidden size={15} />}
      <span className="shrink-0">{label}</span>
      {shownDir ? (
        <span dir="auto" className="ml-auto min-w-0 truncate font-mono text-xs text-ink-3">
          {shownDir}
        </span>
      ) : (
        <span className="ml-auto text-xs text-ink-4">{t(unbind ? "manage.unbound" : "space.defaultFolder")}</span>
      )}
    </button>
  );
  return (
    <div className="min-w-0 py-1">
      <div className="flex min-w-0 items-center gap-1.5">
        {trigger}
        {unbind && path && (
          <IconKey label={t("group.unbind")} className="size-8 pointer-coarse:size-11" onClick={() => (setOpen(false), unbind())}>
            <Unlink size={15} />
          </IconKey>
        )}
      </div>
      {!useGlobal && <div id={id}>{open && <DirectoryPicker path={path} pick={pick} />}</div>}
    </div>
  );
}

export function WorkingDirectory({ id, agent }: { id: string; agent?: boolean }) {
  const full = useHostAccess();
  const row = useListRow(id);
  const state = useSession(id);
  const session = row ?? state;
  if (!full || !session || isFar(id) || session.node || session.computer || (agent && !session.hosted)) return null;
  const save = async (cwd: string) => {
    const path = await api.place(undefined, cwd);
    await change(id, { cwd }, () => (agent ? api.patch(id, { cwd: path }, false) : api.patchChannel(id, { cwd: path })));
    for (const channel of agent ? session.in ?? [] : [id]) void queryClient.invalidateQueries({ queryKey: ["members", channel] });
  };
  return <DirectoryRow path={session.cwd || ""} save={save} />;
}
