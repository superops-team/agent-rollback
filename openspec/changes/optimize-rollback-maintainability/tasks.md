## 1. Regression and Characterization Tests First

- [ ] 1.1 Add table-driven tests for `PruneCheckpoints` covering `KeepLast`, `KeepPinned`, `OlderThan`, and combined retention rules.
- [ ] 1.2 Add or tighten workspace enumeration tests proving default Git enumeration still includes tracked and eligible untracked files and falls back to filesystem walking when Git probing fails.
- [ ] 1.3 Add behavior assertions to `TestRealScenario_GitRepo` for tracked, untracked, and ignored-file handling.
- [ ] 1.4 Add behavior assertions to `TestRealScenario_DedupeEfficiency` proving identical files share object hashes across repeated checkpoints.
- [ ] 1.5 Add behavior assertions to `TestRealScenario_LargeFiles` proving large-file checkpoint and restore preserve byte-identical content.
- [ ] 1.6 Update `TestRealScenario_ManyCheckpoints` to assert checkpoint count and ordering without failing on wall-clock duration.

## 2. Workspace Enumeration Boundary

- [ ] 2.1 Introduce a minimal package-owned `FileEnumerator` abstraction or equivalent private seam.
- [ ] 2.2 Make `Store` use the default enumerator without changing `NewStore` or `NewDefaultStore` caller behavior.
- [ ] 2.3 Keep the current Git-first, filesystem-fallback behavior equivalent to `ListWorkspaceFiles`.
- [ ] 2.4 Use fake or controlled enumerators in tests only where they clarify failure or fallback behavior.

## 3. Prune Simplification

- [ ] 3.1 Remove the no-op preliminary pass from `PruneCheckpoints`.
- [ ] 3.2 Build protected IDs for `KeepLast` once from the newest-first checkpoint list.
- [ ] 3.3 Replace duplicated retention checks with a single `shouldDelete` predicate or equivalent helper.
- [ ] 3.4 Confirm pruning deletes the same checkpoint IDs as before for existing supported option combinations.

## 4. Test Signal and Fixture Cleanup

- [ ] 4.1 Replace log-only success criteria in benchmark scenario tests with deterministic assertions.
- [ ] 4.2 Keep timing and size measurements as `t.Logf` only where useful for local diagnostics.
- [ ] 4.3 Add package-local helper functions for exact-limit, over-limit, binary, and high-complexity patch fixture data.
- [ ] 4.4 Update existing patch guardrail tests to use helper-generated fixture data instead of repeated magic numbers.

## 5. Validation

- [ ] 5.1 Run `go test ./...`.
- [ ] 5.2 Run `go test -race ./...`.
- [ ] 5.3 Run `go vet ./...`.
- [ ] 5.4 Run `openspec validate optimize-rollback-maintainability --strict`.
- [ ] 5.5 Run `go test ./benchmark -bench=. -benchmem -run '^$'` and confirm timing remains benchmark-only guidance.

