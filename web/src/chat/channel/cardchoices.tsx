// A template and an appearance each carry their own library address.
import { Choose } from "../../choose";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { ArrowUpDown, Check, ChevronLeft, FileText, Folder, History, Palette, Server } from "lucide-react";
import type { Template, Appearance, NewMember } from "../../api/types.gen";
import type { ScopedCard } from "../../libraries";
import { NodeBadge, NodeChip } from "../../nodebadge";
import { allFolders, within } from "../../rolefolders";
import { t } from "../../i18n";
import { ago, cn, useMinute } from "../../ui";
import { cardSortMode, setCardSortMode, type CardSort } from "./adding";

export type Selection = Pick<NewMember, "template" | "templateNode" | "appearance" | "appearanceNode">;
type Item = ScopedCard<Template | Appearance>;

export function useCardFilter(items: Item[]) {
  const [folder, setFolder] = useState("");
  const [filter, setFilter] = useState("*");
  const nodes = new Map(items.map((x) => [x.origin.source, x.origin.name]));
  const node = nodes.has(filter) ? filter : "*";
  const filtered = node === "*" ? items : items.filter((x) => x.origin.source === node);
  const folders = allFolders(filtered);
  const activeFolder = folders.includes(folder) ? folder : "";
  const choices = filtered.filter((x) => within(x.folder ?? "", activeFolder));
  const setNode = (next: string) => {
    setFilter(next);
    if (folder && !items.some((x) => (next === "*" || x.origin.source === next) && within(x.folder ?? "", folder))) setFolder("");
  };
  return { nodes, node, setNode, folders, folder: activeFolder, setFolder, choices };
}

