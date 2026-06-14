## Context

`agent-rollback` is a local Go CLI and library for content-addressed workspace checkpoints. The current implementation already has a compact model: `Store` owns checkpoint manifests and objects, `OpsLog` records operations, `RestoreCheckpoint` applies a manifest to the workspace, and `SelectiveRevert` restores only files touched by one operation.

The review found three production blockers:

1. `SelectiveRevert` reads `ListOps()` newest-first but searches as if it were oldest-first. This can select a future checkpoint as the previous state.
2. `RestoreCheckpoint` deletes files before validating all objects and paths required for the target checkpoint. A missing object can leave the workspace half-restored.
3. Patch generation uses an in-memory LCS table. This is fine for small text files, but has no guardrail for large files or huge line counts.

## Goals / Non-Goals

**Goals:**

- Make selective revert choose the correct chronological baseline.
- Make restore fail before destructive writes when the target checkpoint is invalid.
- Make restore failures explicit and not recorded as successful operations.
- Bound patch generation resource use.
- Add tests that would have caught the review findings.
- Keep the existing public API source-compatible for current callers.

**Non-Goals:**

- Rewriting the storage engine.
- Adding external dependencies.
- Implementing cloud sync, encryption, compression, or multi-process locking.
- Replacing the diff algorithm for all cases. This change only adds safe bounds and can optimize internals where low-risk.
- Changing the checkpoint manifest schema unless a backward-compatible field is required.

## Decisions

### Decision 1: Normalize operation chronology inside selective revert

`OpsLog.List()` can keep returning newest-first for display. `SelectiveRevert` will not depend on that display ordering. It will create an oldest-first view before resolving the target operation.

Algorithm:

1. Load `ops := s.ListOps()`.
2. Reverse into chronological order, or iterate the returned slice backwards.
3. Find the index whose `op.ID == opts.OpID`.
4. Reject the target operation unless its type is `checkpoint.created` or `checkpoint.restored` and it has a checkpoint ID.
5. Walk backward from `index - 1` to find the nearest operation whose type is `checkpoint.created` or `checkpoint.restored` and has a checkpoint ID.
6. Use that checkpoint as `prevManifest`.
7. Use the target operation's checkpoint as `manifest`.

Alternative considered: change `OpsLog.List()` to oldest-first. Rejected because list/log UI currently expects newest-first output and changing it would create user-facing behavior churn.

### Decision 2: Add restore preflight before deleting or overwriting files

`RestoreCheckpoint` will validate the target checkpoint before mutating the workspace.

Preflight checks:

- Checkpoint ID is safe.
- Manifest schema version is supported.
- Every manifest path resolves within `workspaceRoot`.
- Every file entry has a non-empty object hash.
- Every referenced object exists and its bytes hash to the manifest hash.
- Every symlink entry has a non-empty `Target` string in the manifest. Symlink restore uses `FileEntry.Target`; it does not read symlink target content from the object store.

Preflight is read-only with respect to the workspace. It validates that target paths are safe, but it does not create parent directories, temp files, regular files, symlinks, or operation log entries. Parent directories are created later during the write phase only after preflight succeeds.

The first implementation can read objects during preflight. That duplicates some I/O during restore, but it gives a simple correctness boundary. If performance becomes a problem, a later change can cache preflight object metadata or stream object verification into a staging layer.

Alternative considered: write a full staging copy of the entire target workspace, then swap directories. Rejected for now because it changes more behavior, doubles disk usage during restore, and is harder on cross-platform filesystem semantics. Preflight removes the highest-risk failure class without a full engine rewrite.

### Decision 3: Only record restore success after all writes complete

The operation log is an audit trail. A `checkpoint.restored` entry must mean the restore succeeded. Preflight failures and write-time failures will return errors and not append `checkpoint.restored`.

Alternative considered: append failed operations with a separate type. Deferred because the current log model tracks state-changing operations. Failure telemetry can be added later without changing this safety fix.

### Decision 4: Bound patch generation by size and line count

Introduce private package default patch limits:

- Maximum bytes per file for LCS patch: 1 MiB.
- Maximum lines per file for LCS patch: 20,000.
- Maximum LCS work estimate per file pair: 2,000,000 old-line × new-line cells.

Files above either limit will be summarized as skipped for patch generation. Binary files will also be summarized as skipped. Diff summaries still work because manifest comparison is hash-based. These limits are intentionally private constants in the first implementation; public configuration is out of scope until usage proves the API shape.

Alternative considered: replace LCS with Myers diff immediately. Rejected for this change because the urgent production risk is unbounded resource use. A bounded LCS path plus tests is smaller and safer.

## Risks / Trade-offs

- Preflight reads objects before restore, then restore reads them again → Accept for safety. Mitigate later with streaming or caching if benchmark evidence shows unacceptable overhead.
- Restore can still fail after preflight due to race conditions, disk full, permissions, or external writes → Return path-specific errors and avoid success log entries. Full transactional restore remains out of scope.
- Patch limits can hide useful diffs for large text files → Emit explicit skipped-patch messages so users know why detail is missing.
- New errors can affect scripts that match exact stderr text → Keep existing command exit semantics, but document new error categories in tests and README guidance.

## Migration Plan

1. Add failing tests for selective revert ordering, restore preflight, and patch limits.
2. Implement selective revert chronological baseline selection.
3. Implement restore preflight helper and wire it into `RestoreCheckpoint`.
4. Implement patch generation limits and CLI/user-facing skipped-patch output.
5. Update benchmark guidance to classify high-frequency checkpoint suitability by measured workspace size without adding benchmark timing SLOs to CI.
6. Run `go test ./...`, `go test -race ./...`, `go vet ./...`, and benchmark suite.

Rollback strategy: revert the implementation commit. No persistent data migration is planned. Existing checkpoints and manifests remain readable.

## Closed Questions

- Default patch thresholds are fixed for this change at 1 MiB, 20,000 lines per file, and 2,000,000 LCS cells per file pair. Future tuning requires a separate change.
- Patch limits stay private package constants in this change. Public CLI or Go API configuration is explicitly out of scope.
