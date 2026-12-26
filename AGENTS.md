# AGENTS.md

Rules for agents and contributors working in shipyard-cli. Build commands and architecture are in [CLAUDE.md](CLAUDE.md).

## PR Delivery Gates (MANDATORY)

Every PR, and every design doc that proposes a change, meets five gates. The PR body has a `## Delivery gates` table listing all five; each is **Done** (with a link) or **N/A** (with a one-line reason). Never omitted, never "TODO" once out of draft. Same rule as appcd-dev/stackgen-guild and appcd-dev/appcd-e2e. How-to, per-repo commands, PR-body block and review checklist: [pr-delivery-gates skill](.claude/skills/pr-delivery-gates/SKILL.md). Read it before opening, updating or reviewing a PR, writing a design doc, or creating a Linear ticket.

1. **Before/after Mermaid diagrams** of data flow (`sequenceDiagram`) and control flow (`flowchart`), in the PR body and in design docs.
2. **User docs**: a PR in [appcd-dev/external-docs](https://github.com/appcd-dev/external-docs) (`docs-shipyard/`) for any user-facing change (UI/UX, CLI, MCP tools, plugin text, config, API behavior, error text).
3. **End-to-end tests** in [appcd-dev/appcd-e2e](https://github.com/appcd-dev/appcd-e2e) to its standards: API or web (Playwright) as the change needs.
4. **Metrics and logs that alert ops**: outcome counters and durations with bounded labels, structured logs, and SLO alerts plus runbooks in [appcd-dev/devops-tools `slo/`](https://github.com/appcd-dev/devops-tools/tree/main/slo).
5. **Unit tests for every edge case**, and **benchmarks** wherever work grows with data and could get slow.

Companion PRs (docs, e2e, SLO) use the same `SHIP-xxx` ticket, link back to this PR, and open as drafts alongside it. New Linear tickets for code work include the "Delivery gates" checklist from the skill.