export function SingleCardChoice({
  kind,
  items,
  selected,
  source = "",
  usedAt,
  summary,
  onBack,
  pick,
}: {
  kind: "template" | "appearance";
  items: Item[];
  selected?: string;
  source?: string;
  usedAt?: (item: Item) => number;
  summary?: ReactNode;
  onBack: () => void;
  pick: (id?: string, node?: string) => void;
}) {
  const { nodes, node, setNode, folders, folder, setFolder, choices } = useCardFilter(items);
  const [sort, setSort] = useState<CardSort>(cardSortMode);
  const now = useMinute();
  const backRef = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    backRef.current?.focus({ preventScroll: true });
  }, []);
  const toggleSort = () => {
    const next: CardSort = sort === "recent" ? "default" : "recent";
    setSort(next);
    setCardSortMode(next);
  };
  const usedOf = (item: Item) => (usedAt ? usedAt(item) : (item.used ?? 0));
  const ordered = sort === "recent" ? [...choices].sort((a, b) => usedOf(b) - usedOf(a)) : choices;
  const template = kind === "template";
  const Icon = template ? FileText : Palette;
  const label = t(template ? "role.roles" : "role.decors");
  const empty = t(template ? "invite.pickCard" : "invite.pickDecor");
  const sortText = t(sort === "recent" ? "invite.sortRecent" : "invite.sortDefault");
  const option = (item?: Item) => {
    const on = selected === item?.id && (!item || source === item.origin.source);
    const avatar = item?.avatar;
    const title = item?.name ?? empty;
    const details = item && "persona" in item ? item.persona : item?.folder;
    const used = item ? usedOf(item) : 0;
    const face = avatar ? <img src={avatar} alt="" draggable={false} className="size-full object-cover" /> : <Icon size={15} className="shrink-0 text-ink-3" />;
    return (
      <button
        type="button"
        key={item ? item.origin.source + ":" + item.id : ""}
        aria-pressed={on}
        onClick={() => (on || !item ? pick() : pick(item.id, item.origin.source || undefined))}
        title={details || title}
        data-card-option={item?.id ?? ""}
        data-source={item?.origin.source}
        className={cn(
          "g-press relative flex min-h-9 w-full shrink-0 cursor-pointer items-center gap-2.5 rounded-lg px-2 py-1.5 text-left text-sm outline-none transition-[transform,background] hover:g-picked-in focus-visible:ring-2 focus-visible:ring-ink/40 pointer-coarse:min-h-10",
          on && "g-picked-in",
        )}
      >
        {item ? (
          <span className="relative grid size-7 shrink-0 place-items-center">
            <span className="grid size-full place-items-center overflow-hidden rounded-face bg-paper shadow-[0_0_0_0.5px_var(--edge)]">{face}</span>
            {item.origin.info && <NodeBadge node={item.origin.info} size={11} />}
          </span>
        ) : (
          <span aria-hidden className="grid size-7 shrink-0 place-items-center rounded-face border border-dashed border-ink/20 text-ink-3" />
        )}
        <span className="relative min-w-0 flex-1">
          <span className="flex min-w-0 items-center gap-1 font-medium">
            <span dir="auto" className="truncate">
              {title}
            </span>
            {item?.origin.info && <NodeChip node={item.origin.info} compact className="max-w-20" />}
          </span>
          {details && (
            <span dir="auto" className="block truncate text-xs text-ink-3">
              {details}
            </span>
          )}
        </span>
        {sort === "recent" && used > 0 && !on && <span className="shrink-0 text-[11px] tabular-nums text-ink-4">{ago(used, now, true)}</span>}
        {on && <Check size={15} strokeWidth={2.6} className="ml-auto shrink-0 text-ink" />}
      </button>
    );
  };
  return (
    <section data-library={kind} className="flex min-h-0 min-w-0 flex-col overflow-hidden">
      <div className="flex shrink-0 items-center gap-1.5 pb-1 pr-1 text-xs text-ink-3">
        <button
          ref={backRef}
          type="button"
          aria-label={t("row.back")}
          onClick={onBack}
          className="g-press mr-auto flex h-8 cursor-pointer items-center gap-2.5 rounded-md px-2.5 text-base text-ink-2 outline-none select-none hover:g-picked-in hover:text-ink focus-visible:g-picked-in pointer-coarse:h-9"
        >
          <ChevronLeft size={15} className="shrink-0" />
          <span className="truncate">{label}</span>
        </button>
        <button
          type="button"
          aria-pressed={sort === "recent"}
          aria-label={`${t("invite.sortLabel")} · ${sortText}`}
          title={`${t("invite.sortLabel")} · ${sortText}`}
          data-card-sort={sort}
          onClick={toggleSort}
          className={cn(
            "g-press flex h-6 shrink-0 cursor-pointer items-center gap-1 rounded-md px-1.5 text-xs outline-none transition-colors hover:g-picked hover:text-ink pointer-coarse:h-7",
            sort === "recent" ? "g-picked font-medium text-ink" : "text-ink-3",
          )}
        >
          {sort === "recent" ? <History size={12} className="shrink-0" /> : <ArrowUpDown size={12} className="shrink-0" />}
          <span>{sortText}</span>
        </button>
        {nodes.size > 1 && (
          <Choose
            compact
            prefix={<Server size={12} className="shrink-0" />}
            label={label + " " + t("bot.node")}
            value={node}
            className="max-w-28"
            options={[{ value: "*", label: t("role.filterAll") }, ...Array.from(nodes, ([value, label]) => ({ value, label }))]}
            onChange={setNode}
          />
        )}
        {folders.length > 0 && (
          <Choose
            compact
            prefix={<Folder size={12} className="shrink-0" />}
            value={folder}
            label={label + " " + t("role.folder")}
            className="max-w-36"
            options={[{ value: "", label: t("role.filterAll") }, ...folders.map((f) => ({ value: f, label: f }))]}
            onChange={setFolder}
          />
        )}
      </div>
      {summary && (
        <>
          {summary}
          <div role="separator" className="mx-2.5 mb-1 shrink-0 border-t border-(--edge)" />
        </>
      )}
      <div className="no-bar flex min-h-0 flex-1 flex-col gap-0.5 overflow-y-auto overscroll-contain px-1">
        {option()}
        {ordered.map(option)}
      </div>
    </section>
  );
}
