import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import App from "../App";
import { fakeAPI, type Post } from "../test/fake";

let posts: Post[];

beforeEach(() => {
  posts = [];
  document.head.innerHTML = '<meta name="factory-token" content="tok-1">';
  history.replaceState(null, "", "/f/loja");
  fakeAPI(posts);
});

afterEach(() => vi.unstubAllGlobals());

test("shows the factory's sandboxes, cards and runs", async () => {
  render(<App />);
  expect(await screen.findByText("Carrinho")).toBeInTheDocument();
  expect(screen.getByText("livre")).toBeInTheDocument();
  expect(screen.getByRole("link", { name: "http://localhost:8002" })).toHaveAttribute("href", "http://localhost:8002");
  expect(screen.getByText(/2 commits à frente/)).toBeInTheDocument();
  expect(screen.getByText("mudanças não commitadas")).toBeInTheDocument();
  expect(screen.getByText("1 rejeição")).toBeInTheDocument();
  expect(screen.getByText("implementation · desenvolvedor")).toBeInTheDocument();
  expect(screen.getByText("Qual transportadora?")).toBeInTheDocument();
  expect(screen.getByText("esperando a sua resposta")).toBeInTheDocument();
});

test("a card waiting for an answer is answered in the inbox", async () => {
  render(<App />);
  const row = (await screen.findByText("Frete")).closest("tr")!;
  expect(within(row).getByRole("button", { name: "Retomar" })).toBeDisabled();
  expect(within(row).getByRole("link", { name: "responder" })).toHaveAttribute("href", "/inbox");
});

test("runs, dry-runs and brings up cards with the token, and shows the action's output", async () => {
  const user = userEvent.setup();
  render(<App />);
  const row = (await screen.findByText("Carrinho")).closest("tr")!;
  await user.click(within(row).getByRole("button", { name: "Rodar" }));
  await user.click(within(row).getByRole("button", { name: "Dry-run" }));
  await user.type(screen.getByLabelText("card a subir"), "loja-12");
  await user.click(screen.getByLabelText("--seed"));
  await user.click(screen.getByRole("button", { name: "Subir" }));
  expect(posts).toEqual([
    { path: "/api/cards/loja-7/run?factory=loja", body: {}, token: "tok-1" },
    { path: "/api/cards/loja-7/run?factory=loja", body: { dryRun: true }, token: "tok-1" },
    { path: "/api/sandboxes/loja-12/up?factory=loja", body: { options: ["seed"] }, token: "tok-1" },
  ]);
  expect(await screen.findByText("subindo…")).toBeInTheDocument();
});

test("asks before taking a sandbox down", async () => {
  const user = userEvent.setup();
  const confirm = vi.fn(() => false);
  vi.stubGlobal("confirm", confirm);
  render(<App />);
  await user.click(await screen.findByRole("button", { name: /Derrubar/ }));
  expect(confirm).toHaveBeenCalledWith("Derrubar o sandbox de loja-7? A branch fica.");
  expect(posts).toEqual([]);
  confirm.mockReturnValue(true);
  await user.click(screen.getByRole("button", { name: /Derrubar/ }));
  expect(posts).toEqual([{ path: "/api/sandboxes/loja-7/down?factory=loja", body: {}, token: "tok-1" }]);
});

test("shows a refused action's error", async () => {
  const user = userEvent.setup();
  const alert = vi.fn();
  vi.stubGlobal("alert", alert);
  render(<App />);
  const other = await screen.findByLabelText("outro card");
  await user.type(other, "loja-busy");
  await user.click(within(other.parentElement!).getByRole("button", { name: "Rodar" }));
  await waitFor(() => expect(alert).toHaveBeenCalledWith("loja-busy already has an action running"));
});

test("shows a card's history with the totals", async () => {
  const user = userEvent.setup();
  render(<App />);
  const row = (await screen.findByText("Carrinho")).closest("tr")!;
  await user.click(within(row).getByRole("link", { name: "loja-7" }));
  expect(await screen.findByText("Histórico de loja-7")).toBeInTheDocument();
  expect(screen.getByText("1min 30s")).toBeInTheDocument();
  expect(screen.getByText("US$ 1.75")).toBeInTheDocument();
  expect(screen.getByText("/l/2.json")).toBeInTheDocument();
});
