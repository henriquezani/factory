import type { Run } from "../api";
import { ago } from "../format";
import { Box } from "./ui";

export function Running({ running, onHistory }: { running: Run[]; onHistory: (card: string) => void }) {
  if (running.length === 0) return <div className="text-muted">Nada rodando.</div>;
  return (
    <div className="grid gap-2">
      {running.map((run) => (
        <Box key={run.branch} className="flex flex-wrap items-center gap-2">
          <a href="#" onClick={(e) => (e.preventDefault(), onHistory(run.branch))}>
            <strong>{run.branch}</strong>
          </a>
          <span>
            {run.stage} · {run.agent}
          </span>
          <span className="text-muted">
            etapa há {ago(run.stageStartedAt)} · rodada há {ago(run.startedAt)}
          </span>
        </Box>
      ))}
    </div>
  );
}
