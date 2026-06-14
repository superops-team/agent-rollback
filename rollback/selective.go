package rollback

import (
	"fmt"
	"os"
	"strings"
	"time"
)

// SelectiveRevertOptions configures a selective revert operation.
type SelectiveRevertOptions struct {
	OpID         string
	Force        bool
	DryRun       bool
	CreateSafety bool // create a safety checkpoint before reverting
}

// SelectiveRevertResult describes the outcome of a selective revert.
type SelectiveRevertResult struct {
	OpID         string
	FilesToTouch []string
	Conflicts    []string
	Skipped      []string
	SafetyCP     *Manifest
	Applied      bool
	DryRun       bool
}

// SelectiveRevert reverts only the files affected by a specific operation.
// It compares the checkpoint before the operation with the checkpoint after,
// and restores only those files that were changed by that operation.
func (s *Store) SelectiveRevert(opts SelectiveRevertOptions) (*SelectiveRevertResult, error) {
	result := &SelectiveRevertResult{
		OpID: opts.OpID,
	}

	// Find the operation
	op, err := s.GetOp(opts.OpID)
	if err != nil {
		return nil, fmt.Errorf("find operation %s: %w", opts.OpID, err)
	}

	// Get the checkpoint that was created/restored by this operation
	if op.Type != "checkpoint.created" && op.Type != "checkpoint.restored" {
		return nil, fmt.Errorf("unsupported operation %s of type %s for selective revert", opts.OpID, op.Type)
	}

	checkpointID := op.Details.CheckpointID
	if checkpointID == "" {
		return nil, fmt.Errorf("operation %s has no associated checkpoint", opts.OpID)
	}

	// Get the checkpoint manifest
	manifest, err := s.ShowCheckpoint(checkpointID)
	if err != nil {
		return nil, fmt.Errorf("show checkpoint %s: %w", checkpointID, err)
	}

	// Find the previous checkpoint (the state before this operation)
	ops, err := s.ListOps()
	if err != nil {
		return nil, fmt.Errorf("list operations: %w", err)
	}

	targetIndex := -1
	for i := len(ops) - 1; i >= 0; i-- {
		if ops[i].ID == opts.OpID {
			targetIndex = i
			break
		}
	}

	if targetIndex == -1 {
		return nil, fmt.Errorf("operation %s not found in operation history", opts.OpID)
	}

	var prevCheckpointID string
	for i := targetIndex + 1; i < len(ops); i++ {
		o := ops[i]
		if (o.Type == "checkpoint.created" || o.Type == "checkpoint.restored") && o.Details.CheckpointID != "" {
			prevCheckpointID = o.Details.CheckpointID
			break
		}
	}

	if prevCheckpointID == "" {
		return nil, fmt.Errorf("no previous checkpoint found before operation %s", opts.OpID)
	}

	prevManifest, err := s.ShowCheckpoint(prevCheckpointID)
	if err != nil {
		return nil, fmt.Errorf("show previous checkpoint %s: %w", prevCheckpointID, err)
	}

	// Compute the diff between prev and this operation's checkpoint
	diffs := DiffManifests(prevManifest, manifest)
	if len(diffs) == 0 {
		return result, nil
	}

	// Collect files to revert
	var filesToRevert []string
	for _, d := range diffs {
		filesToRevert = append(filesToRevert, d.Path)
	}
	result.FilesToTouch = filesToRevert

	// Check for conflicts with current workspace state
	currentFiles, err := CurrentWorkspaceFiles(s.workspaceRoot)
	if err != nil {
		return nil, fmt.Errorf("get current workspace state: %w", err)
	}

	for _, d := range diffs {
		currentEntry, exists := currentFiles[d.Path]
		if !exists {
			if d.After != nil {
				result.Conflicts = append(result.Conflicts, d.Path+": missing-current-file")
			}
			continue
		}
		if d.After == nil {
			result.Conflicts = append(result.Conflicts, d.Path+": unexpected-current-file")
			continue
		}

		// Check if the file has been modified since the operation
		if d.After != nil && currentEntry.FileIdentity() != d.After.FileIdentity() {
			result.Conflicts = append(result.Conflicts, d.Path)
		}
	}

	if len(result.Conflicts) > 0 && !opts.Force {
		return result, fmt.Errorf("conflicts detected in %d files; use --force to overwrite", len(result.Conflicts))
	}

	if opts.DryRun {
		result.DryRun = true
		return result, nil
	}

	// Create safety checkpoint if requested
	if opts.CreateSafety {
		safetyCP, err := s.CreateCheckpoint(CheckpointOptions{
			Label:  fmt.Sprintf("safety-before-op-revert-%s", opts.OpID[:8]),
			Source: "op-revert-safety",
		})
		if err != nil {
			return nil, fmt.Errorf("create safety checkpoint: %w", err)
		}
		result.SafetyCP = safetyCP
	}

	// Apply the revert: restore each changed file to its "before" state
	for _, d := range diffs {
		if d.Before == nil {
			// File was added by the operation — delete it
			if err := DeleteFile(s.workspaceRoot, d.Path); err != nil && !os.IsNotExist(err) {
				result.Skipped = append(result.Skipped, d.Path)
				continue
			}
		} else if d.Before.Type == "file" {
			data, err := s.ReadObject(d.Before.SHA256)
			if err != nil {
				result.Skipped = append(result.Skipped, d.Path)
				continue
			}
			if err := WriteFile(s.workspaceRoot, d.Path, data, os.FileMode(d.Before.Mode)); err != nil {
				result.Skipped = append(result.Skipped, d.Path)
				continue
			}
		} else if d.Before.Type == "symlink" {
			if err := CreateSymlink(s.workspaceRoot, d.Path, d.Before.Target); err != nil {
				result.Skipped = append(result.Skipped, d.Path)
				continue
			}
		}
	}

	result.Applied = true

	// Record the revert operation
	s.AppendOp(Operation{
		Type: "op.reverted",
		Details: OpDetails{
			CheckpointID: prevCheckpointID,
			Paths:        filesToRevert,
		},
	})

	return result, nil
}

