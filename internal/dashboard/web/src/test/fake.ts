// A fake dashboard API for the page's tests: fetch answers from these
// fixtures and records the POSTs.
import { vi } from "vitest";
import type { Definition, FactoryInfo, Graph, History, Inbox, Metrics, Overview, State } from "../api";

export const factories: FactoryInfo[] = [
  {
    name: "loja",
    description: "a loja",
    path: "/x/loja",
    options: [{ name: "seed", description: "dados de exemplo" }],
    repos: [
      { key: "app", github: "o/loja", default: true },
      { key: "api", github: "o/loja-api", default: false },
    ],
    columns: [
      { key: "todo", name: "Todo" },
      { key: "spec", name: "Refinement" },
    ],
  },
  { name: "quebrada", description: "", path: "", error: "schemaVersion: missing", options: [], repos: [], columns: [] },
];

export const state: State = {
  factory: "loja",
  sandboxes: [
    { slot: 1, free: true },
    {
      slot: 2,
      card: "loja-7",
      branch: "loja-7",
      options: ["seed"],
      path: "/sandbox/loja-7",
      show: ["app: http://localhost:8002"],
      status: [],
      worktrees: [{ repo: "app", path: "/sandbox/loja-7/app", ahead: 2, dirty: 1 }],
    },
  ],
  cards: [
    {
      ref: "loja-7",
      title: "Carrinho",
      url: "https://github.com/o/loja/issues/7",
      column: "In progress",
      lastMarker: "implementation",
      rejections: 1,
      needsYou: null,
      pullRequests: [],
      repo: "app",
    },
    {
      ref: "loja-9",
      title: "Frete",
      url: "https://github.com/o/loja/issues/9",
      column: "Needs You",
      lastMarker: "needs-you",
      rejections: 0,
      needsYou: { reason: "decisão", excerpt: "Qual transportadora?", waiting: true, question: "Qual transportadora?" },
      pullRequests: [],
      repo: "app",
    },
  ],
  running: [{ branch: "loja-7", stage: "implementation", agent: "desenvolvedor", pid: 1, startedAt: "", stageStartedAt: "" }],
  jobs: [],
  boardError: "",
  boardReadAt: "2026-12-03T10:00:00Z",
};

export const history: History = {
  sessions: [
    { stage: "analysis", startedAt: "2026-12-03T09:00:00Z", durationMs: 90000, costUsd: 0.5, result: "ok", log: "/l/1.json" },
    { stage: "implementation", startedAt: "2026-12-03T09:10:00Z", durationMs: 5000, costUsd: 1.25, result: "erro", log: "/l/2.json" },
  ],
  totalCostUsd: 1.75,
  totalDurationMs: 95000,
};

export const overview: Overview[] = [
  {
    name: "loja",
    description: "a loja",
    repos: ["o/loja", "o/loja-api"],
    slotsUsed: 1,
    slotsTotal: 2,
    running: 1,
    queue: [{ card: "loja-12", automation: "comecar", why: "every slot of loja is taken" }],
    needsYou: 1,
    gates: 1,
    approved: 1,
    cost7Days: 12.5,
    problems: ["port clash: port 8000: loja app and outra app"],
  },
  { name: "quebrada", description: "", repos: [], error: "schemaVersion: missing", slotsUsed: 0, slotsTotal: 0, running: 0, queue: null, needsYou: 0, gates: 0, approved: 0, cost7Days: 0, problems: [] },
];

export const inbox: Inbox = {
  items: [
    {
      kind: "gate",
      factory: "loja",
      card: { ...state.cards[0], ref: "loja-5", title: "Cupom", needsYou: { reason: "aprovação", excerpt: "", waiting: true, gate: "spec", question: "## Aprovação: spec\n\nA especificação está boa?" } },
    },
    { kind: "needs-you", factory: "loja", card: state.cards[1] },
    {
      kind: "needs-you",
      factory: "loja",
      card: { ...state.cards[1], ref: "loja-11", title: "Respondido", needsYou: { reason: "erro", excerpt: "", waiting: false, question: "O agente falhou." } },
    },
    { kind: "merge", factory: "loja", card: { ...state.cards[0], ref: "loja-3", title: "Busca", pullRequests: ["https://github.com/o/loja/pull/30"] } },
  ],
  errors: [],
};

