package rollback

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// setupTestStore creates a temporary workspace and store for testing.
func setupTestStore(t *testing.T) (*Store, string, func()) {
	t.Helper()
	tmpDir, err := os.MkdirTemp("", "agent-rollback-test-*")
	if err != nil {
		t.Fatal(err)
	}

	store := NewDefaultStore(tmpDir)
	if err := store.Initialize(); err != nil {
		os.RemoveAll(tmpDir)
		t.Fatal(err)
	}

	cleanup := func() {
		os.RemoveAll(tmpDir)
	}

	return store, tmpDir, cleanup
}

// createTestFiles creates test files in the workspace.
func createTestFiles(root string, files map[string]string) error {
	for path, content := range files {
		fullPath := filepath.Join(root, path)
		dir := filepath.Dir(fullPath)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(fullPath, []byte(content), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func operationForCheckpoint(t *testing.T, store *Store, checkpointID string) Operation {
	t.Helper()
	ops, err := store.ListOps()
	if err != nil {
		t.Fatalf("ListOps failed: %v", err)
	}
	for _, op := range ops {
		if op.Details.CheckpointID == checkpointID && (op.Type == "checkpoint.created" || op.Type == "checkpoint.restored") {
			return op
		}
	}
	t.Fatalf("operation for checkpoint %s not found", checkpointID)
	return Operation{}
}

func readWorkspaceFile(t *testing.T, root, relPath string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, relPath))
	if err != nil {
		t.Fatalf("read %s failed: %v", relPath, err)
	}
	return string(data)
}

func assertWorkspaceFile(t *testing.T, root, relPath, want string) {
	t.Helper()
	if got := readWorkspaceFile(t, root, relPath); got != want {
		t.Fatalf("%s = %q, want %q", relPath, got, want)
	}
}

type fakeFileEnumerator struct {
	files []WorkspaceFile
	err   error
}

func (f fakeFileEnumerator) ListWorkspaceFiles(string) ([]WorkspaceFile, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.files, nil
}

func writeManifestForTest(t *testing.T, store *Store, manifest *Manifest) {
	t.Helper()
	manifestPath := filepath.Join(store.CheckpointsDir(), manifest.ID, "manifest.json")
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		t.Fatalf("marshal manifest failed: %v", err)
	}
	if err := os.WriteFile(manifestPath, data, 0o644); err != nil {
		t.Fatalf("write manifest failed: %v", err)
	}
}

func removeObjectForTest(t *testing.T, store *Store, hash string) {
	t.Helper()
	if len(hash) < 2 {
		t.Fatalf("invalid hash %q", hash)
	}
	objectPath := filepath.Join(store.ObjectsDir(), hash[:2], hash)
	if err := os.Remove(objectPath); err != nil {
		t.Fatalf("remove object failed: %v", err)
	}
}

func overwriteObjectForTest(t *testing.T, store *Store, hash string, data []byte) {
	t.Helper()
	if len(hash) < 2 {
		t.Fatalf("invalid hash %q", hash)
	}
	objectPath := filepath.Join(store.ObjectsDir(), hash[:2], hash)
	if err := os.WriteFile(objectPath, data, 0o644); err != nil {
		t.Fatalf("overwrite object failed: %v", err)
	}
}

func opsCount(t *testing.T, store *Store) int {
	t.Helper()
	ops, err := store.ListOps()
	if err != nil {
		t.Fatalf("ListOps failed: %v", err)
	}
	return len(ops)
}

func TestStore_Initialize(t *testing.T) {
	store, _, cleanup := setupTestStore(t)
	defer cleanup()

	// Verify directories exist
	if !IsDir(store.ObjectsDir()) {
		t.Error("objects directory not created")
	}
	if !IsDir(store.CheckpointsDir()) {
		t.Error("checkpoints directory not created")
	}
}

func TestStore_WriteAndReadObject(t *testing.T) {
	store, _, cleanup := setupTestStore(t)
	defer cleanup()

	data := []byte("hello, world!")
	hash, err := store.WriteObject(data)
	if err != nil {
		t.Fatalf("WriteObject failed: %v", err)
	}

	if len(hash) != 64 {
		t.Errorf("expected 64-char hash, got %d", len(hash))
	}

	read, err := store.ReadObject(hash)
	if err != nil {
		t.Fatalf("ReadObject failed: %v", err)
	}

	if string(read) != string(data) {
		t.Errorf("expected %q, got %q", data, read)
	}

	// Test dedup: writing same data should return same hash
	hash2, err := store.WriteObject(data)
	if err != nil {
		t.Fatalf("WriteObject dedup failed: %v", err)
	}
	if hash != hash2 {
		t.Errorf("dedup: expected same hash %q, got %q", hash, hash2)
	}
}

func TestStore_CreateCheckpoint(t *testing.T) {
	store, tmpDir, cleanup := setupTestStore(t)
	defer cleanup()

	// Create test files
	if err := createTestFiles(tmpDir, map[string]string{
		"main.go":     "package main\nfunc main() {}\n",
		"README.md":   "# Test Project\n",
		"src/util.go": "package util\n",
	}); err != nil {
		t.Fatal(err)
	}

	manifest, err := store.CreateCheckpoint(CheckpointOptions{
		Label:  "initial",
		Source: "manual",
		Dedupe: true,
	})
	if err != nil {
		t.Fatalf("CreateCheckpoint failed: %v", err)
	}

	if manifest.ID == "" {
		t.Error("expected non-empty checkpoint ID")
	}
	if !strings.HasPrefix(manifest.ID, "cp-") {
		t.Errorf("expected ID to start with 'cp-', got %q", manifest.ID)
	}
	if manifest.SchemaVersion != SchemaVersion {
		t.Errorf("expected schema version %d, got %d", SchemaVersion, manifest.SchemaVersion)
	}
	if len(manifest.Files) != 3 {
		t.Errorf("expected 3 files, got %d", len(manifest.Files))
	}
	if manifest.Metadata.Label != "initial" {
		t.Errorf("expected label 'initial', got %q", manifest.Metadata.Label)
	}
	if manifest.StateHash == "" {
		t.Error("expected non-empty state hash")
	}
}

