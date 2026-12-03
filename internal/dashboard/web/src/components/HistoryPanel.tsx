import type { History } from "../api";
import { duration, money } from "../format";
import { Button, Section, table, td, th } from "./ui";

export function HistoryPanel({ card, history, onClose }: { card: string; history: History; onClose: () => void }) {
  return (
    <Section
      title={
        <>
          Histórico de {card} <Button onClick={onClose}>fechar</Button>
        </>
      }
    >
      {history.sessions.length === 0 ? (
        <div className="text-muted">Nenhuma sessão de agente registrada para {card}.</div>
      ) : (
        <table className={table}>
          <thead>
            <tr>
              <th className={th}>Etapa</th>
              <th className={th}>Início</th>
              <th className={th}>Duração</th>
              <th className={th}>Custo</th>
              <th className={th}>Resultado</th>
            </tr>
          </thead>
          <tbody>
            {history.sessions.map((s) => (
              <tr key={s.log}>
                <td className={td}>{s.stage}</td>
                <td className={td}>{new Date(s.startedAt).toLocaleString()}</td>
                <td className={td}>{duration(s.durationMs)}</td>
                <td className={td}>{money(s.costUsd)}</td>
                <td className={td}>
                  {s.result === "erro" ? (
                    <>
                      <span className="text-bad">erro</span>
                      <div className="text-xs text-muted">
                        {s.log}
                        {s.stderr && (
                          <>
                            <br />
                            {s.stderr}
                          </>
                        )}
                      </div>
                    </>
                  ) : (
                    s.result
                  )}
                </td>
              </tr>
            ))}
            <tr className="font-semibold">
              <td className={td} colSpan={2}>
                Total
              </td>
              <td className={td}>{duration(history.totalDurationMs)}</td>
              <td className={td}>{money(history.totalCostUsd)}</td>
              <td className={td}></td>
            </tr>
          </tbody>
        </table>
      )}
    </Section>
  );
}