export const graph: Graph = {
  hash: "abc123",
  extends: "default",
  maxRejections: 3,
  start: [{ when: "todo card", to: "spec" }],
  stages: [
    { name: "spec", agent: "analista", column: "Refinement", sandbox: "worktree", checks: false, gates: [{ name: "spec", ask: "Está boa?", approved: "", changes: "spec" }], edges: [{ result: "spec", to: "implementation", limit: 0 }, { result: "needs-you", to: "needs-you:decisão", limit: 0 }] },
    { name: "implementation", agent: "desenvolvedor", column: "In progress", sandbox: "full", checks: false, gates: [], edges: [{ result: "implementation", to: "review", limit: 0 }] },
    { name: "review", agent: "revisor", column: "Code Review", sandbox: "worktree", checks: false, gates: [], edges: [{ result: "review:approved", to: "approved", limit: 0 }, { result: "review:rejected", to: "implementation", limit: 3 }] },
  ],
  approved: "Approved",
  needsYou: "Needs You",
  done: "Done",
};

export const definition: Definition = {
  factory: "loja",
  root: "/x/loja/.factory",
  problems: [],
  files: [
    { path: "factory.yaml", content: "name: loja\n" },
    { path: "agents/revisor.md", content: "---\nname: revisor\n---\nRevise." },
  ],
  agents: [
    { name: "analista", source: "default", stages: ["spec"] },
    { name: "revisor", source: "factory", stages: ["review"], model: "opus" },
  ],
  pipeline: "Pipeline abc123 (extends default)",
};

export const metrics: Metrics = {
  cards: [
    { ref: "loja-3", title: "Busca", url: "u", column: "Done", firstAt: "2026-12-01T08:00:00Z", approvedAt: "2026-12-01T14:00:00Z", mergedAt: "2026-12-01T20:00:00Z", interventions: 1, rejections: 1, costUsd: 6, durationMs: 180000 },
  ],
  autonomy: 0.5,
  approved: 2,
  autonomous: 1,
  toApprovedMs: 3.5 * 3600000,
  toMergeMs: 6 * 3600000,
  costPerCard: 3.5,
  rejectionsPerCard: 0.5,
  stages: [{ stage: "spec", sessions: 2, avgDurationMs: 40000, avgCostUsd: 1.5 }],
  readAt: "2026-12-03T10:00:00Z",
};

export interface Post {
  path: string;
  body: unknown;
  token: string | null;
}

function json(body: unknown, status = 200) {
  return Promise.resolve(new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } }));
}

/** Stubs fetch with the fixtures; the POSTs go to posts. */
export function fakeAPI(posts: Post[]) {
  vi.stubGlobal(
    "fetch",
    vi.fn((input: string, init?: RequestInit) => {
      const url = new URL(input, "http://localhost");
      if (init?.method === "POST") {
        const headers = new Headers(init.headers);
        posts.push({ path: url.pathname + url.search, body: JSON.parse(String(init.body)), token: headers.get("X-Factory-Token") });
        if (url.pathname.includes("loja-busy")) return json({ error: "loja-busy already has an action running" }, 409);
        if (url.pathname === "/api/issues") return json({ card: "loja-99", url: "https://github.com/o/loja/issues/99", id: "job-2" }, 201);
        return json({ id: "job-1" }, 202);
      }
      const routes: Record<string, unknown> = {
        "/api/factories": factories,
        "/api/state": state,
        "/api/overview": overview,
        "/api/inbox": inbox,
        "/api/pipeline": graph,
        "/api/definition": definition,
        "/api/metrics": metrics,
        "/api/cards/loja-7/history": history,
        "/api/jobs/job-1": { id: "job-1", output: "subindo…" },
      };
      if (url.pathname in routes) return json(routes[url.pathname]);
      return json({ error: "not found" }, 404);
    }),
  );
}
