import { useState } from "react";
import { api, type InboxItem } from "../api";
import { Box, Button, External, Section, Tag } from "../components/ui";
import { ago } from "../format";
import { useLive } from "../live";
import { Link, factoryHref } from "../router";

const titles: Record<InboxItem["kind"], string> = {
  gate: "Gates a aprovar",
  "needs-you": "Precisa de você",
  merge: "Aprovados esperando o merge",
};

/** Everything only the user can do, in every factory. */
export function InboxPage() {
  const { data, error, reload } = useLive(api.inbox, "inbox");
  if (error) return <Box className="text-bad">{error}</Box>;
  if (!data) return <div className="text-muted">Lendo os boards…</div>;
  const kinds = (["gate", "needs-you", "merge"] as const).filter((kind) => data.items.some((i) => i.kind === kind));
  return (
    <div className="grid gap-[18px]">
      {data.errors.map((e) => (
        <Box key={e} className="text-bad">
          board de {e}
        </Box>
      ))}
      {kinds.length === 0 && <div className="text-muted">Nada esperando por você.</div>}
      {kinds.map((kind) => (
        <Section key={kind} title={titles[kind]}>
          <div className="grid gap-3">
            {data.items
              .filter((item) => item.kind === kind)
              .map((item) => (
                <Item key={`${item.factory} ${item.card.ref}`} item={item} onDone={reload} />
              ))}
          </div>
        </Section>
      ))}
    </div>
  );
}

function Item({ item, onDone }: { item: InboxItem; onDone: () => void }) {
  const { card, factory } = item;
  const needsYou = card.needsYou;
  return (
    <Box>
      <div className="flex flex-wrap items-baseline gap-2">
        <Link href={factoryHref(factory)} className="text-muted">
          {factory}
        </Link>
        <strong>{card.ref}</strong>
        <External href={card.url}>{card.title}</External>
        {needsYou?.reason && <Tag>{needsYou.reason}</Tag>}
        {needsYou?.since && <span className="text-xs text-muted">há {ago(needsYou.since)}</span>}
      </div>
      {needsYou?.question && (
        <pre className="mt-2 max-h-72 overflow-auto rounded-md bg-subtle p-2 font-sans text-[13px] whitespace-pre-wrap">
          {needsYou.question}
        </pre>
      )}
      {item.kind === "gate" && <GateForm factory={factory} card={card.ref} onDone={onDone} />}
      {item.kind === "needs-you" && (
        <AnswerForm factory={factory} card={card.ref} answered={!needsYou?.waiting} onDone={onDone} />
      )}
      {item.kind === "merge" && (
        <div className="mt-2">
          {card.pullRequests.length === 0 ? (
            <span className="text-muted">O comentário de aprovação não cita pull requests.</span>
          ) : (
            card.pullRequests.map((url) => (
              <div key={url}>
                <External href={url}>{url.replace("https://github.com/", "")}</External>
              </div>
            ))
          )}
          <div className="mt-1 text-xs text-muted">
            Faça o merge no GitHub: o factory watch (ou um Rodar) leva o card para Done.
          </div>
        </div>
      )}
    </Box>
  );
}

/** Sends an answer and says what came of it. */
function useSend(onDone: () => void) {
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<{ ok: boolean; text: string } | null>(null);
  const send = async (action: () => Promise<{ id: string }>, ok: string) => {
    setBusy(true);
    setMessage(null);
    try {
      await action();
      setMessage({ ok: true, text: ok });
      onDone();
    } catch (e) {
      setMessage({ ok: false, text: (e as Error).message });
    } finally {
      setBusy(false);
    }
  };
  const shown = message && (
    <div role="status" className={`mt-2 ${message.ok ? "text-good" : "text-bad"}`}>
      {message.text}
    </div>
  );
  return { busy, send, shown };
}

function GateForm({ factory, card, onDone }: { factory: string; card: string; onDone: () => void }) {
  const [text, setText] = useState("");
  const { busy, send, shown } = useSend(onDone);
  return (
    <div className="mt-2">
      <textarea
        aria-label={`o que mudar em ${card}`}
        className="w-full rounded-md border border-line bg-card p-2"
        rows={2}
        placeholder="Para pedir mudança: o que mudar"
        value={text}
        onChange={(e) => setText(e.target.value)}
      />
      <div className="mt-1 flex gap-2">
        <Button variant="primary" disabled={busy} onClick={() => send(() => api.gate(factory, card, "approved", text), "Aprovado; o card seguiu.")}>
          Aprovar
        </Button>
        <Button
          disabled={busy || !text.trim()}
          title={text.trim() ? "" : "escreva o que mudar"}
          onClick={() => send(() => api.gate(factory, card, "changes", text), "Mudança pedida; o card voltou.")}
        >
          Pedir mudança
        </Button>
      </div>
      {shown}
    </div>
  );
}

function AnswerForm({ factory, card, answered, onDone }: { factory: string; card: string; answered: boolean; onDone: () => void }) {
  const [text, setText] = useState("");
  const { busy, send, shown } = useSend(onDone);
  return (
    <div className="mt-2">
      {answered && <div className="mb-1 text-good">Você já respondeu na issue: falta retomar.</div>}
      <textarea
        aria-label={`resposta para ${card}`}
        className="w-full rounded-md border border-line bg-card p-2"
        rows={3}
        placeholder="Sua resposta, que vira um comentário seu na issue"
        value={text}
        onChange={(e) => setText(e.target.value)}
      />
      <div className="mt-1 flex gap-2">
        <Button
          variant="primary"
          disabled={busy || (!answered && !text.trim())}
          onClick={() => send(() => api.answer(factory, card, text), "Respondido; o card retomou.")}
        >
          {text.trim() || !answered ? "Responder e retomar" : "Retomar"}
        </Button>
      </div>
      {shown}
    </div>
  );
}
