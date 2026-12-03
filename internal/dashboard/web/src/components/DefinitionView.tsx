import { useState } from "react";
import { api } from "../api";
import { useLive } from "../live";
import { Box, Pre, Section, Tag, table, td, th } from "./ui";

/** The factory's definition, to read: the check, the agents and the files. */
export function DefinitionView({ factory }: { factory: string }) {
  const { data: d, error } = useLive(() => api.definition(factory), `definition ${factory}`);
  const [file, setFile] = useState("factory.yaml");
  if (error) return <Box className="text-bad">{error}</Box>;
  if (!d) return <div className="text-muted">Lendo a definição…</div>;
  const shown = d.files.find((f) => f.path === file) ?? d.files[0];
  return (
    <div className="grid gap-[18px]">
      <Section title="factory check">
        {d.error ? (
          <Box className="border-bad text-bad">
            A definição não carrega:
            <Pre>{d.error}</Pre>
          </Box>
        ) : d.problems.length ? (
          <Box className="text-bad">
            <ul className="list-disc pl-5">
              {d.problems.map((p) => (
                <li key={p}>{p}</li>
              ))}
            </ul>
          </Box>
        ) : (
          <Box className="text-good">A definição é válida, sem portas em conflito com as outras fábricas.</Box>
        )}
        {d.root && <div className="mt-1 text-xs text-muted">{d.root}</div>}
      </Section>
      {d.agents.length > 0 && (
        <Section title="Agentes">
          <table className={table}>
            <thead>
              <tr>
                <th className={th}>Agente</th>
                <th className={th}>De onde</th>
                <th className={th}>Etapas</th>
                <th className={th}>Modelo</th>
              </tr>
            </thead>
            <tbody>
              {d.agents.map((a) => (
                <tr key={a.name}>
                  <td className={td}>{a.name}</td>
                  <td className={td}>{a.source === "factory" ? <Tag>agents/{a.name}.md</Tag> : <span className="text-muted">padrão do motor</span>}</td>
                  <td className={td}>{a.stages.join(", ") || <span className="text-muted">nenhuma</span>}</td>
                  <td className={td}>{a.model || <span className="text-muted">o da sessão</span>}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </Section>
      )}
      {d.pipeline && (
        <Section title="Esteira resolvida">
          <Pre>{d.pipeline}</Pre>
        </Section>
      )}
      {shown && (
        <Section title="Arquivos">
          <div className="flex flex-wrap gap-1.5">
            {d.files.map((f) => (
              <button
                type="button"
                key={f.path}
                onClick={() => setFile(f.path)}
                className={`cursor-pointer rounded-md border px-2 py-0.5 text-xs ${f.path === shown.path ? "border-accent text-accent" : "border-line"}`}
              >
                {f.path}
              </button>
            ))}
          </div>
          <Pre>{shown.content}</Pre>
        </Section>
      )}
    </div>
  );
}
