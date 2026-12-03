import { useState } from "react";
import type { Option, Slot } from "../api";
import { plural } from "../format";
import { Box, Button, Linkify, Pre, Tag, input } from "./ui";

interface Props {
  slots: Slot[];
  options: Option[];
  onDown: (card: string) => void;
  onUp: (card: string, options: string[]) => void;
  onHistory: (card: string) => void;
}

export function Sandboxes({ slots, options, onDown, onUp, onHistory }: Props) {
  return (
    <>
      {slots.length === 0 ? (
        <div className="text-muted">Esta fábrica não tem vagas de sandbox.</div>
      ) : (
        <div className="grid grid-cols-[repeat(auto-fill,minmax(330px,1fr))] gap-3">
          {slots.map((slot) => (
            <SlotBox key={slot.slot} slot={slot} onDown={onDown} onHistory={onHistory} />
          ))}
        </div>
      )}
      <UpForm options={options} onUp={onUp} />
    </>
  );
}

function SlotBox({ slot, onDown, onHistory }: { slot: Slot; onDown: (card: string) => void; onHistory: (card: string) => void }) {
  if (slot.free) {
    return (
      <Box>
        <strong>Vaga {slot.slot}</strong> <span className="text-muted">livre</span>
      </Box>
    );
  }
  if (slot.error && !slot.worktrees) {
    return (
      <Box>
        <strong>Vaga {slot.slot}</strong> {slot.card || slot.branch}
        <div className="whitespace-pre-wrap text-bad">{slot.error}</div>
      </Box>
    );
  }
  const card = slot.card ?? "";
  const dirty = (slot.worktrees ?? []).some((w) => w.dirty > 0);
  return (
    <Box>
      <div className="flex flex-wrap items-center gap-2">
        <strong>Vaga {slot.slot}</strong>
        <a href="#" onClick={(e) => (e.preventDefault(), onHistory(card))}>
          {card}
        </a>
        {(slot.options ?? []).map((o) => (
          <Tag key={o}>--{o}</Tag>
        ))}
        <span className="flex-1" />
        <Button
          variant="danger"
          title={dirty ? "mudanças não commitadas: o down vai recusar" : ""}
          onClick={() => onDown(card)}
        >
          Derrubar{dirty ? " ⚠" : ""}
        </Button>
      </div>
      <div className="text-xs text-muted">{slot.path}</div>
      <div className="mt-1.5 font-mono text-xs">
        {(slot.show ?? []).map((line, i) => (
          <div key={i}>
            <Linkify text={line} />
          </div>
        ))}
      </div>
      {(slot.status ?? []).length > 0 && <Pre>{slot.status!.join("\n")}</Pre>}
      <div className="mt-1.5">
        {(slot.worktrees ?? []).map((w) => (
          <div key={w.repo}>
            {w.repo}: {plural(w.ahead, "commit", "commits")} à frente
            {w.dirty > 0 && <span className="text-warn">, {plural(w.dirty, "arquivo", "arquivos")} com mudança</span>}
          </div>
        ))}
      </div>
      {dirty && <div className="mt-1 text-warn">mudanças não commitadas</div>}
    </Box>
  );
}

function UpForm({ options, onUp }: { options: Option[]; onUp: (card: string, options: string[]) => void }) {
  const [card, setCard] = useState("");
  const [chosen, setChosen] = useState<string[]>([]);
  return (
    <Box className="mt-3 flex flex-wrap items-center gap-2">
      <strong>Subir sandbox</strong>
      <input
        className={input}
        aria-label="card a subir"
        placeholder="card: número ou branch"
        size={18}
        value={card}
        onChange={(e) => setCard(e.target.value)}
      />
      {options.map((o) => (
        <label key={o.name} title={o.description} className="flex items-center gap-1">
          <input
            type="checkbox"
            checked={chosen.includes(o.name)}
            onChange={(e) => setChosen(e.target.checked ? [...chosen, o.name] : chosen.filter((n) => n !== o.name))}
          />
          --{o.name}
        </label>
      ))}
      <Button variant="primary" onClick={() => card.trim() && onUp(card.trim(), chosen)}>
        Subir
      </Button>
    </Box>
  );
}
