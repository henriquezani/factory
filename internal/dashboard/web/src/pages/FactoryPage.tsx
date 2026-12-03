import { api, type FactoryInfo } from "../api";
import { DefinitionView } from "../components/DefinitionView";
import { FactoryState } from "../components/FactoryState";
import { MetricsView } from "../components/MetricsView";
import { NewCardForm } from "../components/NewCardForm";
import { PipelineGraph } from "../components/PipelineGraph";
import { Box } from "../components/ui";
import { useLive } from "../live";

export const tabs = [
  { key: "", label: "Agora" },
  { key: "esteira", label: "Esteira" },
  { key: "metricas", label: "Métricas" },
  { key: "definicao", label: "Definição" },
  { key: "novo", label: "Novo card" },
] as const;

export function FactoryPage({ factory, tab }: { factory: FactoryInfo; tab: string }) {
  const invalid = Boolean(factory.error);
  return (
    <div className="grid gap-4">
      {factory.description && <div className="text-muted">{factory.description}</div>}
      {invalid && tab !== "definicao" ? (
        <Box className="whitespace-pre-wrap text-bad">
          A definição de {factory.name} não carrega:{"\n"}
          {factory.error}
        </Box>
      ) : (
        <Tab factory={factory} tab={tab} />
      )}
    </div>
  );
}

function Tab({ factory, tab }: { factory: FactoryInfo; tab: string }) {
  switch (tab) {
    case "esteira":
      return <PipelineTab factory={factory.name} />;
    case "metricas":
      return <MetricsView factory={factory.name} />;
    case "definicao":
      return <DefinitionView factory={factory.name} />;
    case "novo":
      return <NewCardForm factory={factory} />;
    default:
      return <FactoryState factory={factory} />;
  }
}

function PipelineTab({ factory }: { factory: string }) {
  const graph = useLive(() => api.pipeline(factory), `pipeline ${factory}`);
  const state = useLive(() => api.state(factory), `state ${factory}`);
  if (graph.error) return <Box className="text-bad">{graph.error}</Box>;
  if (!graph.data) return <div className="text-muted">Lendo a esteira…</div>;
  const counts: Record<string, number> = {};
  for (const card of state.data?.cards ?? []) counts[card.column] = (counts[card.column] ?? 0) + 1;
  return <PipelineGraph graph={graph.data} counts={counts} />;
}
