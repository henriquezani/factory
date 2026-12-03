# Plano: fábrica v1

> Status: **implementada**. Este documento registra as decisões e a arquitetura da v1; o uso e cada chave do `factory.yaml` estão no [README](../../README.md).

A v1 faz do `factory` uma ferramenta para várias fábricas declaradas como código. Cada fábrica tem a sua definição (`factory.yaml`, agentes, skills e uma esteira que se customiza a partir de um padrão). Ela conversa com o GitHub nos dois sentidos: cria issues e PRs e reage a eles. Um painel local mostra todas as fábricas e o que espera pelo usuário.

A referência é o [Warp Factories](https://docs.warp.dev/factories/). A seção 2 diz o que copiamos dele e o que deixamos de fora.

---

## 1. O objetivo em uma frase

Declarar uma fábrica nova é escrever um diretório de arquivos. Ela começa com a esteira padrão e muda só o que precisa. O usuário acompanha e decide tudo num painel, sem decorar comandos.

## 2. O que aprendemos com o Warp Factories

O que foi lido: a documentação de `docs/factories/` em [warpdotdev/docs](https://github.com/warpdotdev/docs), os exemplos de [warp-factory-examples](https://github.com/warpdotdev/warp-factory-examples) (o principal é `warp-default-agents`, com os prompts dos agentes padrão), a arquitetura de [oz-for-oss](https://github.com/warpdotdev/oz-for-oss) (o orquestrador aberto ligado a webhooks do GitHub) e o cliente [warpdotdev/warp](https://github.com/warpdotdev/warp). O orquestrador deles é fechado; a documentação descreve o comportamento e o formato dos arquivos.

### O modelo deles

| Conceito Warp | O que é | Equivalente nosso |
| --- | --- | --- |
| **Factory definition** | Árvore de arquivos com raiz em `factory.yaml`: agentes, skills, automações, runners, scorers, benchmarks e webhooks. Fica num repositório e muda por PR, com um check que valida a definição. | O diretório `.factory/` com `factory.yaml`. |
| **Blueprint** | Etapas com `worker`, `inputs`, `prompt`, `outputs`, `gates` e `to`. O `to` pode ser uma condição em prosa que um LLM avalia. Uma execução segue com o blueprint com que começou. | `pipeline.stages` com `next` (RESULT → etapa). |
| **Worker** | Agente com papel, modelo, harness, runner, segredos e MCP. A etapa diz o que fazer agora; o worker traz o que vale em todas as etapas. | Os agentes (`analyst`, `developer`, `reviewer`, `tester` e os da definição). |
| **Foreman** | Agente LLM que conduz o blueprint e é o único que fala com o usuário. | O `Runner` em Go, determinístico. |
| **Gate** | Pergunta a uma pessoa dentro de uma etapa. "Mudanças pedidas" faz a etapa voltar. | `gates` por etapa. |
| **Automation** | Gatilho por evento (GitHub, Slack, Linear, cron, webhook) com filtros e um destino. | `automations` e `factory watch`. |
| **Skills** | Compartilhadas, por agente, ou referências a outro repositório presas a um SHA. | `skills/`, `agent-skills/<agente>/` e `skills/refs.yaml`. |
| **Rótulo `factory:<alias>`** | Marca toda issue e todo PR que passa pela fábrica. | O mesmo rótulo. |
| **Painel** | "Waiting on you", execuções, blueprint, workers, automações, definição e métricas (autonomia, tempo de ciclo, custo por PR). | `factory dashboard`. |
| **Scorers, benchmarks, self-improvement** | Um LLM avalia as execuções contra uma rubrica; benchmarks comparam configurações; falhas recorrentes viram PRs na definição. | Fica para depois. |

### O que levamos para a v1

1. **A definição como diretório versionado**, validado de forma estrita antes de valer.
2. **Um blueprint padrão que se sobrescreve por partes**, em vez de cada fábrica repetir a esteira inteira.
3. **Gates declarados**, separados do Needs You de erro.
4. **Skills compartilhadas, por agente e externas presas a SHA.**
5. **O rótulo `factory:<nome>`** em issues e PRs, e **automações** a partir do estado do GitHub.
6. **O painel com a caixa "Precisa de você"** de todas as fábricas e as métricas de autonomia, tempo de ciclo e custo por card.
7. **A separação entre etapa e agente:** a mesma etapa pode usar outro agente e o mesmo agente pode servir duas etapas.

### O que fica diferente, de propósito

- **Sem foreman LLM.** Quem conduz é o `Runner` em Go. As transições saem do `RESULT:` de cada agente e de condições sobre dados da issue (rótulos e repositório), nunca de prosa interpretada por um LLM. A esteira fica reproduzível, testável sem rede e mais barata. Uma decisão que precise de julgamento vira uma etapa com um agente que devolve um `RESULT`.
- **Roda na máquina do usuário**, sem runners na nuvem: o sandbox usa o Docker local e alcança a rede local (dispositivos, serviços de desenvolvimento).
- **Estado só no GitHub.** As automações reconciliam o estado atual (*level-triggered*) em vez de consumir uma fila de eventos, então não há cursor nem banco local.
- **Só o harness Claude Code.** O modelo muda por agente; o harness não.

### O que fica para depois da v1

Scorers, benchmarks, self-improvement, outros harnesses (Codex, Pi), Slack, Linear e Jira, roteadores de modelo, política de rede e um chat com a fábrica. O motor hospedado com workers remotos, o container por card e os webhooks de entrada também ficam para depois, mas a v1 já se prepara para eles (seção 5). A v1 guarda os dados que o scorer e as métricas vão precisar (custo, tokens, tempo e resultado por etapa).

## 3. Decisões

1. **O motor é separado da definição.** Este repositório tem só o motor: o CLI, os agentes e o blueprint padrão (embutidos no binário) e as skills do plugin. Cada fábrica é um diretório com `factory.yaml` (seção 6), e nem o código Go nem os agentes padrão citam projeto algum.
2. **Um `factory.yaml` por fábrica, não por repositório.** Uma fábrica agrupa os repositórios que são entregues juntos (por exemplo, uma aplicação web e o agente que roda nas máquinas dos clientes). Produtos diferentes ficam em fábricas diferentes.
3. **A definição fica no repositório do produto** (`.factory/`), versionada junto dele e alterada por PR como qualquer código. A definição lista os repositórios da fábrica como iguais; os outros não têm definição própria. O motor não depende dessa escolha: ele só precisa do caminho, ou do repositório, no registro.
4. **Várias fábricas por máquina.** O registro (seção 4) lista as definições; é configuração, não estado. As vagas e as portas são de cada fábrica, e o `factory check` recusa portas que se sobrepõem entre fábricas.
5. **Esteira padrão embutida.** Uma fábrica sem `pipeline` usa o blueprint `default` (análise → implementação → revisão → testes → aprovado). Com `pipeline.extends: default`, ela muda só o que declara.
6. **Transições determinísticas** (seção 2).
7. **Automações são opcionais e vêm desligadas.** O disparo manual continua sendo o padrão.
8. **O merge é do usuário.** A fábrica nunca faz merge nem push na base.
9. **O painel é uma página local** servida pelo CLI, por padrão em `127.0.0.1`, em React + TypeScript + Tailwind embutido no binário (seção 11). As ações chamam o próprio binário como subprocesso desacoplado.
10. **A v1 roda na máquina do usuário, mas nada impede hospedar depois.** Três escolhas baratas da seção 5 deixam essa porta aberta.

## 4. Como o motor e as fábricas se conectam

A conexão vai nos dois sentidos, e nenhum depende de rede nem de servidor.

### O motor acha as fábricas pelo registro

O `factory` é instalado uma vez (`make install`). Cada fábrica é cadastrada com um comando, que só escreve um arquivo local:

```sh
factory factories add ~/work/shop/.factory
factory factories add github.com/acme/billing --ref main
```

```yaml
# ~/.config/factory/factories.yaml
factories:
  - name: shop                          # vem do campo name do factory.yaml
    path: ~/work/shop/.factory
  - name: billing
    source: github.com/acme/billing     # um repositório git (seção 5)
    path: .factory
    ref: main
```

- Uma entrada tem `path` (uma pasta local) ou `source` + `path` + `ref` (um repositório git que o motor clona e relê quando o `ref` avança).
- Cada comando descobre a fábrica por `-c`, `-f <nome>`, `$FACTORY_CONFIG`, o `.factory/factory.yaml` achado subindo as pastas (como o git acha o `.git`) ou a única registrada. `factory dashboard` e `factory watch` atendem todas.

### A fábrica usa o que vem do motor pelo nome

A definição não copia nada do motor, só cita pelo nome o que ele traz embutido:

```yaml
schemaVersion: v1
name: shop
repos:
  - { key: shop, github: acme/shop, … }
  - { key: agent, github: acme/agent, … }
pipeline:
  extends: default          # a esteira padrão, que vem dentro do binário
  stages:
    - name: spec
      instructions: |       # acrescenta só o que é do projeto
        Planos ficam em docs/<área>/PLAN.md …
```

- **Esteira:** `extends: default` busca a esteira padrão dentro do binário (seção 7).
- **Agentes:** `agent: analyst` usa o analista padrão; `.factory/agents/analyst.md` o substitui.
- **Versão:** `schemaVersion` diz para qual formato a definição foi escrita. Um motor que não entende aquela versão recusa a definição com uma mensagem clara.

### Juntando tudo

```
factory (motor)  ──instala──►  ~/.local/bin/factory  (traz os padrões embutidos)
                                      │ lê
                                      ▼
                     ~/.config/factory/factories.yaml  (só os caminhos)
                                      │
                 ┌────────────────────┴────────────────────┐
                 ▼                                         ▼
        shop/.factory/                             billing/.factory/
        factory.yaml → extends: default            factory.yaml → extends: default
```

Atualizar o motor (`git pull && make install`) melhora a esteira e os agentes padrão de todas as fábricas de uma vez. Mudar uma fábrica é editar só a pasta `.factory/` dela.

## 5. Hospedar o motor

A v1 roda na máquina do usuário. Esta seção diz o que muda num servidor e o que a v1 já faz para não precisar ser reescrita.

| Peça | Na máquina do usuário (v1) | Num servidor |
| --- | --- | --- |
| **Onde a definição está** | Um caminho local ou um repositório git no registro | Um repositório git, relido depois de cada merge. |
| **Login no GitHub** | O `gh` logado do usuário | Um token ou uma GitHub App própria, com permissão só aos repositórios escolhidos. |
| **Login no Claude** | O `claude` logado do usuário | Uma chave de API guardada como segredo. |
| **Sandbox** | O Docker da máquina | Docker no servidor, com CPU e memória para as vagas. |
| **Gatilhos** | O `factory watch` consulta o GitHub a cada intervalo | O mesmo `watch`, ou webhooks do GitHub com uma URL pública. |
| **Painel** | Só em `127.0.0.1`, sem login | Login (OAuth do GitHub) e HTTPS, ou atrás de uma VPN. |
| **Logs e histórico** | Arquivos em `<sandbox.dir>` | Os mesmos arquivos, no disco do servidor. |

**Controle hospedado e worker local.** Quando o trabalho precisa da rede local (um dispositivo físico, um serviço que só existe ali), o Warp separa **o controle hospedado** (painel, automações, definições) de **workers instalados onde o trabalho roda**, que abrem a conexão para o servidor. O mesmo serve aqui: o servidor decide "rode a etapa X do card 44", e o worker na máquina do usuário sobe o sandbox e roda o agente. Um produto sem nada local pode rodar tudo no servidor.

O que a v1 já faz para isso:

1. **Definição por repositório git.** O registro aceita `source` + `path` + `ref`. O motor mantém o clone em `~/.cache/factory/definitions/`, só troca para um commit novo se a definição dele passar no `factory check`, e guarda a anterior por sete dias, porque as rodadas em andamento ainda apontam para ela.
2. **Painel com endereço configurável.** `dashboard.listen` (padrão `127.0.0.1:7400`); um `listen` fora do loopback é recusado enquanto não houver login.
3. **Quem decide separado de quem executa.** O `Runner` decide a etapa e chama o executor por uma interface (`Executor`). A v1 só tem o executor local; um worker remoto é mais uma implementação dela.

Ficam para a v2: o worker remoto (protocolo, fila e reconexão), o container por card (seção 8), os webhooks de entrada, o login no painel e a GitHub App.

## 6. A definição

```text
.factory/
  factory.yaml              # board, repositórios, sandbox, pipeline, automações, publish
  agents/
    analyst.md              # substitui o agente padrão de mesmo nome
    security-reviewer.md    # agente novo
  skills/
    repository-conventions/SKILL.md     # para todos os agentes
    refs.yaml                           # skills de outros repositórios, presas a SHA
  agent-skills/
    developer/laravel-tests/SKILL.md    # só para o desenvolvedor
```

- **Agentes:** os padrões (`analyst`, `developer`, `reviewer`, `tester`) vêm embutidos. Um arquivo de mesmo nome na definição substitui o padrão. O formato é o de subagente do Claude Code, e `agents.<nome>.model` no `factory.yaml` muda o modelo sem copiar o arquivo.
- **Skills externas** (`skills/refs.yaml`), sempre presas a um SHA de 40 caracteres e baixadas uma vez para o cache:

  ```yaml
  - source: github.com/warpdotdev/common-skills@<sha>
    include: [write-product-spec, check-impl-against-spec]
    agents: [analyst, reviewer]   # opcional: sem isso, vale para todos
  ```

- **Como uma sessão recebe tudo isso:** para cada etapa, o `factory` monta um plugin temporário com o agente da etapa e as skills permitidas a ele, e o passa em `--plugin-dir`. Cada agente só enxerga as suas skills.
- **Validação estrita** (`factory check`): chave desconhecida é erro. O check confere que todo agente, coluna e skill citados existem, que todo destino de transição existe, que toda etapa é alcançável e chega a `approved`, que toda referência externa está presa a um SHA e que as portas não colidem com as de outras fábricas.
- **`factory schema`** imprime o JSON Schema do `factory.yaml`; **`factory docs`** imprime o README; **`factory init`** escreve uma definição mínima para o repositório atual.

## 7. A esteira customizável

O blueprint `default` fica em [`blueprints/default.yaml`](../../blueprints/default.yaml), embutido no binário: spec (analista) → implementation (desenvolvedor) → review (revisor) → test (testador) → approved, com as rejeições voltando para a implementação, no máximo três vezes em cada caminho.

Uma fábrica muda só o que quer. As etapas se juntam pelo `name`:

```yaml
pipeline:
  extends: default
  context: |
    O que todo agente precisa saber do projeto.
  start:                      # a primeira regra que casar vale
    - when: { labels: ["tipo: docs"] }
      to: implementation
    - to: spec
  stages:
    - name: spec
      gates:
        plan-review:          # pausa depois da etapa, até o usuário responder
          ask: Aprove a especificação ou diga o que mudar.
    - name: security          # nome novo: etapa nova
      agent: security-reviewer
      column: code-review
      next:
        "security:approved": test
        "security:rejected": { to: implementation, limit: 2 }
    - name: review
      next:
        "review:approved": security
    - name: test
      next:
        "test:approved hardware": "needs-you:teste"
```

- **Junção:** uma chave declarada substitui a da esteira padrão. Numa etapa de mesmo nome, `next` e `gates` se juntam por chave, `null` remove um resultado, um gate sem `ask` remove o gate e `remove: true` remove a etapa. O `factory check` valida o grafo depois da junção, e `factory pipeline show` imprime a esteira resultante.
- **Condições** (`when`) só olham dados da issue: `labels`, `notLabels` e `repo`. Não existe condição em prosa. Um card que nenhuma regra aceita vai para Needs You.
- **Limite por caminho:** `limit` conta as passagens por aquele resultado desde a última saída de Needs You. Um `*:rejected` sem `limit` usa o `maxRejections`.
- **Gate:** quando a etapa termina, a fábrica comenta a pergunta (`<!-- factory:gate:<nome> -->`), move o card para Needs You com o motivo `aprovação` e avisa. O usuário responde com `/aprovar` ou `/mudar <texto>` na issue, ou com os botões do painel (marcadores `gate:<nome>:approved|changes`).
- **Uma rodada usa a esteira com que começou:** a primeira rodada comenta o hash da forma da esteira. Se a forma mudou, o `factory run` para e só segue com `--accept-new-pipeline`.
- **`outputs`** (opcional, em prosa) entra no prompt como o que o comentário da etapa precisa conter.

## 8. O sandbox

O sandbox é o ambiente isolado de um card, e o motor não sabe nada do projeto: ele só executa a seção `sandbox:` do `factory.yaml`. O `factory sandbox up` reserva uma vaga com trava, calcula as portas da vaga (`porta + vaga × portStep`) e confere que estão livres, cria um `git worktree` na branch do card, monta o `.env` a partir do checkout principal, gera os `files`, copia os `copy` e roda os passos `up`.

O sandbox vive o card inteiro: atravessa as etapas, fica de pé em Needs You e só sai no `down`. Um repositório fora de `sandbox.repo` ganha só o worktree. Uma CLI que roda no host não declara vagas nem passos; uma aplicação com banco declara portas, `.env` e um compose.

**Por que não um ambiente novo a cada etapa, como o Warp:** subir o compose, instalar dependências e recriar o banco a cada etapa custaria minutos a cada vez, e um card parado em Needs You não teria mais o app de pé para conferir. Trazemos as ideias, não o modelo:

1. **Ambiente por etapa:** `sandbox: worktree` (só o worktree) ou `full` (o padrão, com os passos `up`). A vaga só é reservada na primeira etapa `full`, então um card que para na análise não ocupa vaga.
2. **Timeout da preparação:** `sandbox.upTimeout` (30 min) limita os passos `up` e `start`; um passo que estoura manda o card para Needs You com o motivo `erro`.
3. **Sandbox mantido na falha:** `sandbox.keepOnFailure: true` (o padrão), e o painel oferece derrubar.
4. **Limite da máquina:** `maxSandboxes`, no registro, limita os sandboxes `full` de todas as fábricas juntas; quem passa do limite espera.
5. **Verificações declaradas:** `sandbox.checks` lista os comandos (lint, tipos, suíte) que o motor roda antes da etapa de testes. Todos rodam, mesmo depois de uma falha, e o testador recebe a tabela com a saída das que falharam: ele só analisa as falhas e confere os casos de teste.

**Para a v2:** quando o motor for hospedado, um container por card passa a valer a pena; acaba com a disputa de portas e com o `copy` do checkout principal.

## 9. GitHub

| O quê | Como |
| --- | --- |
| **Criar issues** | `factory issue new [--repo] [--parent <card>] [--label …] [--column] [--dry-run]`, com o corpo no stdin: põe o rótulo `factory:<nome>`, adiciona ao project na coluna e, com `--parent`, faz uma sub-issue. O painel e o `/factory:new` usam o mesmo código. |
| **Rótulo da fábrica** | `factory:<nome>` em todo card e PR que a fábrica toca, criado pelo `board setup`. |
| **PR mais cedo** | `publish.open: approved` (o padrão) ou o nome de uma etapa, que abre o PR em rascunho depois dela; `publish.labels` e `publish.reviewers` pedem a revisão. |
| **Revisão no PR** | Com `postOnPR: true`, o veredito do revisor também vai para o PR. O comentário marcado na issue continua sendo o estado. |
| **Merge → Done** | Quando os PRs de um card aprovado são mergeados, a fábrica move o card para Done e derruba o sandbox. |
| **Pedido de mudança → volta** | Uma review "changes requested", ou um comentário ou review que começa com `/mudar`, no PR de um card aprovado leva o card de volta à implementação. Como o GitHub não deixa o autor pedir mudanças no próprio PR, o `/mudar` vale também. |

## 10. Automações

```yaml
automations:
  - name: comecar
    when: { label: "factory:go", column: todo }
    do: run
  - name: merge
    when: { pullRequest: merged }
    do: done
  - name: mudancas
    when: { pullRequest: changes }
    do: run
```

- **`factory watch`** reconcilia a cada `watch.interval`: lê o board e os PRs e calcula, só a partir do estado atual, o que cada automação manda fazer. Rodar o `watch` duas vezes não faz nada duas vezes, e não há cursor de eventos.
- **Fila:** quando as vagas da fábrica ou o `maxSandboxes` estão cheios, o card espera; a fila fica em `<sandbox.dir>/watch/queue.json` para o painel. Um card nunca roda duas vezes ao mesmo tempo: `<sandbox.dir>/runs/<branch>.json` é a trava.
- **Custo:** `watch.maxCostPerDay` para de iniciar rodadas quando o custo do dia passa do limite, e avisa.
- **Para rodar sempre:** `factory watch --install` gera uma unidade de usuário do systemd.
- **Sem cascata:** o `watch` só age sobre estado (coluna, rótulo posto pelo usuário, PR mergeado), nunca sobre "chegou um comentário", então o que a própria fábrica escreve não dispara nada.

## 11. O painel

### A stack da página

- **React + TypeScript + Tailwind**, com **Vite**, em `internal/dashboard/web/`. O servidor é Go com a biblioteca padrão, e as rotas ficam em `/api/*`.
- **Build:** o `make` roda `npm ci` e `npm run build` antes do Go, que embute `web/dist/` com `//go:embed`: o binário continua sendo um arquivo só e o painel abre sem internet. `dist/` fica fora do git; um `go build` sem o `make` embute uma página que pede `make build`.
- **Node é requisito para compilar o motor**, não para usá-lo.
- **Testes:** a API em Go com `httptest` e board, sandboxes e lançador falsos; a página no Vitest com Testing Library e `fetch` falso.
- **Sem biblioteca de componentes, de estado ou de gráficos:** a esteira é um SVG desenhado pelo React, e as métricas são números e barras em Tailwind.
- **Roteamento no navegador** (`/`, `/inbox`, `/f/<nome>/<página>`); o servidor devolve o `index.html` para qualquer caminho fora de `/api/`.

### O que a página mostra

Uma barra lateral leva às páginas: a visão geral, o inbox e, sob cada fábrica, as páginas dela.

- **Visão geral (`/`):** um cartão por fábrica com repositórios, vagas em uso, rodadas, fila, gates, Needs You, aprovados esperando merge, custo dos últimos 7 dias e os erros do `factory check`.
- **Precisa de você (`/inbox`)**, de todas as fábricas: gates com Aprovar e Pedir mudança; Needs You com um campo cuja resposta vira um comentário do usuário na issue e "Responder e retomar"; os PRs aprovados esperando merge.
- **Página da fábrica (`/f/<nome>`):**
  - **Agora:** sandboxes, cards na esteira, rodadas vivas, histórico de cada card e as ações (subir, derrubar, rodar, retomar, dry-run);
  - **Esteira:** o blueprint resolvido desenhado em SVG, com quantos cards há em cada coluna;
  - **Métricas:** autonomia (fatia dos cards aprovados sem Needs You de erro ou decisão), tempo de ciclo (do primeiro comentário ao aprovado, e do aprovado ao merge), custo por card, rejeições por card e tempo por etapa, só dos cards em que uma etapa rodou;
  - **Definição:** `factory.yaml`, agentes e skills em leitura, com a saída do check;
  - **Novo card:** um formulário que abre a issue e pode já começar a rodada.
- **Atualização:** Server-Sent Events; o servidor confere a cada 2 s o que mudou, com o board relido no máximo a cada 30 s.
- **Segurança:** escuta em `127.0.0.1:7400` por padrão e recusa um `Host` fora do loopback (contra DNS rebinding). Toda ação POST exige um token gerado na partida e embutido na página.

Para depois: logs ao vivo dos agentes e a contagem de tokens por etapa.

## 12. As skills do plugin

- **`/factory:run`** leva um card pela fábrica (`factory run`).
- **`/factory:new`** escreve um card a partir da conversa e do código que ele toca, mostra com `factory issue new --dry-run` e só abre com o OK do usuário.
- **`/factory:setup`** gera ou ajusta uma definição: lê o repositório, pergunta pelo board, pelos repositórios, pelo sandbox e pelos checks, e roda o `factory check` até passar. É o equivalente da skill `factory-setup` do Warp.

## 13. Etapas

Todas concluídas. Cada etapa atualizou o README com as chaves novas e tem testes sem rede.

| # | Etapa | O que entregou |
| --- | --- | --- |
| 0 | Plano | Este documento. |
| 1 | Definição em diretório e várias fábricas | `.factory/` com `schemaVersion`, o registro (local e por repositório git, só troca de commit se o check passar), a escolha da fábrica por `-c`, `-f`, ambiente, diretório ou registro, `factory init`, `factory schema` e o check de portas entre fábricas. |
| 2 | Painel básico | `factory dashboard`: sandboxes, cards, rodadas vivas, histórico e as ações, com as rodadas em `<sandbox.dir>/runs` e os processos em sessão própria. |
| 3 | Esteira customizável | `blueprints/default.yaml` embutido, `extends` com junção por nome, `start` condicional, limites por caminho, gates, `outputs`, o hash da esteira por card e `factory pipeline show`. |
| 4 | Sandbox por etapa e verificações | `sandbox: worktree|full`, a vaga só na primeira etapa `full`, `upTimeout`, `keepOnFailure`, `maxSandboxes` e `sandbox.checks` rodados pelo motor. |
| 5 | Skills | Skills compartilhadas, por agente e externas presas a SHA, montadas num plugin por sessão; `factory skills` lista o que cada agente recebe. |
| 6 | GitHub | `factory issue new`, o rótulo `factory:<nome>`, `publish.open|labels|reviewers|changes`, `postOnPR`, `factory pr review`, merge → Done e `/mudar` no PR → volta. |
| 7 | Automações | `automations`, `factory watch` (reconciliação, fila, trava, `maxCostPerDay`, `--install`). |
| 8 | Painel completo | A página em React + Tailwind: visão geral, inbox com respostas e gates, esteira desenhada, definição, novo card, métricas, SSE e token. |
| 9 | Skills do plugin e pilotos | `/factory:new`, `/factory:setup`, `issue new --dry-run`, `factory docs` e três cards reais de ponta a ponta. |

### O que os pilotos ensinaram

- **O analista para quando deve.** Cards que traziam uma decisão em aberto, ou que tocavam um repositório fora do alcance do card, pararam em Needs You logo depois da especificação, com opções e uma recomendação, em vez de inventar. Chegar até essa pergunta custou de US$ 1 a 1,50 e de 3 a 4 minutos.
- **Um card bem recortado vai sozinho até o PR.** Um card pequeno, de um repositório só, passou pelas quatro etapas sem o usuário: 11 minutos de ponta a ponta (7 de agentes) e US$ 3,72. Dividir um card grande em sub-issues pequenas (o `/factory:new` faz isso) é o que mais aumenta a autonomia.
- **Verificações que já falhavam na base não travam o card:** o testador confere se a falha está nas linhas do card e a registra como pré-existente.
- **Um card de um repositório que não é o `sandbox.repo` só tem o worktree do próprio repositório.** Quando ele também precisa mexer no repositório principal, vira dois cards, ou um card do repositório principal com a opção que traz o outro worktree.
- **Quem segura o caminho de uma definição não pode perdê-lo:** o registro guarda a definição trocada por sete dias, e o painel e o watch lançam uma fábrica registrada pelo nome.

## 14. Riscos

- **A fábrica muda a própria definição.** Com a definição dentro do repositório do produto, um card pode alterar `.factory/`. O revisor recusa uma mudança em `.factory/` quando o card não é sobre a fábrica, e o check valida a definição no PR.
- **Cascata de automações.** O `watch` ignora o que foi escrito pelo `factory` e só age sobre o estado.
- **Processos órfãos.** Uma rodada iniciada pelo painel ou pelo `watch` sobrevive ao processo pai; o `runs/<branch>.json` guarda o PID, e uma rodada morta é detectada e limpa.
- **Custo sem supervisão.** `watch.maxCostPerDay`, por fábrica, para de iniciar rodadas quando o custo do dia passa do limite, e avisa.
- **Definição remota quebrada.** O motor só troca para a versão nova se o `factory check` passar; senão segue com a última válida e mostra o erro no painel.
- **Hospedar cedo demais.** Abrir o painel na rede sem login exporia ações sem autenticação; por isso a v1 recusa um `listen` fora do loopback.
- **O escopo cresce até virar o Warp.** O que está em "fica para depois" (seção 2) não entra na v1.
