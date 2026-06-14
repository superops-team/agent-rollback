package rollback

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// CheckpointOptions configures checkpoint creation.
type CheckpointOptions struct {
	Label    string
	Source   string // manual, hook, run, mcp, op-revert-safety
	Phase    string // before, after
	Prompt   string
	ToolName string
	Message  string
	Dedupe   bool // skip if state is identical to latest checkpoint

	// Session correlation fields (used by bingo integration).
	SessionID  string
	RunID      string
	TurnNumber int
}

// CreateCheckpoint snapshots the current workspace and stores it as a checkpoint.
func (s *Store) CreateCheckpoint(opts CheckpointOptions) (*Manifest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.EnsureStore(); err != nil {
		return nil, err
	}

	// Enumerate workspace files
	wsFiles, err := s.listWorkspaceFiles()
	if err != nil {
		return nil, fmt.Errorf("list workspace files: %w", err)
	}

	// Build file entries and store objects
	files := make(map[string]FileEntry, len(wsFiles))
	for _, wf := range wsFiles {
		entry := FileEntry{
			Type: wf.Type,
			Mode: uint32(wf.Mode & 0o777),
		}

		if wf.Type == "file" {
			data, err := ReadFileContent(s.workspaceRoot, wf.Path)
			if err != nil {
				continue // skip unreadable files
			}
			hash, err := s.WriteObject(data)
			if err != nil {
				return nil, fmt.Errorf("store object for %s: %w", wf.Path, err)
			}
			entry.SHA256 = hash
			entry.Size = int64(len(data))
		} else if wf.Type == "symlink" {
			hash, err := s.WriteSymlinkObject(wf.Target)
			if err != nil {
				return nil, fmt.Errorf("store symlink object for %s: %w", wf.Path, err)
			}
			entry.SHA256 = hash
			entry.Target = wf.Target
		}

		files[wf.Path] = entry
	}

	// Compute state hash for dedup
	stateHash := ComputeStateHash(files)

	// Dedup check
	if opts.Dedupe {
		latest := s.latestCheckpointNoLock()
		if latest != nil && latest.StateHash == stateHash {
			return latest, nil // identical state, return existing
		}
	}

	// Generate checkpoint ID
	id := CreateCheckpointID(opts.Label)

	// Build manifest
	manifest := &Manifest{
		ID:            id,
		CreatedAt:     time.Now().UTC(),
		SchemaVersion: SchemaVersion,
		WorkspaceRoot: s.workspaceRoot,
		StateHash:     stateHash,
		Metadata: Metadata{
			Label:      opts.Label,
			Source:     opts.Source,
			Phase:      opts.Phase,
			Prompt:     opts.Prompt,
			ToolName:   opts.ToolName,
			Message:    opts.Message,
			SessionID:  opts.SessionID,
			RunID:      opts.RunID,
			TurnNumber: opts.TurnNumber,
		},
		Files: files,
	}

	// Write manifest
	manifestDir := filepath.Join(s.CheckpointsDir(), id)
	if err := os.MkdirAll(manifestDir, 0o755); err != nil {
		return nil, fmt.Errorf("create checkpoint dir: %w", err)
	}

	manifestPath := filepath.Join(manifestDir, "manifest.json")
	if err := writeJSONAtomic(manifestPath, manifest); err != nil {
		return nil, fmt.Errorf("write manifest: %w", err)
	}

	// Record operation
	s.appendOpNoLock(Operation{
		Type: "checkpoint.created",
		Details: OpDetails{
			CheckpointID: id,
			StateHash:    stateHash,
			Metadata:     manifest.Metadata,
		},
	})

	return manifest, nil
}

// ListCheckpoints returns all checkpoints sorted by creation time (newest first).
func (s *Store) ListCheckpoints() ([]*Manifest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listCheckpointsNoLock()
}

func (s *Store) listCheckpointsNoLock() ([]*Manifest, error) {
	checkpointsDir := s.CheckpointsDir()
	if _, err := os.Stat(checkpointsDir); os.IsNotExist(err) {
		return nil, nil
	}

	entries, err := os.ReadDir(checkpointsDir)
	if err != nil {
		return nil, fmt.Errorf("read checkpoints dir: %w", err)
	}

	var manifests []*Manifest
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		id := entry.Name()
		manifestPath := filepath.Join(checkpointsDir, id, "manifest.json")
		var m Manifest
		if err := readJSONFile(manifestPath, &m); err != nil {
			continue // skip corrupt manifests
		}
		manifests = append(manifests, &m)
	}

	// Sort by creation time, newest first
	sort.Slice(manifests, func(i, j int) bool {
		return manifests[i].CreatedAt.After(manifests[j].CreatedAt)
	})

	return manifests, nil
}

