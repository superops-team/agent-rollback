## 1. Regression Tests First

- [x] 1.1 Add a unit test proving `SelectiveRevert` uses the chronological preceding checkpoint for a middle operation.
- [x] 1.2 Add a unit test proving newest-operation selective revert finds the nearest older checkpoint instead of failing because logs are newest-first.
- [x] 1.3 Add a unit test proving first-operation selective revert returns a clear error and does not mutate the workspace.
- [x] 1.4 Add a unit test proving unsupported operation types cannot be selectively reverted and do not mutate the workspace.
- [x] 1.5 Add a unit test proving a touched file deleted after the target operation is reported as a conflict when force is false.
- [x] 1.6 Add a unit test proving restore with a missing object fails before deleting, overwriting, creating parent directories, or creating workspace files.
- [x] 1.7 Add a unit test proving restore with a hash-mismatched object fails before mutating the workspace.
- [x] 1.8 Add a unit test proving restore with an unsafe manifest path fails before mutating the workspace.
- [x] 1.9 Add a unit test proving invalid symlink entries fail preflight without object-store symlink reads or workspace mutation.
- [x] 1.10 Add unit tests proving large, high-line-count, high-complexity, and binary files are summarized instead of sent through unbounded LCS patch generation.
- [x] 1.11 Add boundary tests proving files exactly at 1 MiB and exactly 20,000 lines remain eligible for patch generation.
- [x] 1.12 Add a CLI-level or command-level test proving `diff --patch` emits skipped-patch summaries and still emits eligible small-file patches.

## 2. Selective Revert Correctness

- [x] 2.1 Update `rollback.SelectiveRevert` to resolve operation history in chronological order without changing `OpsLog.List()` display order.
- [x] 2.2 Reject selective revert for operations other than `checkpoint.created` and `checkpoint.restored` with a clear unsupported-operation error.
- [x] 2.3 Ensure conflict detection compares current files against the target operation's after-state and treats missing current files as conflicts when force is false.
- [x] 2.4 Ensure dry-run reports the same files and conflicts as apply mode without writing files.
- [x] 2.5 Ensure force mode restores only files from the target operation diff and reports restored, skipped, and conflicted files consistently.

## 3. Restore Preflight and Failure Safety

- [x] 3.1 Add a read-only restore preflight helper that validates manifest schema, workspace-safe paths, file object presence, object hash integrity, and symlink `Target` entries.
- [x] 3.2 Call preflight at the start of `RestoreCheckpoint` before listing current files for deletion, creating parent directories, writing target files, or appending ops.
- [x] 3.3 Ensure preflight failures return category and affected path/hash when available.
- [x] 3.4 Ensure `checkpoint.restored` is appended only after all restore writes complete successfully.
- [x] 3.5 Preserve existing successful restore behavior for regular files, symlinks, modes, and deleted extra files.

## 4. Patch Generation Guardrails

- [x] 4.1 Add private default maximum byte, line-count, and LCS-complexity limits: 1 MiB, 20,000 lines per file, and 2,000,000 cells per file pair.
- [x] 4.2 Update patch formatting so oversized, high-line-count, high-complexity, and binary files produce explicit skipped-patch summaries instead of an unbounded patch attempt.
- [x] 4.3 Keep diff summary behavior unchanged for added, deleted, and modified files.
- [x] 4.4 Avoid breaking existing small-file `UnifiedDiff` behavior and tests.
- [x] 4.5 Keep patch limits out of the public CLI and Go API for this change.

## 5. Performance Guidance and Validation

- [x] 5.1 Update benchmark documentation or README guidance with current measured guardrails and suitability guidance for high-frequency checkpoints; do not add benchmark timing SLOs as CI pass/fail gates.
- [x] 5.2 Run `go test ./...` and confirm all unit/integration tests pass.
- [x] 5.3 Run `go test -race ./...` and confirm no data races are reported.
- [x] 5.4 Run `go vet ./...` and confirm no vet findings are reported.
- [x] 5.5 Run `go test ./benchmark -bench=. -benchmem -run '^$'` and capture checkpoint, restore, diff, patch, list, search, and GC metrics.
