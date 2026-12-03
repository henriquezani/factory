import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import App from "./App";
import { fakeAPI, type Post } from "./test/fake";

let posts: Post[];

/** Renders the page at a path. */
function open(path: string) {
  history.replaceState(null, "", path);
  return render(<App />);
}

beforeEach(() => {
  posts = [];
  document.head.innerHTML = '<meta name="factory-token" content="tok-1">';
  fakeAPI(posts);
});

afterEach(() => vi.unstubAllGlobals());

test("the overview shows each factory and what waits for the user", async () => {
  open("/");
  expect(await screen.findByText("custo dos últimos 7 dias: US$ 12.50")).toBeInTheDocument();
  expect(screen.getByText("1/2")).toBeInTheDocument();
  expect(screen.getByText(/every slot of loja is taken/)).toBeInTheDocument();
  expect(screen.getByText(/port clash/)).toBeInTheDocument();
  expect(screen.getByText("definição inválida")).toBeInTheDocument();
  // The inbox count in the header.
  expect(within(screen.getByRole("link", { name: /Precisa de você/ })).getByText("4")).toBeInTheDocument();
});

test("the old /?factory= address opens the factory's page", async () => {
  open("/?factory=loja");
  expect(await screen.findByText("Carrinho")).toBeInTheDocument();
  expect(location.pathname).toBe("/f/loja");
});

test("links move between the pages without reloading", async () => {
  const user = userEvent.setup();
  open("/");
  await user.click(await screen.findByRole("link", { name: "loja" }));
  expect(await screen.findByText("Carrinho")).toBeInTheDocument();
  await user.click(screen.getByRole("link", { name: "Esteira" }));
  expect(await screen.findByRole("img", { name: "esteira" })).toBeInTheDocument();
  expect(location.pathname).toBe("/f/loja/esteira");
  history.back();
  expect(await screen.findByText("Carrinho")).toBeInTheDocument();
});

test("the inbox approves a gate with the token and resumes the card", async () => {
  const user = userEvent.setup();
  open("/inbox");
  expect(await screen.findByText("Gates a aprovar")).toBeInTheDocument();
  expect(screen.getByText(/A especificação está boa\?/)).toBeInTheDocument();
  const changes = screen.getByRole("button", { name: "Pedir mudança" });
  expect(changes).toBeDisabled();
  await user.click(screen.getByRole("button", { name: "Aprovar" }));
  expect(await screen.findByText("Aprovado; o card seguiu.")).toBeInTheDocument();
  await user.type(screen.getByLabelText("o que mudar em loja-5"), "Falta o caso de erro.");
  await user.click(changes);
  expect(posts).toEqual([
    { path: "/api/cards/loja-5/gate?factory=loja", body: { answer: "approved", text: "" }, token: "tok-1" },
    { path: "/api/cards/loja-5/gate?factory=loja", body: { answer: "changes", text: "Falta o caso de erro." }, token: "tok-1" },
  ]);
});

test("the inbox answers a Needs You, or resumes one answered on the issue", async () => {
  const user = userEvent.setup();
  open("/inbox");
  const answer = await screen.findByLabelText("resposta para loja-9");
  const box = answer.closest("div")!.parentElement!;
  const send = within(box).getByRole("button", { name: "Responder e retomar" });
  expect(send).toBeDisabled();
  await user.type(answer, "Correios.");
  await user.click(send);
  expect(await screen.findByText("Respondido; o card retomou.")).toBeInTheDocument();

  expect(screen.getByText("Você já respondeu na issue: falta retomar.")).toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Retomar" }));
  expect(posts).toEqual([
    { path: "/api/cards/loja-9/answer?factory=loja", body: { text: "Correios." }, token: "tok-1" },
    { path: "/api/cards/loja-11/answer?factory=loja", body: { text: "" }, token: "tok-1" },
  ]);
  expect(screen.getByRole("link", { name: "o/loja/pull/30" })).toHaveAttribute("href", "https://github.com/o/loja/pull/30");
});

