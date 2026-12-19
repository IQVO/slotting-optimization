# Mutation testing

> Fleet rule: `.claude/rules/fleet/property-and-fuzz-testing.md` section 4. Tool: gremlins v0.6.0, settings in
> `.gremlins.yaml` (workers 1, timeout coefficient 30, thresholds `efficacy: 99` and `mutant-coverage: 99`, plain
> numbers, so the gate is live; gremlins fails when a value is <= its threshold).

## What runs where

| Where | Command | Packages |
|---|---|---|
| PR (`mutation-fast` job, blocking, 30 min, `ulimit -v 4000000`) | `make mutation` | `MUTATION_FAST_PKGS`: `./internal/domain/slotplan`, `./internal/domain/packlevel`, `./internal/domain/planning`, each gated on its own (`|| exit 1`) |
| Weekly / dispatch (`mutation` job) | `make mutation-full` (`gremlins unleash ./internal/domain`) | the whole domain layer at once |
| `drift` job | gremlins over `./internal/domain` feeding `scripts/coverage-quality.py` | report only |

`MUTATION_FAST_PKGS` in the Makefile is the single list: the CI job runs `make mutation`, so the two cannot drift.
Every class-A package of PBT.md "Model-based coverage" is in it (slotplan, packlevel; packlevel is new on PRs), plus the
planner (class B), which was already there.

## Per package, before and after (wave 2)

Measured locally on macOS with a private `GOCACHE` and `go clean -testcache` first, each package on its own with the
repo's `.gremlins.yaml`. "Before" is origin/develop (52352ad), "after" is this branch.

| Package | Before: killed / lived / not covered, efficacy, mutator coverage | After | Gate |
|---|---|---|---|
| `internal/domain/slotplan` | 126 / 0 / 0, 100.00 %, 100.00 % | 126 / 0 / 0, 100.00 %, 100.00 % | pass (already on PRs) |
| `internal/domain/packlevel` | 35 / 0 / 0, 100.00 %, 100.00 % | 35 / 0 / 0, 100.00 %, 100.00 % | pass (added to PRs) |
| `internal/domain/planning` | 69 / 0 / 0 (+1 timed out), 100.00 %, 100.00 % | 69 / 0 / 0 (+1 timed out), 100.00 %, 100.00 % | pass (already on PRs) |

No package was below the gate, so no threshold changed and no package is left out of the PR loop. The scores did not
move because wave 1 already killed every gremlins mutant; the new model tests add what gremlins does not generate
(21 hand mutants on state guards, events, persistence zones, aliasing and service idempotency, listed in PBT.md
"Mutation check").

Timed out (excluded from both ratios by gremlins): `planning/planner_placement.go:96:14` ARITHMETIC_BASE, the same
before and after. It turns a loop bound into one that never ends; on the CI runner the `ulimit -v` cap ends it, which
gremlins then counts as KILLED, so the CI killed count for planning can be one higher than the local one.

Run time: the model tests make the slotplan run longer (1 min 29 s before, about 10 min after on a loaded laptop where
planning alone also took 3x its usual time); the job timeout was raised from 15 to 30 minutes.

## Equivalent mutants

None.
