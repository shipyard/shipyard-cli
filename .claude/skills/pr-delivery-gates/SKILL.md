---
name: pr-delivery-gates
description: >-
  Checks a Shipyard PR, design doc or new Linear ticket against the five
  delivery gates: before/after Mermaid diagrams of data flow and control flow,
  an appcd-dev/external-docs PR for user-facing changes, appcd-dev/appcd-e2e
  end-to-end tests, metrics and logs that alert ops (appcd-dev/devops-tools
  slo/), and unit tests for every edge case plus benchmarks for data-heavy
  paths. Use when opening, updating or reviewing a PR, writing its
  description, writing a design doc, or creating a Linear ticket.
---

# PR delivery gates (Shipyard)

Every feature PR ships with five pieces of evidence. The PR body has a
**Delivery gates** section that lists all five. Each gate is either **Done**
with a link, or **N/A** with a one-line reason. A gate is never left out,
and "TODO" is not an answer for a PR leaving draft.

The rule is mandatory in this repo's `AGENTS.md` ("PR Delivery Gates"). This
skill is the how-to. It is the Shipyard version of the same skill in
appcd-dev/stackgen-guild and appcd-dev/appcd-e2e, and the same file is in
every Shipyard repo: change it everywhere or nowhere.

## The gates at a glance

| # | Gate | Required when | Lives in |
| --- | --- | --- | --- |
| 1 | Before/after diagrams | Data flow or control flow changes | PR body and design docs (Mermaid) |
| 2 | User docs | Anything a user sees changes: UI, UX, CLI, MCP tools, plugin text, config, API behavior, error text, permissions, defaults | `appcd-dev/external-docs` PR (`docs-shipyard/`) |
| 3 | End-to-end tests | Behavior a user or API client can observe changes | `appcd-dev/appcd-e2e` PR |
| 4 | Metrics, logs, alerts | A runtime path can fail on its own (route, Celery task, gRPC handler, reconcile loop, webhook, proxy hop) | Code here, plus `appcd-dev/devops-tools` PR under `slo/shipyard/` |
| 5 | Unit tests, benchmarks | Unit tests always; benchmarks when data volume can slow the path | This repo |

Companion PRs (docs, e2e, SLO) use the same `SHIP-xxx` ticket in their
titles, link back to this PR, and are linked from it. Open them as drafts at
the same time as this PR, not after merge.

### Where each repo stands

| Repo | Unit tests | Benchmarks | Metrics and logs today | User-facing surface (gate 2) |
| --- | --- | --- | --- | --- |
| shipyardbuild/shipyard | pytest + Factory Boy (`make test.functional`), Jest (`make test.jest`) | none yet: the first PR that needs one adds `pytest-benchmark` as a dev dependency; ORM paths also assert the query count | Sentry; logs through `u.info`/`u.error`; no metrics library | web UI, public API, emails, Slack/GitHub comments, what the CLI and MCP return |
| shipyard/shipyard-cli | `make test` (`go test` + golangci-lint) | `testing.B` | logs; hosted MCP server has no metrics yet | commands, flags, MCP tools, `mcp.shipyard.build` |
| shipyard/shipyard-plugins | `.github/scripts/check_plugin.py`, `test_shipyard_git.py` | N/A unless a script walks large input | none (client-side text) | plugin and skill text, install steps, listing metadata |
| shipyardbuild/nautilus | `make test` (lint + unit), `make test.functional` | `testing.B` | OpenTelemetry metrics to Google Cloud Monitoring, Prometheus client, Sentry | build and deploy errors users read |
| shipyardbuild/provisionator | `make test` | `testing.B` | OpenTelemetry metrics to Google Cloud Monitoring | cluster setup steps and errors |
| shipyardbuild/autoscaler | `make test.unit`, `test.integration`, `test.load` | `testing.B` | logs | none directly |
| shipyardbuild/protos | no CI: `make` (`buf generate`) must succeed, and the consuming repos' tests pass on the new pin | N/A | N/A | API fields other repos expose |
| shipyardbuild/webhooks | `python -m unittest discover -s tests` (handlers with celery, GCS and click stubbed), `ci/smoke-test.sh` | N/A | logs | none directly |
| shipyardbuild/tugboat | `make test.local` | N/A unless config generation grows with input | Grafana dashboards in `grafana/` | environment URLs, proxy errors |

## Gate 1: before/after diagrams

Draw what changes, not the whole system. Each diagram stays under about 15
nodes.

- **Control flow**: a `flowchart` of decisions, retries, approvals and
  failure branches. It answers "who decides what happens next?".
- **Data flow**: a `sequenceDiagram` of what data moves between which
  components (browser, web, Celery worker, Postgres, Redis, nautilus, org
  cluster, GitHub, MCP client), where it is stored, and under which identity.
- Draw both **Before** and **After**. Mark changed nodes with a `changed`
  class so reviewers see the difference at a glance. For a brand-new path,
  Before is one line ("not handled today").
