// Code and the login's own list are ready before the window mounts.
import { Dialog } from "@base-ui/react/dialog";
import { Bot } from "lucide-react";
import { useSyncExternalStore } from "react";
import { api, queryClient } from "./api/client";
import type { Me } from "./api/types.gen";
import { useMe } from "./data";
import { FileWindow } from "./file-window";
import { t } from "./i18n";
import { useAhead } from "./prefetch";
import type { MenuItem } from "./sidebar";
import { errText, toast } from "./toast";

export const managedQ = (me: Me) => ({
  queryKey: ["managedAgents", me.id, !!me.bash] as const,
  queryFn: api.managedAgents,
  staleTime: 5_000,
});

const load = () => import("./agentsboard");
let Board: typeof import("./agentsboard").AgentsBoard | undefined;
let owner: Me | undefined;
const subs = new Set<() => void>();
const subscribe = (f: () => void) => (subs.add(f), () => void subs.delete(f));
function show(me?: Me) {
  owner = me;
  subs.forEach((f) => f());
}

export function agentsAhead() {
  const me = queryClient.getQueryData<Me>(["me"]);
  if (!me?.id || document.hidden) return;
  void load().catch(() => {});
  void queryClient.prefetchQuery(managedQ(me));
}

async function openAgents() {
  try {
    const me = queryClient.getQueryData<Me>(["me"]) ?? await api.me();
    const q = managedQ(me);
    // Show a warm list immediately. useQuery refreshes stale data in place.
    const [code] = await Promise.all([load(), queryClient.getQueryData(q.queryKey) ?? queryClient.fetchQuery(q)]);
    Board = code.AgentsBoard;
    show(me);
  } catch (e) {
    toast(t("err.action"), { error: true, description: errText(e) });
  }
}

export function agentsItem(): MenuItem {
  return { icon: <Bot size={15} />, label: t("managed.title"), run: openAgents, ahead: agentsAhead };
}

export function AgentsMount() {
  const me = useMe().data;
  useAhead(me?.id ? agentsAhead : undefined, [me?.id, me?.bash]);
  const opened = useSyncExternalStore(subscribe, () => owner);
  const open = !!opened && opened.id === me?.id && !!opened.bash === !!me?.bash;
  return (
    <Dialog.Root open={open} onOpenChange={(v) => !v && show()}>
      <FileWindow size="l" className="@container">
        {Board && me && <Board me={me} close={() => show()} />}
      </FileWindow>
    </Dialog.Root>
  );
}