// ShowCheckpoint returns a specific checkpoint by ID.
func (s *Store) ShowCheckpoint(id string) (*Manifest, error) {
	if err := RequireSafeCheckpointID(id); err != nil {
		return nil, err
	}
	manifestPath := filepath.Join(s.CheckpointsDir(), id, "manifest.json")
	var m Manifest
	if err := readJSONFile(manifestPath, &m); err != nil {
		return nil, fmt.Errorf("read checkpoint %s: %w", id, err)
	}
	if m.SchemaVersion != SchemaVersion {
		return nil, fmt.Errorf("checkpoint %s has unsupported schema version %d", id, m.SchemaVersion)
	}
	return &m, nil
}

// PinCheckpoint marks a checkpoint as pinned with a name.
func (s *Store) PinCheckpoint(id, name string) error {
	if err := RequireSafeCheckpointID(id); err != nil {
		return err
	}

	manifest, err := s.ShowCheckpoint(id)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	manifest.Metadata.Pinned = true
	manifest.Metadata.PinName = name

	manifestPath := filepath.Join(s.CheckpointsDir(), id, "manifest.json")
	if err := writeJSONAtomic(manifestPath, manifest); err != nil {
		return fmt.Errorf("write pinned manifest: %w", err)
	}

	s.appendOpNoLock(Operation{
		Type: "checkpoint.pinned",
		Details: OpDetails{
			CheckpointID: id,
			Metadata:     manifest.Metadata,
		},
	})

	return nil
}

// UnpinCheckpoint removes the pinned status from a checkpoint.
func (s *Store) UnpinCheckpoint(id string) error {
	if err := RequireSafeCheckpointID(id); err != nil {
		return err
	}

	manifest, err := s.ShowCheckpoint(id)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	manifest.Metadata.Pinned = false
	manifest.Metadata.PinName = ""

	manifestPath := filepath.Join(s.CheckpointsDir(), id, "manifest.json")
	if err := writeJSONAtomic(manifestPath, manifest); err != nil {
		return fmt.Errorf("write unpinned manifest: %w", err)
	}

	s.appendOpNoLock(Operation{
		Type: "checkpoint.unpinned",
		Details: OpDetails{
			CheckpointID: id,
		},
	})

	return nil
}

// DeleteCheckpoint removes a checkpoint and its manifest directory.
func (s *Store) DeleteCheckpoint(id string) error {
	if err := RequireSafeCheckpointID(id); err != nil {
		return err
	}

	manifestDir := filepath.Join(s.CheckpointsDir(), id)
	return os.RemoveAll(manifestDir)
}

// RestoreCheckpoint restores the workspace to match a checkpoint's file state.
func (s *Store) RestoreCheckpoint(id string) (*Manifest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	manifest, err := s.showCheckpointNoLock(id)
	if err != nil {
		return nil, err
	}
	if err := s.preflightRestore(id, manifest); err != nil {
		return nil, err
	}

	// Get current workspace files
	currentFiles, err := s.listWorkspaceFiles()
	if err != nil {
		return nil, fmt.Errorf("list current workspace files: %w", err)
	}

	// Delete files that don't exist in the target checkpoint
	for _, cf := range currentFiles {
		if _, exists := manifest.Files[cf.Path]; !exists {
			if err := DeleteFile(s.workspaceRoot, cf.Path); err != nil {
				return nil, fmt.Errorf("write-failed: delete file %s: %w", cf.Path, err)
			}
		}
	}

	// Restore files from the checkpoint
	for path, entry := range manifest.Files {
		if entry.Type == "file" {
			data, err := s.ReadObject(entry.SHA256)
			if err != nil {
				return nil, fmt.Errorf("read object for %s: %w", path, err)
			}
			if err := WriteFile(s.workspaceRoot, path, data, os.FileMode(entry.Mode)); err != nil {
				return nil, fmt.Errorf("write-failed: restore file %s: %w", path, err)
			}
		} else if entry.Type == "symlink" {
			if err := CreateSymlink(s.workspaceRoot, path, entry.Target); err != nil {
				return nil, fmt.Errorf("write-failed: restore symlink %s: %w", path, err)
			}
		}
	}

	// Record operation
	s.appendOpNoLock(Operation{
		Type: "checkpoint.restored",
		Details: OpDetails{
			CheckpointID: id,
			StateHash:    manifest.StateHash,
			Metadata:     manifest.Metadata,
		},
	})

	return manifest, nil
}

