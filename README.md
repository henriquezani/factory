# Factory

Turns cards of a GitHub board into merge-ready pull requests. A card goes through an analyst, a developer, a reviewer and a tester, each a Claude Code agent (or a [Codex](#running-the-agents-with-codex) one), in a sandbox of its own. It comes out as a pull request in **Approved**, or stops in **Needs You** when it depends on the user. The user always merges.

This repository is the engine: the `factory` CLI, the default agents in [`agents/`](agents) (built into the binary) and the `/factory:run` skill. A **factory** is a definition directory, usually `.factory/` in a repository of the product it works on, with a `factory.yaml` and optionally `agents/<name>.md`. Everything about a project is there: the board, the repositories, how a sandbox starts and stops, the pipeline and what each agent must know. The Go code and the default agents do not name any project. [`testdata/shop`](testdata/shop) is a complete example: the factory of a Laravel store and a Go agent, with a sandbox per card in Docker Compose, which the tests use.

The plan for the engine is in [`docs/v1/PLAN.md`](docs/v1/PLAN.md).

The engine is built by a factory of its own: [`.factory/`](.factory) takes the issues of this repository through the pipeline, on [its board](https://github.com/users/henriquezani/projects/2), with `make lint`, `make test` and `make build` as the checks.

## Install

```sh
git clone https://github.com/henriquezani/factory && cd factory
make install        # builds ~/.local/bin/factory
```

Needs `gh` (logged in, with the `project` scope), `git`, `docker` and `claude` on PATH (`codex`, logged in, instead of `claude` for a factory with `executor.provider: codex`). Building it also needs Node and npm, for the dashboard's page; the binary does not.

In the registry, `watch.interval` is how often `factory watch` looks, and `maxSandboxes: <n>` limits the full sandboxes of all the factories together on this machine: `factory run` waits for one to go down, and `factory sandbox up` refuses.

`factory run` gives each agent session a plugin with the default agents and the factory's own, so nothing else is needed to run cards. The repository is also a Claude Code plugin for your own sessions:

```
/plugin marketplace add henriquezani/factory
/plugin install factory@factory
```

- `/factory:run <card>` takes a card through the factory (`factory run`).
- `/factory:new [what]` writes a card with you, from the conversation and the code it touches, shows it with `factory issue new --dry-run` and opens it once you approve.
- `/factory:setup [what]` writes or adjusts a definition: it reads the repository, asks for the board, the repositories, the sandbox and the checks, runs `factory init` for a new one and `factory check` until it passes. Registering it, `board setup` and committing `.factory/` wait for your word.

## Factories

`factory` works on one factory at a time. It takes, in this order:

1. `-c <factory.yaml or its directory>`;
2. `-f <name>`: a registered factory;
3. `$FACTORY_CONFIG`, which `factory run` sets for its agents so they see the same definition;
4. the `.factory/factory.yaml` found from the working directory upwards, the way git finds `.git`;
5. the only registered factory, when there is just one.

The registry is `~/.config/factory/factories.yaml` (or `$FACTORY_REGISTRY`). It only says where each definition is:

```sh
factory factories add ~/work/app/.factory                # a local definition
factory factories add github.com/acme/shop --ref master   # .factory/ of a repository
factory factories list | remove <name> | sync [<name>]
```

The short form `github.com/owner/repo` clones over SSH or HTTPS, as `gh config get git_protocol` says, so a private repository clones with the credentials your own checkouts use. A definition from a repository is cloned into `~/.cache/factory/definitions` (or `$FACTORY_CACHE`). The registry fetches it at most every five minutes when a command uses it, and by `factories sync`. `--path` picks another directory than `.factory`, and `--ref` takes a branch, a tag or a full commit SHA. A new commit is used only if its definition passes `factory check`; otherwise the last valid one stays and the command warns. Following the repository's base branch, as above, keeps the definition independent of the branch checked out locally.

`factory init [<dir>] [--project <n>]` writes a starting definition for the repository in the working directory: its GitHub remote, the default pipeline with the four default agents, and a sandbox that is only a worktree per card. `factory schema` prints the JSON Schema of `factory.yaml`, for editors (`# yaml-language-server: $schema=<file>`).

## Commands

```
factory [-f <factory> | -c <factory.yaml>] <command>

factory run <card> [--<option>] [--from <stage>] [--dry-run] [--accept-new-pipeline]
factory pipeline show
factory skills [<agent>]
factory issue new --title <title> [--repo <key>] [--parent <card>] [--label <label>]... [--column <column>] [--dry-run]   (body on stdin)
factory pr review <card>                                                                                    (body on stdin)
factory board setup | status <card> | move <card> <column> | comment <card> <marker> [file]
              comments <card> [--json] | label <card> add|remove <name>
factory sandbox up <card> [--<option>] | down <card> [--force] | list
                exec <card> <cmd...> | run <card> '<shell>' | path <card> | checks <card>
factory check
factory factories list | add <dir> | add <git source> [--path <dir>] [--ref <ref>] | remove <name> | sync [<name>]
factory init [<dir>] [--project <n>]
factory schema
factory docs
factory dashboard [--listen <host:port>] [--port <n>]
factory watch [--once] [--dry-run] [--interval <60s>] [--install]
```

`factory check` validates the factory, lists its repositories (by key), columns and labels, and checks that its sandboxes take no port of another registered factory, counting every slot. `factory issue new --dry-run` checks a card the same way and prints the repository, labels, column and parent it would get, without opening it. `factory docs` prints this README, for writing a definition away from this repository.

A card is its branch name (`shop-29`, `agent-4`) or, for the default repository, its issue number (`29`).

## Dashboard

`factory dashboard` serves a local page with every registered factory, plus the one `-c`, `-f` or the working directory points at when it is not registered. It has three kinds of page, reached from a sidebar that lists the factories, each opening its own pages (the sidebar hides with the panel button):

- **Overview (`/`):** a card per factory with its repositories, slots in use, live runs, the queue `factory watch` left at its last look, the gates and Needs You waiting, the approved cards waiting for their merge, the cost of the last 7 days and what `factory check` finds (a definition that does not load shows in red, without taking the dashboard down).
- **Needs you (`/inbox`)**, across every factory:
  - gates to answer, with **Aprovar** and **Pedir mudança** (which says what to change). The answer is the comment `gate:<name>:approved` or `:changes`, and the card resumes;
  - Needs You of a decision, an error or a test, with a field whose text becomes your own comment on the issue and **Responder e retomar**; a card you already answered on the issue only needs **Retomar**;
  - the pull requests of the approved cards, to merge on GitHub.
- **A factory (`/f/<name>`)**, in pages:
  - **Agora:** what the factory does now. Its sandboxes (each slot with its card, options, the `show` lines, the output of `sandbox.status` and each worktree's commits ahead and uncommitted files), the cards in the pipeline (in a stage's column, Needs You or Approved, plus any card with a sandbox or a live run, with the last marker, rejections, the Needs You comment and the approved pull requests), every live `factory run` with its stage and agent, a card's history (each agent session with duration, cost and result) and the actions: bring a sandbox up (with its options), take one down (refused while a worktree has uncommitted changes), run, resume or dry-run a card;
  - **Esteira:** the resolved pipeline drawn as a graph, with the entry, the stages (agent, column, sandbox, checks, gates), Approved and Needs You, each result's way with its limit, and how many cards are in each column now;
  - **Métricas**, from the marked comments of the approved and done cards on which a stage ran, and from the logs: autonomy (the share of approved cards that never stopped in a Needs You other than the manual test; the factory's needs-you comments record their reason as `<!-- reason:<reason> -->`), the medians from the first factory comment to the approval and from the approval to the issue closing, the cost and rejections per card, and each stage's mean time and cost;
  - **Definição:** the definition read-only (the check, the agents and where each comes from, the resolved pipeline and every file);
  - **Novo card:** opens an issue as `factory issue new` does, and with **Começar agora** runs it.

Each action is the factory binary started in a session of its own, so closing the dashboard does not stop a run; its output goes to `<sandbox.dir>/dashboard/<card>-<action>-<time>.log`. The page gets changes by Server-Sent Events (`/api/events`): while it is open, the dashboard looks every 2 s at the sandboxes, the runs, the watch's queue, the actions and the board, which it reads at most every 30 s (**Atualizar board** reads it now). The metrics are read at most every 5 minutes, and a closed card's comments only once.

The dashboard has no login, so it only listens on this machine: `--listen`, else `dashboard.listen` in the registry, else `127.0.0.1:7400`; `--port` changes only the port. An address that is not loopback is refused, and so is a request whose `Host` is not `127.0.0.1`, `localhost` or `[::1]`. Every POST must carry the token the dashboard puts in its page (`X-Factory-Token`), made anew at each start, and a browser's `Origin`, when sent, must be the dashboard's own: another site open in the browser cannot start runs.

```yaml
# ~/.config/factory/factories.yaml
dashboard:
    listen: 127.0.0.1:7400
    auth: none          # the only one so far
```

## Automations

`factory watch` starts what each factory's `automations` ask, by itself. Every interval (`--interval`, else `watch.interval` in the registry, else 60 s) it reads the board of every registered factory and matches each card's **state** against the automations, the first match winning:

```yaml
automations:
    - name: comecar
      when: { label: "factory:go", column: todo }   # labels/label, notLabels, column, repo
      do: run                                        # factory run <card>
    - name: merge
      when: { pullRequest: merged }                  # an approved card after merge or issue closure, or a merged card still holding a slot in Done
      do: done                                       # move to Done and remove the sandbox, keeping uncommitted work safe
    - name: mudancas-no-pr
      when: { pullRequest: changes }                 # an approved card with /mudar or changes requested after the approval
      do: run                                        # or { run: { from: <stage> } }
watch:
    maxCostPerDay: 25                                # US$, from today's logs; 0 is no limit
```

- **State, not events.** Once a run starts, the card leaves the state that matched (it moves out of Todo, out of Approved, or gets a newer approval), so watching again, or after a restart, never repeats an action, and there is no event cursor to keep. A trigger without a label, a column or `pullRequest` is refused, since it would match every card. `enabled: false` keeps an automation written but off.
- **Nothing twice.** A card with a live run (`runs/`) or a command the watch started is left alone.
- **A queue.** A card that needs a new slot waits for the next tick while the factory's slots, or the machine's `maxSandboxes`, are taken. `factory run` itself also waits for a slot of its factory instead of failing.
- **A cost limit.** Past `watch.maxCostPerDay`, no new run starts that day (`done` still does), and `notify` tells you once.
- **Detached.** Each command runs in a session of its own (its output in `<sandbox.dir>/watch/`), so stopping the watch does not stop a run.
- `--once` looks once, `--dry-run` once without starting anything. `--install` writes `~/.config/systemd/user/factory-watch.service` and says how to enable it.

## How a card moves

```
Todo → Refinement → In Progress → Code Review → Testing → Approved → (merge) → Done
            spec    implementation      review      test
                         ↑                │          │
                         └── rejected ←───┴──────────┘
        from any stage ─────────────────────────────► Needs You
```

`factory run <card>`:

1. Reads the issue, its labels and its comments. Every stage leaves a comment marked `<!-- factory:<marker> -->`. The last marker says where the card resumes, so nothing is stored outside GitHub; a new card enters where `pipeline.start` sends it. The first run also leaves a `pipeline` comment with the hash of the pipeline's shape. If the pipeline changes while the card is on it (a stage, a target, a limit, a gate; not the wording), `factory run` stops until you run it with `--accept-new-pipeline`.
2. Gives each stage the sandbox it needs (`sandbox` of the stage). A `worktree` stage gets the card's worktrees (its own and those of its options) without a slot, so it starts no service. The first `full` stage of the run takes a slot, keeps the worktrees already there, and runs the `up` steps, or the `start` steps when the slot was already taken. When the machine has all the sandboxes it allows (`maxSandboxes` in the registry), it waits for one to go down. An `up` or `start` step that takes longer than `sandbox.upTimeout` is stopped, and the card goes to Needs You with the step's last lines.
3. For each stage: moves the card, runs the stage's agent (`claude -p --agent factory:<agent>` in the card's worktree, with a plugin written for the session holding the default agents and the definition's own; or [`codex exec`](#running-the-agents-with-codex)) and follows the `RESULT:` line of its last message through the stage's `next`.
4. Stops in **Needs You** when an agent asks (`RESULT: needs-you <reason>`), when a way reaches its limit (the `maxRejections`-th rejection on the same way, by default), at a gate, on hardware tests, or on any error. It comments the reason, adds the label of the reason (`pipeline.needsYou.labels`) and notifies. Answer on the issue and run `factory run <card>` again: it resumes after the last finished stage. `--from <stage>` overrides that, for example `--from implementation` after a failed hardware test.
5. When the tests pass, pushes every worktree with commits, opens the pull requests with `Closes #<n>` and the label `factory:<name>` (or marks the drafts ready, see below), adds `publish.labels` and asks `publish.reviewers`, comments their links (`approved`) and moves the card to Approved.
6. On an approved card, reads its pull requests. When all are merged, it moves the card to Done (`pipeline.done.column`, or the column with the key `done`) and removes the sandbox. When one got a request for changes after the approval (a review that requests changes, or a review or comment that starts with `/mudar`), it copies them to the card in a `pr-changes` comment and the card goes back to `publish.changes` (implementation). Since the pull requests are opened with your `gh` account, GitHub does not let you request changes on them: write `/mudar <what>` instead.
7. On a closed card, moves it to Done and removes the sandbox. A sandbox with uncommitted changes stays.

Each agent session is logged in `<sandbox.dir>/logs/<branch>-<stage>-<time>.json` (`.jsonl` with Codex). While a run works on a card, `<sandbox.dir>/runs/<branch>.json` says which stage and agent it is on, for the dashboard; it goes away when the run ends. The logs, `runs/` and `dashboard/` are local and only describe what happened on this machine: the card's state stays in its comments.

## The pipeline

`pipeline.extends: default` takes the pipeline built into the binary ([`blueprints/default.yaml`](blueprints/default.yaml)): spec (analyst) → implementation (developer) → review (reviewer) → test (tester) → approved, with rejections back to implementation, three at most on each way. When the tester ends with `test:approved hardware` (the checks passed and a test case is left that only a person can run, on real hardware or by hand), the card goes to Needs You with the reason `teste` and waits for the user's answer; `"test:approved hardware": null` in the test stage's `next` removes that way. A factory then changes only what it declares:

```yaml
pipeline:
    extends: default
    context: What every agent must know about the project.
    start:                              # the first rule that matches takes the card
        - when: { labels: ["tipo: docs"] }
          to: implementation
        - to: spec
    stages:
        - name: spec                    # same name: merges into the default stage
          instructions: Plans live in docs/.
          outputs: The numbered test cases.   # goes into the prompt as what the comment must contain
          gates:
              plan-review:
                  ask: Approve the specification or say what to change.
        - name: security                # new name: a new stage
          agent: security-reviewer      # agents/security-reviewer.md in the definition
          column: code-review
          next:
              "security:approved": test
              "security:rejected": { to: implementation, limit: 2 }
        - name: review
          next:
              "review:approved": security   # same result: new target
        - name: test
          next:
              "test:rejected": null     # null drops a result
              "test:failed": implementation
```

- **Merging.** The scalar keys a factory sets replace the base's; `needsYou.labels` merge by reason. Stages merge by `name`: a stage keeps what the factory does not set, its `next` and `gates` merge by key, `null` drops a result, a gate without `ask` drops the gate, and `remove: true` drops the stage. A new name adds a stage. `factory pipeline show
factory skills [<agent>]
factory issue new --title <title> [--repo <key>] [--parent <card>] [--label <label>]... [--column <column>] [--dry-run]   (body on stdin)
factory pr review <card>                                                                                    (body on stdin)` prints the result.
- **Start.** `start` is a stage name or a list of rules. A rule's `when` looks only at the issue (`labels` all present, `notLabels` none, `repo` key), never at prose, so the same card always takes the same way. A card that no rule takes goes to Needs You. Without `start`, cards enter at the first stage.
- **Limits.** `{to: <target>, limit: n}` sends the card to Needs You the n-th time it takes that way since it last left Needs You. A `*:rejected` result without a limit gets `maxRejections`.
- **Sandbox per stage.** `sandbox: worktree` gives a stage only the card's worktrees; `full` (the default) the whole sandbox. The default pipeline gives `worktree` to spec and review, which only read code.
- **Checks.** `checks: true` has the factory run the card's checks before the stage's agent: `sandbox.checks` and those of the card's options, for a card of `sandbox.repo` (or any card, when the factory has no `sandbox.repo`), then the `repos[].checks` of the card's repository. A card of another repository runs only its repository's checks, in its worktree and without a slot. It runs all of them even after a failure, and puts a table of their results, with the last lines of each failure and its log, in the prompt. The default pipeline sets it on test, so the tester reads the results instead of running the suite and waiting for it. `factory sandbox checks <card>` runs them by hand.
- **Gates.** A gate asks the user after the stage's agent finished: the factory posts the question (`gate:<name>`), moves the card to Needs You with the reason `aprovação` and waits. Answer on the issue with `/aprovar` (to where the result goes, or the gate's `approved`) or `/mudar <what to change>` (back to the stage, or the gate's `changes`), then run `factory run` again. One gate per stage.

A definition without `extends` declares the whole pipeline, as before.

## GitHub

- **The factory's label.** `factory:<name>` goes on every card the factory runs and every pull request it opens; `board setup` creates it in every repository.
- **Issues.** `factory issue new` opens an issue with the factory's label (and `--label`s) in the default repository or `--repo`, puts it on the board in `--column` (the first column by default) and, with `--parent <card>`, makes it a sub-issue of the card. The agents have it too, to split a card or record a follow-up.
- **Draft pull requests.** `publish.open: <stage>` opens the pull requests as drafts right after that stage (implementation, say), so the later stages can comment on them; the approval marks them ready. `approved` (the default) opens them only at the end.
- **Reviews on the pull request.** `postOnPR: true` on a stage copies its comment to the card's open pull requests as a review comment, marked so it is not read back as yours. `factory pr review <card>` does it by hand.

## Agents and skills

A session gets only its stage's agent and the skills that agent may use, in a plugin written for it. The agent is a default (`analyst`, `developer`, `reviewer`, `tester`, built into the binary) or the definition's `agents/<name>.md`. `agents.<name>.model` in `factory.yaml` changes an agent's model without copying its file. The skills come from:

```text
.factory/
  skills/<name>/SKILL.md                 every agent
  agent-skills/<agent>/<name>/SKILL.md   only that agent
  skills/refs.yaml                       skills of other repositories, pinned to a commit
```

```yaml
# skills/refs.yaml
- source: github.com/warpdotdev/common-skills@8792394ff1b655e0af451b8fabb68ef0cfcbd208
  include: [write-product-spec]          # a skill's name, or the path of its folder
  agents: [analyst]                      # every agent when left out
```

- A skill's folder name must be its frontmatter `name`; its supporting files go with it.
- A skill of another repository must be pinned to a full 40-character commit SHA. Its commit is fetched once into `~/.cache/factory/skills` (or `$FACTORY_SKILLS_CACHE`); the short form clones as `gh` does.
- A skill of the same name from a later source replaces an earlier one: other repositories, then `skills/`, then `agent-skills/`.
- The prompt lists the agent's skills (`factory:<name>`), and an agent that lists its tools gets `Skill` added when it has skills.
- `factory skills [<agent>]
factory issue new --title <title> [--repo <key>] [--parent <card>] [--label <label>]... [--column <column>] [--dry-run]   (body on stdin)
factory pr review <card>                                                                                    (body on stdin)` shows what each agent gets and where it comes from. `factory check` checks the skills without the network: `refs.yaml`, the agents it and `agent-skills/` name, and each skill's frontmatter.

## Running the agents with Codex

Claude Code runs the agents unless the factory asks for Codex, for all its stages:

```yaml
executor:
    provider: codex             # claude is the default
    codex:
        command: codex
        args: [--dangerously-bypass-approvals-and-sandbox]   # see Permissions; the default is [--sandbox, workspace-write]
        model: <model id>       # optional
```

The pipeline, the comments and the gates are the same. What changes:

- **The session.** `codex exec <args> --cd <worktree> --add-dir <each other worktree> --json --output-last-message <file> -`, run in the card's worktree with the prompt on stdin. The last message must end with the same `RESULT: <result>` line, and the card goes to Needs You without it.
- **The agent and its skills** go in the prompt, since Codex has no `--agent` or plugin. It starts with the body of the stage's agent (`# Your role`), without its frontmatter, so the frontmatter's `tools` and `model` do not apply. Then it lists only that agent's skills, each with the path of its `SKILL.md`, in a copy that lasts for the session. `factory run <card> --dry-run` shows the whole prompt.
- **The model.** `--model` gets `executor.codex.model`, else `agents.<name>.model`, which must then be a model Codex knows (not `sonnet` or `opus`). Without both, Codex uses its own configuration's.
- **Permissions.** The default, `--sandbox workspace-write`, writes only in the worktrees and has no network. **It is not enough for the default pipeline:** without network, an agent cannot read or comment on the card (`factory board`, `gh`), and Codex keeps a worktree's git data read-only, so the developer cannot commit. Adding `-c sandbox_workspace_write.network_access=true` to `args` opens the network, but commits still fail. For every stage to work, set `args: [--dangerously-bypass-approvals-and-sandbox]`. **The risk:** the agent then runs any command as your user, with your files, your credentials and the network, with nobody to confirm, and a card's text reaches it. Use it only on a board whose issues and comments you trust, ideally on a machine or container made for it.
- **Logs.** The events go to `<sandbox.dir>/logs/<branch>-<stage>-<time>.jsonl` and stderr, when there is any, to the `.stderr` next to it. A missing command, an exit code other than 0 or an empty last message sends the card to Needs You with the command, the code and the end of stderr. The dashboard's history and metrics read only Claude's `.json` logs, so they do not show these sessions.
- **Cost.** Codex reports tokens, not US$, so these sessions count as US$ 0: **`watch.maxCostPerDay` does not limit them**. What limits their cost is your Codex plan or account.

## factory.yaml

| Key | What it is |
| --- | --- |
| `schemaVersion` | The format the file was written for: `v1`. Required; a file for another version is refused before anything else. |
| `name`, `description` | `name` identifies the factory in the registry and in `-f` (lowercase letters, digits and hyphens). |
| `board.owner`, `board.project`, `board.statusField` | The GitHub user project and its single select field. |
| `board.columns` | Options of the field, in order (`key`, `name`, `color`, `description`). `board setup` keeps existing ids and refuses to drop a column it does not know. |
| `board.labels` | Created in every repository by `board setup`. |
| `repos[]` | `key`, `github` (owner/name), `path` (main checkout), `base`, `branch` (with `{n}`), `default` (takes a bare number) and `checks`. |
| `repos[].checks` | `{name, run, timeout}`, like `sandbox.checks`: the repository's own checks, run in the worktree of its cards before a stage with `checks: true`, after `sandbox.checks` when those run too. A repository that only gets a worktree declares its checks here; its cards need no slot, so `{slot}` is `0` and `{port:<VAR>}` the base port. A name can repeat one of another repository, and one of `sandbox.checks` when the repository is not `sandbox.repo`. |
| `sandbox.repo` | Cards of this repository get a slot; cards of the others get only a worktree. |
| `sandbox.dir`, `slots`, `portStep`, `ports` | Where worktrees live, how many cards at once, and the ports: slot `s` gets `port + s × portStep`. |
| `sandbox.envFile`, `env` | Copied from the main checkout, then every port and `env` written into it. |
| `sandbox.copy`, `files` | Paths copied from the main checkout and files generated next to the sandbox. |
| `sandbox.exec` | Prefix of `sandbox exec` (`{tty}` becomes `-T` without a terminal). |
| `sandbox.up`, `start`, `down`, `show` | Shell steps run in the worktree: on creation, on a later `up`, on removal (failures do not stop it), and lines printed by `list`. |
| `sandbox.status` | Shell commands run in the worktree whose output the dashboard shows for each sandbox (`docker compose ps`), with the placeholders of `show`. Each has 10 s; a failure or a timeout shows as a line, without stopping the page. |
| `sandbox.checks`, `options.<name>.checks` | `{name, run, timeout}`: commands the factory runs in the worktree before a stage with `checks: true`, with the placeholders of the steps (`{exec}`…). They run only for the cards of `sandbox.repo` (with its options' checks for a card up with them), or for every card when there is no `sandbox.repo`; the cards of the other repositories run their `repos[].checks` only. `timeout` is `15m` by default. Each output goes to `<sandbox.dir>/logs/<branch>-check-<name>-<time>.log`. |
| `sandbox.upTimeout` | How long one `up` or `start` step may take (`30m` by default). |
| `sandbox.keepOnFailure` | `true` (the default) keeps the sandbox of a card that stops on an error, to look at it; `false` takes it down then, unless a worktree has uncommitted changes. |
| `sandbox.options.<name>` | A `--<name>` flag of `up` and `run`: `worktrees` (other repositories checked out on the card's branch), `env`, `up`, `start`, `down`, `show`. |
| `pipeline.extends` | A built-in pipeline this one changes: `default`. See [The pipeline](#the-pipeline). |
| `pipeline.start` | Where a new card enters: a stage name, or rules `{when: {labels, notLabels, repo}, to}` taken in order. |
| `pipeline.stages[]` | `name`, `agent`, `column`, `instructions` for this project, `outputs` (what its comment must contain), `postOnPR`, `gates` (`<name>: {ask, approved, changes}`) and `next`: RESULT → a stage, `approved` or `needs-you:<reason>`, or `{to, limit}`. With `extends`, also `remove: true`. The agent is a default (`analyst`, `developer`, `reviewer`, `tester`) or the definition's `agents/<name>.md`, which also replaces a default of the same name; its frontmatter `name` must match the file. Every stage must be reached from where cards start and lead to `approved`. The markers a comment can carry come from the results in `next` (their first word), the approved and needs-you markers, the gates' `gate:<name>` (and `:approved`, `:changes`) and `pipeline`. |
| `pipeline.context` | What every agent must know about the project. |
| `pipeline.maxRejections`, `approved`, `needsYou` | The limit of each `*:rejected` way without its own, and the column, marker and labels (by reason: `decisão`, `erro`, `teste`, `aprovação` for gates) of the two ends. |
| `publish.open`, `labels`, `reviewers`, `changes` | When the pull requests open (`approved`, or a stage's name for drafts after it), the labels they get besides `factory:<name>`, who is asked to review them, and the stage a request for changes on an approved card's pull request sends it back to (`implementation` when there is one). |
| `pipeline.done.column` | Where a card goes when its pull requests are merged or its issue is closed; the column with the key `done` by default. |
| `automations[]` | `name`, `enabled`, `when` (`label`/`labels`, `notLabels`, `column`, `repo`, `pullRequest: merged\|changes`) and `do` (`run`, `done` or `{run: {from}}`). See [Automations](#automations). |
| `watch.maxCostPerDay` | The day's cost (US$) past which `factory watch` starts no new run for this factory. Sessions run by Codex count as 0. |
| `agents.<name>.model` | The model of an agent (`sonnet`, `opus`, `haiku` or a model id), in place of its frontmatter's. With the `codex` provider, a model id of Codex's. |
| `executor.provider` | The agent CLI that runs every stage: `claude` (the default) or `codex`. See [Running the agents with Codex](#running-the-agents-with-codex). |
| `executor.codex.command`, `args`, `model` | How the `codex` provider runs: the command (`codex`), the arguments right after `codex exec`, which set its sandbox (`[--sandbox, workspace-write]`; `[]` passes none), and the model of every agent, over `agents.<name>.model`. Ignored with `claude`. |
| `claude.command`, `args`, `plugin` | How agents run with the `claude` provider; `args` sets the permission mode. |
| `notify` | Shell command run with `FACTORY_TITLE` and `FACTORY_MESSAGE` when a card stops or is approved. |

Placeholders in `sandbox`: `{card}`, `{branch}`, `{slot}`, `{dir}`, `{worktree}`, `{main}`, `{exec}`, `{tty}`, `{port:<VAR>}` and `{worktree:<repo key>}`. Uppercase `${VAR}` is left for the shell.

## Develop

```sh
make test lint build
```

The dashboard's page is a React + TypeScript + Tailwind project in [`internal/dashboard/web`](internal/dashboard/web), built by Vite into `web/dist/`, which the binary embeds; `dist/` is not in git. `make build`, `make install` and `make test` run `npm ci` (when `package-lock.json` changed) and the build or the Vitest tests before Go. A `go build` without them still compiles, and its dashboard says to run `make build`. For a page with hot reload, run `factory dashboard` and, in `web/`, `npm run dev`, which sends `/api` to `127.0.0.1:7400`; the actions only work from the page the dashboard serves, which carries the token.

## License

[MIT](LICENSE).
