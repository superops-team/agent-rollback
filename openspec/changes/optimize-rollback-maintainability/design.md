## Context

`agent-rollback` now has stronger rollback correctness guarantees, but several implementation seams still make future changes harder than necessary. The main maintainability smells are structural coupling in workspace enumeration, dead code in pruning, and tests whose names imply behavior coverage while their only oracle is `t.Logf` output.

The goal of this change is not to add new product features. It is to make existing behavior easier to reason about, easier to test, and less flaky in CI while preserving the rollback-safety work already completed.

## Goals / Non-Goals

**Goals:**

- Keep workspace enumeration behavior compatible while isolating Git CLI probing behind a small boundary.
- Make `PruneCheckpoints` express its deletion rules once, without a no-op first pass.
- Make benchmark scenario tests assert observable behavior instead of only logging measurements.
- Remove wall-clock timing as a unit-test failure condition.
- Reduce duplicated test magic numbers for patch guardrail boundaries.
- Preserve all existing CLI behavior, manifest schema, and public method compatibility.

**Non-Goals:**

- Changing which files are included in checkpoints.
- Adding user-facing CLI flags for enumerator selection or patch limits.
- Replacing `git ls-files` with a different discovery strategy.
- Creating benchmark performance SLOs for CI.
- Rewriting the checkpoint storage engine.

## Decisions

### Decision 1: Introduce a minimal workspace enumerator boundary

Add a small interface for listing workspace files, for example:

```go
type FileEnumerator interface {
    ListWorkspaceFiles(workspaceRoot string) ([]WorkspaceFile, error)
}
```

The default implementation should preserve current behavior: use Git enumeration when the workspace is a Git repository and fall back to filesystem walking when Git is unavailable or fails. `Store` should continue to work with `NewStore` and `NewDefaultStore` without caller changes.

The interface should be introduced where it improves ownership. Core checkpoint code should depend on the abstraction; the concrete default enumerator can remain in `rollback/workspace.go` or move to a nearby file if that reads more clearly. Tests may use a fake enumerator only where it reduces filesystem setup or exercises failure behavior.

Alternative considered: split a new package for Git enumeration. Rejected for this pass because the project is small; a package split would add ceremony before there are multiple enumeration implementations outside tests.

### Decision 2: Rewrite pruning around a single predicate

`PruneCheckpoints` should compute protected checkpoint IDs once, then apply one `shouldDelete(cp)` predicate. The predicate should encode:

1. Keep pinned checkpoints when `KeepPinned` is true.
2. Keep the newest `KeepLast` checkpoints when `KeepLast > 0`.
3. If `OlderThan > 0`, delete only checkpoints older than the threshold.
4. If `OlderThan == 0`, delete every unprotected checkpoint.

This removes the current preliminary loop that performs checks but never populates `toDelete`. The rewritten code should be behavior-preserving and easier to unit test.

Alternative considered: leave pruning untouched because tests pass. Rejected because dead control flow invites future bugs when retention rules are extended.

### Decision 3: Make scenario tests use functional oracles

Tests named `TestRealScenario_*` should prove behavior. Timing and size measurements can remain as logs, but pass/fail should come from stable assertions.

Examples:

- Git repo scenario: assert both tracked and untracked eligible files appear in the checkpoint, and ignored files do not appear if an ignore fixture is created.
- Dedupe scenario: assert identical files reference one shared object hash across checkpoints and that object count is bounded; use store size only as supplementary information.
- Large file scenario: assert the 10 MiB file is captured, restored, and byte-identical after mutation; timing remains log-only.
- Many checkpoints scenario: assert exactly 200 checkpoints are listed newest-first, with expected labels or IDs; remove the `< 1s` unit-test failure.

Alternative considered: move all `TestRealScenario_*` tests into benchmarks. Rejected because several scenarios are valuable integration tests; only timing expectations belong in benchmarks.

### Decision 4: Centralize patch-limit fixtures without exporting configuration

Patch limits should remain private production defaults. Tests can avoid duplicated magic values by using package-local test helpers or helper functions that construct data relative to the private constants from the same package.

Preferred shape:

- Keep production constants private in `rollback/diff.go`.
- Add test helper functions in `rollback/rollback_test.go` or a `_test.go` helper file in package `rollback` that build exact-limit, over-limit, and high-complexity inputs from `maxPatchBytes`, `maxPatchLines`, and `maxPatchComplexity`.
- Do not add CLI flags or public Go API for patch limits in this optimization round.

Alternative considered: export patch limits so CLI and tests can share them. Rejected because exporting configuration would create API surface before users have asked for tunable patch limits.

## Risks / Trade-offs

- Adding an interface too early can create indirection. Keep it tiny and package-owned, and do not introduce factories beyond what tests need.
- Rewriting pruning can accidentally change retention semantics. Mitigate with table-driven tests before the refactor.
- More assertions in scenario tests can expose existing fixture assumptions, especially Git availability. Continue to skip only when Git itself is unavailable; otherwise assert behavior.
- Package-local test helpers can still depend on private constants. That is intentional for white-box boundary tests and avoids public API churn.

## Migration Plan

1. Add or tighten tests for pruning retention combinations and benchmark scenario behaviors.
2. Introduce the enumerator boundary while preserving default Git/filesystem behavior.
3. Refactor `PruneCheckpoints` to a single predicate and run existing/new retention tests.
4. Convert log-only scenario tests to assertions and remove wall-clock failure conditions.
5. Centralize patch-limit fixtures and update patch guardrail tests to use them.
6. Run `go test ./...`, `go test -race ./...`, `go vet ./...`, `openspec validate optimize-rollback-maintainability --strict`, and the benchmark suite.

Rollback strategy: revert the optimization commit. No data migration or checkpoint format migration is required.

## Closed Questions

- The enumerator boundary is internal/package-owned for this change; no public CLI or library configuration is added.
- Performance timings remain benchmark evidence, not unit-test pass/fail criteria.
- Patch limits remain private constants; this change only improves tests and fixture maintainability.