test("the pipeline is drawn with its stages, ends, ways and gates", async () => {
  open("/f/loja/esteira");
  const svg = await screen.findByRole("img", { name: "esteira" });
  for (const text of ["Entrada", "spec", "implementation", "review", "Approved", "Needs You", "review:rejected ×3", "needs-you (decisão)"]) {
    expect(within(svg).getAllByText(text).length).toBeGreaterThan(0);
  }
  expect(screen.getByText(/gate spec/, { selector: "strong" })).toBeInTheDocument();
  // The cards of the state in their columns: one in progress, one in Needs You.
  await waitFor(() => expect(within(svg).getAllByText("1")).toHaveLength(2));
});

test("the metrics show autonomy, cycle and cost", async () => {
  open("/f/loja/metricas");
  expect(await screen.findByText("50%")).toBeInTheDocument();
  expect(screen.getByText("1 de 2 sem Needs You de erro ou decisão")).toBeInTheDocument();
  expect(screen.getByText("3h 30min")).toBeInTheDocument();
  expect(screen.getAllByText("6h 0min")).toHaveLength(3);
  expect(screen.getByText("US$ 3.50")).toBeInTheDocument();
});

test("the definition shows the check, the agents and the files", async () => {
  const user = userEvent.setup();
  open("/f/loja/definicao");
  expect(await screen.findByText(/A definição é válida/)).toBeInTheDocument();
  expect(screen.getByText("agents/revisor.md", { selector: "span" })).toBeInTheDocument();
  expect(screen.getByText("name: loja")).toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "agents/revisor.md" }));
  expect(screen.getByText(/Revise\./)).toBeInTheDocument();
});

test("an invalid factory still shows its definition's error", async () => {
  open("/f/quebrada");
  expect(await screen.findByText(/A definição de quebrada não carrega/)).toBeInTheDocument();
});

test("a new card is opened, and started when asked", async () => {
  const user = userEvent.setup();
  open("/f/loja/novo");
  const submit = await screen.findByRole("button", { name: "Abrir card" });
  expect(submit).toBeDisabled();
  await user.type(screen.getByLabelText("Título"), "Exportar G-code");
  await user.type(screen.getByLabelText("Descrição"), "Corpo");
  await user.selectOptions(screen.getByLabelText("Repositório"), "api");
  await user.type(screen.getByLabelText(/Rótulos/), "factory:go, extra");
  await user.click(screen.getByLabelText(/Começar agora/));
  await user.click(submit);
  expect(await screen.findByText(/loja-99 aberto e rodando/)).toBeInTheDocument();
  expect(posts).toEqual([
    {
      path: "/api/issues?factory=loja",
      body: { title: "Exportar G-code", body: "Corpo", repo: "api", column: "todo", parent: "", labels: ["factory:go", "extra"], run: true },
      token: "tok-1",
    },
  ]);
});

test("the sidebar opens the current factory's pages, and hides", async () => {
  const user = userEvent.setup();
  localStorage.clear();
  open("/f/loja/metricas");
  expect(await screen.findByRole("link", { name: "Métricas", current: "page" })).toBeInTheDocument();
  expect(screen.getAllByRole("link", { name: "Esteira" })).toHaveLength(1);
  await user.click(screen.getByRole("button", { name: "fechar loja" }));
  expect(screen.queryByRole("link", { name: "Esteira" })).not.toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "abrir quebrada" }));
  expect(screen.getAllByRole("link", { name: "Esteira" })).toHaveLength(1);
  await user.click(screen.getByRole("button", { name: "esconder a barra lateral" }));
  expect(screen.queryByRole("link", { name: "Visão geral" })).not.toBeInTheDocument();
  expect(localStorage.getItem("factory-sidebar")).toBe("closed");
  await user.click(screen.getByRole("button", { name: "mostrar a barra lateral" }));
  expect(screen.getByRole("link", { name: "Visão geral" })).toBeInTheDocument();
});
