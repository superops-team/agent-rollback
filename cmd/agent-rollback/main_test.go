package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/superops-team/agent-rollback/rollback"
)

func TestParseDiffArgsHandlesPatchFlagWithoutTreatingItAsCheckpoint(t *testing.T) {
	fromID, toID, showPatch, err := parseDiffArgs([]string{"cp-before", "--patch"})
	if err != nil {
		t.Fatalf("parseDiffArgs returned error: %v", err)
	}
	if fromID != "cp-before" {
		t.Fatalf("fromID = %q, want cp-before", fromID)
	}
	if toID != "" {
		t.Fatalf("toID = %q, want empty", toID)
	}
	if !showPatch {
		t.Fatal("showPatch = false, want true")
	}
}

func TestParseDiffArgsHandlesPatchFlagBetweenCheckpointIDs(t *testing.T) {
	fromID, toID, showPatch, err := parseDiffArgs([]string{"cp-before", "-p", "cp-after"})
	if err != nil {
		t.Fatalf("parseDiffArgs returned error: %v", err)
	}
	if fromID != "cp-before" || toID != "cp-after" || !showPatch {
		t.Fatalf("got from=%q to=%q patch=%v, want cp-before cp-after true", fromID, toID, showPatch)
	}
}

func TestParseDiffArgsRejectsTooManyCheckpointIDs(t *testing.T) {
	_, _, _, err := parseDiffArgs([]string{"cp-one", "cp-two", "cp-three"})
	if err == nil || err.Error() != "too many checkpoint arguments" {
		t.Fatalf("parseDiffArgs error = %v, want too many checkpoint arguments", err)
	}
}

func TestSafetyCheckpointIDAllowsNilCheckpoint(t *testing.T) {
	if got := safetyCheckpointID(nil); got != "" {
		t.Fatalf("safetyCheckpointID(nil) = %q, want empty", got)
	}
}

func TestRunDiffPatchPrintsSkippedSummaryAndEligiblePatch(t *testing.T) {
	tmpDir := t.TempDir()
	store := rollback.NewDefaultStore(tmpDir)
	if err := store.Initialize(); err != nil {
		t.Fatalf("Initialize failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "large.txt"), []byte("small\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "small.txt"), []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cp1, err := store.CreateCheckpoint(rollback.CheckpointOptions{Label: "before"})
	if err != nil {
		t.Fatalf("CreateCheckpoint before failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "large.txt"), bytesRepeat('x', 1024*1024+1), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "small.txt"), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cp2, err := store.CreateCheckpoint(rollback.CheckpointOptions{Label: "after"})
	if err != nil {
		t.Fatalf("CreateCheckpoint after failed: %v", err)
	}

	output := captureStdout(t, func() {
		runDiff(store, []string{cp1.ID, "--patch", cp2.ID}, false)
	})
	if !strings.Contains(output, "Patch skipped for large.txt") || !strings.Contains(output, "exceeds maxPatchBytes") {
		t.Fatalf("output = %q, want skipped large file summary", output)
	}
	if !strings.Contains(output, "--- small.txt") || !strings.Contains(output, "+new") {
		t.Fatalf("output = %q, want eligible small file patch", output)
	}
}

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("create stdout pipe failed: %v", err)
	}
	os.Stdout = w
	defer func() { os.Stdout = old }()

	fn()

	if err := w.Close(); err != nil {
		t.Fatalf("close stdout pipe writer failed: %v", err)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("read stdout pipe failed: %v", err)
	}
	return string(data)
}

func bytesRepeat(b byte, n int) []byte {
	data := make([]byte, n)
	for i := range data {
		data[i] = b
	}
	return data
}