func (s *Store) listWorkspaceFiles() ([]WorkspaceFile, error) {
	enumerator := s.enumerator
	if enumerator == nil {
		enumerator = defaultFileEnumerator{}
	}
	return enumerator.ListWorkspaceFiles(s.workspaceRoot)
}

func (s *Store) preflightRestore(id string, manifest *Manifest) error {
	if err := RequireSafeCheckpointID(id); err != nil {
		return fmt.Errorf("invalid-checkpoint-id: %w", err)
	}
	if manifest == nil {
		return fmt.Errorf("invalid-manifest: checkpoint %s has nil manifest", id)
	}
	if manifest.SchemaVersion != SchemaVersion {
		return fmt.Errorf("unsupported-manifest-version: checkpoint %s has schema version %d", id, manifest.SchemaVersion)
	}
	if manifest.Files == nil {
		return fmt.Errorf("invalid-manifest: checkpoint %s has nil files", id)
	}
	for path, entry := range manifest.Files {
		if _, err := ResolveWorkspacePath(s.workspaceRoot, path); err != nil {
			return fmt.Errorf("unsafe-path: %s: %w", path, err)
		}
		switch entry.Type {
		case "file":
			if entry.SHA256 == "" {
				return fmt.Errorf("invalid-file-entry: %s has empty object hash", path)
			}
			data, err := s.ReadObject(entry.SHA256)
			if err != nil {
				return fmt.Errorf("missing-object: %s for %s: %w", entry.SHA256, path, err)
			}
			actual := sha256.Sum256(data)
			actualHash := hex.EncodeToString(actual[:])
			if actualHash != entry.SHA256 {
				return fmt.Errorf("hash-mismatch: %s for %s: got %s", entry.SHA256, path, actualHash)
			}
		case "symlink":
			if entry.Target == "" {
				return fmt.Errorf("invalid-symlink: %s has empty target", path)
			}
		default:
			return fmt.Errorf("invalid-file-entry: %s has unsupported type %q", path, entry.Type)
		}
	}
	return nil
}

// DiffCheckpoints computes the diff between two checkpoints.
func (s *Store) DiffCheckpoints(fromID, toID string) ([]DiffEntry, error) {
	from, err := s.ShowCheckpoint(fromID)
	if err != nil {
		return nil, fmt.Errorf("show checkpoint %s: %w", fromID, err)
	}

	var to *Manifest
	if toID != "" {
		to, err = s.ShowCheckpoint(toID)
		if err != nil {
			return nil, fmt.Errorf("show checkpoint %s: %w", toID, err)
		}
	} else {
		// Compare with current workspace state
		currentFiles, err := CurrentWorkspaceFiles(s.workspaceRoot)
		if err != nil {
			return nil, fmt.Errorf("get current workspace state: %w", err)
		}
		to = &Manifest{
			Files: currentFiles,
		}
	}

	return DiffManifests(from, to), nil
}

