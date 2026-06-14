## ADDED Requirements

### Requirement: Selective revert uses the real preceding checkpoint
The system SHALL compute a selective revert only for operations of type `checkpoint.created` or `checkpoint.restored`, using the checkpoint state that immediately preceded the target operation in chronological operation history.

#### Scenario: Reverting an unsupported operation type
- **WHEN** the user requests selective revert for an operation whose type is not `checkpoint.created` or `checkpoint.restored`
- **THEN** the system SHALL return a clear unsupported-operation error that includes the operation ID and type
- **AND** the system SHALL NOT modify any workspace file

#### Scenario: Reverting a middle operation
- **WHEN** operation history contains checkpoint operations in chronological order `cp1`, `cp2`, `cp3` and the user reverts the operation that created `cp2`
- **THEN** the system SHALL compare `cp1` to `cp2` to determine files touched by the target operation
- **AND** the system SHALL NOT compare `cp3` to `cp2`

#### Scenario: Reverting the newest operation
- **WHEN** the user reverts the newest checkpoint operation and an older checkpoint operation exists
- **THEN** the system SHALL find the nearest older checkpoint operation as the previous state
- **AND** the system SHALL NOT fail with `no previous checkpoint found` solely because the target operation is newest-first in the log output

#### Scenario: Reverting the first checkpoint operation
- **WHEN** the target operation is the first checkpoint or restore operation in history
- **THEN** the system SHALL return a clear error that no previous checkpoint state exists
- **AND** the system SHALL NOT modify any workspace file

### Requirement: Selective revert preserves unrelated later edits by default
The system SHALL refuse a selective revert when any file touched by the target operation has diverged from the operation's after-state, unless the caller explicitly forces overwrite.

#### Scenario: Later unrelated file edit exists
- **WHEN** a file touched by the target operation differs from that operation's after-state and `Force` is false
- **THEN** the system SHALL report that file as a conflict
- **AND** the system SHALL NOT modify any workspace file

#### Scenario: Touched file was deleted after the target operation
- **WHEN** a file touched by the target operation existed in the operation's after-state but is missing from the current workspace and `Force` is false
- **THEN** the system SHALL report that file as a conflict with reason `missing-current-file`
- **AND** the system SHALL NOT recreate, delete, or overwrite any workspace file

#### Scenario: Force overwrite is enabled
- **WHEN** a file touched by the target operation differs from that operation's after-state and `Force` is true
- **THEN** the system SHALL restore only files included in the target operation diff
- **AND** the system SHALL report which files were restored and which files were skipped

### Requirement: Full restore performs destructive-operation preflight
The system SHALL validate the target checkpoint and all required objects before deleting, overwriting, or creating files in the workspace.

Preflight validation SHALL be read-only with respect to the workspace. It MAY read checkpoint manifests and content-addressed objects, but it SHALL NOT create parent directories, temporary files, symlinks, regular files, or operation log entries.

#### Scenario: Missing object before restore
- **WHEN** a checkpoint manifest references an object that is missing from the object store
- **THEN** restore SHALL fail during preflight
- **AND** the error category SHALL be `missing-object` and include the object hash
- **AND** restore SHALL NOT delete, overwrite, or create any workspace file

#### Scenario: Object hash mismatch before restore
- **WHEN** a checkpoint manifest references an object whose stored bytes do not hash to the manifest SHA-256
- **THEN** restore SHALL fail during preflight
- **AND** the error category SHALL be `hash-mismatch` and include the expected object hash
- **AND** restore SHALL NOT delete, overwrite, or create any workspace file

#### Scenario: Invalid target path before restore
- **WHEN** a checkpoint manifest contains a path that escapes the workspace root or is otherwise unsafe
- **THEN** restore SHALL fail during preflight
- **AND** the error category SHALL be `unsafe-path`
- **AND** restore SHALL identify the unsafe path in the error
- **AND** restore SHALL NOT delete, overwrite, or create any workspace file

#### Scenario: Invalid symlink entry before restore
- **WHEN** a checkpoint manifest contains a symlink entry with an empty target string
- **THEN** restore SHALL fail during preflight
- **AND** the error category SHALL be `invalid-symlink`
- **AND** restore SHALL NOT read a symlink target from the object store for that entry
- **AND** restore SHALL NOT delete, overwrite, or create any workspace file

#### Scenario: Valid checkpoint restore
- **WHEN** the target checkpoint passes preflight validation
- **THEN** restore SHALL make the workspace match the checkpoint's file set, file contents, symlink targets, and file modes
- **AND** restore SHALL record a `checkpoint.restored` operation after the restore succeeds

