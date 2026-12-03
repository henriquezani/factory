import type { Graph } from "../api";
import { Tag } from "./ui";

const W = 170; // a node's width
const H = 74; // and height
const GAP = 112;
const PAD = 16;

interface Way {
  from: number;
  to: number;
  labels: string[];
}

/**
 * The resolved pipeline: the entry, each stage and Approved in a row, Needs
 * You below. Ways to the next node are straight arrows, ways that skip
 * forward arc above, ways back arc below, and ways to Needs You are dashed.
 * counts are the cards in each column now.
 */
export function PipelineGraph({ graph, counts = {} }: { graph: Graph; counts?: Record<string, number> }) {
  const n = graph.stages.length;
  const approved = n + 1;
  const needsYou = -1;
  const index = (to: string) => {
    if (to === "approved") return approved;
    if (to.startsWith("needs-you")) return needsYou;
    const i = graph.stages.findIndex((s) => s.name === to);
    return i < 0 ? needsYou : i + 1;
  };

  // The ways between each pair of nodes, with their labels together.
  const ways = new Map<string, Way>();
  const add = (from: number, to: number, label: string) => {
    const key = `${from}>${to}`;
    const way = ways.get(key) ?? { from, to, labels: [] };
    way.labels.push(label);
    ways.set(key, way);
  };
  graph.start.forEach((rule) => add(0, index(rule.to), rule.when));
  graph.stages.forEach((stage, i) =>
    stage.edges.forEach((edge) => {
      const reason = edge.to.startsWith("needs-you:") ? ` (${edge.to.slice(10)})` : "";
      const limit = edge.limit > 0 ? ` ×${edge.limit}` : "";
      add(i + 1, index(edge.to), `${edge.result}${reason}${limit}`);
    }),
  );

  const all = [...ways.values()];
  const skipH = (w: Way) => 34 + 22 * (w.to - w.from);
  const backH = (w: Way) => 34 + 18 * (w.from - w.to);
  const maxSkip = Math.max(0, ...all.filter((w) => w.to > w.from + 1).map(skipH));
  const maxBack = Math.max(0, ...all.filter((w) => w.to >= 0 && w.to <= w.from).map(backH));
  const top = PAD + 18 + maxSkip * 0.75;
  const bottom = top + H;
  const nyTop = bottom + Math.max(110, maxBack * 0.75 + 60);
  const width = PAD * 2 + (n + 2) * W + (n + 1) * GAP;
  const height = nyTop + H + PAD;
  const x = (i: number) => PAD + i * (W + GAP);
  const nyX = width / 2 - W / 2;

  const label = (lines: string[], lx: number, ly: number, anchor: "middle" | "start" = "middle") => (
    <text x={lx} y={ly} textAnchor={anchor} className="fill-ink stroke-card text-[11px]" strokeWidth={4} style={{ paintOrder: "stroke" }}>
      {lines.map((line, k) => (
        <tspan key={k} x={lx} dy={k === 0 ? 0 : 13}>
          {line}
        </tspan>
      ))}
    </text>
  );

  return (
    <div className="overflow-x-auto rounded-lg border border-line bg-card">
      {/* The drawing shrinks to the page down to 60% of its size, then scrolls. */}
      <svg viewBox={`0 0 ${width} ${height}`} width="100%" style={{ minWidth: width * 0.6, maxWidth: width }} role="img" aria-label="esteira" className="block">
        <defs>
          <marker id="arrow" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
            <path d="M0,0 L10,5 L0,10 z" className="fill-muted" />
          </marker>
        </defs>

        {all.map((w) => {
          const key = `${w.from}>${w.to}`;
          if (w.to === needsYou) {
            const x1 = x(w.from) + W / 2;
            const x2 = nyX + W / 2 + (w.from - (n + 1) / 2) * 16;
            return (
              <g key={key}>
                <path d={`M${x1},${bottom} C${x1},${bottom + 60} ${x2},${nyTop - 60} ${x2},${nyTop}`} fill="none" strokeDasharray="5 4" className="stroke-warn" markerEnd="url(#arrow)" />
                {label(w.labels, x1 + 6, bottom + 18, "start")}
              </g>
            );
          }
          if (w.to === w.from + 1) {
            const y = top + H / 2;
            return (
              <g key={key}>
                <line x1={x(w.from) + W} y1={y} x2={x(w.to)} y2={y} className="stroke-muted" markerEnd="url(#arrow)" />
                {label(w.labels, x(w.from) + W + GAP / 2, y - 8 - 13 * (w.labels.length - 1))}
              </g>
            );
          }
          if (w.to > w.from) {
            const x1 = x(w.from) + W / 2 + 14;
            const x2 = x(w.to) + W / 2 - 14;
            const h = skipH(w);
            return (
              <g key={key}>
                <path d={`M${x1},${top} C${x1},${top - h} ${x2},${top - h} ${x2},${top}`} fill="none" className="stroke-muted" markerEnd="url(#arrow)" />
                {label(w.labels, (x1 + x2) / 2, top - h * 0.75 - 4 - 13 * (w.labels.length - 1))}
              </g>
            );
          }
          const x1 = x(w.from) + W / 2 - 14;
          const x2 = x(w.to) + W / 2 + 14;
          const h = backH(w);
          return (
            <g key={key}>
              <path d={`M${x1},${bottom} C${x1},${bottom + h} ${x2},${bottom + h} ${x2},${bottom}`} fill="none" className="stroke-bad" markerEnd="url(#arrow)" />
              {label(w.labels, (x1 + x2) / 2, bottom + h * 0.75 + 14)}
            </g>
          );
        })}

        <Node x={x(0)} y={top} title="Entrada" lines={["cards novos"]} />
        {graph.stages.map((stage, i) => {
          const badges = [stage.sandbox || "full", stage.checks ? "checks" : "", ...stage.gates.map((g) => `gate ${g.name}`)].filter(Boolean);
          return (
            <Node
              key={stage.name}
              x={x(i + 1)}
              y={top}
              title={stage.name}
              lines={[`${stage.agent} · ${stage.column}`, badges.join(" · ")]}
              count={counts[stage.column]}
              gate={stage.gates.length > 0}
            />
          );
        })}
        <Node x={x(approved)} y={top} title="Approved" lines={[graph.approved, "PR esperando o merge"]} count={counts[graph.approved]} tone="good" />
        <Node x={nyX} y={nyTop} title="Needs You" lines={[graph.needsYou, "espera você"]} count={counts[graph.needsYou]} tone="warn" />
      </svg>
      <div className="flex flex-wrap gap-2 border-t border-line px-3 py-2 text-xs text-muted">
        <Tag>esteira {graph.hash}</Tag>
        {graph.extends && <Tag>extends {graph.extends}</Tag>}
        <Tag>maxRejections {graph.maxRejections}</Tag>
        <span>×n: na n-ésima vez, o card vai para Needs You</span>
      </div>
      {graph.stages.some((s) => s.gates.length > 0) && (
        <ul className="border-t border-line px-3 py-2 text-xs">
          {graph.stages.flatMap((s) =>
            s.gates.map((g) => (
              <li key={g.name}>
                <strong>gate {g.name}</strong> depois de {s.name}: “{g.ask}” — aprovar segue para {g.approved || "onde o resultado manda"}, pedir mudança volta para {g.changes}.
              </li>
            )),
          )}
        </ul>
      )}
    </div>
  );
}