// FormatSelectiveRevertResult formats a selective revert result for display.
func FormatSelectiveRevertResult(r *SelectiveRevertResult, now time.Time) string {
	var lines []string
	lines = append(lines, fmt.Sprintf("Operation: %s", r.OpID))
	lines = append(lines, fmt.Sprintf("Files to touch: %d", len(r.FilesToTouch)))

	if len(r.Conflicts) > 0 {
		lines = append(lines, fmt.Sprintf("Conflicts (%d):", len(r.Conflicts)))
		for _, c := range r.Conflicts {
			lines = append(lines, fmt.Sprintf("  ! %s", c))
		}
	}

	if r.SafetyCP != nil {
		lines = append(lines, fmt.Sprintf("Safety checkpoint: %s", r.SafetyCP.ID))
	}

	if r.DryRun {
		lines = append(lines, "(dry run — no changes applied)")
	} else if r.Applied {
		lines = append(lines, fmt.Sprintf("Applied: %d files restored", len(r.FilesToTouch)-len(r.Skipped)))
		if len(r.Skipped) > 0 {
			lines = append(lines, fmt.Sprintf("Skipped: %d files", len(r.Skipped)))
		}
	}

	return joinLines(lines)
}

func joinLines(lines []string) string {
	result := ""
	for _, l := range lines {
		if result != "" {
			result += "\n"
		}
		result += l
	}
	return result
}

// ParseDuration parses a duration string like "7d", "12h", "30m", "5s".
func ParseDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if len(s) == 0 {
		return 0, nil
	}

	var d time.Duration
	remaining := s

	for len(remaining) > 0 {
		i := 0
		for i < len(remaining) && (remaining[i] >= '0' && remaining[i] <= '9') {
			i++
		}
		if i == 0 {
			return 0, fmt.Errorf("invalid duration: %s", s)
		}

		numStr := remaining[:i]
		remaining = remaining[i:]

		if len(remaining) == 0 {
			return 0, fmt.Errorf("invalid duration: %s (missing unit)", s)
		}

		unit := remaining[0]
		remaining = remaining[1:]

		var unitDur time.Duration
		switch unit {
		case 'd':
			unitDur = 24 * time.Hour
		case 'h':
			unitDur = time.Hour
		case 'm':
			unitDur = time.Minute
		case 's':
			unitDur = time.Second
		default:
			return 0, fmt.Errorf("invalid duration unit: %c in %s", unit, s)
		}

		var num int64
		for _, c := range numStr {
			num = num*10 + int64(c-'0')
		}

		d += time.Duration(num) * unitDur
	}

	return d, nil
}