### Requirement: Restore failure is observable and recoverable
The system SHALL make restore failures explicit enough for users and automation to decide whether retry, repair, or manual recovery is needed.

Restore validation error categories SHALL include `invalid-checkpoint-id`, `unsupported-manifest-version`, `unsafe-path`, `missing-object`, `hash-mismatch`, `invalid-file-entry`, `invalid-symlink`, and `write-failed`.

#### Scenario: Preflight failure occurs
- **WHEN** restore fails before modifying the workspace
- **THEN** the returned error SHALL include the failed validation category and affected path or object hash when available
- **AND** no restore operation SHALL be appended to `ops.jsonl`

#### Scenario: Write-time failure occurs after preflight
- **WHEN** restore passes preflight but a write-time filesystem error occurs
- **THEN** the returned error SHALL identify the failed target path
- **AND** the system SHALL NOT append a successful `checkpoint.restored` operation

### Requirement: Patch generation has bounded resource use
The system SHALL avoid unbounded CPU or memory use when generating unified patches for large files or files with very many lines.

Default patch limits SHALL be private package constants: `maxPatchBytes = 1 MiB` per file, `maxPatchLines = 20000` per file, and `maxPatchComplexity = 2000000` LCS cells per file pair. A file exceeds patch limits when either old or new file content is larger than `maxPatchBytes`, either old or new file content contains more than `maxPatchLines` lines, or the old-line-count × new-line-count LCS work estimate exceeds `maxPatchComplexity`. These limits SHALL apply to `Store.FileDiff` and `Store.FullPatch`; `UnifiedDiff` MAY remain a low-level helper for already-bounded inputs.

#### Scenario: File exceeds patch limits
- **WHEN** `diff --patch` is requested for a file whose size, line count, or LCS work estimate exceeds the default patch limits
- **THEN** the system SHALL emit a summary that the patch was skipped for that file because it exceeds `maxPatchBytes`, `maxPatchLines`, or `maxPatchComplexity`
- **AND** the system SHALL continue producing summaries or patches for other files

#### Scenario: File is binary
- **WHEN** `diff --patch` is requested for a binary file
- **THEN** the system SHALL emit a summary that the patch was skipped for that file because binary patch output is not supported
- **AND** the system SHALL continue producing summaries or patches for other files

#### Scenario: File is within patch limits
- **WHEN** `diff --patch` is requested for a text file within configured patch limits
- **THEN** the system SHALL emit the unified diff with context hunks

### Requirement: Production performance guidance is measured and bounded
The system SHALL document measured local benchmark results and define suitability guidance for automatic checkpoints without turning benchmark timings into required CI pass/fail SLOs.

#### Scenario: Benchmark guardrails are run locally
- **WHEN** developers run the benchmark suite
- **THEN** benchmark output SHALL include checkpoint creation, restore, diff summary, patch generation, list, search, and garbage collection metrics
- **AND** the documented production guidance SHALL state which workspace sizes are suitable for high-frequency automatic checkpoints

#### Scenario: Large workspace exceeds high-frequency checkpoint guidance
- **WHEN** a workspace has at least 1000 files totaling about 100 MB
- **THEN** production guidance SHALL classify every-operation automatic checkpointing as unsuitable by default unless benchmark evidence from the target platform is recorded alongside the guidance

### Requirement: Core rollback safety paths are covered by tests
The system SHALL include regression tests for the behaviors that protect rollback correctness and workspace safety.

#### Scenario: Test suite covers selective revert ordering
- **WHEN** the unit test suite runs
- **THEN** it SHALL include a test proving selective revert uses the chronological preceding checkpoint for a middle operation
- **AND** it SHALL include a test proving newest-operation revert finds the nearest older checkpoint

#### Scenario: Test suite covers restore preflight
- **WHEN** the unit test suite runs
- **THEN** it SHALL include a test proving restore with a missing object fails without modifying workspace files
- **AND** it SHALL include a test proving restore with an unsafe path fails without modifying workspace files
- **AND** it SHALL include a test proving restore with a hash-mismatched object fails without modifying workspace files

#### Scenario: Test suite covers patch limits
- **WHEN** the unit test suite runs
- **THEN** it SHALL include a test proving large files are summarized instead of passed through unbounded LCS patch generation
- **AND** it SHALL include a boundary test proving files exactly at the byte and line limits are still eligible for patch generation
- **AND** it SHALL include a CLI-level or command-level test proving `diff --patch` prints skipped-patch summaries while still printing eligible small-file patches
