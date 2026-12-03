import { useEffect, useState } from "react";
import { api, type FactoryInfo, type History, type State } from "../api";
import { useLive } from "../live";
import { Cards } from "./Cards";
import { HistoryPanel } from "./HistoryPanel";
import { Jobs } from "./Jobs";
import { Running } from "./Running";
import { Sandboxes } from "./Sandboxes";
import { Button, Section } from "./ui";

const card = (ref: string) => encodeURIComponent(ref);

/** What a factory is doing now: runs, sandboxes, cards and actions. */
export function FactoryState({ factory }: { factory: FactoryInfo }) {
  const name = factory.name;
  const { data: state, error, reload } = useLive(() => api.state(name), name);
  const [shownJob, setShownJob] = useState("");
  const [jobOutput, setJobOutput] = useState<string | null>(null);
  const [history, setHistory] = useState<{ card: string; history: History } | null>(null);

  // The output of the action shown, read again while it runs.
  const jobState = state?.jobs.find((job) => job.id === shownJob)?.state;
  useEffect(() => {
    if (!shownJob) return;
    let stop = false;
    const read = () =>
      api
        .job(shownJob)
        .then((job) => !stop && setJobOutput(job.output ?? ""))
        .catch(() => {});
    read();
    if (jobState !== "running") return () => void (stop = true);
    const timer = setInterval(read, 2000);
    return () => {
      stop = true;
      clearInterval(timer);
    };
  }, [shownJob, jobState]);

  const act = async (path: string, body: object = {}, confirmText = "") => {
    if (confirmText && !window.confirm(confirmText)) return;
    try {
      const job = await api.act(name, path, body);
      setShownJob(job.id);
      reload();
    } catch (e) {
      window.alert((e as Error).message);
    }
  };

  const showHistory = async (ref: string) => {
    try {
      setHistory({ card: ref, history: await api.history(name, ref) });
    } catch (e) {
      window.alert((e as Error).message);
    }
  };

  const refresh = async () => {
    try {
      await api.state(name, true);
    } finally {
      reload();
    }
  };

  return (
    <div className="grid gap-[18px]">
      <div className="flex flex-wrap items-center gap-3">
        <span className="flex-1" />
        <BoardStatus state={state} error={error} />
        <Button onClick={refresh}>Atualizar board</Button>
      </div>
      {state && (
        <>
          <Section title="Rodando agora">
            <Running running={state.running} onHistory={showHistory} />
          </Section>
          <Section title="Sandboxes">
            <Sandboxes
              slots={state.sandboxes}
              options={factory.options}
              onHistory={showHistory}
              onDown={(c) => act(`/api/sandboxes/${card(c)}/down`, {}, `Derrubar o sandbox de ${c}? A branch fica.`)}
              onUp={(c, options) => act(`/api/sandboxes/${card(c)}/up`, { options })}
            />
          </Section>
          <Section title="Cards na esteira">
            <Cards
              cards={state.cards}
              onHistory={showHistory}
              onRun={(c, dryRun) => act(`/api/cards/${card(c)}/run`, dryRun ? { dryRun } : {})}
            />
          </Section>
          {history && <HistoryPanel {...history} onClose={() => setHistory(null)} />}
          <Section title="Ações">
            <Jobs jobs={state.jobs} output={jobOutput} onShow={setShownJob} />
          </Section>
        </>
      )}
    </div>
  );
}

function BoardStatus({ state, error }: { state: State | null; error: string }) {
  if (error) return <span className="text-bad">{error}</span>;
  if (!state) return null;
  const read = state.boardReadAt ? `board lido às ${new Date(state.boardReadAt).toLocaleTimeString()}` : "";
  if (state.boardError) {
    return (
      <span className="text-muted">
        <span className="text-bad">board: {state.boardError}</span> {read && `(${read})`}
      </span>
    );
  }
  return <span className="text-muted">{read}</span>;
}
