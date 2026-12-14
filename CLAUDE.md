# O que é

O motor da fábrica de software: o CLI `factory` (Go), os agentes padrão (`agents/`, embutidos no binário) e o plugin do Claude Code com as skills `/factory:run`, `/factory:new` e `/factory:setup` (`skills/`). Ele leva um card de um board até um PR pronto para o merge. O `README.md` explica o uso e cada chave do `factory.yaml` (o binário o embute, em `factory docs`), e o plano da v1 está em `docs/v1/PLAN.md`.

- **Declarativa:** cada fábrica é uma definição, um diretório (`.factory/` no repositório do produto) com `factory.yaml` e, se quiser, `agents/<nome>.md`. `testdata/shop` é o exemplo completo que os testes usam: a fábrica de uma loja em Laravel e de um agente em Go. A fábrica deste próprio repositório fica em `.factory/` (board: project 2 de henriquezani), e só muda quando o card é sobre ela. O código Go e os agentes padrão não citam projeto nenhum. Comportamento novo que dependa do projeto entra como chave nova do `factory.yaml`, documentada no README.
- **Estado só no GitHub:** a etapa de um card sai dos comentários marcados (`<!-- factory:<marker> -->`). O que é local é configuração ou cache: o registro de fábricas (`~/.config/factory/factories.yaml`), as definições clonadas (`~/.cache/factory/definitions`), as vagas do sandbox (`<sandbox.dir>/slots`), as rodadas vivas (`<sandbox.dir>/runs`), a saída das ações do painel e do watch e a fila do watch (`<sandbox.dir>/dashboard`, `<sandbox.dir>/watch`) e os logs.

# Estrutura

```
factory.go            pacote raiz: agentes e esteira padrão embutidos, sobrescrita pela definição, o plugin de cada sessão e as edições do frontmatter (model, tools)
cmd/factory/          main: escolha da fábrica e os subcomandos run, board, sandbox, check, factories, init, schema, docs, dashboard, watch, issue e pr
internal/config/      factory.yaml: tipos, padrões, validação, a esteira (pipeline.go: extends, start, limites, gates, hash), portas, JSON Schema, cards e placeholders {…}
internal/registry/    o registro de fábricas e as definições vindas de repositórios git
internal/gitcache/    clones de repositórios em cache e a árvore de um commit (registro e skills externas)
internal/skills/      as skills de cada agente: skills/, agent-skills/<agente>/ e skills/refs.yaml
internal/board/       gh api graphql: colunas, itens do board, comentários marcados e selos
internal/sandbox/     worktree, vagas, portas, .env, os passos do factory.yaml (com timeout), Prepare (só os worktrees), o limite da máquina, o Info de cada vaga e as verificações (checks.go)
internal/runs/        as rodadas vivas em <sandbox.dir>/runs, para o painel
internal/launch/      comandos da fábrica em sessão própria (Setsid), para o painel e o watch
internal/watch/       factory watch: as automações pelo estado de cada card, com fila e limite de custo
internal/dashboard/   o painel: rotas, estado de cada fábrica, visão geral e inbox, respostas a gates e Needs You, novo card, esteira em grafo, definição, métricas, SSE, token e a página embutida (page.go)
internal/dashboard/web/  a página: React + TypeScript + Tailwind com Vite, construída em web/dist/ (fora do git)
internal/pipeline/    decide.go (onde o card retoma), run.go (a esteira e a interface Executor), claude.go (prompt e claude -p), codex.go (codex exec), publish.go (push e PR)
agents/               analista, desenvolvedor, revisor e testador (padrões, embutidos)
blueprints/           a esteira padrão (default.yaml), embutida, que uma fábrica estende
skills/               as skills do plugin: run, new (escreve e abre um card) e setup (escreve uma definição)
```

# Ambiente

Go roda no host (`go` do mise), e o Node da máquina constrói a página do painel. `make test lint build`; `make install` instala o binário em `~/.local/bin`. Os alvos do `make` rodam o `npm ci` e o build (ou o Vitest) de `internal/dashboard/web` antes do Go.

# Testes

Todo comportamento novo tem teste. O pacote `pipeline` testa a esteira com board, sandbox e agente falsos. O `sandbox` e o `registry` usam repositórios git temporários; os passos do sandbox só escrevem arquivos. O `dashboard` testa as rotas com `httptest` e board, sandboxes e lançador falsos, e a página tem os testes dela no Vitest com Testing Library e `fetch` falso. Nenhum teste chama o GitHub nem o Claude.

# Commits

Os cards do motor são as issues deste repositório, no board da fábrica dele. A branch é `issue-<n>`, os commits são em inglês, no imperativo, e citam `#<n>`, e o PR vai para o `master` com `Closes #<n>`. Quem faz o merge é o usuário.
