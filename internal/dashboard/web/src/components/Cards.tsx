import { useState } from "react";
import type { Card } from "../api";
import { Link } from "../router";
import { Box, Button, External, Pre, Tag, input, table, td, th } from "./ui";

interface Props {
  cards: Card[];
  onRun: (card: string, dryRun: boolean) => void;
  onHistory: (card: string) => void;
}

export function Cards({ cards, onRun, onHistory }: Props) {
  const [other, setOther] = useState("");
  return (
    <>
      <table className={table}>
        <thead>
          <tr>
            <th className={th}>Card</th>
            <th className={th}>Coluna</th>
            <th className={th}>Última etapa</th>
            <th className={th}>Situação</th>
            <th className={th}></th>
          </tr>
        </thead>
        <tbody>
          {cards.length === 0 ? (
            <tr>
              <td className={`${td} text-muted`} colSpan={5}>
                Nenhum card nas colunas da esteira.
              </td>
            </tr>
          ) : (
            cards.map((card) => <CardRow key={card.ref} card={card} onRun={onRun} onHistory={onHistory} />)
          )}
        </tbody>
      </table>
      <Box className="mt-3 flex flex-wrap items-center gap-2">
        <strong>Outro card</strong>
        <input
          className={input}
          aria-label="outro card"
          placeholder="card: número ou branch"
          size={18}
          value={other}
          onChange={(e) => setOther(e.target.value)}
        />
        <Button variant="primary" onClick={() => other.trim() && onRun(other.trim(), false)}>
          Rodar
        </Button>
        <Button onClick={() => other.trim() && onRun(other.trim(), true)}>Dry-run</Button>
      </Box>
    </>
  );
}

function CardRow({ card, onRun, onHistory }: { card: Card; onRun: Props["onRun"]; onHistory: Props["onHistory"] }) {
  const waiting = card.needsYou?.waiting ?? false;
  const runLabel = card.needsYou ? "Retomar" : "Rodar";
  return (
    <tr className="last:[&>td]:border-b-0">
      <td className={td}>
        <a href="#" onClick={(e) => (e.preventDefault(), onHistory(card.ref))}>
          {card.ref}
        </a>
        <br />
        {card.url ? <External href={card.url}>{card.title}</External> : card.title}
      </td>
      <td className={td}>{card.column}</td>
      <td className={td}>{card.lastMarker || <span className="text-muted">—</span>}</td>
      <td className={td}>
        <Situation card={card} />
      </td>
      <td className={td}>
        <div className="flex flex-wrap items-center gap-2">
          {waiting ? (
            <>
              <Button disabled title="responda primeiro">
                {runLabel}
              </Button>
              <Link href="/inbox">responder</Link>
            </>
          ) : (
            <Button variant="primary" onClick={() => onRun(card.ref, false)}>
              {runLabel}
            </Button>
          )}
          <Button onClick={() => onRun(card.ref, true)}>Dry-run</Button>
        </div>
      </td>
    </tr>
  );
}

function Situation({ card }: { card: Card }) {
  const rejections =
    card.rejections > 0 ? (
      <>
        {" "}
        <Tag>
          {card.rejections} rejeiç{card.rejections === 1 ? "ão" : "ões"}
        </Tag>
      </>
    ) : null;
  if (card.error) {
    return (
      <>
        <span className="text-bad">{card.error}</span>
        {rejections}
      </>
    );
  }
  if (card.needsYou) {
    const { reason, waiting, excerpt } = card.needsYou;
    return (
      <>
        {reason && <Tag>{reason}</Tag>}{" "}
        {waiting ? (
          <span className="text-warn">esperando a sua resposta</span>
        ) : (
          <span className="text-good">você respondeu</span>
        )}
        {excerpt && <Pre>{excerpt}</Pre>}
        {rejections}
      </>
    );
  }
  return (
    <>
      {card.pullRequests.map((url) => (
        <div key={url}>
          <External href={url}>{url.replace("https://github.com/", "")}</External>
        </div>
      ))}
      {rejections}
    </>
  );
}
