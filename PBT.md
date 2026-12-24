# Property-based and fuzz tests

> Fleet rule: `.claude/rules/fleet/property-and-fuzz-testing.md`. Run: `make prop` (rapid, 1000 checks), `make fuzz-smoke` (every `Fuzz*`, 10s each).

## Fuzz targets (Go native fuzzing)

| Target | Package | Contract |
|---|---|---|
| `FuzzDecodeStrictAcceptsOnlyOneJSONValue` | `internal/adapters/inbound/a2a` | FuzzDecodeStrictAcceptsOnlyOneJSONValue: any bytes either decode or are rejected; an accepted document is one JSON value (trailing data, including a stray closing bracket, is never accepted), or empty (documented: an absent docume |
| `FuzzSkillArgs` | `internal/adapters/inbound/a2a` | FuzzSkillArgs: ANY argument bytes for the two read skills (and an unknown one) never panic and always get an answer: a result that belongs to the skill asked for, or a 400/404 problem. A 500 would mean a client-controlled value re |
| `FuzzParseSkillRequest` | `internal/adapters/inbound/a2a` | FuzzParseSkillRequest: any text a client puts in the first part either becomes a request that names a skill (and was valid JSON) or a 400 malformed-skill-request problem; it never panics. |
| `FuzzToolArguments` | `internal/adapters/inbound/mcp` | FuzzToolArguments: any argument values for the four read tools never panic and yield either a result or a client-error slug, never internal-error; a returned cursor is accepted back. |
| `FuzzParseForwardSlotsURI` | `internal/adapters/inbound/mcp` | FuzzParseForwardSlotsURI: an accepted URI names exactly one non-empty site and rebuilds to the same URI, so what a client sends is exactly what was parsed; everything else is an error. |
| `FuzzDecodeOptionalJSONAcceptsOnlyOneJSONValue` | `internal/adapters/inbound/http` | FuzzDecodeOptionalJSONAcceptsOnlyOneJSONValue: any request body either decodes or is rejected; an accepted body is exactly one JSON value (trailing data, including a stray closing bracket, is never accepted). |
| `FuzzContainsNULAgreesWithJSONStrings` | `internal/adapters/inbound/http` | FuzzContainsNULAgreesWithJSONStrings: containsNUL never panics on any bytes, and for a JSON string it agrees with the string itself (raw NUL byte or the \u0000 escape found; an escaped backslash followed by "u0000" is not a NUL). |
| `FuzzVelocityAfterParam` | `internal/adapters/inbound/http` | FuzzVelocityAfterParam: any cursor string never panics; an accepted cursor names a non-empty SKU with non-negative picks and units, and the cursor built from that row decodes to the same row. |
| `FuzzValidIdempotencyKey` | `internal/adapters/inbound/http` | FuzzValidIdempotencyKey: a key is valid exactly when it is 1..128 bytes of printable ASCII (0x20..0x7e). |
| `FuzzDecodeCursor` | `internal/adapters/inbound/http/page` | FuzzDecodeCursor: any string is either rejected with ErrInvalidCursor or decodes to a position with a non-empty id that re-encodes to a cursor decoding to the same position. |
| `FuzzLimitAndCursorQuery` | `internal/adapters/inbound/http/page` | FuzzLimitAndCursorQuery: any raw query string never panics the query readers, and Limit only ever returns a value inside 1..MaxLimit. |
| `FuzzConsumersHandleEventData` | `internal/adapters/inbound/kafka` | FuzzConsumersHandleEventData: a well-formed CloudEvents 1.0 envelope around ANY data payload never panics a consumer and never makes it return an error (the relocation consumer may return its poison marker). |
| `FuzzConsumersHandleRawMessage` | `internal/adapters/inbound/kafka` | FuzzConsumersHandleRawMessage: any bytes at all on a topic never panic a consumer and never make it return an error (a non-CloudEvent is logged and skipped). |
| `FuzzNew` | `internal/domain/packlevel` | FuzzNew: any inputs never panic; an accepted level has a non-blank sku and gtin, a known level, at least one unit per pack, a positive version and valid declared dimensions whose cube cannot overflow; a refused one is one of the d |
| `FuzzTokenConstructors` | `internal/domain/slotplan` | FuzzTokenConstructors: any string never panics a constructor; an accepted one is returned unchanged and is 1..64 runes without '/', whitespace or control characters; a refused one breaks one of those rules (or, for a plan id, the  |
| `FuzzParseMoveRef` | `internal/domain/slotplan` | FuzzParseMoveRef: any string never panics; an accepted ref names a valid plan, has a non-negative sequence and renders to a string that parses back to the same ref (leading zeros normalise, so the input itself need not be reproduc |

## Properties (pgregory.net/rapid)

| Test | Package | Property |
|---|---|---|
| `TestVelocityCursorRoundTripProp` | `internal/adapters/inbound/http` | TestVelocityCursorRoundTripProp: the cursor built after a row decodes to that same row, for every non-negative picks and units and every non-empty SKU. |
| `TestCursorRoundTripProp` | `internal/adapters/inbound/http/page` | TestCursorRoundTripProp: Decode(Encode(p)) == p for every position with a non-empty id. |
| `TestPagesConcatenateToTheFullListProp` | `internal/adapters/inbound/http/page` | TestPagesConcatenateToTheFullListProp: walking a keyset-ordered collection page by page returns every row once, in order, never more than `limit` per page, and ends on a page without a cursor. |
| `TestLimitProp` | `internal/adapters/inbound/http/page` | TestLimitProp: Limit accepts exactly the integers 1..MaxLimit and rejects everything else. |
| `TestCursorRoundTripProp` | `internal/application/usecases` | TestCursorRoundTripProp: DecodeCursor(EncodeCursor(id)) == id for every valid plan id; the empty cursor is the first page; a cursor that is not base64url of a valid plan id is ErrInvalidCursor. |
| `TestDecodeCursorAcceptsOnlyValidPlanIDsProp` | `internal/application/usecases` | TestDecodeCursorAcceptsOnlyValidPlanIDsProp: whatever string is sent, an accepted cursor names a valid plan id and re-encodes to a cursor that decodes to the same id; a refused one is ErrInvalidCursor. |
| `TestListPlansPagesPartitionTheFilteredPlansNewestFirstProp` | `internal/application/usecases` | TestListPlansPagesPartitionTheFilteredPlansNewestFirstProp: walking pages by next cursor yields every plan matching the filters exactly once, newest first (ties by id descending), in pages of at most limit and of exactly limit but |
| `TestListPlansRejectsBadQueriesProp` | `internal/application/usecases` | TestListPlansRejectsBadQueriesProp: a limit outside 1..MaxListLimit (0 = default), an unknown state and a malformed site are refused with their own errors; nothing else is. |
| `TestSkuVelocityPagesPartitionTheDemandCopyProp` | `internal/application/usecases` | TestSkuVelocityPagesPartitionTheDemandCopyProp: with ACTIVE and inactive lines, other sites and lines outside the window, the velocity pages walked by the keyset After cursor concatenate to exactly the model's per-SKU totals in (p |
| `TestDimsValidateAcceptsExactlyTheBoundedPositiveSetProp` | `internal/domain/packlevel` | TestDimsValidateAcceptsExactlyTheBoundedPositiveSetProp: every side in 1..MaxDimMM and weight in 1..MaxWeightG; for an accepted set the cube is the plain product and cannot overflow int64. |
| `TestNewAcceptsExactlyWellFormedLevelsProp` | `internal/domain/packlevel` | TestNewAcceptsExactlyWellFormedLevelsProp: blank sku or gtin (whitespace included), an unknown level, fewer than one unit per pack, a version below 1 and unbounded dimensions are refused; an accepted level carries its inputs, its  |
| `TestMeasureAppliesOnlyToItsGTINANewerVersionAndValidDimsProp` | `internal/domain/packlevel` | TestMeasureAppliesOnlyToItsGTINANewerVersionAndValidDimsProp: a stale version, another GTIN or invalid dimensions leave the level exactly as it was and report false; otherwise the version moves to the message's and the measurement |
| `TestRetireAppliesOnlyToItsGTINAndANewerVersionProp` | `internal/domain/packlevel` | TestRetireAppliesOnlyToItsGTINAndANewerVersionProp: a stale version or another GTIN leaves the level exactly as it was and reports false; otherwise the end date is recorded in UTC and the version moves to the message's. |
| `TestActiveAtIsAHalfOpenWindowProp` | `internal/domain/packlevel` | TestActiveAtIsAHalfOpenWindowProp: active from EffectiveFrom (inclusive) until EffectiveTo (exclusive); never before the start; open-ended without an end date. |
| `TestReplayInAnyOrderConvergesOnTheNewestVersionProp` | `internal/domain/packlevel` | TestReplayInAnyOrderConvergesOnTheNewestVersionProp: applying a set of declarations through Supersedes (and Carry) in any order, with duplicates, ends on the one with the greatest version; applying them again changes nothing. |
| `TestCarryKeepsAMeasurementOnlyForTheSameGTINProp` | `internal/domain/packlevel` | TestCarryKeepsAMeasurementOnlyForTheSameGTINProp: a re-declaration of the same GTIN keeps the measurement (as a copy); a new GTIN starts unmeasured. Effective is the measurement when there is one, else the declaration. |
| `TestPlanResultIsAValidSlotPlanProp` | `internal/domain/planning` | TestPlanResultIsAValidSlotPlanProp: whatever valid input, the proposal is one the SlotPlan aggregate accepts (distinct slots and SKUs, moves and unassigned entries consistent with the assignments). |
| `TestPlanPlacesEachCandidateExactlyOnceInRankOrderProp` | `internal/domain/planning` | TestPlanPlacesEachCandidateExactlyOnceInRankOrderProp: every SKU with picks is assigned or unassigned (never both, never twice), SKUs without picks appear nowhere, and both lists keep the candidate rank order. |
| `TestPlanFollowsTheDocumentedPlacementAlgorithmProp` | `internal/domain/planning` | TestPlanFollowsTheDocumentedPlacementAlgorithmProp: candidates are walked in rank order; each takes the slot it held before if that slot is still eligible and free (stickiness), else the best free eligible slot, and is unassigned  |
| `TestPlanAssignmentsAreEligibleAndExclusiveProp` | `internal/domain/planning` | TestPlanAssignmentsAreEligibleAndExclusiveProp: an assigned slot exists, belongs to one SKU only, matches the SKU's hazmat and temperature, is the right kind of face, and one handling unit fits it; a CASE face reports the whole ca |
| `TestPlanCasePickMaterialIsNeverEachPickedOnACaseFacilityProp` | `internal/domain/planning` | TestPlanCasePickMaterialIsNeverEachPickedOnACaseFacilityProp: when a CASE face exists, a SKU whose demand is whole cases and that has a case level is placed on a CASE face or not at all. |
| `TestPlanABCClassFollowsCumulativePickShareProp` | `internal/domain/planning` | TestPlanABCClassFollowsCumulativePickShareProp: the class of a candidate is decided by the share of all picks held by the candidates ranked before it: A below ClassAPercent, B below ClassBPercent, else C. |
| `TestPlanIgnoresInputOrderProp` | `internal/domain/planning` | TestPlanIgnoresInputOrderProp: the same demand and slots listed in any order give the identical proposal. |
| `TestPlanDoesNotMutateItsInputProp` | `internal/domain/planning` | TestPlanDoesNotMutateItsInputProp: planning leaves every input slice, map and pointee as it was, and planning twice gives the same answer. |
| `TestPlanIsAFixedPointOnItsOwnOutputProp` | `internal/domain/planning` | TestPlanIsAFixedPointOnItsOwnOutputProp: feeding a proposal back as the previous state changes nothing: the same assignments, no moves (the churn limit at its strongest). |
| `TestPlanMovesAreTheDiffAgainstPreviousProp` | `internal/domain/planning` | TestPlanMovesAreTheDiffAgainstPreviousProp: a move exists for a SKU exactly when its slot differs from the previous one (Assign: none before; Relocate: another; Vacate: it lost its slot), and only then. |
| `TestPlanRefusesExactlyTheInvalidInputsProp` | `internal/domain/planning` | TestPlanRefusesExactlyTheInvalidInputsProp: thresholds outside 1 <= A <= B <= 100, negative or empty demand, duplicate SKUs or slot codes and an empty slot code are refused with their own error and an empty result; every other inp |
| `TestPlanRefusesARankingThatBreaksItsContractProp` | `internal/domain/planning` | TestPlanRefusesARankingThatBreaksItsContractProp: a policy that drops a slot, repeats one or invents one is an error, never a silently wrong plan. |
| `TestGCDOfIsTheGreatestCommonDivisorOfThePositivesProp` | `internal/domain/planning` | TestGCDOfIsTheGreatestCommonDivisorOfThePositivesProp: 0 without a positive value, otherwise a divisor of every positive value that no larger number divides, whatever the order and whatever non-positive values mix in. |
| `TestSlotPlanLifecycleModelProp` (+ `...PropCoverage`) | `internal/domain/slotplan` | Model-based (wave 2): one SlotPlan through arbitrary Approve / Reject / Supersede / Restore / MatchRef / MatchBins / Progress sequences, legal and illegal, against an independent lifecycle model; every return value, error, event and the persisted form are predicted. |
| `TestPackLevelViewModelProp` (+ `...PropCoverage`) | `internal/domain/packlevel` | Model-based (wave 2): one stored pack level through declarations (New, Supersedes, Carry), measurements, retirements and observations (ActiveAt, Effective), with invalid, stale and other-GTIN messages. |
| `TestSlottingServiceModelProp` (+ `...PropCoverage`) | `internal/application/usecases` | Model-based (wave 2): GeneratePlan / ApprovePlan / RejectPlan / RecordRelocation / GetPlan.View over the in-memory adapters and the real CloudEvents encoder; plan lifecycle across the plans of a site, the published CloudEvents (type, subject, count, payload), consumer idempotency and execution progress. |
| `TestTokenConstructorsAcceptExactlyValidTokensProp` | `internal/domain/slotplan` | TestTokenConstructorsAcceptExactlyValidTokensProp: a valid token comes back unchanged; a token with one forbidden rune injected anywhere, one over 64 runes, or an empty one is refused. PlanID additionally needs the "plan-" prefix  |
| `TestTokenLengthBoundaryProp` | `internal/domain/slotplan` | TestTokenLengthBoundaryProp: 64 runes (not bytes) is the largest accepted token. |
| `TestPlanIDPrefixRuleProp` | `internal/domain/slotplan` | TestPlanIDPrefixRuleProp: only "plan-" followed by something is a plan id. |
| `TestNewWindowAcceptsExactlyOrderedNonZeroInstantsProp` | `internal/domain/slotplan` | TestNewWindowAcceptsExactlyOrderedNonZeroInstantsProp: from < to and neither zero; the result is in UTC and holds the same instants. |
| `TestMoveRefRoundTripProp` | `internal/domain/slotplan` | TestMoveRefRoundTripProp: String and ParseMoveRef are inverse over every valid ref. |
| `TestParseMoveRefRejectsMalformedSequenceProp` | `internal/domain/slotplan` | TestParseMoveRefRejectsMalformedSequenceProp: a sign, a blank or a non-digit in the sequence part is never a ref. |
| `TestGenerateAcceptsOnlyConsistentPlansProp` | `internal/domain/slotplan` | TestGenerateAcceptsOnlyConsistentPlansProp: whatever shape a proposal has, an accepted plan keeps every documented invariant (a slot holds one SKU, a SKU is in one slot, moves and unassigned entries agree with the assignments, con |
| `TestProgressCountsDistinctExecutedMovesProp` | `internal/domain/slotplan` | TestProgressCountsDistinctExecutedMovesProp: MovesExecuted is the number of distinct in-range positions that have an execution (executions out of range are ignored), the quantity of a move is the sum of its executions and its last |
| `TestMatchRefAndMatchBinsAgreeOnAMoveProp` | `internal/domain/slotplan` | TestMatchRefAndMatchBinsAgreeOnAMoveProp: for an Approved plan, the relocation that carries out a move (its SKU and the bins its kind fixes: Relocate both, Assign only the slot it fills, Vacate only the slot it empties) is matched |
| `TestNewRelocationRequiresEveryFieldProp` | `internal/domain/slotplan` | TestNewRelocationRequiresEveryFieldProp: an accepted relocation had non-blank identifiers, quantity >= 1 and an instant; the result is in UTC. |

## Model-based coverage

Wave 2 of the fleet rule (`.claude/rules/fleet/property-and-fuzz-testing.md`): every domain package is classified; every
stateful one (class A) has a model-based rapid test, and the main use-case service has one over the in-memory adapters.

| Package | Class | Test | What the model holds and checks |
|---|---|---|---|
| `internal/domain/slotplan` | A: the `SlotPlan` aggregate (Generate, Approve, Reject, Supersede; Restore; MatchRef, MatchBins, Progress) | `TestSlotPlanLifecycleModelProp` (upgraded from wave 1) | State, version and decision stamps; the expected proposal (sorted by SKU, zero pick unit read as EACH) and the identity written as literals, never read back from the aggregate. Illegal commands for the state (approve/reject a non-Draft, supersede a non-Approved, an invalid or self `supersedes`, a reason over 500 runes) are asserted with `errors.Is` and must leave the snapshot unchanged and raise no event. Every event is compared whole (`SlotPlanGenerated`, `SlotPlanApproved` with the full map and moves, `SlotPlanRejected`). The invariant restores the model's own snapshot; the `restore` action re-zones every instant the way a store might return it and continues on the restored plan. Matching is predicted per state (Draft/Rejected: plan-not-approved; Approved and Superseded: released). |
| `internal/domain/packlevel` | A: the `PackLevel` of the local pack-level view (New + Supersedes + Carry, Measure, Retire) | `TestPackLevelViewModelProp` (new) | The stored level of one (SKU, CASE) as the consumers chain the calls; a declaration is the next valid one with at most one fault injected (blank SKU or GTIN, unknown level, units, version, dims, each refused with its own error); stale versions and another GTIN leave the level as it was; a measurement survives a re-declaration of the same GTIN only; instants in UTC; the caller's dims are copied; the old value is never mutated; ActiveAt is `[from, to)` probed at +-1 ns. PackLevel has no Snapshot/Restore (it is a plain value); the invariant compares the whole struct with the model. |
| `internal/domain/planning` | B: the pure planner (and `GCDOf`) | wave-1 properties (unchanged) | Invariants, postconditions, a reference walk of the documented placement algorithm, metamorphic input order, idempotence (fixed point), refusals. No gap found. |
| `internal/application/usecases` | service | `TestSlottingServiceModelProp` (new) | See below. |

**Service model.** GeneratePlan, ApprovePlan, RejectPlan, RecordRelocation and GetPlan.View run over the in-memory
repositories (every store a unit-of-work participant, so a refusal provably changes nothing) and the REAL Kafka encoder;
every outbox row is decoded with `cloudevents.Decode`. The model holds each plan's site, state and version, the site's
current plan (approving supersedes it in the same unit of work), the claimed CloudEvents ids, the recorded executions
and the exact list of published CloudEvents (type, subject); `SlotPlanApproved` data must name the superseded plan and
carry the plan's moves, `SlotPlanRejected` the trimmed reason. Relocations are predicted on both paths (move reference,
else SKU and bins on the current plan) with every unmatched reason, an invalid fact (nothing claimed), a redelivered
CloudEvents id (duplicate, nothing recorded) and a relocation id recorded before under another event id (duplicate).
A `demand` action changes the demand copy so later plans relocate and vacate. The moves of a plan are taken from the
generated plan (the planner has its own properties) and then pinned: persisted, published and matched exactly so.

**Idempotency-Key.** The REST `Idempotency-Key` guard (`RequireIdempotencyKey`) is bound to `*pgxpool.Pool` and has no
in-memory store, so it cannot run over in-memory adapters; its replay, reuse (409) and replay classes stay covered by
the testcontainers suites (`idempotency_*_integration_test.go`). The idempotency key the service model checks is the
consumer's: the CloudEvents id claim and the relocation id.

**Generator coverage.** Each model test has a `...PropCoverage` twin asserting that every action ran and every state and
outcome was reached at rapid's default 100 checks (the service twin pools three `rapid.Check` runs into one counter,
about 30 required outcomes). Each twin passed 200-300 repetitions in a row (`go test -run Coverage -count=300`).

## Not covered, and why

- The outbox relay, the idempotency middleware and the Postgres adapters: example, BDD and integration (testcontainers) tests cover them; the write use cases are covered by the service model above.
- The REST handlers and the A2A/MCP response mappers (`toSlotPlan`, `toForwardSlots`, ...) are field-by-field copies, covered by example tests; the argument decoders in front of them are fuzzed.
- The analytics projection (`internal/analytics/report`) behind the AnalyticsConsumer: the consumer is fuzzed over a never-failing projection, the projection itself has its own example tests.

## Findings

- Fixed (own commit, with `{}}` crasher seeds under `testdata/fuzz/`): `decodeOptionalJSON` (REST) and `decodeStrict` (A2A) used `dec.More()` to reject trailing data; it is false before a closing `}` or `]`, so a body like `{}}` was accepted. The second token must now be `io.EOF`.

## Observations (behaviour kept, for the owner)

- The relocation consumer (`NewStockConsumerForTopic`, `DeadLetterInvalid`) returns its poison marker for a `StockRelocated` that can never be applied (ADR 0010). `FuzzConsumersHandleEventData` allows exactly that one error for that one consumer; every other consumer must return nil.
- **Fixed in the PR `fix/slotting-cases-capacity-bound`: `planning.casesCapacity` converted an unbounded float to `int64`.** A slot whose `maxVolumeM3`/`maxWeightKg` was absurdly large (about 1e300) saturated to `MaxInt64` on arm64 and was implementation-defined elsewhere (a negative capacity makes `slotplan.Generate` refuse the plan). Slot capacities are now bounded at 1e9 kg and 1e6 m3 (`planning.MaxSlotWeightKg`/`MaxSlotVolumeM3`, so a case count stays an exact integer below 2^53): the layout consumer refuses a larger or NaN capacity like a negative one (`ErrInvalidEvent`, dead-lettered, not applied) and `Planner.Plan` refuses such a slot with `ErrInvalidSlot`. `TestPlanRefusesExactlyTheInvalidInputsProp` draws such slots; `TestAbsurdSlotCapacityIsRefusedNotConverted` pins the boundary count.
- `packlevel.PackLevel.Retire` accepts an end date before `EffectiveFrom` (product-master's data): the level then is never active. The model draws such ends and pins exactly that (`ActiveAt` false everywhere). No contract says it should be refused.
- `packlevel.PackLevel.ActiveAt` on the zero value (nothing stored) is true at the zero instant: callers only ask a level the view reported as found, so the model never asks an absent one.
- `slotplan.ParseMoveRef` normalises leading zeros in the sequence (`plan-1:007` parses to seq 7, which renders `plan-1:7`). The fuzz target therefore pins the round trip through the rendered form, not byte identity of the input.

## Mutation check

Each property and fuzz target was checked by breaking the code under test (41 mutants: lifecycle guards, token and pack-level rules, planner eligibility, stickiness and class boundaries, pagination, consumer error classification, decoders); every mutant fails at least one test.

- cloudevents.Decode tolerates member order and numbers beyond float64 inside `data` (harness-template decision 0003): the SDK failed the envelope, dropped the members after `data` or cut `data` short, so a valid event was rejected as not-a-CloudEvent. `cloudevents_order_test.go` pins it.

Wave 2: 21 hand mutants against the three model tests (run with `go test -overlay`, the tree untouched): lifecycle guards (`Approve` from Rejected only, the reject-reason boundary, `Supersede` without a version bump, `Restore` keeping the store's zone, `SlotPlanApproved` without moves), execution (Superseded not released, Vacate bins ignored, executed-move count), pack levels (the version boundary of Measure, Carry across GTINs, Retire end not in UTC, aliased declared dims, a closed `ActiveAt` end, invalid measured dims, a whitespace GTIN) and the service (approve without `supersedes`, a relocation-id duplicate recorded as applied, the source ref not trimmed, a redelivered CloudEvents id re-processed, the lookback boundary, the previous plan not superseded). All 21 are killed, each with a shrunk counterexample.
