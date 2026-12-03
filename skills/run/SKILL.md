---
name: run
description: Take a board card through the software factory (spec, implementation, review, test) until it is a pull request or needs the user. Use when the user types /factory:run <card> or asks to put a card in the factory.
argument-hint: <card> [--agent] [--from <stage>] [--dry-run]
allowed-tools: Bash(factory *)
---

Run the factory for the card in the arguments (`$ARGUMENTS`): `factory run $ARGUMENTS`.

- A card is its issue number (`29`) or its branch name (`shop-29`, `agent-4`). If no card was given, ask for it.
- `factory run` resumes from the card's marked comments: run it again after answering a card in Needs You, or on a closed card to remove its sandbox.
- A full run takes from minutes to an hour. Start it with the Bash tool in the background and wait for it to finish; do not poll it, and do not run the stages yourself.
- `--dry-run` only shows where the card would resume and the next agent's prompt: run it in the foreground.

When it ends, report in a few lines what the last output says: the stages that ran, the result (pull request link, or Needs You with the reason and the issue link) and the cost. Do not merge, push or move the card yourself.