- A pure refactor, a doc change or a dependency bump is N/A, but say that
  flow is unchanged.
- Check the rendered diagram in the GitHub preview before asking for review.

The same applies to **design docs**: a design doc, ADR, Linear design comment
or Claude doc that proposes a change shows the before/after diagrams of the
flow it changes.

````markdown
### Control flow

**Before**
```mermaid
flowchart LR
  A[ChatGPT sends /authorize] --> L{redirect_uri in the list?}
  L -- yes --> R[302 to redirect_uri with code]
  L -- no --> E[400, no redirect]
```

**After**
```mermaid
flowchart LR
  A[ChatGPT sends /authorize] --> L{redirect_uri in the list?}
  L -- no --> E[400, no redirect]
  L -- yes --> H{https and not loopback?}:::changed
  H -- yes --> R[302 to redirect_uri with code]
  H -- no --> E
  classDef changed fill:#fff3bf,stroke:#f08c00
```

### Data flow

**After**
```mermaid
sequenceDiagram
  participant C as ChatGPT
  participant W as web (OAuth server)
  participant DB as Postgres
  C->>W: /authorize (client_id, redirect_uri, PKCE challenge)
  W->>DB: save code (user, scopes, challenge)
  W-->>C: 302 redirect_uri?code&state&iss
  C->>W: /token (code, verifier)
  W-->>C: access + refresh token
```
````

## Gate 2: user docs in external-docs

Required when a customer would notice the change: screens and wording, CLI
commands and flags, MCP tools, plugin install steps, config keys, API
behavior, error messages, permissions, defaults.

1. Read `appcd-dev/external-docs` `AGENTS.md` and `PRODUCT_CONTEXT.md`.
   Text is ASCII only, with no em dashes.
2. Shipyard pages live in `docs-shipyard/`, in the matching section
   (`getting-started/`, `environments/`, `environments/configuration/`,
   `environments/integrations/`, `environments/mcp.md`). New pages go in
   `sidebars-shipyard.js`.
3. Write the steps the user takes, then what they see, then the limits and
   failure cases.
4. Open a draft PR. `docs-pr.yaml` comments a preview URL; put it in the
   Delivery gates section.
5. Merge after the feature is live (or its flag is on) for the audience the
   page describes.

N/A: internal refactors, backend-only changes with no visible behavior, and
operator-only changes covered by a runbook (gate 4). The PR template's
"Public changelog one-liner" is still required and does not replace the page.

## Gate 3: end-to-end tests in appcd-e2e

appcd-e2e runs against a deployed stack, so it catches wiring, auth and
deploy breakage that unit tests can't. In-repo tests don't replace it.

**appcd-e2e has no Shipyard suites yet.** The first Shipyard PR that needs
one also adds the Shipyard harness there, agreed with the appcd-e2e owner
(see its `AGENTS.md`): a `Shipyard` value for `@repo`/`[repo:…]` in
`docs/E2E_NAMING.md`, the target URL and token variables in
`docs/E2E_ENV.md` (never a personal token in CI), and a client helper. Until
then, link the draft harness PR, not "N/A".

1. Read `appcd-dev/appcd-e2e` `AGENTS.md`, `docs/E2E_NAMING.md`,
   `docs/CI_TIERS.md` and the `e2e-arrange-act-assert` skill.
2. Pick the kind of test:
   - **API**: a Jest suite against Shipyard's public API or the hosted MCP
     server, through the shared Shipyard client helper.
   - **Web**: Playwright for UI flows, desktop and phone width, like the
     existing `*Playwright*` suites.
3. Pick the tier by cost: merge tier (cheap, no live builds) by default,
   `nightly/` for anything that builds or deploys an environment.
4. Name for outcomes: header tags `@tier`, `@repo Shipyard`, `@capability`;
   `describe`/`it` text states a user outcome, not an HTTP verb.
5. Assert what a user can see, including at least one failure path (denied,
   expired token, missing permission, bad input) and a negative control.
   Each suite creates and deletes its own `e2e-testing-*` fixtures (apps,
   environments, tokens) and proves the delete.
6. Run it against QA or a preview environment, then link the run.

N/A only when no externally observable behavior changes. Give the reason,
for example "log wording only, no API or UI change".

## Gate 4: metrics, logs and alerts that reach ops

The goal: ops is alerted, with a runbook, before a customer notices.

**Code (this repo)**

- Record the outcome of each new path that can fail on its own: a counter
  with a bounded `outcome` label (`success`, `error`, `timeout`, `denied`),
  plus a duration. Go services use their existing OpenTelemetry meter. Core
  has no metrics library yet: the first core PR that needs a series adds one
  (agree the exporter with ops first, see below). Sentry alone does not meet
  this gate: it reports exceptions, not a failure rate.
- Logs: core uses `u.info`/`u.error`, never bare `logging`. Use a static
  message with IDs as fields (org, application, build, environment, trace),
  log an error once where it is handled, and never log secrets, tokens,
  env var values or customer data.