function Node({ x, y, title, lines, count, tone, gate }: { x: number; y: number; title: string; lines: string[]; count?: number; tone?: "good" | "warn"; gate?: boolean }) {
  const border = tone === "good" ? "stroke-good" : tone === "warn" ? "stroke-warn" : count ? "stroke-accent" : "stroke-line";
  return (
    <g>
      <rect x={x} y={y} width={W} height={H} rx={8} className={`fill-card ${border}`} strokeWidth={count ? 2 : 1} />
      {gate && <rect x={x + W - 12} y={y + H / 2 - 6} width={12} height={12} transform={`rotate(45 ${x + W - 6} ${y + H / 2})`} className="fill-warn" />}
      <text x={x + 10} y={y + 20} className="fill-ink text-[13px] font-semibold">
        {title}
      </text>
      {lines.map((line, i) => (
        <text key={i} x={x + 10} y={y + 38 + i * 15} className="fill-muted text-[11px]">
          {line.length > 28 ? line.slice(0, 27) + "…" : line}
        </text>
      ))}
      {count ? (
        <g>
          <circle cx={x + W - 14} cy={y + 14} r={10} className="fill-accent" />
          <text x={x + W - 14} y={y + 18} textAnchor="middle" className="fill-accent-ink text-[11px] font-semibold">
            {count}
          </text>
        </g>
      ) : null}
    </g>
  );
}