func TestStore_CreateCheckpointUsesInjectedFileEnumerator(t *testing.T) {
	store, tmpDir, cleanup := setupTestStore(t)
	defer cleanup()

	if err := createTestFiles(tmpDir, map[string]string{
		"included.txt": "included",
		"skipped.txt":  "skipped",
	}); err != nil {
		t.Fatal(err)
	}

	store.enumerator = fakeFileEnumerator{files: []WorkspaceFile{
		{Path: "included.txt", Type: "file", Mode: 0o644, Size: int64(len("included"))},
	}}

	cp, err := store.CreateCheckpoint(CheckpointOptions{Label: "custom-enumerator", Source: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cp.Files["included.txt"]; !ok {
		t.Fatalf("included.txt not captured from injected enumerator")
	}
	if _, ok := cp.Files["skipped.txt"]; ok {
		t.Fatalf("skipped.txt captured even though injected enumerator did not return it")
	}
}

func TestStore_RestoreCheckpointUsesInjectedFileEnumeratorForDeletes(t *testing.T) {
	store, tmpDir, cleanup := setupTestStore(t)
	defer cleanup()

	if err := createTestFiles(tmpDir, map[string]string{
		"kept.txt":    "kept",
		"ignored.txt": "ignored",
	}); err != nil {
		t.Fatal(err)
	}
	store.enumerator = fakeFileEnumerator{files: []WorkspaceFile{
		{Path: "kept.txt", Type: "file", Mode: 0o644, Size: int64(len("kept"))},
	}}
	cp, err := store.CreateCheckpoint(CheckpointOptions{Label: "restore-enumerator", Source: "test"})
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(tmpDir, "extra.txt"), []byte("extra"), 0o644); err != nil {
		t.Fatal(err)
	}
	store.enumerator = fakeFileEnumerator{files: []WorkspaceFile{
		{Path: "kept.txt", Type: "file", Mode: 0o644, Size: int64(len("changed"))},
		{Path: "extra.txt", Type: "file", Mode: 0o644, Size: int64(len("extra"))},
	}}
	if _, err := store.RestoreCheckpoint(cp.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(tmpDir, "extra.txt")); !os.IsNotExist(err) {
		t.Fatalf("extra.txt should be deleted using injected restore enumerator, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(tmpDir, "ignored.txt")); err != nil {
		t.Fatalf("ignored.txt should be untouched because injected restore enumerator did not return it: %v", err)
	}
}

func TestStore_Dedupe(t *testing.T) {
	store, tmpDir, cleanup := setupTestStore(t)
	defer cleanup()

	if err := createTestFiles(tmpDir, map[string]string{
		"main.go": "package main\n",
	}); err != nil {
		t.Fatal(err)
	}

	cp1, err := store.CreateCheckpoint(CheckpointOptions{Dedupe: true})
	if err != nil {
		t.Fatal(err)
	}

	// Create identical checkpoint — should return the same one
	cp2, err := store.CreateCheckpoint(CheckpointOptions{Dedupe: true})
	if err != nil {
		t.Fatal(err)
	}

	if cp1.ID != cp2.ID {
		t.Errorf("dedup: expected same checkpoint ID %q, got %q", cp1.ID, cp2.ID)
	}
}

func TestStore_ListCheckpoints(t *testing.T) {
	store, tmpDir, cleanup := setupTestStore(t)
	defer cleanup()

	if err := createTestFiles(tmpDir, map[string]string{"a.txt": "a"}); err != nil {
		t.Fatal(err)
	}

	cp1, _ := store.CreateCheckpoint(CheckpointOptions{Label: "first"})
	if err := os.WriteFile(filepath.Join(tmpDir, "b.txt"), []byte("b"), 0o644); err != nil {
		t.Fatal(err)
	}
	cp2, _ := store.CreateCheckpoint(CheckpointOptions{Label: "second"})

	checkpoints, err := store.ListCheckpoints()
	if err != nil {
		t.Fatalf("ListCheckpoints failed: %v", err)
	}

	if len(checkpoints) != 2 {
		t.Fatalf("expected 2 checkpoints, got %d", len(checkpoints))
	}

	// Newest first
	if checkpoints[0].ID != cp2.ID {
		t.Errorf("expected newest first, got %q then %q", checkpoints[0].ID, checkpoints[1].ID)
	}
	if checkpoints[1].ID != cp1.ID {
		t.Errorf("expected oldest second, got %q", checkpoints[1].ID)
	}
}

func TestStore_PruneCheckpointsRetentionRules(t *testing.T) {
	store, _, cleanup := setupTestStore(t)
	defer cleanup()

	now := time.Now().UTC()
	checkpoints := []struct {
		id      string
		age     time.Duration
		pinned  bool
		pinName string
	}{
		{id: "cp-newest", age: 1 * time.Hour},
		{id: "cp-pinned", age: 2 * time.Hour, pinned: true, pinName: "keep"},
		{id: "cp-old", age: 72 * time.Hour},
		{id: "cp-oldest", age: 96 * time.Hour},
	}
	for _, cp := range checkpoints {
		if err := os.MkdirAll(filepath.Join(store.CheckpointsDir(), cp.id), 0o755); err != nil {
			t.Fatal(err)
		}
		writeManifestForTest(t, store, &Manifest{
			ID:            cp.id,
			CreatedAt:     now.Add(-cp.age),
			SchemaVersion: SchemaVersion,
			WorkspaceRoot: store.WorkspaceRoot(),
			StateHash:     cp.id,
			Metadata: Metadata{
				Label:   cp.id,
				Pinned:  cp.pinned,
				PinName: cp.pinName,
			},
			Files: map[string]FileEntry{},
		})
	}

	tests := []struct {
		name string
		opts PruneOptions
		want []string
	}{
		{
			name: "keep newest and pinned while deleting old checkpoints",
			opts: PruneOptions{KeepLast: 1, KeepPinned: true, OlderThan: 24 * time.Hour},
			want: []string{"cp-old", "cp-oldest"},
		},
		{
			name: "no age threshold deletes every unprotected checkpoint",
			opts: PruneOptions{KeepLast: 2, KeepPinned: true},
			want: []string{"cp-old", "cp-oldest"},
		},
		{
			name: "age threshold protects recent checkpoints",
			opts: PruneOptions{OlderThan: 3 * time.Hour},
			want: []string{"cp-old", "cp-oldest"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := store.PruneCheckpoints(tt.opts)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("PruneCheckpoints() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestStore_ShowCheckpoint(t *testing.T) {
	store, tmpDir, cleanup := setupTestStore(t)
	defer cleanup()

	if err := createTestFiles(tmpDir, map[string]string{"test.go": "test"}); err != nil {
		t.Fatal(err)
	}

	cp, _ := store.CreateCheckpoint(CheckpointOptions{Label: "show-test"})

	shown, err := store.ShowCheckpoint(cp.ID)
	if err != nil {
		t.Fatalf("ShowCheckpoint failed: %v", err)
	}

	if shown.ID != cp.ID {
		t.Errorf("expected ID %q, got %q", cp.ID, shown.ID)
	}
}

func TestStore_PinUnpin(t *testing.T) {
	store, tmpDir, cleanup := setupTestStore(t)
	defer cleanup()

	if err := createTestFiles(tmpDir, map[string]string{"x.go": "x"}); err != nil {
		t.Fatal(err)
	}

	cp, _ := store.CreateCheckpoint(CheckpointOptions{Label: "pin-test"})

	if err := store.PinCheckpoint(cp.ID, "known-good"); err != nil {
		t.Fatalf("PinCheckpoint failed: %v", err)
	}

	shown, _ := store.ShowCheckpoint(cp.ID)
	if !shown.Metadata.Pinned || shown.Metadata.PinName != "known-good" {
		t.Error("checkpoint not pinned correctly")
	}

	if err := store.UnpinCheckpoint(cp.ID); err != nil {
		t.Fatalf("UnpinCheckpoint failed: %v", err)
	}

	shown, _ = store.ShowCheckpoint(cp.ID)
	if shown.Metadata.Pinned {
		t.Error("checkpoint still pinned after unpin")
	}
}

func TestStore_DiffCheckpoints(t *testing.T) {
	store, tmpDir, cleanup := setupTestStore(t)
	defer cleanup()

	if err := createTestFiles(tmpDir, map[string]string{
		"a.go": "original",
		"b.go": "shared",
	}); err != nil {
		t.Fatal(err)
	}

	cp1, _ := store.CreateCheckpoint(CheckpointOptions{Label: "before"})

	// Modify files
	os.WriteFile(filepath.Join(tmpDir, "a.go"), []byte("modified"), 0o644)
	os.Remove(filepath.Join(tmpDir, "b.go"))
	os.WriteFile(filepath.Join(tmpDir, "c.go"), []byte("new"), 0o644)

	cp2, _ := store.CreateCheckpoint(CheckpointOptions{Label: "after"})

	diffs, err := store.DiffCheckpoints(cp1.ID, cp2.ID)
	if err != nil {
		t.Fatalf("DiffCheckpoints failed: %v", err)
	}

	if len(diffs) != 3 {
		t.Fatalf("expected 3 diffs, got %d", len(diffs))
	}

	// Verify change types
	changes := map[string]string{}
	for _, d := range diffs {
		changes[d.Path] = d.Change
	}

	if changes["a.go"] != "modified" {
		t.Errorf("expected a.go to be modified, got %s", changes["a.go"])
	}
	if changes["b.go"] != "deleted" {
		t.Errorf("expected b.go to be deleted, got %s", changes["b.go"])
	}
	if changes["c.go"] != "added" {
		t.Errorf("expected c.go to be added, got %s", changes["c.go"])
	}
}

func TestStore_RestoreCheckpoint(t *testing.T) {
	store, tmpDir, cleanup := setupTestStore(t)
	defer cleanup()

	if err := createTestFiles(tmpDir, map[string]string{
		"a.go": "original-a",
		"b.go": "original-b",
	}); err != nil {
		t.Fatal(err)
	}

	cp, _ := store.CreateCheckpoint(CheckpointOptions{Label: "restore-test"})

	// Modify workspace
	os.WriteFile(filepath.Join(tmpDir, "a.go"), []byte("modified-a"), 0o644)
	os.Remove(filepath.Join(tmpDir, "b.go"))
	os.WriteFile(filepath.Join(tmpDir, "c.go"), []byte("new-c"), 0o644)

	// Restore
	restored, err := store.RestoreCheckpoint(cp.ID)
	if err != nil {
		t.Fatalf("RestoreCheckpoint failed: %v", err)
	}

	if restored.ID != cp.ID {
		t.Errorf("expected restored to %q, got %q", cp.ID, restored.ID)
	}

	// Verify file contents
	data, _ := os.ReadFile(filepath.Join(tmpDir, "a.go"))
	if string(data) != "original-a" {
		t.Errorf("expected a.go restored to 'original-a', got %q", string(data))
	}

	if _, err := os.Stat(filepath.Join(tmpDir, "b.go")); os.IsNotExist(err) {
		t.Error("b.go should have been restored")
	}

	if _, err := os.Stat(filepath.Join(tmpDir, "c.go")); !os.IsNotExist(err) {
		t.Error("c.go should have been deleted")
	}
}

func TestStore_SelectiveRevertUsesChronologicalPreviousCheckpointForMiddleOperation(t *testing.T) {
	store, tmpDir, cleanup := setupTestStore(t)
	defer cleanup()

	if err := createTestFiles(tmpDir, map[string]string{"a.txt": "v1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateCheckpoint(CheckpointOptions{Label: "cp1"}); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(tmpDir, "a.txt"), []byte("v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	cp2, err := store.CreateCheckpoint(CheckpointOptions{Label: "cp2"})
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(tmpDir, "later.txt"), []byte("later"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateCheckpoint(CheckpointOptions{Label: "cp3"}); err != nil {
		t.Fatal(err)
	}

	op := operationForCheckpoint(t, store, cp2.ID)
	result, err := store.SelectiveRevert(SelectiveRevertOptions{OpID: op.ID, DryRun: true})
	if err != nil {
		t.Fatalf("SelectiveRevert dry-run failed: %v", err)
	}

	want := []string{"a.txt"}
	if !reflect.DeepEqual(result.FilesToTouch, want) {
		t.Fatalf("FilesToTouch = %v, want %v", result.FilesToTouch, want)
	}
}

func TestStore_SelectiveRevertNewestOperationFindsNearestOlderCheckpoint(t *testing.T) {
	store, tmpDir, cleanup := setupTestStore(t)
	defer cleanup()

	if err := createTestFiles(tmpDir, map[string]string{"a.txt": "v1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateCheckpoint(CheckpointOptions{Label: "cp1"}); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(tmpDir, "a.txt"), []byte("v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	cp2, err := store.CreateCheckpoint(CheckpointOptions{Label: "cp2"})
	if err != nil {
		t.Fatal(err)
	}

	op := operationForCheckpoint(t, store, cp2.ID)
	result, err := store.SelectiveRevert(SelectiveRevertOptions{OpID: op.ID, DryRun: true})
	if err != nil {
		t.Fatalf("SelectiveRevert dry-run failed: %v", err)
	}

	want := []string{"a.txt"}
	if !reflect.DeepEqual(result.FilesToTouch, want) {
		t.Fatalf("FilesToTouch = %v, want %v", result.FilesToTouch, want)
	}
}

func TestStore_SelectiveRevertFirstCheckpointReturnsErrorWithoutMutation(t *testing.T) {
	store, tmpDir, cleanup := setupTestStore(t)
	defer cleanup()

	if err := createTestFiles(tmpDir, map[string]string{"a.txt": "v1"}); err != nil {
		t.Fatal(err)
	}
	cp1, err := store.CreateCheckpoint(CheckpointOptions{Label: "cp1"})
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(tmpDir, "a.txt"), []byte("v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateCheckpoint(CheckpointOptions{Label: "cp2"}); err != nil {
		t.Fatal(err)
	}

	op := operationForCheckpoint(t, store, cp1.ID)
	_, err = store.SelectiveRevert(SelectiveRevertOptions{OpID: op.ID})
	if err == nil || !strings.Contains(err.Error(), "no previous checkpoint") {
		t.Fatalf("SelectiveRevert error = %v, want no previous checkpoint", err)
	}
	assertWorkspaceFile(t, tmpDir, "a.txt", "v2")
}

func TestStore_SelectiveRevertRejectsUnsupportedOperationWithoutMutation(t *testing.T) {
	store, tmpDir, cleanup := setupTestStore(t)
	defer cleanup()

	if err := createTestFiles(tmpDir, map[string]string{"a.txt": "v1"}); err != nil {
		t.Fatal(err)
	}
	cp, err := store.CreateCheckpoint(CheckpointOptions{Label: "cp1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.PinCheckpoint(cp.ID, "known-good"); err != nil {
		t.Fatal(err)
	}

	ops, err := store.ListOps()
	if err != nil {
		t.Fatal(err)
	}
	var pinOp Operation
	for _, op := range ops {
		if op.Type == "checkpoint.pinned" {
			pinOp = op
			break
		}
	}
	if pinOp.ID == "" {
		t.Fatal("pin operation not found")
	}

	_, err = store.SelectiveRevert(SelectiveRevertOptions{OpID: pinOp.ID})
	if err == nil || !strings.Contains(err.Error(), "unsupported operation") {
		t.Fatalf("SelectiveRevert error = %v, want unsupported operation", err)
	}
	assertWorkspaceFile(t, tmpDir, "a.txt", "v1")
}

func TestStore_SelectiveRevertMissingCurrentFileIsConflict(t *testing.T) {
	store, tmpDir, cleanup := setupTestStore(t)
	defer cleanup()

	if err := createTestFiles(tmpDir, map[string]string{"base.txt": "base"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateCheckpoint(CheckpointOptions{Label: "cp1"}); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(tmpDir, "added.txt"), []byte("added"), 0o644); err != nil {
		t.Fatal(err)
	}
	cp2, err := store.CreateCheckpoint(CheckpointOptions{Label: "cp2"})
	if err != nil {
		t.Fatal(err)
	}

	if err := os.Remove(filepath.Join(tmpDir, "added.txt")); err != nil {
		t.Fatal(err)
	}
	op := operationForCheckpoint(t, store, cp2.ID)
	result, err := store.SelectiveRevert(SelectiveRevertOptions{OpID: op.ID})
	if err == nil || !strings.Contains(err.Error(), "conflicts detected") {
		t.Fatalf("SelectiveRevert error = %v, want conflicts detected", err)
	}
	wantConflicts := []string{"added.txt: missing-current-file"}
	if !reflect.DeepEqual(result.Conflicts, wantConflicts) {
		t.Fatalf("Conflicts = %v, want %v", result.Conflicts, wantConflicts)
	}
	if _, err := os.Stat(filepath.Join(tmpDir, "added.txt")); !os.IsNotExist(err) {
		t.Fatalf("added.txt should remain missing, stat err = %v", err)
	}
}

func TestStore_SelectiveRevertRecreatedDeletedFileIsConflict(t *testing.T) {
	store, tmpDir, cleanup := setupTestStore(t)
	defer cleanup()

	if err := createTestFiles(tmpDir, map[string]string{"deleted.txt": "v1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateCheckpoint(CheckpointOptions{Label: "cp1"}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(tmpDir, "deleted.txt")); err != nil {
		t.Fatal(err)
	}
	cp2, err := store.CreateCheckpoint(CheckpointOptions{Label: "cp2"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "deleted.txt"), []byte("user-recreated"), 0o644); err != nil {
		t.Fatal(err)
	}

	op := operationForCheckpoint(t, store, cp2.ID)
	result, err := store.SelectiveRevert(SelectiveRevertOptions{OpID: op.ID})
	if err == nil || !strings.Contains(err.Error(), "conflicts detected") {
		t.Fatalf("SelectiveRevert error = %v, want conflicts detected", err)
	}
	wantConflicts := []string{"deleted.txt: unexpected-current-file"}
	if !reflect.DeepEqual(result.Conflicts, wantConflicts) {
		t.Fatalf("Conflicts = %v, want %v", result.Conflicts, wantConflicts)
	}
	assertWorkspaceFile(t, tmpDir, "deleted.txt", "user-recreated")
}

func TestStore_RestoreCheckpointMissingObjectFailsWithoutMutatingWorkspace(t *testing.T) {
	store, tmpDir, cleanup := setupTestStore(t)
	defer cleanup()

	if err := createTestFiles(tmpDir, map[string]string{
		"keep.txt":     "target",
		"nested/a.txt": "nested-target",
	}); err != nil {
		t.Fatal(err)
	}
	cp, err := store.CreateCheckpoint(CheckpointOptions{Label: "target"})
	if err != nil {
		t.Fatal(err)
	}
	missingHash := cp.Files["nested/a.txt"].SHA256
	removeObjectForTest(t, store, missingHash)

	if err := os.WriteFile(filepath.Join(tmpDir, "keep.txt"), []byte("current"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "extra.txt"), []byte("extra"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(tmpDir, "nested")); err != nil {
		t.Fatal(err)
	}
	beforeOps := opsCount(t, store)

	_, err = store.RestoreCheckpoint(cp.ID)
	if err == nil || !strings.Contains(err.Error(), "missing-object") || !strings.Contains(err.Error(), missingHash) {
		t.Fatalf("RestoreCheckpoint error = %v, want missing-object with hash", err)
	}
	assertWorkspaceFile(t, tmpDir, "keep.txt", "current")
	assertWorkspaceFile(t, tmpDir, "extra.txt", "extra")
	if _, err := os.Stat(filepath.Join(tmpDir, "nested")); !os.IsNotExist(err) {
		t.Fatalf("nested dir should not be recreated during preflight, stat err = %v", err)
	}
	if gotOps := opsCount(t, store); gotOps != beforeOps {
		t.Fatalf("ops count = %d, want %d", gotOps, beforeOps)
	}
}

func TestStore_RestoreCheckpointHashMismatchFailsWithoutMutatingWorkspace(t *testing.T) {
	store, tmpDir, cleanup := setupTestStore(t)
	defer cleanup()

	if err := createTestFiles(tmpDir, map[string]string{"a.txt": "target"}); err != nil {
		t.Fatal(err)
	}
	cp, err := store.CreateCheckpoint(CheckpointOptions{Label: "target"})
	if err != nil {
		t.Fatal(err)
	}
	hash := cp.Files["a.txt"].SHA256
	overwriteObjectForTest(t, store, hash, []byte("corrupt"))
	if err := os.WriteFile(filepath.Join(tmpDir, "a.txt"), []byte("current"), 0o644); err != nil {
		t.Fatal(err)
	}
	beforeOps := opsCount(t, store)

	_, err = store.RestoreCheckpoint(cp.ID)
	if err == nil || !strings.Contains(err.Error(), "hash-mismatch") || !strings.Contains(err.Error(), hash) {
		t.Fatalf("RestoreCheckpoint error = %v, want hash-mismatch with hash", err)
	}
	assertWorkspaceFile(t, tmpDir, "a.txt", "current")
	if gotOps := opsCount(t, store); gotOps != beforeOps {
		t.Fatalf("ops count = %d, want %d", gotOps, beforeOps)
	}
}

func TestStore_RestoreCheckpointUnsafePathFailsWithoutMutatingWorkspace(t *testing.T) {
	store, tmpDir, cleanup := setupTestStore(t)
	defer cleanup()

	if err := createTestFiles(tmpDir, map[string]string{"a.txt": "target"}); err != nil {
		t.Fatal(err)
	}
	cp, err := store.CreateCheckpoint(CheckpointOptions{Label: "target"})
	if err != nil {
		t.Fatal(err)
	}
	entry := cp.Files["a.txt"]
	cp.Files["../escape.txt"] = entry
	writeManifestForTest(t, store, cp)
	if err := os.WriteFile(filepath.Join(tmpDir, "a.txt"), []byte("current"), 0o644); err != nil {
		t.Fatal(err)
	}
	beforeOps := opsCount(t, store)

	_, err = store.RestoreCheckpoint(cp.ID)
	if err == nil || !strings.Contains(err.Error(), "unsafe-path") || !strings.Contains(err.Error(), "../escape.txt") {
		t.Fatalf("RestoreCheckpoint error = %v, want unsafe-path", err)
	}
	assertWorkspaceFile(t, tmpDir, "a.txt", "current")
	if gotOps := opsCount(t, store); gotOps != beforeOps {
		t.Fatalf("ops count = %d, want %d", gotOps, beforeOps)
	}
}

func TestStore_RestoreCheckpointInvalidSymlinkFailsWithoutMutatingWorkspace(t *testing.T) {
	store, tmpDir, cleanup := setupTestStore(t)
	defer cleanup()

	if err := createTestFiles(tmpDir, map[string]string{"a.txt": "target"}); err != nil {
		t.Fatal(err)
	}
	cp, err := store.CreateCheckpoint(CheckpointOptions{Label: "target"})
	if err != nil {
		t.Fatal(err)
	}
	cp.Files["bad-link"] = FileEntry{Type: "symlink", Mode: 0o777}
	writeManifestForTest(t, store, cp)
	if err := os.WriteFile(filepath.Join(tmpDir, "a.txt"), []byte("current"), 0o644); err != nil {
		t.Fatal(err)
	}
	beforeOps := opsCount(t, store)

	_, err = store.RestoreCheckpoint(cp.ID)
	if err == nil || !strings.Contains(err.Error(), "invalid-symlink") || !strings.Contains(err.Error(), "bad-link") {
		t.Fatalf("RestoreCheckpoint error = %v, want invalid-symlink", err)
	}
	assertWorkspaceFile(t, tmpDir, "a.txt", "current")
	if _, err := os.Lstat(filepath.Join(tmpDir, "bad-link")); !os.IsNotExist(err) {
		t.Fatalf("bad-link should not be created, stat err = %v", err)
	}
	if gotOps := opsCount(t, store); gotOps != beforeOps {
		t.Fatalf("ops count = %d, want %d", gotOps, beforeOps)
	}
}

func TestStore_RestoreCheckpointNilFilesManifestFailsWithoutMutatingWorkspace(t *testing.T) {
	store, tmpDir, cleanup := setupTestStore(t)
	defer cleanup()

	if err := createTestFiles(tmpDir, map[string]string{"a.txt": "target"}); err != nil {
		t.Fatal(err)
	}
	cp, err := store.CreateCheckpoint(CheckpointOptions{Label: "target"})
	if err != nil {
		t.Fatal(err)
	}
	cp.Files = nil
	writeManifestForTest(t, store, cp)
	if err := os.WriteFile(filepath.Join(tmpDir, "a.txt"), []byte("current"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "extra.txt"), []byte("extra"), 0o644); err != nil {
		t.Fatal(err)
	}
	beforeOps := opsCount(t, store)

	_, err = store.RestoreCheckpoint(cp.ID)
	if err == nil || !strings.Contains(err.Error(), "invalid-manifest") || !strings.Contains(err.Error(), "nil files") {
		t.Fatalf("RestoreCheckpoint error = %v, want invalid-manifest nil files", err)
	}
	assertWorkspaceFile(t, tmpDir, "a.txt", "current")
	assertWorkspaceFile(t, tmpDir, "extra.txt", "extra")
	if gotOps := opsCount(t, store); gotOps != beforeOps {
		t.Fatalf("ops count = %d, want %d", gotOps, beforeOps)
	}
}

func TestStore_RestoreCheckpointWriteFailureIncludesCategoryWithoutSuccessOp(t *testing.T) {
	store, tmpDir, cleanup := setupTestStore(t)
	defer cleanup()

	if err := createTestFiles(tmpDir, map[string]string{"a.txt": "target"}); err != nil {
		t.Fatal(err)
	}
	cp, err := store.CreateCheckpoint(CheckpointOptions{Label: "target"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(tmpDir, "a.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(tmpDir, "a.txt"), 0o755); err != nil {
		t.Fatal(err)
	}
	beforeOps := opsCount(t, store)

	_, err = store.RestoreCheckpoint(cp.ID)
	if err == nil || !strings.Contains(err.Error(), "write-failed") || !strings.Contains(err.Error(), "a.txt") {
		t.Fatalf("RestoreCheckpoint error = %v, want write-failed with path", err)
	}
	if info, statErr := os.Stat(filepath.Join(tmpDir, "a.txt")); statErr != nil || !info.IsDir() {
		t.Fatalf("a.txt directory should remain after failed restore, info=%v err=%v", info, statErr)
	}
	if gotOps := opsCount(t, store); gotOps != beforeOps {
		t.Fatalf("ops count = %d, want %d", gotOps, beforeOps)
	}
}

func TestStore_Undo(t *testing.T) {
	store, tmpDir, cleanup := setupTestStore(t)
	defer cleanup()

	if err := createTestFiles(tmpDir, map[string]string{"f.go": "v1"}); err != nil {
		t.Fatal(err)
	}

	store.CreateCheckpoint(CheckpointOptions{Label: "v1"})

	os.WriteFile(filepath.Join(tmpDir, "f.go"), []byte("v2"), 0o644)
	store.CreateCheckpoint(CheckpointOptions{Label: "v2"})

	os.WriteFile(filepath.Join(tmpDir, "f.go"), []byte("v3"), 0o644)
	store.CreateCheckpoint(CheckpointOptions{Label: "v3"})

	// Undo 1 — should go back to v2
	restored, err := store.Undo(1)
	if err != nil {
		t.Fatalf("Undo failed: %v", err)
	}

	data, _ := os.ReadFile(filepath.Join(tmpDir, "f.go"))
	if string(data) != "v2" {
		t.Errorf("expected 'v2' after undo, got %q", string(data))
	}
	_ = restored
}

func TestStore_CollectGarbage(t *testing.T) {
	store, tmpDir, cleanup := setupTestStore(t)
	defer cleanup()

	if err := createTestFiles(tmpDir, map[string]string{"f.go": "content"}); err != nil {
		t.Fatal(err)
	}

	store.CreateCheckpoint(CheckpointOptions{Label: "gc-test"})

	// Write an orphan object directly
	orphanData := []byte("orphan content")
	store.WriteObject(orphanData)

	// Delete the checkpoint
	checkpoints, _ := store.ListCheckpoints()
	for _, cp := range checkpoints {
		store.DeleteCheckpoint(cp.ID)
	}

	deleted, bytes, err := store.CollectGarbage()
	if err != nil {
		t.Fatalf("CollectGarbage failed: %v", err)
	}

	if deleted == 0 {
		t.Error("expected some objects to be garbage collected")
	}
	if bytes == 0 {
		t.Error("expected some bytes to be reclaimed")
	}
}

func TestStore_SearchCheckpoints(t *testing.T) {
	store, tmpDir, cleanup := setupTestStore(t)
	defer cleanup()

	if err := createTestFiles(tmpDir, map[string]string{"f.go": "f"}); err != nil {
		t.Fatal(err)
	}

	store.CreateCheckpoint(CheckpointOptions{Label: "auth refactor"})
	os.WriteFile(filepath.Join(tmpDir, "f.go"), []byte("g"), 0o644)
	store.CreateCheckpoint(CheckpointOptions{Label: "database migration"})

	results, err := store.SearchCheckpoints("auth")
	if err != nil {
		t.Fatalf("SearchCheckpoints failed: %v", err)
	}

	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}

	if results[0].Metadata.Label != "auth refactor" {
		t.Errorf("expected 'auth refactor', got %q", results[0].Metadata.Label)
	}
}

func TestOpsLog(t *testing.T) {
	store, _, cleanup := setupTestStore(t)
	defer cleanup()

	op := Operation{
		Type: "test.operation",
		Details: OpDetails{
			CheckpointID: "cp-test-123",
		},
	}

	if err := store.AppendOp(op); err != nil {
		t.Fatalf("AppendOp failed: %v", err)
	}

	ops, err := store.ListOps()
	if err != nil {
		t.Fatalf("ListOps failed: %v", err)
	}

	if len(ops) != 1 {
		t.Fatalf("expected 1 op, got %d", len(ops))
	}

	if ops[0].Type != "test.operation" {
		t.Errorf("expected type 'test.operation', got %q", ops[0].Type)
	}
}

func TestDiffManifests(t *testing.T) {
	before := &Manifest{
		Files: map[string]FileEntry{
			"a.txt": {Type: "file", SHA256: "aaa", Mode: 0o644},
			"b.txt": {Type: "file", SHA256: "bbb", Mode: 0o644},
		},
	}

	after := &Manifest{
		Files: map[string]FileEntry{
			"a.txt": {Type: "file", SHA256: "aaa-modified", Mode: 0o644},
			"b.txt": {Type: "file", SHA256: "bbb", Mode: 0o644},
			"c.txt": {Type: "file", SHA256: "ccc", Mode: 0o644},
		},
	}

	diffs := DiffManifests(before, after)

	if len(diffs) != 2 {
		t.Fatalf("expected 2 diffs, got %d", len(diffs))
	}

	changes := map[string]string{}
	for _, d := range diffs {
		changes[d.Path] = d.Change
	}

	if changes["a.txt"] != "modified" {
		t.Errorf("expected a.txt modified, got %s", changes["a.txt"])
	}
	if changes["c.txt"] != "added" {
		t.Errorf("expected c.txt added, got %s", changes["c.txt"])
	}
}

func TestUnifiedDiff(t *testing.T) {
	old := []byte("line1\nline2\nline3\n")
	new := []byte("line1\nmodified\nline3\nline4\n")

	result := UnifiedDiff("old.txt", "new.txt", old, new)

	if !strings.Contains(result, "@@") {
		t.Error("expected hunk markers in diff")
	}
	if !strings.Contains(result, "+modified") {
		t.Error("expected added line in diff")
	}
	if !strings.Contains(result, "-line2") {
		t.Error("expected removed line in diff")
	}
	if !strings.Contains(result, "+line4") {
		t.Error("expected added line4 in diff")
	}
}

func TestStore_FileDiffSkipsOversizedHighLineAndBinaryFiles(t *testing.T) {
	store, _, cleanup := setupTestStore(t)
	defer cleanup()

	tests := []struct {
		name     string
		oldData  []byte
		newData  []byte
		contains string
	}{
		{
			name:     "oversized file",
			oldData:  []byte("small\n"),
			newData:  append([]byte{}, bytesRepeat('x', 1024*1024+1)...),
			contains: "exceeds maxPatchBytes",
		},
		{
			name:     "high line count file",
			oldData:  []byte("small\n"),
			newData:  []byte(strings.Repeat("x\n", 20001)),
			contains: "exceeds maxPatchLines",
		},
		{
			name:     "high lcs complexity file",
			oldData:  []byte(strings.Repeat("a\n", 1500)),
			newData:  []byte(strings.Repeat("b\n", 1500)),
			contains: "exceeds maxPatchComplexity",
		},
		{
			name:     "binary file",
			oldData:  []byte("text\n"),
			newData:  []byte{'t', 'e', 0, 't'},
			contains: "binary patch output is not supported",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			oldHash, err := store.WriteObject(tt.oldData)
			if err != nil {
				t.Fatal(err)
			}
			newHash, err := store.WriteObject(tt.newData)
			if err != nil {
				t.Fatal(err)
			}
			patch := store.FileDiff("file.txt", "file.txt",
				&FileEntry{Type: "file", SHA256: oldHash, Size: int64(len(tt.oldData)), Mode: 0o644},
				&FileEntry{Type: "file", SHA256: newHash, Size: int64(len(tt.newData)), Mode: 0o644},
			)
			if !strings.Contains(patch, "Patch skipped for file.txt") || !strings.Contains(patch, tt.contains) {
				t.Fatalf("patch = %q, want skipped summary containing %q", patch, tt.contains)
			}
		})
	}
}

func TestStore_FileDiffAllowsPatchAtExactLimits(t *testing.T) {
	store, _, cleanup := setupTestStore(t)
	defer cleanup()

	oldData := []byte(strings.Repeat("a", 1024*1024))
	newData := []byte(strings.Repeat("b", 1024*1024))
	oldHash, err := store.WriteObject(oldData)
	if err != nil {
		t.Fatal(err)
	}
	newHash, err := store.WriteObject(newData)
	if err != nil {
		t.Fatal(err)
	}
	patch := store.FileDiff("bytes.txt", "bytes.txt",
		&FileEntry{Type: "file", SHA256: oldHash, Size: int64(len(oldData)), Mode: 0o644},
		&FileEntry{Type: "file", SHA256: newHash, Size: int64(len(newData)), Mode: 0o644},
	)
	if strings.Contains(patch, "Patch skipped") {
		t.Fatalf("exact byte limit should be patchable, got %q", patch)
	}

	oldLines := []byte(strings.Repeat("a\n", 20000))
	newLines := []byte("b\n")
	oldHash, err = store.WriteObject(oldLines)
	if err != nil {
		t.Fatal(err)
	}
	newHash, err = store.WriteObject(newLines)
	if err != nil {
		t.Fatal(err)
	}
	patch = store.FileDiff("lines.txt", "lines.txt",
		&FileEntry{Type: "file", SHA256: oldHash, Size: int64(len(oldLines)), Mode: 0o644},
		&FileEntry{Type: "file", SHA256: newHash, Size: int64(len(newLines)), Mode: 0o644},
	)
	if strings.Contains(patch, "Patch skipped") {
		t.Fatalf("exact line limit should be patchable, got %q", patch)
	}
}

func TestStore_FullPatchContinuesAfterSkippedFile(t *testing.T) {
	store, _, cleanup := setupTestStore(t)
	defer cleanup()

	largeOldHash, err := store.WriteObject([]byte("small\n"))
	if err != nil {
		t.Fatal(err)
	}
	largeNewData := bytesRepeat('x', 1024*1024+1)
	largeNewHash, err := store.WriteObject(largeNewData)
	if err != nil {
		t.Fatal(err)
	}
	smallOldHash, err := store.WriteObject([]byte("old\n"))
	if err != nil {
		t.Fatal(err)
	}
	smallNewHash, err := store.WriteObject([]byte("new\n"))
	if err != nil {
		t.Fatal(err)
	}

	patch := store.FullPatch(
		&Manifest{Files: map[string]FileEntry{
			"large.txt": {Type: "file", SHA256: largeOldHash, Size: 6, Mode: 0o644},
			"small.txt": {Type: "file", SHA256: smallOldHash, Size: 4, Mode: 0o644},
		}},
		&Manifest{Files: map[string]FileEntry{
			"large.txt": {Type: "file", SHA256: largeNewHash, Size: int64(len(largeNewData)), Mode: 0o644},
			"small.txt": {Type: "file", SHA256: smallNewHash, Size: 4, Mode: 0o644},
		}},
	)
	if !strings.Contains(patch, "Patch skipped for large.txt") {
		t.Fatalf("patch = %q, want skipped large file summary", patch)
	}
	if !strings.Contains(patch, "--- small.txt") || !strings.Contains(patch, "+new") {
		t.Fatalf("patch = %q, want small file unified diff", patch)
	}
}

func bytesRepeat(b byte, n int) []byte {
	data := make([]byte, n)
	for i := range data {
		data[i] = b
	}
	return data
}

func TestParseDuration(t *testing.T) {
	tests := []struct {
		input    string
		expected time.Duration
	}{
		{"7d", 7 * 24 * time.Hour},
		{"12h", 12 * time.Hour},
		{"30m", 30 * time.Minute},
		{"45s", 45 * time.Second},
		{"1d12h", 36 * time.Hour},
	}

	for _, tt := range tests {
		d, err := ParseDuration(tt.input)
		if err != nil {
			t.Errorf("ParseDuration(%q) error: %v", tt.input, err)
			continue
		}
		if d != tt.expected {
			t.Errorf("ParseDuration(%q) = %v, want %v", tt.input, d, tt.expected)
		}
	}
}

func TestRequireSafeCheckpointID(t *testing.T) {
	valid := []string{"cp-123456-test-abcd", "cp-cold-start-deadbeef", "my-checkpoint.1"}
	invalid := []string{"../etc/passwd", "cp/../../bad", "cp\000evil"}

	for _, id := range valid {
		if err := RequireSafeCheckpointID(id); err != nil {
			t.Errorf("expected %q to be valid: %v", id, err)
		}
	}

	for _, id := range invalid {
		if err := RequireSafeCheckpointID(id); err == nil {
			t.Errorf("expected %q to be invalid", id)
		}
	}
}

func TestResolveWorkspacePath(t *testing.T) {
	_, err := ResolveWorkspacePath("/workspace", "../etc/passwd")
	if err == nil {
		t.Error("expected error for path traversal")
	}

	_, err = ResolveWorkspacePath("/workspace", "/etc/passwd")
	if err == nil {
		t.Error("expected error for absolute path")
	}

	result, err := ResolveWorkspacePath("/workspace", "src/main.go")
	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	if result != "/workspace/src/main.go" {
		t.Errorf("expected /workspace/src/main.go, got %q", result)
	}
}

func TestComputeStateHash(t *testing.T) {
	files1 := map[string]FileEntry{
		"a.txt": {Type: "file", SHA256: "abc", Mode: 0o644},
		"b.txt": {Type: "file", SHA256: "def", Mode: 0o644},
	}

	files2 := map[string]FileEntry{
		"a.txt": {Type: "file", SHA256: "abc", Mode: 0o644},
		"b.txt": {Type: "file", SHA256: "def", Mode: 0o644},
	}

	files3 := map[string]FileEntry{
		"a.txt": {Type: "file", SHA256: "xyz", Mode: 0o644},
	}

	h1 := ComputeStateHash(files1)
	h2 := ComputeStateHash(files2)
	h3 := ComputeStateHash(files3)

	if h1 != h2 {
		t.Error("identical file sets should have same state hash")
	}
	if h1 == h3 {
		t.Error("different file sets should have different state hashes")
	}
}

func TestFormatCheckpointsList(t *testing.T) {
	now := time.Now()
	checkpoints := []*Manifest{
		{
			ID:        "cp-120000-test-abcd",
			CreatedAt: now.Add(-5 * time.Minute),
			Metadata:  Metadata{Label: "test checkpoint"},
		},
	}

	output := FormatCheckpointsList(checkpoints, now)
	if !strings.Contains(output, "cp-120000-test-abcd") {
		t.Error("expected checkpoint ID in output")
	}
	if !strings.Contains(output, "test checkpoint") {
		t.Error("expected label in output")
	}
}

func TestManifestJSON(t *testing.T) {
	m := &Manifest{
		ID:            "cp-test",
		CreatedAt:     time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		SchemaVersion: 1,
		WorkspaceRoot: "/test",
		StateHash:     "abc123",
		Files: map[string]FileEntry{
			"test.go": {Type: "file", SHA256: "def456", Size: 100, Mode: 0o644},
		},
	}

	data, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}

	var m2 Manifest
	if err := json.Unmarshal(data, &m2); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}

	if m2.ID != m.ID {
		t.Errorf("expected ID %q, got %q", m.ID, m2.ID)
	}
	if m2.Files["test.go"].SHA256 != "def456" {
		t.Errorf("expected SHA256 'def456', got %q", m2.Files["test.go"].SHA256)
	}
}

// --- Session correlation tests ---

func TestStore_CreateCheckpointWithSessionFields(t *testing.T) {
	store, tmpDir, cleanup := setupTestStore(t)
	defer cleanup()

	if err := createTestFiles(tmpDir, map[string]string{"a.txt": "hello"}); err != nil {
		t.Fatal(err)
	}

	cp, err := store.CreateCheckpoint(CheckpointOptions{
		Label:      "session-test",
		Source:     "auto",
		SessionID:  "session-abc",
		RunID:      "run-xyz",
		TurnNumber: 3,
	})
	if err != nil {
		t.Fatalf("CreateCheckpoint failed: %v", err)
	}

	if cp.Metadata.SessionID != "session-abc" {
		t.Errorf("expected SessionID 'session-abc', got %q", cp.Metadata.SessionID)
	}
	if cp.Metadata.RunID != "run-xyz" {
		t.Errorf("expected RunID 'run-xyz', got %q", cp.Metadata.RunID)
	}
	if cp.Metadata.TurnNumber != 3 {
		t.Errorf("expected TurnNumber 3, got %d", cp.Metadata.TurnNumber)
	}

	// Verify persistence round-trip
	loaded, err := store.ShowCheckpoint(cp.ID)
	if err != nil {
		t.Fatalf("ShowCheckpoint failed: %v", err)
	}
	if loaded.Metadata.SessionID != "session-abc" {
		t.Errorf("round-trip SessionID: got %q", loaded.Metadata.SessionID)
	}
	if loaded.Metadata.RunID != "run-xyz" {
		t.Errorf("round-trip RunID: got %q", loaded.Metadata.RunID)
	}
	if loaded.Metadata.TurnNumber != 3 {
		t.Errorf("round-trip TurnNumber: got %d", loaded.Metadata.TurnNumber)
	}
}

func TestStore_CreateCheckpointWithoutSessionFields(t *testing.T) {
	store, tmpDir, cleanup := setupTestStore(t)
	defer cleanup()

	if err := createTestFiles(tmpDir, map[string]string{"a.txt": "hello"}); err != nil {
		t.Fatal(err)
	}

	cp, err := store.CreateCheckpoint(CheckpointOptions{
		Label:  "no-session",
		Source: "manual",
	})
	if err != nil {
		t.Fatalf("CreateCheckpoint failed: %v", err)
	}

	// Session fields should be empty (backward compatible)
	if cp.Metadata.SessionID != "" {
		t.Errorf("expected empty SessionID, got %q", cp.Metadata.SessionID)
	}
	if cp.Metadata.RunID != "" {
		t.Errorf("expected empty RunID, got %q", cp.Metadata.RunID)
	}
	if cp.Metadata.TurnNumber != 0 {
		t.Errorf("expected TurnNumber 0, got %d", cp.Metadata.TurnNumber)
	}

	// JSON serialization should omit empty session fields
	data, err := json.Marshal(cp.Metadata)
	if err != nil {
		t.Fatalf("Marshal Metadata failed: %v", err)
	}
	if strings.Contains(string(data), "sessionId") {
		t.Error("JSON should omit empty sessionId")
	}
}

func TestStore_ListCheckpointsBySession(t *testing.T) {
	store, tmpDir, cleanup := setupTestStore(t)
	defer cleanup()

	if err := createTestFiles(tmpDir, map[string]string{"a.txt": "v1"}); err != nil {
		t.Fatal(err)
	}

	// Create checkpoints for session A
	cpA1, _ := store.CreateCheckpoint(CheckpointOptions{Label: "a1", SessionID: "session-a", TurnNumber: 1})
	if err := os.WriteFile(filepath.Join(tmpDir, "a.txt"), []byte("v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	cpA2, _ := store.CreateCheckpoint(CheckpointOptions{Label: "a2", SessionID: "session-a", TurnNumber: 2})

	// Create checkpoint for session B
	if err := os.WriteFile(filepath.Join(tmpDir, "a.txt"), []byte("v3"), 0o644); err != nil {
		t.Fatal(err)
	}
	cpB1, _ := store.CreateCheckpoint(CheckpointOptions{Label: "b1", SessionID: "session-b", TurnNumber: 1})

	// Create checkpoint with no session
	if err := os.WriteFile(filepath.Join(tmpDir, "a.txt"), []byte("v4"), 0o644); err != nil {
		t.Fatal(err)
	}
	cpNoSession, _ := store.CreateCheckpoint(CheckpointOptions{Label: "no-session"})

	// List session A
	aCPs, err := store.ListCheckpointsBySession("session-a")
	if err != nil {
		t.Fatalf("ListCheckpointsBySession failed: %v", err)
	}
	if len(aCPs) != 2 {
		t.Fatalf("expected 2 checkpoints for session-a, got %d", len(aCPs))
	}
	ids := map[string]bool{cpA1.ID: true, cpA2.ID: true}
	for _, cp := range aCPs {
		if !ids[cp.ID] {
			t.Errorf("unexpected checkpoint %s in session-a results", cp.ID)
		}
	}

	// List session B
	bCPs, err := store.ListCheckpointsBySession("session-b")
	if err != nil {
		t.Fatalf("ListCheckpointsBySession failed: %v", err)
	}
	if len(bCPs) != 1 {
		t.Fatalf("expected 1 checkpoint for session-b, got %d", len(bCPs))
	}
	if bCPs[0].ID != cpB1.ID {
		t.Errorf("expected %s, got %s", cpB1.ID, bCPs[0].ID)
	}

	// List non-existent session
	noneCPs, err := store.ListCheckpointsBySession("session-none")
	if err != nil {
		t.Fatalf("ListCheckpointsBySession failed: %v", err)
	}
	if len(noneCPs) != 0 {
		t.Errorf("expected 0 checkpoints for non-existent session, got %d", len(noneCPs))
	}

	// Verify no-session checkpoint still in full list
	allCPs, _ := store.ListCheckpoints()
	found := false
	for _, cp := range allCPs {
		if cp.ID == cpNoSession.ID {
			found = true
			break
		}
	}
	if !found {
		t.Error("checkpoint without session should appear in full list")
	}
}

func TestStore_DeleteCheckpointsBySession(t *testing.T) {
	store, tmpDir, cleanup := setupTestStore(t)
	defer cleanup()

	if err := createTestFiles(tmpDir, map[string]string{"a.txt": "v1"}); err != nil {
		t.Fatal(err)
	}

	// Create checkpoints for session A
	store.CreateCheckpoint(CheckpointOptions{Label: "a1", SessionID: "session-a"})
	if err := os.WriteFile(filepath.Join(tmpDir, "a.txt"), []byte("v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	store.CreateCheckpoint(CheckpointOptions{Label: "a2", SessionID: "session-a"})

	// Create checkpoint for session B
	if err := os.WriteFile(filepath.Join(tmpDir, "a.txt"), []byte("v3"), 0o644); err != nil {
		t.Fatal(err)
	}
	cpB1, _ := store.CreateCheckpoint(CheckpointOptions{Label: "b1", SessionID: "session-b"})

	// Delete session A
	deleted, err := store.DeleteCheckpointsBySession("session-a")
	if err != nil {
		t.Fatalf("DeleteCheckpointsBySession failed: %v", err)
	}
	if deleted != 2 {
		t.Errorf("expected 2 deleted, got %d", deleted)
	}

	// Verify session A checkpoints are gone
	aCPs, _ := store.ListCheckpointsBySession("session-a")
	if len(aCPs) != 0 {
		t.Errorf("expected 0 checkpoints for session-a after delete, got %d", len(aCPs))
	}

	// Verify session B checkpoint still exists
	bCPs, _ := store.ListCheckpointsBySession("session-b")
	if len(bCPs) != 1 {
		t.Errorf("expected 1 checkpoint for session-b, got %d", len(bCPs))
	}
	if bCPs[0].ID != cpB1.ID {
		t.Errorf("session-b checkpoint should survive deletion of session-a")
	}

	// Delete non-existent session
	deleted, err = store.DeleteCheckpointsBySession("session-none")
	if err != nil {
		t.Fatalf("DeleteCheckpointsBySession failed: %v", err)
	}
	if deleted != 0 {
		t.Errorf("expected 0 deleted for non-existent session, got %d", deleted)
	}
}

func TestStore_DeleteCheckpointsBySessionWithNoSessionCheckpoints(t *testing.T) {
	store, tmpDir, cleanup := setupTestStore(t)
	defer cleanup()

	if err := createTestFiles(tmpDir, map[string]string{"a.txt": "v1"}); err != nil {
		t.Fatal(err)
	}

	// Create checkpoint without session
	cp, _ := store.CreateCheckpoint(CheckpointOptions{Label: "no-session"})

	// Delete by session should not affect checkpoints without session
	deleted, err := store.DeleteCheckpointsBySession("some-session")
	if err != nil {
		t.Fatalf("DeleteCheckpointsBySession failed: %v", err)
	}
	if deleted != 0 {
		t.Errorf("expected 0 deleted, got %d", deleted)
	}

	// Verify no-session checkpoint still exists
	loaded, err := store.ShowCheckpoint(cp.ID)
	if err != nil {
		t.Fatalf("no-session checkpoint should still exist: %v", err)
	}
	if loaded.ID != cp.ID {
		t.Errorf("expected %s, got %s", cp.ID, loaded.ID)
	}
}