// DiffManifests compares two manifests and returns the differences.
func DiffManifests(before, after *Manifest) []DiffEntry {
	allPaths := make(map[string]bool)
	for p := range before.Files {
		allPaths[p] = true
	}
	for p := range after.Files {
		allPaths[p] = true
	}

	paths := make([]string, 0, len(allPaths))
	for p := range allPaths {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	var diffs []DiffEntry
	for _, path := range paths {
		beforeEntry, beforeExists := before.Files[path]
		afterEntry, afterExists := after.Files[path]

		if !beforeExists && afterExists {
			diffs = append(diffs, DiffEntry{
				Path:   path,
				Change: "added",
				After:  &afterEntry,
			})
		} else if beforeExists && !afterExists {
			diffs = append(diffs, DiffEntry{
				Path:   path,
				Change: "deleted",
				Before: &beforeEntry,
			})
		} else if beforeEntry.FileIdentity() != afterEntry.FileIdentity() {
			diffs = append(diffs, DiffEntry{
				Path:   path,
				Change: "modified",
				Before: &beforeEntry,
				After:  &afterEntry,
			})
		}
	}

	return diffs
}

// PruneCheckpoints removes old checkpoints based on the given options.
func (s *Store) PruneCheckpoints(opts PruneOptions) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	checkpoints, err := s.listCheckpointsNoLock()
	if err != nil {
		return nil, err
	}

	var toDelete []string
	now := time.Now()

	protected := make(map[string]bool)
	if opts.KeepLast > 0 {
		keepLast := opts.KeepLast
		if keepLast > len(checkpoints) {
			keepLast = len(checkpoints)
		}
		for i := 0; i < keepLast; i++ {
			protected[checkpoints[i].ID] = true
		}
	}

	shouldDelete := func(cp *Manifest) bool {
		if protected[cp.ID] {
			return false
		}
		if opts.KeepPinned && cp.Metadata.Pinned {
			return false
		}
		if opts.OlderThan > 0 && now.Sub(cp.CreatedAt) <= opts.OlderThan {
			return false
		}
		return true
	}

	for _, cp := range checkpoints {
		if shouldDelete(cp) {
			toDelete = append(toDelete, cp.ID)
		}
	}

	return toDelete, nil
}

// PruneOptions configures which checkpoints to prune.
type PruneOptions struct {
	KeepLast   int           // keep the newest N checkpoints
	KeepPinned bool          // never delete pinned checkpoints
	OlderThan  time.Duration // delete checkpoints older than this
}

// SearchCheckpoints searches checkpoints by query string.
func (s *Store) SearchCheckpoints(query string) ([]*Manifest, error) {
	checkpoints, err := s.ListCheckpoints()
	if err != nil {
		return nil, err
	}

	query = strings.ToLower(query)
	var results []*Manifest
	for _, cp := range checkpoints {
		if matchesQuery(cp, query) {
			results = append(results, cp)
		}
	}
	return results, nil
}

func matchesQuery(cp *Manifest, query string) bool {
	fields := []string{
		cp.ID,
		cp.Metadata.Label,
		cp.Metadata.Message,
		cp.Metadata.Source,
		cp.Metadata.PinName,
		cp.Metadata.Prompt,
		cp.Metadata.ToolName,
	}
	for _, f := range fields {
		if strings.Contains(strings.ToLower(f), query) {
			return true
		}
	}
	return false
}

// Undo reverts the last N checkpoints, restoring to the state before them.
func (s *Store) Undo(count int) (*Manifest, error) {
	if count < 1 {
		count = 1
	}

	checkpoints, err := s.ListCheckpoints()
	if err != nil {
		return nil, err
	}

	if len(checkpoints) < count {
		return nil, fmt.Errorf("only %d checkpoints exist, cannot undo %d", len(checkpoints), count)
	}

	// The checkpoint to restore to is the one at position `count` (0-indexed)
	// which is the state before the last N checkpoints
	targetIdx := count
	if targetIdx >= len(checkpoints) {
		targetIdx = len(checkpoints) - 1
	}

	targetID := checkpoints[targetIdx].ID
	return s.RestoreCheckpoint(targetID)
}

