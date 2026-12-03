---
name: new
description: Write a new board card for the software factory from a conversation and open it with factory issue new. Use when the user types /factory:new or asks to create, open or write a card or issue for the factory.
argument-hint: [what the card is about]
allowed-tools: Bash(factory check*), Bash(factory issue new * --dry-run*), Bash(factory board comments *)
---

Help the user turn what they want (`$ARGUMENTS`, or the conversation so far) into one card of the factory's board, then open it with `factory issue new`. The card is what the factory's analyst reads to write the specification: it says what the user wants and how they will know it is done, not how to build it.

# 1. Know the factory

Run `factory check`. It names the factory and lists its repositories (by key, with the default one), its columns and its labels. If it fails because several factories are registered and none is found from the current directory, ask which one and pass `-f <name>` to every `factory` command from then on (`factory factories list` shows them).

# 2. Understand the card

Ask only what the arguments and the conversation do not already say, in one short round of questions:

- **What and why:** the change the user wants and the problem it solves.
- **Done when:** what the user will see or check to accept it.
- **Repository:** which of the factory's repositories the work is in, when it is not the default one.
- **Out of scope:** what looks related but must stay out, if anything.
- **Parent:** a card this one belongs to (a plan, an epic), if any.

When the card touches existing behavior, read the code it touches (Grep, Glob, Read) so the card names the real screen, command or file, and links the plan or document it comes from. Do not design the solution: that is the analyst's job.

One card is one pull request. If what the user describes is several independent changes, say so and offer one card each.

# 3. Write it

Write the card in the language of the project's existing cards (the user's language when unsure):

- **Title:** short, the outcome in the imperative or as a noun phrase ("Exportar os pedidos em CSV").
- **Body:** markdown with:
  - one to three sentences of context: what and why, with links;
  - the behavior wanted, as a short list;
  - **Pronto quando:** (or "Done when:") the observable checks;
  - **Fora do escopo:** only if something was set aside.

Check it with a dry run, which opens nothing:

```bash
factory issue new --title '<title>' [--repo <key>] [--parent <card>] [--label <label>]... [--column <column>] --dry-run
```

Show the user the title, the body and the dry run's output (repository, labels, column, parent). Mention the labels the factory has that would apply: a label such as `factory:go` may make `factory watch` start the card by itself, so add it only if the user wants that.

# 4. Open it

Only after the user approves the draft, open the issue with the body on stdin, using a quoted heredoc so nothing in the body is expanded:

```bash
factory issue new --title '<title>' [--repo <key>] [...] <<'CARD'
<body>
CARD
```

It prints the card's reference and URL (`shop-61 https://github.com/...`). Report both, and that `/factory:run <ref>` takes the card through the factory. Do not start it yourself.
