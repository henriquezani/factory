import { api } from "../api";
import { duration, money, span } from "../format";
import { useLive } from "../live";
import { Box, Button, External, Section, table, td, th } from "./ui";

/** A factory's autonomy, cycle, cost and rejections over its finished cards. */
export function MetricsView({ factory }: { factory: string }) {
  const { data: m, error, reload } = useLive(() => api.metrics(factory), `metrics ${factory}`);
  if (error) return <Box className="text-bad">{error}</Box>;
  if (!m) return <div className="text-muted">Lendo os cards aprovados e feitos…</div>;
  if (m.error) return <Box className="text-bad">As métricas não leram o board: {m.error}</Box>;
  const longest = Math.max(1, ...m.stages.map((s) => s.avgDurationMs));
  return (
    <div className="grid gap-[18px]">
      <div className="flex items-center gap-3 text-muted">
        <span>
          {m.approved} cards aprovados pela fábrica · lidos às {new Date(m.readAt).toLocaleTimeString()}
        </span>
        <Button onClick={() => api.metrics(factory, true).then(reload)}>Ler de novo</Button>
      </div>
      <div className="grid grid-cols-[repeat(auto-fill,minmax(170px,1fr))] gap-3">
        <Tile label="autonomia" value={m.autonomy === null ? "—" : `${Math.round(m.autonomy * 100)}%`} hint={`${m.autonomous} de ${m.approved} sem Needs You de erro ou decisão`} />
        <Tile label="até o aprovado" value={span(m.toApprovedMs)} hint="mediana, do primeiro comentário da fábrica" />
        <Tile label="do aprovado ao merge" value={span(m.toMergeMs)} hint="mediana, até a issue fechar" />
        <Tile label="custo por card" value={money(m.costPerCard)} hint="média dos logs dos agentes" />
        <Tile label="rejeições por card" value={m.rejectionsPerCard.toFixed(1)} hint="média" />
      </div>
      {m.stages.length > 0 && (
        <Section title="Tempo por etapa">
          <Box className="grid gap-1.5">
            {m.stages.map((s) => (
              <div key={s.stage} className="grid grid-cols-[120px_1fr_190px] items-center gap-3">
                <span>{s.stage}</span>
                <div className="h-3 rounded bg-subtle">
                  <div className="h-3 rounded bg-accent" style={{ width: `${(s.avgDurationMs / longest) * 100}%` }} />
                </div>
                <span className="text-xs text-muted">
                  {duration(s.avgDurationMs)} · {money(s.avgCostUsd)} · {s.sessions} sess.
                </span>
              </div>
            ))}
          </Box>
        </Section>
      )}
      <Section title="Cards">
        {m.cards.length === 0 ? (
          <div className="text-muted">Nenhum card aprovado pela fábrica ainda.</div>
        ) : (
          <table className={table}>
            <thead>
              <tr>
                <th className={th}>Card</th>
                <th className={th}>Aprovado</th>
                <th className={th}>Até o aprovado</th>
                <th className={th}>Até o merge</th>
                <th className={th}>Custo</th>
                <th className={th}>Rejeições</th>
                <th className={th}>Needs You</th>
              </tr>
            </thead>
            <tbody>
              {m.cards.map((c) => (
                <tr key={c.ref}>
                  <td className={td}>
                    {c.ref} <External href={c.url}>{c.title}</External>
                  </td>
                  <td className={td}>{new Date(c.approvedAt).toLocaleDateString()}</td>
                  <td className={td}>{span(between(c.firstAt, c.approvedAt))}</td>
                  <td className={td}>{c.mergedAt ? span(between(c.approvedAt, c.mergedAt)) : <span className="text-muted">aberto</span>}</td>
                  <td className={td}>{money(c.costUsd)}</td>
                  <td className={td}>{c.rejections}</td>
                  <td className={`${td} ${c.interventions ? "text-warn" : ""}`}>{c.interventions}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </Section>
    </div>
  );
}

const between = (from: string, to: string) => Math.max(0, Date.parse(to) - Date.parse(from)) || 0;

function Tile({ label, value, hint }: { label: string; value: string; hint: string }) {
  return (
    <Box>
      <div className="text-2xl font-semibold">{value}</div>
      <div>{label}</div>
      <div className="text-xs text-muted">{hint}</div>
    </Box>
  );
}
