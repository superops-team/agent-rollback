## Why

The rollback hardening pass closed correctness and safety blockers. The Brooks-Lint health review then identified maintainability issues that are not production blockers but will slow the next round of changes if left in place: Git CLI probing is embedded in the core workspace enumeration path, pruning contains a dead first pass, benchmark scenario tests rely on logs instead of assertions, one test uses a wall-clock timing gate, and patch-limit fixtures are coupled to private constants by duplicated magic values.

This change is worth doing now because the repository is still small and the safety work is fresh. A focused optimization round can improve boundaries and test signal without changing user-facing CLI behavior or the checkpoint format.

## What Changes

- Extract workspace file enumeration behind a small interface so core checkpoint logic does not directly own Git CLI probing from `rollback/workspace.go:23` and `rollback/workspace.go:32`.
- Simplify `PruneCheckpoints` by replacing the current no-op preliminary pass at `rollback/checkpoint.go:445` with a single deletion predicate that combines keep-last, keep-pinned, and older-than rules.
- Convert log-only benchmark scenario tests into deterministic behavior assertions, especially the Git-repo, dedupe, and large-file scenarios around `benchmark/benchmark_test.go:342`, `benchmark/benchmark_test.go:373`, and `benchmark/benchmark_test.go:534`.
- Remove the wall-clock pass/fail threshold from `TestRealScenario_ManyCheckpoints` at `benchmark/benchmark_test.go:415`; keep timing information as logs or benchmarks only.
- Centralize patch-limit test fixtures so tests do not repeat private guardrail constants from `rollback/diff.go:10` in multiple places.

## Capabilities

### New Capabilities

- `rollback-maintainability`: covers workspace enumeration boundaries, pruning clarity, deterministic benchmark scenario assertions, non-flaky performance tests, and patch guardrail fixture reuse.

### Modified Capabilities

- `rollback-safety`: no behavior change. Existing rollback safety requirements remain intact and should continue passing.

## Impact

- Affected code:
  - `rollback/workspace.go`: introduce a narrow enumerator boundary and keep Git/filesystem enumeration behavior equivalent.
  - `rollback/store.go` or constructor area: allow `Store` to use the default enumerator while tests may inject alternatives if needed.
  - `rollback/checkpoint.go`: simplify `PruneCheckpoints` without changing pruning semantics.
  - `rollback/diff.go` and `rollback/rollback_test.go`: add test-facing fixture helpers or package-local helper functions for patch guardrail boundaries without exposing public API knobs.
  - `benchmark/benchmark_test.go`: replace log-only checks and wall-clock failures with functional assertions.
- APIs:
  - Existing public Go methods and CLI commands remain source-compatible.
  - Any new interface should be minimal and package-owned; avoid forcing callers to configure it for normal use.
- Dependencies:
  - No new external Go dependencies.