- Test the success path and at least one failure path of each new series.

**Alerts (`appcd-dev/devops-tools`)**

`slo/` holds one folder per application (`slo/appcd/`, `slo/stackgen-guild/`).
**There is no `slo/shipyard/` yet.** The first Shipyard PR that needs an
alert creates it, copying `slo/appcd/iac/grafana/slo/` (Sloth spec,
`SLOs.md`, runbooks, `tests/`, `Makefile`). Before that, confirm with ops how
Shipyard series reach the Grafana that devops-tools deploys to: the Go
services export to Google Cloud Monitoring today. Then:

- **SLO**: a Sloth spec with the burn numerator and denominator, and a row
  in `SLOs.md`.
- **Runbook**: `why_it_matters`, `stop_paging_when`, the first three checks,
  how to mitigate. Link Shipyard's own runbooks in `docs/runbooks/` where
  they exist.
- **Non-SLO alerts**: saturation, stuck work (queue depth, builds stuck in
  a phase), drops; each with a runbook.
- **Alert test** under `tests/` that fires on a bad series and stays quiet
  on a good one.
- **Merge order**: ship the metric first, confirm it on QA or prod, then
  merge the SLO. An SLO over a series that doesn't exist alerts on nothing.

N/A only when the change adds no path that can fail on its own, and you name
what already covers it.

## Gate 5: unit tests for every edge case, benchmarks for data-heavy paths

**Unit tests.** Walk this list for every changed function and name in the PR
the cases you skipped:

- empty, zero and missing input; one element; the maximum size; one past it
- malformed and hostile input: bad encodings, oversize strings, injection
  characters, URLs with userinfo, fragments, loopback or odd ports
- each dependency failing in turn (Postgres, Redis, nautilus/gRPC, Kubernetes,
  GitHub/GitLab/Bitbucket, GCS, Vault), plus partial failure and the rollback
  it should cause
- timeouts and cancellation mid-operation
- concurrency: the same key twice at once, retries, idempotency (Celery tasks
  run more than once)
- authorization: denied, wrong org, expired or revoked token, visitor vs member
- backward compatibility: old rows, old clients, nullable new columns,
  migrations on existing data

For a bug fix, the test fails on the base branch and passes on the PR (say
so in the PR). Don't write redundant tests.

**Benchmarks.** Required when the code's work grows with data: loops over
collections with no fixed size (orgs, apps, environments, builds, services,
env vars), parsing or serialization (compose files, build logs, webhooks),
query building and result mapping, regexes on hot paths, caches and
per-request middleware.

- Go: `*_bench_test.go` with `testing.B`, `b.ReportAllocs()`, `for b.Loop()`,
  sizes like `b.Run("n=1000", ...)` including the worst case. Put
  `benchstat` before/after in the PR:
  `go test -run '^$' -bench . -benchmem -count=6 ./path/... > new.txt`.
- Python (core): `pytest-benchmark` at production-like sizes, plus a query
  count assertion for ORM paths (an N+1 is the usual cliff). Put before/after
  numbers in the PR.
- When a benchmark shows a cliff, bound it in code (a cap, a page size, a
  batch query, a timeout). Don't only document it.

## Delivery gates block for the PR body

```markdown
## Delivery gates
| Gate | Status | Evidence |
| --- | --- | --- |
| Before/after data + control flow diagrams | Done / N/A: <reason> | See "Flow changes" below |
| User docs (external-docs) | Done / N/A: <reason> | appcd-dev/external-docs#<n> (preview: <url>) |
| End-to-end tests (appcd-e2e) | Done / N/A: <reason> | appcd-dev/appcd-e2e#<n>, tier: merge/nightly |
| Metrics, logs, alerts (devops-tools) | Done / N/A: <reason> | series: `<name>`; appcd-dev/devops-tools#<n>; runbook: <path> |
| Unit tests + benchmarks | Done | edge cases: <list>; skipped: <list + why>; benchmark: <summary or N/A: reason> |
```

## New Linear tickets

A new SHIP ticket for code work carries the same five gates as a checklist,
so the estimate includes them:

```markdown
## Delivery gates
- [ ] Before/after data + control flow diagrams (PR and design doc)
- [ ] User docs PR in appcd-dev/external-docs, or N/A: <reason>
- [ ] E2E tests in appcd-dev/appcd-e2e, or N/A: <reason>
- [ ] Metrics, logs and alerts (appcd-dev/devops-tools slo/shipyard), or N/A: <reason>
- [ ] Unit tests for every edge case; benchmarks for data-heavy paths
```

## Reviewing a PR against the gates

- A gate is missing, or N/A with no reason: request changes.
- A companion PR is linked but empty, or its title has a different ticket:
  request changes.
- The diagram doesn't match the diff (for example it shows a retry the code
  doesn't have): request changes.
- An alert has no runbook, or its runbook has no `stop_paging_when`: request
  changes.
- A benchmark has no realistic size, or there is no before/after: ask for the
  numbers.
