// The dashboard's API, as the Go server in internal/dashboard writes it.

export interface Option {
  name: string;
  description: string;
}

export interface RepoInfo {
  key: string;
  github: string;
  default: boolean;
}

export interface Column {
  key: string;
  name: string;
}

export interface FactoryInfo {
  name: string;
  description: string;
  path: string;
  error?: string;
  options: Option[];
  repos: RepoInfo[];
  columns: Column[];
}

export interface Worktree {
  repo: string;
  path: string;
  ahead: number;
  dirty: number;
}

export interface Slot {
  slot: number;
  free?: boolean;
  card?: string;
  branch?: string;
  options?: string[];
  path?: string;
  show?: string[];
  status?: string[];
  worktrees?: Worktree[];
  error?: string;
}

export interface NeedsYou {
  reason: string;
  excerpt: string;
  waiting: boolean;
  /** The gate the card waits at; absent for a Needs You. */
  gate?: string;
  question: string;
  since?: string;
  url?: string;
}

export interface Card {
  ref: string;
  title: string;
  url: string;
  column: string;
  lastMarker: string;
  rejections: number;
  needsYou: NeedsYou | null;
  pullRequests: string[];
  repo: string;
  error?: string;
}

export interface Run {
  branch: string;
  stage: string;
  agent: string;
  pid: number;
  startedAt: string;
  stageStartedAt: string;
}

export interface Job {
  id: string;
  factory: string;
  card: string;
  action: string;
  command: string;
  startedAt: string;
  state: "running" | "ok" | "failed";
  code: number;
  log: string;
  output?: string;
}

export interface State {
  factory: string;
  sandboxes: Slot[];
  cards: Card[];
  running: Run[];
  jobs: Job[];
  boardError: string;
  boardReadAt: string | null;
}

export interface Session {
  stage: string;
  startedAt: string;
  durationMs: number;
  costUsd: number;
  result: string;
  log: string;
  stderr?: string;
}

export interface History {
  sessions: Session[];
  totalCostUsd: number;
  totalDurationMs: number;
}

export interface Waiting {
  card: string;
  automation: string;
  why: string;
}

export interface Overview {
  name: string;
  description: string;
  repos: string[];
  error?: string;
  boardError?: string;
  slotsUsed: number;
  slotsTotal: number;
  running: number;
  /** null when factory watch has not looked at this factory lately. */
  queue: Waiting[] | null;
  needsYou: number;
  gates: number;
  approved: number;
  cost7Days: number;
  problems: string[];
}

export interface InboxItem {
  kind: "gate" | "needs-you" | "merge";
  factory: string;
  card: Card;
}

export interface Inbox {
  items: InboxItem[];
  errors: string[];
}

export interface Edge {
  result: string;
  to: string;
  limit: number;
}

export interface GateInfo {
  name: string;
  ask: string;
  approved: string;
  changes: string;
}

export interface StageNode {
  name: string;
  agent: string;
  column: string;
  sandbox: string;
  checks: boolean;
  edges: Edge[];
  gates: GateInfo[];
}

export interface Graph {
  hash: string;
  extends?: string;
  maxRejections: number;
  start: { when: string; to: string }[];
  stages: StageNode[];
  approved: string;
  needsYou: string;
  done: string;
}

export interface Definition {
  factory: string;
  root: string;
  error?: string;
  problems: string[];
  files: { path: string; content: string }[];
  agents: { name: string; source: "default" | "factory"; stages: string[]; model?: string }[];
  pipeline: string;
}

export interface CardMetrics {
  ref: string;
  title: string;
  url: string;
  column: string;
  firstAt: string;
  approvedAt: string;
  mergedAt: string;
  interventions: number;
  rejections: number;
  costUsd: number;
  durationMs: number;
}

export interface Metrics {
  cards: CardMetrics[];
  autonomy: number | null;
  approved: number;
  autonomous: number;
  toApprovedMs: number;
  toMergeMs: number;
  costPerCard: number;
  rejectionsPerCard: number;
  stages: { stage: string; sessions: number; avgDurationMs: number; avgCostUsd: number }[];
  readAt: string;
  error?: string;
}

export interface NewCard {
  title: string;
  body: string;
  repo: string;
  column: string;
  parent: string;
  labels: string[];
  run: boolean;
}

/** The token the dashboard put in the page, which every POST carries. */
export function token(): string {
  return document.querySelector<HTMLMetaElement>('meta[name="factory-token"]')?.content ?? "";
}

/** Fetches a route of the API, throwing the server's error message. */
export async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const response = await fetch(path, init);
  const body = await response.json().catch(() => ({}));
  if (!response.ok) {
    throw new Error((body as { error?: string }).error || response.statusText);
  }
  return body as T;
}

/** A route of one factory: ?factory=<name> added to the path. */
export function factoryPath(factory: string, path: string): string {
  const sep = path.includes("?") ? "&" : "?";
  return `${path}${sep}factory=${encodeURIComponent(factory)}`;
}

function post<T>(factory: string, path: string, body: object): Promise<T> {
  return request<T>(factoryPath(factory, path), {
    method: "POST",
    headers: { "Content-Type": "application/json", "X-Factory-Token": token() },
    body: JSON.stringify(body),
  });
}

const card = (ref: string) => encodeURIComponent(ref);

export const api = {
  factories: () => request<FactoryInfo[]>("/api/factories"),
  overview: () => request<Overview[]>("/api/overview"),
  inbox: () => request<Inbox>("/api/inbox"),
  pipeline: (factory: string) => request<Graph>(factoryPath(factory, "/api/pipeline")),
  definition: (factory: string) => request<Definition>(factoryPath(factory, "/api/definition")),
  metrics: (factory: string, refresh = false) =>
    request<Metrics>(factoryPath(factory, `/api/metrics${refresh ? "?refresh=1" : ""}`)),
  state: (factory: string, refresh = false) =>
    request<State>(factoryPath(factory, `/api/state${refresh ? "?refresh=1" : ""}`)),
  history: (factory: string, card: string) =>
    request<History>(factoryPath(factory, `/api/cards/${encodeURIComponent(card)}/history`)),
  job: (id: string) => request<Job>(`/api/jobs/${encodeURIComponent(id)}`),
  /** Starts an action (up, down, run) and returns the job's id. */
  act: (factory: string, path: string, body: object = {}) => post<{ id: string }>(factory, path, body),
  /** Answers a Needs You as the user's comment and resumes the card. */
  answer: (factory: string, ref: string, text: string) =>
    post<{ id: string }>(factory, `/api/cards/${card(ref)}/answer`, { text }),
  /** Approves the gate a card waits at, or asks for changes. */
  gate: (factory: string, ref: string, answer: "approved" | "changes", text = "") =>
    post<{ id: string }>(factory, `/api/cards/${card(ref)}/gate`, { answer, text }),
  newCard: (factory: string, card: NewCard) =>
    post<{ card: string; url: string; id?: string; error?: string }>(factory, "/api/issues", card),
};
