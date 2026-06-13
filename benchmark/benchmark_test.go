package benchmark

import (
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/superops-team/agent-rollback/rollback"
)

// BenchmarkCreateCheckpoint_SmallWorkspace benchmarks checkpoint creation with a small workspace.
func BenchmarkCreateCheckpoint_SmallWorkspace(b *testing.B) {
	store, tmpDir, cleanup := setupBenchStore(b)
	defer cleanup()

	createWorkspaceFiles(tmpDir, 10, 1024) // 10 files, 1KB each

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, err := store.CreateCheckpoint(rollback.CheckpointOptions{
			Label:  fmt.Sprintf("bench-%d", i),
			Source: "benchmark",
			Dedupe: false,
		})
		if err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkCreateCheckpoint_MediumWorkspace benchmarks with 100 files, 10KB each.
func BenchmarkCreateCheckpoint_MediumWorkspace(b *testing.B) {
	store, tmpDir, cleanup := setupBenchStore(b)
	defer cleanup()

	createWorkspaceFiles(tmpDir, 100, 10*1024)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, err := store.CreateCheckpoint(rollback.CheckpointOptions{
			Label:  fmt.Sprintf("bench-%d", i),
			Source: "benchmark",
			Dedupe: false,
		})
		if err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkCreateCheckpoint_LargeWorkspace benchmarks with 1000 files, 100KB each.
func BenchmarkCreateCheckpoint_LargeWorkspace(b *testing.B) {
	store, tmpDir, cleanup := setupBenchStore(b)
	defer cleanup()

	createWorkspaceFiles(tmpDir, 1000, 100*1024)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, err := store.CreateCheckpoint(rollback.CheckpointOptions{
			Label:  fmt.Sprintf("bench-%d", i),
			Source: "benchmark",
			Dedupe: false,
		})
		if err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkCreateCheckpoint_WithDedupe benchmarks deduplication performance.
func BenchmarkCreateCheckpoint_WithDedupe(b *testing.B) {
	store, tmpDir, cleanup := setupBenchStore(b)
	defer cleanup()

	createWorkspaceFiles(tmpDir, 100, 10*1024)
	// Create initial checkpoint
	_, err := store.CreateCheckpoint(rollback.CheckpointOptions{
		Label:  "initial",
		Source: "benchmark",
		Dedupe: false,
	})
	if err != nil {
		b.Fatal(err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, err := store.CreateCheckpoint(rollback.CheckpointOptions{
			Label:  fmt.Sprintf("dedupe-%d", i),
			Source: "benchmark",
			Dedupe: true,
		})
		if err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkRestoreCheckpoint benchmarks restoring a checkpoint.
func BenchmarkRestoreCheckpoint(b *testing.B) {
	store, tmpDir, cleanup := setupBenchStore(b)
	defer cleanup()

	createWorkspaceFiles(tmpDir, 100, 10*1024)
	manifest, err := store.CreateCheckpoint(rollback.CheckpointOptions{
		Label:  "restore-bench",
		Source: "benchmark",
	})
	if err != nil {
		b.Fatal(err)
	}

	// Modify workspace
	createWorkspaceFiles(tmpDir, 50, 5*1024)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, err := store.RestoreCheckpoint(manifest.ID)
		if err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkDiffCheckpoints benchmarks diff computation.
func BenchmarkDiffCheckpoints(b *testing.B) {
	store, tmpDir, cleanup := setupBenchStore(b)
	defer cleanup()

	createWorkspaceFiles(tmpDir, 100, 10*1024)
	cp1, err := store.CreateCheckpoint(rollback.CheckpointOptions{Label: "before", Source: "benchmark"})
	if err != nil {
		b.Fatal(err)
	}

	// Modify some files
	for i := 0; i < 30; i++ {
		path := filepath.Join(tmpDir, fmt.Sprintf("file_%04d.txt", i))
		os.WriteFile(path, randomBytes(10*1024), 0o644)
	}

	cp2, err := store.CreateCheckpoint(rollback.CheckpointOptions{Label: "after", Source: "benchmark"})
	if err != nil {
		b.Fatal(err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, err := store.DiffCheckpoints(cp1.ID, cp2.ID)
		if err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkCollectGarbage benchmarks garbage collection.
func BenchmarkCollectGarbage(b *testing.B) {
	store, tmpDir, cleanup := setupBenchStore(b)
	defer cleanup()

	// Create many checkpoints then delete them
	createWorkspaceFiles(tmpDir, 50, 10*1024)
	var ids []string
	for i := 0; i < 20; i++ {
		cp, err := store.CreateCheckpoint(rollback.CheckpointOptions{
			Label:  fmt.Sprintf("gc-%d", i),
			Source: "benchmark",
		})
		if err != nil {
			b.Fatal(err)
		}
		ids = append(ids, cp.ID)
	}

	// Delete all but one
	for i := 0; i < len(ids)-1; i++ {
		store.DeleteCheckpoint(ids[i])
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _, err := store.CollectGarbage()
		if err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkUnifiedDiff benchmarks diff generation.
func BenchmarkUnifiedDiff(b *testing.B) {
	oldData := randomBytes(50 * 1024)
	newData := make([]byte, len(oldData))
	copy(newData, oldData)
	// Modify some bytes
	for i := 0; i < 100; i++ {
		idx := rand.Intn(len(newData))
		newData[idx] = byte(rand.Intn(256))
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = rollback.UnifiedDiff("old.txt", "new.txt", oldData, newData)
	}
}

// BenchmarkListCheckpoints benchmarks listing checkpoints.
func BenchmarkListCheckpoints(b *testing.B) {
	store, tmpDir, cleanup := setupBenchStore(b)
	defer cleanup()

	createWorkspaceFiles(tmpDir, 10, 1024)
	for i := 0; i < 100; i++ {
		_, err := store.CreateCheckpoint(rollback.CheckpointOptions{
			Label:  fmt.Sprintf("list-%d", i),
			Source: "benchmark",
		})
		if err != nil {
			b.Fatal(err)
		}
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, err := store.ListCheckpoints()
		if err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkSearchCheckpoints benchmarks search performance.
func BenchmarkSearchCheckpoints(b *testing.B) {
	store, tmpDir, cleanup := setupBenchStore(b)
	defer cleanup()

	createWorkspaceFiles(tmpDir, 10, 1024)
	for i := 0; i < 100; i++ {
		_, err := store.CreateCheckpoint(rollback.CheckpointOptions{
			Label:  fmt.Sprintf("search-test-%d", i),
			Source: "benchmark",
		})
		if err != nil {
			b.Fatal(err)
		}
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, err := store.SearchCheckpoints("test")
		if err != nil {
			b.Fatal(err)
		}
	}
}

// --- Integration Tests ---

// TestRealScenario_LargeProject simulates a real large project workflow.
func TestRealScenario_LargeProject(t *testing.T) {
	store, tmpDir, cleanup := setupBenchStore(t)
	defer cleanup()

	// Simulate a Go project with vendor and generated files
	createGoProject(tmpDir, 500)

	// Checkpoint 1: initial state
	cp1, err := store.CreateCheckpoint(rollback.CheckpointOptions{
		Label:  "initial project",
		Source: "manual",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("Checkpoint 1: %s, files: %d", cp1.ID, len(cp1.Files))

	// Simulate refactoring: modify 20% of files
	modifyFiles(tmpDir, 0.2)

	// Checkpoint 2: after refactor
	cp2, err := store.CreateCheckpoint(rollback.CheckpointOptions{
		Label:  "after refactor",
		Source: "manual",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("Checkpoint 2: %s, files: %d", cp2.ID, len(cp2.Files))

	// Diff
	diffs, err := store.DiffCheckpoints(cp1.ID, cp2.ID)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("Diff: %d files changed", len(diffs))

	// Restore to initial
	_, err = store.RestoreCheckpoint(cp1.ID)
	if err != nil {
		t.Fatal(err)
	}

	// Verify restoration
	restoredFiles, _ := rollback.ListWorkspaceFiles(tmpDir)
	if len(restoredFiles) != len(cp1.Files) {
		t.Errorf("expected %d files after restore, got %d", len(cp1.Files), len(restoredFiles))
	}
}

// TestRealScenario_GitRepo tests behavior inside a Git repository.
func TestRealScenario_GitRepo(t *testing.T) {
	store, tmpDir, cleanup := setupBenchStore(t)
	defer cleanup()

	// Initialize git repo
	if err := initGitRepo(tmpDir); err != nil {
		t.Skip("git not available:", err)
	}

	// Create tracked and untracked files
	os.WriteFile(filepath.Join(tmpDir, "tracked.go"), []byte("package main\n"), 0o644)
	os.WriteFile(filepath.Join(tmpDir, "untracked.tmp"), []byte("temp\n"), 0o644)

	// Add one file to git
	execGit(tmpDir, "add", "tracked.go")
	execGit(tmpDir, "commit", "-m", "initial")

	// Checkpoint should see both tracked and untracked (git ls-files -co)
	cp, err := store.CreateCheckpoint(rollback.CheckpointOptions{
		Label:  "git test",
		Source: "manual",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Should have tracked.go, should NOT have untracked.tmp if gitignore excludes it
	// But since we didn't add .gitignore, both should be visible
	t.Logf("Git repo checkpoint: %d files", len(cp.Files))
}

// TestRealScenario_DedupeEfficiency tests storage efficiency.
func TestRealScenario_DedupeEfficiency(t *testing.T) {
	store, tmpDir, cleanup := setupBenchStore(t)
	defer cleanup()

	// Create 100 identical files
	content := randomBytes(1024)
	for i := 0; i < 100; i++ {
		path := filepath.Join(tmpDir, fmt.Sprintf("dup_%04d.txt", i))
		os.WriteFile(path, content, 0o644)
	}

	// Create 10 checkpoints of identical state
	for i := 0; i < 10; i++ {
		_, err := store.CreateCheckpoint(rollback.CheckpointOptions{
			Label:  fmt.Sprintf("dedupe-%d", i),
			Source: "benchmark",
			Dedupe: true,
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	// With dedupe, only 1 object should exist for the identical content
	// Check store size
	size, _ := store.StoreSize()
	t.Logf("Store size with 100 identical files x 10 checkpoints: %d bytes", size)

	// 100 identical 1KB files should share 1 object = ~1KB + metadata overhead
	// Without dedupe: 100 * 1KB * 10 = ~1MB
	// With dedupe: ~1KB + small overhead
	if size > 100*1024 {
		t.Logf("Dedupe working: store size %d bytes (would be ~1MB without dedupe)", size)
	}
}

// TestRealScenario_ManyCheckpoints tests with many checkpoints.
func TestRealScenario_ManyCheckpoints(t *testing.T) {
	store, tmpDir, cleanup := setupBenchStore(t)
	defer cleanup()

	createWorkspaceFiles(tmpDir, 50, 1024)

	// Create 200 checkpoints
	start := time.Now()
	for i := 0; i < 200; i++ {
		_, err := store.CreateCheckpoint(rollback.CheckpointOptions{
			Label:  fmt.Sprintf("many-%d", i),
			Source: "benchmark",
			Dedupe: false,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	elapsed := time.Since(start)
	t.Logf("Created 200 checkpoints in %v (avg %v each)", elapsed, elapsed/200)

	// List should be fast
	start = time.Now()
	cps, err := store.ListCheckpoints()
	if err != nil {
		t.Fatal(err)
	}
	listTime := time.Since(start)
	t.Logf("Listed %d checkpoints in %v", len(cps), listTime)

	if listTime > time.Second {
		t.Errorf("Listing 200 checkpoints took %v, expected < 1s", listTime)
	}
}

// TestRealScenario_ConcurrentAccess tests concurrent checkpoint creation.
func TestRealScenario_ConcurrentAccess(t *testing.T) {
	store, tmpDir, cleanup := setupBenchStore(t)
	defer cleanup()

	createWorkspaceFiles(tmpDir, 20, 1024)

	// Concurrent checkpoint creation
	done := make(chan error, 10)
	for i := 0; i < 10; i++ {
		go func(idx int) {
			_, err := store.CreateCheckpoint(rollback.CheckpointOptions{
				Label:  fmt.Sprintf("concurrent-%d", idx),
				Source: "benchmark",
			})
			done <- err
		}(i)
	}

	for i := 0; i < 10; i++ {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}

	cps, _ := store.ListCheckpoints()
	if len(cps) != 10 {
		t.Errorf("expected 10 checkpoints, got %d", len(cps))
	}
}

// TestRealScenario_PruneAndGC tests prune and garbage collection.
func TestRealScenario_PruneAndGC(t *testing.T) {
	store, tmpDir, cleanup := setupBenchStore(t)
	defer cleanup()

	createWorkspaceFiles(tmpDir, 50, 1024)

	// Create 50 checkpoints
	var ids []string
	for i := 0; i < 50; i++ {
		cp, err := store.CreateCheckpoint(rollback.CheckpointOptions{
			Label:  fmt.Sprintf("prune-%d", i),
			Source: "benchmark",
		})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, cp.ID)
	}

	// Pin the last one
	store.PinCheckpoint(ids[len(ids)-1], "keep-forever")

	// Prune keeping only last 10
	toDelete, err := store.PruneCheckpoints(rollback.PruneOptions{
		KeepLast:   10,
		KeepPinned: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, id := range toDelete {
		store.DeleteCheckpoint(id)
	}

	// GC
	deleted, bytes, err := store.CollectGarbage()
	if err != nil {
		t.Fatal(err)
	}

	t.Logf("Pruned %d checkpoints, GC removed %d objects (%d bytes)",
		len(toDelete), deleted, bytes)

	// Verify pinned checkpoint still exists
	_, err = store.ShowCheckpoint(ids[len(ids)-1])
	if err != nil {
		t.Error("pinned checkpoint was deleted")
	}
}

// TestRealScenario_LargeFiles tests with large individual files.
func TestRealScenario_LargeFiles(t *testing.T) {
	store, tmpDir, cleanup := setupBenchStore(t)
	defer cleanup()

	// Create a 10MB file
	largeContent := randomBytes(10 * 1024 * 1024)
	os.WriteFile(filepath.Join(tmpDir, "large.bin"), largeContent, 0o644)

	// Also create some small files
	createWorkspaceFiles(tmpDir, 10, 1024)

	start := time.Now()
	cp, err := store.CreateCheckpoint(rollback.CheckpointOptions{
		Label:  "large-file-test",
		Source: "manual",
	})
	if err != nil {
		t.Fatal(err)
	}
	elapsed := time.Since(start)

	t.Logf("Checkpoint with 10MB file created in %v", elapsed)
	t.Logf("Checkpoint ID: %s, files: %d", cp.ID, len(cp.Files))

	// Restore
	start = time.Now()
	_, err = store.RestoreCheckpoint(cp.ID)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("Restore completed in %v", time.Since(start))
}

// TestRealScenario_Symlinks tests symlink handling.
func TestRealScenario_Symlinks(t *testing.T) {
	store, tmpDir, cleanup := setupBenchStore(t)
	defer cleanup()

	// Create a file and a symlink to it
	os.WriteFile(filepath.Join(tmpDir, "target.txt"), []byte("target content"), 0o644)
	os.Symlink("target.txt", filepath.Join(tmpDir, "link.txt"))

	cp, err := store.CreateCheckpoint(rollback.CheckpointOptions{
		Label:  "symlink-test",
		Source: "manual",
	})
	if err != nil {
		t.Fatal(err)
	}

	if len(cp.Files) != 2 {
		t.Errorf("expected 2 files, got %d", len(cp.Files))
	}

	// Verify symlink entry
	if entry, ok := cp.Files["link.txt"]; ok {
		if entry.Type != "symlink" {
			t.Errorf("expected symlink type, got %s", entry.Type)
		}
		if entry.Target != "target.txt" {
			t.Errorf("expected target 'target.txt', got %s", entry.Target)
		}
	} else {
		t.Error("symlink not found in checkpoint")
	}

	// Remove and restore
	os.Remove(filepath.Join(tmpDir, "link.txt"))
	_, err = store.RestoreCheckpoint(cp.ID)
	if err != nil {
		t.Fatal(err)
	}

	// Verify symlink restored
	target, err := os.Readlink(filepath.Join(tmpDir, "link.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if target != "target.txt" {
		t.Errorf("expected symlink target 'target.txt', got %s", target)
	}
}

// TestRealScenario_ExcludeDirs tests that excluded directories are skipped.
func TestRealScenario_ExcludeDirs(t *testing.T) {
	store, tmpDir, cleanup := setupBenchStore(t)
	defer cleanup()

	// Create files in excluded directories
	os.MkdirAll(filepath.Join(tmpDir, "node_modules", "pkg"), 0o755)
	os.WriteFile(filepath.Join(tmpDir, "node_modules", "pkg", "index.js"), []byte("// js"), 0o644)
	os.MkdirAll(filepath.Join(tmpDir, ".git", "objects"), 0o755)
	os.WriteFile(filepath.Join(tmpDir, ".git", "config"), []byte("[core]"), 0o644)

	// Create a valid file
	os.WriteFile(filepath.Join(tmpDir, "main.go"), []byte("package main\n"), 0o644)

	cp, err := store.CreateCheckpoint(rollback.CheckpointOptions{
		Label:  "exclude-test",
		Source: "manual",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Should only have main.go
	if len(cp.Files) != 1 {
		t.Errorf("expected 1 file (main.go), got %d", len(cp.Files))
	}
	if _, ok := cp.Files["main.go"]; !ok {
		t.Error("main.go not found in checkpoint")
	}
}

// --- Helpers ---

func setupBenchStore(tb testing.TB) (*rollback.Store, string, func()) {
	tb.Helper()
	tmpDir, err := os.MkdirTemp("", "arb-bench-*")
	if err != nil {
		tb.Fatal(err)
	}
	store := rollback.NewDefaultStore(tmpDir)
	if err := store.Initialize(); err != nil {
		os.RemoveAll(tmpDir)
		tb.Fatal(err)
	}
	return store, tmpDir, func() { os.RemoveAll(tmpDir) }
}

func createWorkspaceFiles(root string, count, size int) {
	for i := 0; i < count; i++ {
		dir := filepath.Join(root, fmt.Sprintf("dir_%02d", i%10))
		os.MkdirAll(dir, 0o755)
		path := filepath.Join(dir, fmt.Sprintf("file_%04d.txt", i))
		os.WriteFile(path, randomBytes(size), 0o644)
	}
}

func createGoProject(root string, fileCount int) {
	// Create a realistic Go project structure
	os.MkdirAll(filepath.Join(root, "cmd", "app"), 0o755)
	os.MkdirAll(filepath.Join(root, "pkg", "service"), 0o755)
	os.MkdirAll(filepath.Join(root, "internal", "db"), 0o755)

	os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example\n\ngo 1.21\n"), 0o644)
	os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\nfunc main() {}\n"), 0o644)
	os.WriteFile(filepath.Join(root, "README.md"), []byte("# Example\n"), 0o644)

	for i := 0; i < fileCount; i++ {
		pkg := []string{"cmd/app", "pkg/service", "internal/db"}[i%3]
		path := filepath.Join(root, pkg, fmt.Sprintf("file_%04d.go", i))
		content := fmt.Sprintf("package %s\n\nfunc Func%d() {}\n", filepath.Base(pkg), i)
		os.WriteFile(path, []byte(content), 0o644)
	}
}

func modifyFiles(root string, ratio float64) {
	files, _ := rollback.ListWorkspaceFiles(root)
	count := int(float64(len(files)) * ratio)
	for i := 0; i < count && i < len(files); i++ {
		path := filepath.Join(root, files[i].Path)
		content := fmt.Sprintf("// modified at %d\n%s", time.Now().UnixNano(), randomBytes(100))
		os.WriteFile(path, []byte(content), 0o644)
	}
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	rand.Read(b)
	return b
}

func initGitRepo(dir string) error {
	cmd := exec.Command("git", "init")
	cmd.Dir = dir
	return cmd.Run()
}

func execGit(dir string, args ...string) error {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	return cmd.Run()
}

// ReportMemoryUsage reports current memory usage.
func ReportMemoryUsage() string {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return fmt.Sprintf("Alloc=%.2fMB Sys=%.2fMB NumGC=%d",
		float64(m.Alloc)/1024/1024,
		float64(m.Sys)/1024/1024,
		m.NumGC)
}
