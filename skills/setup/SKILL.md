---
name: setup
description: Write or adjust a software factory's definition (.factory/factory.yaml and its agents) for a repository, asking for the repositories, the board and the sandbox, until factory check passes. Use when the user types /factory:setup or asks to set up, create, configure or change a factory.
argument-hint: [what to set up or change]
allowed-tools: Bash(factory check*), Bash(factory docs*), Bash(factory schema*), Bash(factory pipeline show*), Bash(factory skills*), Bash(factory factories list*), Bash(git remote *), Bash(git rev-parse *), Bash(gh project list *)
---

Write or adjust the definition of a software factory: the `.factory/` directory of the repository the factory works on, with `factory.yaml` and, if the project needs them, `agents/<name>.md`. The factory takes each card of a GitHub board through a pipeline of agents (by default an analyst, a developer, a reviewer and a tester) until it is a pull request. The request is `$ARGUMENTS`, or the conversation so far.

`factory docs` prints the engine's README: every command and, under `## factory.yaml`, every key. Read that section before writing a key, and follow it rather than memory. `factory schema` is the JSON Schema the file must pass.

# 1. Find where to start

- `git rev-parse --show-toplevel` and `git remote get-url origin`: the repository must be a git checkout with a GitHub remote.
- If `.factory/factory.yaml` exists there, or the factory is registered (`factory factories list`), this is an adjustment: read the definition and its `agents/`, run `factory check` and `factory pipeline show`, and change only what the user asked.
- Otherwise it is a new factory, made from `factory init`.

# 2. Ask

For a new factory, ask what the repository does not already answer, in one or two short rounds. Read the repository first (`README`, `CLAUDE.md`, `Makefile`, `package.json`, `docker-compose.yml`, the CI workflows) and offer what you found as the default for each answer:

1. **Board:** the GitHub project the cards are on. `gh project list --owner <owner>` lists them; a new project is created by the user on GitHub. The default columns and labels of `factory init` usually fit.
2. **Repositories:** the cards' repositories besides this one, with their main checkouts on this machine, and which one takes a bare issue number. Each gets a branch pattern such as `app-{n}`.
3. **Sandbox:** what a card needs to run the project: only a worktree, or services (containers, a database), the ports they take, the `.env` and files copied from the main checkout, and the commands to start, stop and run a command in it (`sandbox.exec`). How many cards at once (`slots`).
4. **Checks:** the tests and linters that must pass before review, each with its timeout: `sandbox.checks` for the cards of `sandbox.repo`, and `repos[].checks` for a repository that only gets a worktree (or for checks of one repository only).
5. **What every agent must know:** the project's language, conventions, test kinds and where the plan or documents live (`pipeline.context`), and anything one stage must do differently (its `instructions`).
6. **Automations**, only if the user wants cards to start by themselves (`automations`, `factory watch`).

For an adjustment, ask only about what the change leaves open.

# 3. Write

- New factory: `factory init [--project <n>]` writes `.factory/factory.yaml` from the repository's remote. Then edit it with what the answers gave.
- Keep the default pipeline (`pipeline.extends: default`) and change only the stages that differ; write an agent in `.factory/agents/<name>.md` only when instructions in `factory.yaml` are not enough. A file with the name of a default agent replaces it.
- Nothing about the project goes outside `.factory/`.
- Write the comments and instructions in the project's language.

# 4. Check until it passes

Run `factory -c .factory check` after each change and fix what it reports until it passes, including port clashes with the other registered factories. Then show the user `factory -c .factory pipeline show`, and `factory -c .factory skills` if the repository has skills.

# 5. Hand it over

Tell the user what was written and what is left, and do the following only once the user says so:

- `factory factories add .factory` registers it on this machine (or `factory factories add github.com/<owner>/<repo> --ref <base>` once `.factory/` is merged, so the definition follows the base branch).
- `factory board setup` creates the columns and labels on the board and in every repository. It changes GitHub.
- Committing `.factory/` follows the repository's own rules for commits and pull requests.
- A first card proves the sandbox: `factory sandbox up <card>`, `factory sandbox checks <card>` and `factory sandbox down <card>`.
