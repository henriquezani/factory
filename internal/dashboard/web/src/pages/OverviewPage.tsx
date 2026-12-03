import { api, type Overview } from "../api";
import { Box } from "../components/ui";
import { money, plural } from "../format";
import { useLive } from "../live";
import { Link, factoryHref } from "../router";

/** A card per factory: what it is doing and what waits for the user. */
export function OverviewPage() {
  const { data, error } = useLive(api.overview, "overview");
  if (error) return <Box className="text-bad">{error}</Box>;
  if (!data) return <div className="text-muted">Lendo as fábricas…</div>;
  return (
    <div className="grid grid-cols-[repeat(auto-fill,minmax(340px,1fr))] gap-3">
      {data.map((factory) => (
        <FactoryCard key={factory.name} factory={factory} />
      ))}
    </div>
  );
}

function FactoryCard({ factory: f }: { factory: Overview }) {
  const invalid = Boolean(f.error);
  return (
    <Box className={invalid ? "border-bad" : ""}>
      <div className="flex items-baseline gap-2">
        <Link href={factoryHref(f.name)} className="text-[16px] font-semibold">
          {f.name}
        </Link>
        {invalid && <span className="text-bad">definição inválida</span>}
      </div>
      {f.description && <div className="text-muted">{f.description}</div>}
      {invalid ? (
        <pre className="mt-2 text-xs whitespace-pre-wrap text-bad">{f.error}</pre>
      ) : (
        <>
          <div className="mt-1 text-xs text-muted">{f.repos.join(" · ")}</div>
          <dl className="mt-3 grid grid-cols-3 gap-2">
            <Stat label="vagas em uso" value={f.slotsTotal ? `${f.slotsUsed}/${f.slotsTotal}` : "—"} />
            <Stat label="rodando" value={f.running} />
            <Stat label="na fila" value={f.queue === null ? "—" : f.queue.length} title={f.queue === null ? "o factory watch não olhou esta fábrica nos últimos minutos" : ""} />
            <Stat label="gates" value={f.gates} warn={f.gates > 0} href="/inbox" />
            <Stat label="Needs You" value={f.needsYou} warn={f.needsYou > 0} href="/inbox" />
            <Stat label="esperando merge" value={f.approved} href="/inbox" />
          </dl>
          <div className="mt-2 text-muted">custo dos últimos 7 dias: {money(f.cost7Days)}</div>
          {f.queue && f.queue.length > 0 && (
            <ul className="mt-2 text-xs">
              {f.queue.map((w) => (
                <li key={w.card}>
                  <strong>{w.card}</strong> ({w.automation}): <span className="text-muted">{w.why}</span>
                </li>
              ))}
            </ul>
          )}
          {f.boardError && <div className="mt-2 text-bad">board: {f.boardError}</div>}
          {f.problems.length > 0 && (
            <div className="mt-2 text-bad">
              factory check: {plural(f.problems.length, "problema", "problemas")}
              <ul className="list-disc pl-5 text-xs">
                {f.problems.map((p) => (
                  <li key={p}>{p}</li>
                ))}
              </ul>
            </div>
          )}
        </>
      )}
    </Box>
  );
}

function Stat({ label, value, warn, href, title }: { label: string; value: number | string; warn?: boolean; href?: string; title?: string }) {
  const number = <span className={`text-xl font-semibold ${warn ? "text-warn" : ""}`}>{value}</span>;
  return (
    <div title={title}>
      <dd>{href && warn ? <Link href={href}>{number}</Link> : number}</dd>
      <dt className="text-xs text-muted">{label}</dt>
    </div>
  );
}
