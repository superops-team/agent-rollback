## ADDED Requirements

### Requirement: Workspace enumeration is isolated behind a package-owned boundary
The system SHALL preserve the current default workspace file discovery behavior while allowing checkpoint code to depend on a minimal file-enumeration boundary instead of directly owning Git CLI probing.

#### Scenario: Default enumeration in a Git repository
- **WHEN** a checkpoint is created in a Git repository containing tracked files and eligible untracked files
- **THEN** the system SHALL include both tracked files and eligible untracked files in the checkpoint
- **AND** the system SHALL continue respecting `.gitignore` through the Git-backed enumeration path

#### Scenario: Git probing is unavailable or fails
- **WHEN** Git-backed enumeration cannot run successfully
- **THEN** the system SHALL fall back to filesystem enumeration
- **AND** checkpoint creation SHALL still discover regular files and symlinks that are not in excluded directories

#### Scenario: Existing constructors remain compatible
- **WHEN** callers use existing store constructors without providing an enumerator
- **THEN** the system SHALL use the default Git-first, filesystem-fallback enumerator
- **AND** existing public Go call sites SHALL continue compiling without source changes

### Requirement: Pruning retention logic is expressed once
The system SHALL decide checkpoint pruning through a single clear retention predicate or equivalent structure that combines keep-last, keep-pinned, and older-than rules without dead preliminary passes.

#### Scenario: Keep newest checkpoints
- **WHEN** pruning runs with `KeepLast` greater than zero
- **THEN** the newest `KeepLast` checkpoints SHALL be protected from deletion
- **AND** older unprotected checkpoints SHALL remain eligible for deletion according to the other options

#### Scenario: Keep pinned checkpoints
- **WHEN** pruning runs with `KeepPinned` enabled
- **THEN** pinned checkpoints SHALL be protected from deletion
- **AND** unpinned checkpoints SHALL remain eligible for deletion according to `KeepLast` and `OlderThan`

#### Scenario: Age threshold is configured
- **WHEN** pruning runs with `OlderThan` greater than zero
- **THEN** checkpoints newer than or equal to that age threshold SHALL be protected from deletion
- **AND** checkpoints older than that threshold SHALL be deleted only if they are not otherwise protected

#### Scenario: No age threshold is configured
- **WHEN** pruning runs with `OlderThan` equal to zero
- **THEN** all checkpoints not protected by `KeepLast` or `KeepPinned` SHALL be eligible for deletion

### Requirement: Real-scenario tests assert behavior rather than only logging diagnostics
The system SHALL keep integration-style real-scenario tests deterministic by using functional assertions as pass/fail oracles and treating timing or byte-size measurements as diagnostics only.

#### Scenario: Git repository scenario is tested
- **WHEN** the Git repository scenario test runs with Git available
- **THEN** it SHALL assert expected checkpoint membership for tracked, eligible untracked, and ignored files
- **AND** it SHALL NOT pass solely because checkpoint creation returned no error

#### Scenario: Dedupe scenario is tested
- **WHEN** repeated checkpoints contain many identical files
- **THEN** the test SHALL assert that identical file entries share the same object hash
- **AND** the test SHALL assert object reuse across repeated checkpoints without relying only on logged store size

#### Scenario: Large-file scenario is tested
- **WHEN** a checkpoint includes a large regular file and that file is later modified or removed
- **THEN** restoring the checkpoint SHALL recreate byte-identical large-file content
- **AND** timing output, if logged, SHALL NOT determine test pass or fail

### Requirement: Unit tests do not fail based on wall-clock benchmark thresholds
The system SHALL keep performance timing checks in benchmarks or diagnostics, not as hard-coded unit-test failure thresholds.

#### Scenario: Many checkpoints scenario is tested
- **WHEN** a scenario creates and lists many checkpoints
- **THEN** the test SHALL assert the expected checkpoint count and ordering semantics
- **AND** the test SHALL NOT fail solely because listing exceeded a fixed wall-clock duration on the current machine

#### Scenario: Benchmark suite reports timing
- **WHEN** developers need timing evidence for checkpoint, restore, list, search, diff, patch, or GC behavior
- **THEN** they SHALL use the benchmark suite or diagnostic logs
- **AND** those timing measurements SHALL NOT become CI pass/fail SLOs in this change

### Requirement: Patch guardrail test fixtures are centralized
The system SHALL avoid repeating patch guardrail magic numbers across tests by deriving boundary fixtures from package-local helpers or equivalent centralized test fixtures.

#### Scenario: Exact patch limits are tested
- **WHEN** tests need content exactly at the patch byte or line limits
- **THEN** the test data SHALL be produced by helper functions that derive from the package's patch guardrail constants
- **AND** changing a private patch guardrail constant SHALL require updating the helper behavior, not multiple scattered magic numbers

#### Scenario: Over-limit and high-complexity patch cases are tested
- **WHEN** tests need oversized, high-line-count, binary, or high-LCS-complexity inputs
- **THEN** those inputs SHALL be created through centralized helper functions
- **AND** the assertions SHALL continue checking the user-visible skipped-patch reasons

#### Scenario: Patch limits remain private
- **WHEN** test fixtures are centralized
- **THEN** the production patch limit constants SHALL remain private implementation details
- **AND** no new CLI flags or public Go API options for patch limits SHALL be introduced by this optimization change

