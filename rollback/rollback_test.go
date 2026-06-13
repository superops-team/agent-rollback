package rollback

import (
	"encoding/json"
	"os"
	"path/filepath"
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
