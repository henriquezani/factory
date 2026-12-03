import type { Job } from "../api";
import { Button, Pre, table, td } from "./ui";

export function Jobs({ jobs, output, onShow }: { jobs: Job[]; output: string | null; onShow: (id: string) => void }) {
  return (
    <>
      {jobs.length === 0 ? (
        <div className="text-muted">O painel ainda não disparou nada.</div>
      ) : (
        <table className={table}>
          <tbody>
            {jobs.map((job) => (
              <tr key={job.id}>
                <td className={td}>{job.command}</td>
                <td className={td}>{new Date(job.startedAt).toLocaleTimeString()}</td>
                <td className={td}>
                  <JobState job={job} />
                </td>
                <td className={td}>
                  <Button onClick={() => onShow(job.id)}>saída</Button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {output !== null && <Pre>{output || "(sem saída ainda)"}</Pre>}
    </>
  );
}

function JobState({ job }: { job: Job }) {
  if (job.state === "running") return <span className="text-warn">rodando</span>;
  if (job.state === "ok") return <span className="text-good">ok</span>;
  return <span className="text-bad">falhou (código {job.code})</span>;
}