// StoreSize returns the total size of the store on disk.
func (s *Store) StoreSize() (int64, error) {
	var total int64
	err := filepath.WalkDir(s.storeRoot, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() {
			info, err := d.Info()
			if err == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total, err
}

// CheckpointCount returns the number of checkpoints.
func (s *Store) CheckpointCount() (int, error) {
	checkpoints, err := s.ListCheckpoints()
	if err != nil {
		return 0, err
	}
	return len(checkpoints), nil
}

// helper methods (no lock)

func (s *Store) showCheckpointNoLock(id string) (*Manifest, error) {
	if err := RequireSafeCheckpointID(id); err != nil {
		return nil, err
	}
	manifestPath := filepath.Join(s.CheckpointsDir(), id, "manifest.json")
	var m Manifest
	if err := readJSONFile(manifestPath, &m); err != nil {
		return nil, fmt.Errorf("read checkpoint %s: %w", id, err)
	}
	if m.SchemaVersion != SchemaVersion {
		return nil, fmt.Errorf("checkpoint %s has unsupported schema version %d", id, m.SchemaVersion)
	}
	return &m, nil
}

func (s *Store) latestCheckpointNoLock() *Manifest {
	checkpoints, err := s.listCheckpointsNoLock()
	if err != nil || len(checkpoints) == 0 {
		return nil
	}
	return checkpoints[0]
}

// FormatDiffSummary formats diff entries as a human-readable summary.
func FormatDiffSummary(diffs []DiffEntry) string {
	if len(diffs) == 0 {
		return "No changes."
	}

	var added, deleted, modified int
	for _, d := range diffs {
		switch d.Change {
		case "added":
			added++
		case "deleted":
			deleted++
		case "modified":
			modified++
		}
	}

	parts := []string{}
	if added > 0 {
		parts = append(parts, fmt.Sprintf("%d added", added))
	}
	if deleted > 0 {
		parts = append(parts, fmt.Sprintf("%d deleted", deleted))
	}
	if modified > 0 {
		parts = append(parts, fmt.Sprintf("%d modified", modified))
	}

	summary := strings.Join(parts, ", ")
	lines := make([]string, 0, len(diffs)+1)
	lines = append(lines, fmt.Sprintf("%d files changed: %s", len(diffs), summary))
	for _, d := range diffs {
		var detail string
		switch d.Change {
		case "added":
			detail = fmt.Sprintf("  + %s", d.Path)
		case "deleted":
			detail = fmt.Sprintf("  - %s", d.Path)
		case "modified":
			if d.Before != nil && d.After != nil {
				detail = fmt.Sprintf("  ~ %s (+%d, -%d)", d.Path, d.After.Size-d.Before.Size, 0)
			} else {
				detail = fmt.Sprintf("  ~ %s", d.Path)
			}
		}
		lines = append(lines, detail)
	}
	return strings.Join(lines, "\n")
}

// FormatManifestJSON returns a checkpoint manifest as formatted JSON.
func FormatManifestJSON(m *Manifest) (string, error) {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// FormatCheckpointsList formats a list of checkpoints for display.
func FormatCheckpointsList(checkpoints []*Manifest, now time.Time) string {
	if len(checkpoints) == 0 {
		return "No checkpoints found."
	}

	lines := make([]string, 0, len(checkpoints)+1)
	for _, cp := range checkpoints {
		ago := now.Sub(cp.CreatedAt)
		label := cp.Metadata.Label
		if label == "" {
			label = "(no label)"
		}
		pin := ""
		if cp.Metadata.Pinned {
			pin = " [pinned]"
		}
		lines = append(lines, fmt.Sprintf("  %s  %s  %s%s",
			cp.ID,
			formatDuration(ago),
			label,
			pin,
		))
	}

	lines = append([]string{fmt.Sprintf("%d checkpoint(s):", len(checkpoints))}, lines...)
	return strings.Join(lines, "\n")
}

func formatDuration(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%d sec ago", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	}
	if d < 24*time.Hour {
		return fmt.Sprintf("%.1f hr ago", d.Hours())
	}
	return fmt.Sprintf("%.1f days ago", d.Hours()/24)
}

// ListCheckpointsBySession returns checkpoints filtered by Metadata.SessionID.
// Checkpoints without a SessionID are excluded from the result.
func (s *Store) ListCheckpointsBySession(sessionID string) ([]*Manifest, error) {
	all, err := s.ListCheckpoints()
	if err != nil {
		return nil, err
	}
	var filtered []*Manifest
	for _, cp := range all {
		if cp.Metadata.SessionID == sessionID {
			filtered = append(filtered, cp)
		}
	}
	return filtered, nil
}

// DeleteCheckpointsBySession deletes all checkpoint manifests matching the given sessionID.
// Returns the number of deleted checkpoints. Checkpoints without a SessionID are not affected.
func (s *Store) DeleteCheckpointsBySession(sessionID string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	all, err := s.listCheckpointsNoLock()
	if err != nil {
		return 0, err
	}

	var deleted int
	for _, cp := range all {
		if cp.Metadata.SessionID == sessionID {
			if err := s.DeleteCheckpoint(cp.ID); err != nil {
				return deleted, fmt.Errorf("delete checkpoint %s: %w", cp.ID, err)
			}
			deleted++
		}
	}
	return deleted, nil
}
