import { useState } from "react";
import { api, type FactoryInfo } from "../api";
import { Box, Button, External, input } from "./ui";

/** Opens a card on the board, as factory issue new does. */
export function NewCardForm({ factory }: { factory: FactoryInfo }) {
  const defaultRepo = factory.repos.find((r) => r.default)?.key ?? factory.repos[0]?.key ?? "";
  const [title, setTitle] = useState("");
  const [body, setBody] = useState("");
  const [repo, setRepo] = useState(defaultRepo);
  const [column, setColumn] = useState(factory.columns[0]?.key ?? "");
  const [parent, setParent] = useState("");
  const [labels, setLabels] = useState("");
  const [run, setRun] = useState(false);
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<{ ok: boolean; text: string; url?: string } | null>(null);

  const submit = async () => {
    setBusy(true);
    setResult(null);
    try {
      const created = await api.newCard(factory.name, {
        title,
        body,
        repo,
        column,
        parent: parent.trim(),
        labels: labels.split(",").map((l) => l.trim()).filter(Boolean),
        run,
      });
      setResult({
        ok: !created.error,
        text: created.error ?? `${created.card} aberto${run ? " e rodando" : ""}`,
        url: created.url,
      });
      setTitle("");
      setBody("");
    } catch (e) {
      setResult({ ok: false, text: (e as Error).message });
    } finally {
      setBusy(false);
    }
  };

  const field = "grid gap-1";
  return (
    <Box className="grid max-w-3xl gap-3">
      <label className={field}>
        Título
        <input className={input} value={title} onChange={(e) => setTitle(e.target.value)} />
      </label>
      <label className={field}>
        Descrição
        <textarea className={`${input} font-mono text-[13px]`} rows={10} value={body} onChange={(e) => setBody(e.target.value)} placeholder="O que fazer e por quê. O analista detalha." />
      </label>
      <div className="flex flex-wrap gap-4">
        <label className={field}>
          Repositório
          <select className={input} value={repo} onChange={(e) => setRepo(e.target.value)}>
            {factory.repos.map((r) => (
              <option key={r.key} value={r.key}>
                {r.github}
              </option>
            ))}
          </select>
        </label>
        <label className={field}>
          Coluna
          <select className={input} value={column} onChange={(e) => setColumn(e.target.value)}>
            {factory.columns.map((c) => (
              <option key={c.key} value={c.key}>
                {c.name}
              </option>
            ))}
          </select>
        </label>
        <label className={field}>
          Card pai (opcional)
          <input className={input} size={12} value={parent} onChange={(e) => setParent(e.target.value)} placeholder="número ou branch" />
        </label>
        <label className={field}>
          Rótulos (separados por vírgula)
          <input className={input} size={24} value={labels} onChange={(e) => setLabels(e.target.value)} placeholder="factory:go" />
        </label>
      </div>
      <label className="flex items-center gap-2">
        <input type="checkbox" checked={run} onChange={(e) => setRun(e.target.checked)} />
        Começar agora (factory run)
      </label>
      <div>
        <Button variant="primary" disabled={busy || !title.trim()} onClick={submit}>
          Abrir card
        </Button>
      </div>
      {result && (
        <div role="status" className={result.ok ? "text-good" : "text-bad"}>
          {result.text} {result.url && <External href={result.url}>{result.url}</External>}
        </div>
      )}
    </Box>
  );
}
