// A GitHub pull request an agent named (kumo, 2026-12-01): its address
// (github.com/owner/repo/pull/123) or owner/repo#123, never a bare #123, which is a message of
// the channel (channel/lib.ts refSpans). Drawn as a link is, its mark before it, underlined;
// pressed, its card in the step card's popover (work.tsx), read with the one looking's own bound
// GitHub account (routes_github.go githubPull), fetched ahead: idle once drawn, and as it is
// pointed at or pressed. None bound or not found: its number and the link out alone.
import { Popover } from "@base-ui/react/popover";
import { ArrowUpRight, GitMerge, GitPullRequest, GitPullRequestClosed, GitPullRequestDraft } from "lucide-react";
import { useRef, useState, type ReactNode } from "react";
import { api, queryClient } from "../api/client";
import { useQuery } from "../api/query";
import type { GitHubPull } from "../api/types.gen";
import { t, useLang } from "../i18n";
import { useAhead } from "../prefetch";
import { ago, Avatar, cn, PopSurface, useMinute } from "../ui";
import { STEP_POP } from "./work";
import { usePx } from "./size";

export type Pull = { owner: string; repo: string; n: number };

/** The pull request an address is of: https://github.com/owner/repo/pull/123 (a path or a
 *  fragment after it too). */
export function pullOfURL(url: unknown): Pull | undefined {
  const m = typeof url === "string" ? /^https?:\/\/(?:www\.)?github\.com\/([A-Za-z0-9][A-Za-z0-9-]{0,38})\/([A-Za-z0-9_.-]{1,100})\/pull\/([1-9]\d*)(?:[/?#].*)?$/.exec(url) : null;
  return m && repoName(m[2]!) ? { owner: m[1]!, repo: m[2]!, n: Number(m[3]) } : undefined;
}

/** A repository's name GitHub may have: not "." or "..", not ending ".git" (the server's
 *  routes_github.go pullName). */
export const repoName = (r: string) => r !== "." && r !== ".." && !/\.git$/i.test(r);
export const pullURL = (p: Pull) => `https://github.com/${p.owner}/${p.repo}/pull/${p.n}`;
export const pullName = (p: Pull) => `${p.owner}/${p.repo}#${p.n}`;

const pullQ = (p: Pull) => ({ queryKey: ["github-pull", p.owner, p.repo, p.n], queryFn: () => api.githubPull(p.owner, p.repo, p.n), staleTime: 5 * 60_000, retry: false });

const STATE = { open: GitPullRequest, draft: GitPullRequestDraft, merged: GitMerge, closed: GitPullRequestClosed } as const;

/** The mark kept on the line of the words' first letter: they wrap as a word does, the mark
 *  never left alone at a line's end. */
function glued(mark: ReactNode, words: ReactNode): ReactNode {
  if (typeof words !== "string" || !words) return [mark, words];
  const first = [...words][0]!;
  return (
    <>
      <span className="whitespace-nowrap">
        {mark}
        {first}
      </span>
      {words.slice(first.length)}
    </>
  );
}

/** label: the words it is written with (its own name for a bare address). */
export function PullLink({ p, label }: { p: Pull; label?: ReactNode }) {
  useLang();
  const [open, setOpen] = useState(false);
  const key = useRef<HTMLSpanElement>(null);
  const keyProps = useAhead(() => void queryClient.prefetchQuery(pullQ(p)), [p.owner, p.repo, p.n]);
  // What was fetched ahead, never fetched as it is drawn.
  const q = useQuery({ ...pullQ(p), enabled: false });
  const Mark = STATE[(q.data?.state ?? "open") as keyof typeof STATE] ?? GitPullRequest;
  return (
    <Popover.Root open={open} onOpenChange={setOpen}>
      {/* Inline, not a box of its own: it wraps as the words around it do (a box was carried
          to the next line whole, a "，" after it left at a line's start). */}
      <Popover.Trigger
        nativeButton={false}
        render={
          <span ref={key} role="button" tabIndex={0} {...keyProps} className="cursor-pointer rounded-sm text-ink underline decoration-ink-4 underline-offset-2 [overflow-wrap:anywhere] hover:decoration-ink-2">
            {glued(<Mark size={13} className="mr-1 inline align-[-1px] text-ink-3" aria-hidden />, label ?? pullName(p))}
          </span>
        }
      />
      <PopSurface anchor={key.current} still className={STEP_POP}>
        <PullCard p={p} pull={q.data ?? undefined} />
      </PopSurface>
    </Popover.Root>
  );
}

/** Its card: state and name, title, who opened it, its branches, what it changes, when; the link
 *  out last. pull: none (none bound, not found): the name and the link alone. */
function PullCard({ p, pull }: { p: Pull; pull?: GitHubPull }) {
  const px = usePx("chat");
  const now = useMinute();
  const Mark = pull ? (STATE[pull.state as keyof typeof STATE] ?? GitPullRequest) : GitPullRequest;
  return (
    <div className="grid min-w-0 gap-1.5 px-3 py-3 text-sm">
      <div className="flex min-w-0 items-center gap-1.5 text-xs text-ink-3">
        <Mark size={13} className={cn("shrink-0", pull?.state === "merged" && "text-ink-2")} aria-hidden />
        {pull && <span>{t(`pull.state.${pull.state}` as "pull.state.open")}</span>}
        <span className="min-w-0 truncate tabular-nums">{pullName(p)}</span>
      </div>
      {pull && (
        <>
          <div className="text-md font-medium [overflow-wrap:anywhere] text-ink">{pull.title}</div>
          <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 text-xs text-ink-3">
            {pull.author && (
              <span className="flex items-center gap-1.5">
                <Avatar src={pull.avatar} name={pull.author} size={px(16)} />
                {pull.author}
              </span>
            )}
            {pull.head && (
              <span className="min-w-0 truncate font-mono">
                {pull.base} ← {pull.head}
              </span>
            )}
            <span className="tabular-nums">
              <span className="text-plus">+{pull.additions}</span> <span className="text-minus">−{pull.deletions}</span>
            </span>
            <span className="tabular-nums">{t("pull.files", { n: pull.files })}</span>
            {pull.comments > 0 && <span className="tabular-nums">{t("pull.comments", { n: pull.comments })}</span>}
            {pull.updated > 0 && <span>{ago(pull.updated, now)}</span>}
          </div>
        </>
      )}
      <a href={pullURL(p)} target="_blank" rel="noreferrer" className="flex w-fit items-center gap-1 text-xs text-ink-2 hover:text-ink">
        {t("pull.link")}
        <ArrowUpRight size={13} aria-hidden />
      </a>
    </div>
  );
}
