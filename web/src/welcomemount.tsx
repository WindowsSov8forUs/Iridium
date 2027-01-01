import { lazy, Suspense, useCallback, useEffect, useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { api } from "./api/client";
import { useQuery } from "./api/query";
import { availableAgents } from "./agentkinds";
import { agentsQ, useAppsQuery, useMeQuery, type Me } from "./data";
import { inApp } from "./irapp";
import { motion } from "./motion";
import type { WelcomeStep } from "./welcome";

const Welcome = lazy(() => import("./welcome"));
const paper = <div className="fixed inset-0 z-[60] bg-paper" />;

// Only a fresh response can start or finish onboarding. useMe can initially have a
// different login's saved data, and a failed refetch leaves that data in place.
export function WelcomeMount() {
  const me = useMeQuery();
  if (!me.isFetchedAfterMount || !me.isSuccess || !me.data.welcome) return null;
  return <FirstLogin key={me.data.id} me={me.data} />;
}

function FirstLogin({ me }: { me: Me }) {
  const checkHarness = !!(me.master || me.local);
  const agents = useQuery({ ...agentsQ, enabled: checkHarness });
  const apps = useAppsQuery();
  const steps: WelcomeStep[] = [];
  if (me.canBindPasskey && (inApp() || window.PublicKeyCredential)) steps.push("passkey");
  if (checkHarness) {
    // Browser copies have dataUpdatedAt 0 until the first fresh read.
    if ((!agents.dataUpdatedAt && agents.isFetching) || (!apps.dataUpdatedAt && apps.isFetching)) return paper;
    if (agents.data && apps.data) {
      const { kinds, farNodes } = availableAgents(agents.data, apps.data);
      if (!kinds.length && !farNodes.some((node) => node.kinds.length)) steps.push("harness");
    }
  }
  return <WelcomeSteps me={me} initial={steps} />;
}

// Keep the steps fixed for this login while the catalogs refresh in the background.
function WelcomeSteps({ me, initial }: { me: Me; initial: WelcomeStep[] }) {
  const [steps] = useState(initial);
  const client = useQueryClient();
  const sent = useRef(false);
  const finish = useCallback(() => {
    if (sent.current) return;
    sent.current = true;
    const dismiss = () => client.setQueryData<Me>(["me"], (prev) => prev?.id === me.id ? { ...prev, welcome: false } : prev);
    void api.finishWelcome().then(
      () => {
        if (!steps.length) dismiss();
      },
      () => { sent.current = false; },
    );
    if (steps.length) setTimeout(dismiss, motion.fade() + 50);
  }, [client, me.id, steps]);

  useEffect(() => {
    if (!steps.length) finish();
  }, [steps, finish]);

  return steps.length ? (
    <Suspense fallback={paper}>
      <Welcome steps={steps} login={me.login || me.id} finish={finish} />
    </Suspense>
  ) : null;
}
