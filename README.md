# agent-rollback

> **Golang native** — the undo button for AI agent workspaces.

`agent-rollback` captures content-addressed snapshots of your workspace before, during, and after any AI agent run, so you can restore any file — or the entire project — in one command. It works with or without a Git repo, is 100% local, and purpose-built for AI coding agent safety.

A Go CLI (`agent-rollback`) and a Go library (`github.com/superops-team/agent-rollback/rollback`). MIT-licensed, 100% local — no telemetry, no cloud sync.

## Features

- **Content-addressed storage** — identical files share one blob via SHA-256, ~zero disk overhead
- **Git-aware scanning** — uses `git ls-files` in Git repos, falls back to filesystem walk
- **State deduplication** — identical workspace states are not stored twice
- **Atomic writes** — temp file + rename for crash safety
- **Unified diff** — LCS-based line-level diff with context hunks
- **Selective revert** — revert a single operation's files without losing later unrelated edits
- **Operation log** — append-only `ops.jsonl` for full audit trail
- **Pin & Prune** — pin known-good checkpoints, auto-prune old ones with GC
- **Path safety** — checkpoint ID validation prevents path traversal

## Install

```bash
go install github.com/superops-team/agent-rollback/cmd/agent-rollback@latest
```

Or build from source:

```bash
git clone https://github.com/superops-team/agent-rollback.git
cd agent-rollback
go build -o agent-rollback ./cmd/agent-rollback/
```

## Quick Start

```bash
# 1. Initialize the store in your project
agent-rollback init

# 2. Create a checkpoint before risky work
agent-rollback checkpoint "before refactor"

# 3. Let your AI agent do its thing...

# 4. Made a mess? Roll back
agent-rollback list
agent-rollback revert cp-123456-before-refactor-abcd --yes

# 5. See what changed
agent-rollback diff cp-before cp-after --patch
```

## CLI Commands

| Command | Description |
|---|---|
| `init` | Initialize the rollback store |
| `checkpoint [label]` | Create a checkpoint |
| `list`, `ls` | List checkpoints (newest first) |
| `show <id>` | Show checkpoint details |
| `diff <from> [to]` | Diff between checkpoints |
| `revert <id>` | Restore workspace to checkpoint |
| `undo [count]` | Undo last N checkpoints |
| `pin <id> [name]` | Pin a checkpoint |
| `unpin <id>` | Unpin a checkpoint |
| `prune [opts]` | Delete old checkpoints |
| `log` | Show operation history |
| `search <query>` | Search checkpoints |
| `op revert <op-id>` | Selectively revert an operation |
| `gc` | Run garbage collection |
| `info` | Show store statistics |

### Global Options

- `--cwd <dir>` — working directory
- `--store <dir>` — store directory (default: `.agent-rollback/`)
- `--json` — output as JSON
- `--yes` — skip confirmations

## Storage Model

```
.agent-rollback/
├── checkpoints/<id>/manifest.json   # checkpoint manifests
├── objects/<sha-prefix>/<sha>       # content-addressed file blobs
└── ops.jsonl                        # append-only operation log
```

## Library Usage

```go
import "github.com/superops-team/agent-rollback/rollback"

store := rollback.NewDefaultStore("/path/to/workspace")
store.Initialize()

// Create checkpoint
manifest, err := store.CreateCheckpoint(rollback.CheckpointOptions{
    Label:  "before refactor",
    Source: "manual",
    Dedupe: true,
})

// Restore
manifest, err = store.RestoreCheckpoint(manifest.ID)

// Diff
diffs, err := store.DiffCheckpoints(fromID, toID)

// Undo
manifest, err = store.Undo(1)
```

## API Reference

### Core Types

- `Store` — storage engine
- `Manifest` — checkpoint manifest
- `FileEntry` — file/symlink entry
- `Metadata` — checkpoint metadata
- `DiffEntry` — file difference
- `Operation` — operation log entry

### Key Functions

- `NewDefaultStore(workspaceRoot)` — create store with default `.agent-rollback/`
- `NewStore(workspaceRoot, storeRoot)` — create store with custom path
- `CreateCheckpoint(opts)` — snapshot workspace
- `RestoreCheckpoint(id)` — restore workspace
- `ListCheckpoints()` — list all checkpoints
- `ShowCheckpoint(id)` — show single checkpoint
- `DiffCheckpoints(from, to)` — compute diff
- `Undo(count)` — undo last N checkpoints
- `PinCheckpoint(id, name)` / `UnpinCheckpoint(id)` — pin management
- `PruneCheckpoints(opts)` — prune old checkpoints
- `CollectGarbage()` — remove unreferenced objects
- `SearchCheckpoints(query)` — search by label/message
- `SelectiveRevert(opts)` — revert single operation

## Testing

```bash
go test ./rollback/ -v
```

## License

MIT
