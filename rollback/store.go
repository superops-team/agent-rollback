// Package rollback provides a content-addressed snapshot engine for AI agent workspaces.
// It enables checkpoint creation, listing, diffing, restoring, and selective rollback
// of file changes made by AI coding agents.
package rollback

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// SchemaVersion is the current manifest schema version.
const SchemaVersion = 1

// DefaultStoreDir is the default directory name for the rollback store.
const DefaultStoreDir = ".agent-rollback"

// DefaultExcludeDirs are directories excluded from workspace scanning.
var DefaultExcludeDirs = map[string]bool{
	".agent-rollback": true,
	".git":            true,
	".hg":             true,
	".svn":            true,
	"node_modules":    true,
	".idea":           true,
	".vscode":         true,
	"vendor":          true,
	"__pycache__":     true,
	".tox":            true,
}

// safeCheckpointIDPattern validates checkpoint IDs to prevent path traversal.
var safeCheckpointIDPattern = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)

// FileEntry represents a single file or symlink in a checkpoint manifest.
type FileEntry struct {
	Type   string `json:"type"`             // "file" or "symlink"
	SHA256 string `json:"sha256,omitempty"`  // content hash (for files)
	Size   int64  `json:"size,omitempty"`     // file size in bytes
	Mode   uint32 `json:"mode"`               // file mode (& 0o777)
	Target string `json:"target,omitempty"`   // symlink target
}

// FileIdentity returns a string that uniquely identifies this file entry's content.
func (e FileEntry) FileIdentity() string {
	if e.Type == "symlink" {
		return fmt.Sprintf("symlink:%s:%d", e.Target, e.Mode)
	}
	return fmt.Sprintf("file:%s:%d", e.SHA256, e.Mode)
}

// Metadata holds optional checkpoint metadata.
type Metadata struct {
	Label    string `json:"label,omitempty"`
	Source   string `json:"source,omitempty"` // manual, hook, run, mcp, op-revert-safety
	Pinned   bool   `json:"pinned"`
	PinName  string `json:"pinName,omitempty"`
	Phase    string `json:"phase,omitempty"` // before, after
	Prompt   string `json:"prompt,omitempty"`
	ToolName string `json:"toolName,omitempty"`
	Message  string `json:"message,omitempty"`

	// Session correlation (used by bingo integration).
	SessionID  string `json:"sessionId,omitempty"`
	RunID      string `json:"runId,omitempty"`
	TurnNumber int    `json:"turnNumber,omitempty"`
}

// Manifest represents a checkpoint manifest.
type Manifest struct {
	ID            string            `json:"id"`
	CreatedAt     time.Time         `json:"createdAt"`
	SchemaVersion int               `json:"schemaVersion"`
	WorkspaceRoot string            `json:"workspaceRoot"`
	StateHash     string            `json:"stateHash"`
	Metadata      Metadata          `json:"metadata"`
	Files         map[string]FileEntry `json:"files"`
}

// DiffEntry represents a single file difference between two checkpoints.
type DiffEntry struct {
	Path     string `json:"path"`
	Change   string `json:"change"` // "added", "deleted", "modified"
	Before   *FileEntry `json:"before,omitempty"`
	After    *FileEntry `json:"after,omitempty"`
}

// Store is the core storage engine for the rollback system.
type Store struct {
	workspaceRoot string
	storeRoot     string
	enumerator   fileEnumerator
	mu            sync.Mutex
}

// NewStore creates a new Store with the given workspace and store roots.
func NewStore(workspaceRoot, storeRoot string) *Store {
	return &Store{
		workspaceRoot: filepath.Clean(workspaceRoot),
		storeRoot:     filepath.Clean(storeRoot),
		enumerator:   defaultFileEnumerator{},
	}
}

// NewDefaultStore creates a Store using the default store directory.
func NewDefaultStore(workspaceRoot string) *Store {
	return NewStore(workspaceRoot, filepath.Join(workspaceRoot, DefaultStoreDir))
}

// WorkspaceRoot returns the workspace root path.
func (s *Store) WorkspaceRoot() string { return s.workspaceRoot }

// StoreRoot returns the store root path.
func (s *Store) StoreRoot() string { return s.storeRoot }

// ObjectsDir returns the objects directory path.
func (s *Store) ObjectsDir() string { return filepath.Join(s.storeRoot, "objects") }

// CheckpointsDir returns the checkpoints directory path.
func (s *Store) CheckpointsDir() string { return filepath.Join(s.storeRoot, "checkpoints") }

// OpsLogPath returns the operations log file path.
func (s *Store) OpsLogPath() string { return filepath.Join(s.storeRoot, "ops.jsonl") }

// Initialize creates the store directory structure.
func (s *Store) Initialize() error {
	dirs := []string{
		s.storeRoot,
		s.ObjectsDir(),
		s.CheckpointsDir(),
	}
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create store dir %s: %w", dir, err)
		}
	}
	return nil
}

// EnsureStore initializes the store if it doesn't exist.
func (s *Store) EnsureStore() error {
	if _, err := os.Stat(s.storeRoot); os.IsNotExist(err) {
		return s.Initialize()
	}
	return nil
}

// WriteObject writes a content-addressed object to the store.
// Returns the SHA-256 hash of the content. If the object already exists, it is a no-op.
func (s *Store) WriteObject(data []byte) (string, error) {
	hash := sha256.Sum256(data)
	hashStr := hex.EncodeToString(hash[:])

	prefix := hashStr[:2]
	objDir := filepath.Join(s.ObjectsDir(), prefix)
	if err := os.MkdirAll(objDir, 0o755); err != nil {
		return "", fmt.Errorf("create object dir: %w", err)
	}

	objPath := filepath.Join(objDir, hashStr)
	// Use O_CREATE|O_EXCL for atomic dedup — if file exists, skip.
	f, err := os.OpenFile(objPath, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o644)
	if err != nil {
		if os.IsExist(err) {
			return hashStr, nil // already stored
		}
		return "", fmt.Errorf("write object: %w", err)
	}
	defer f.Close()

	if _, err := f.Write(data); err != nil {
		// Clean up the partially written file
		os.Remove(objPath)
		return "", fmt.Errorf("write object data: %w", err)
	}

	return hashStr, nil
}

// ReadObject reads an object by its SHA-256 hash.
func (s *Store) ReadObject(hash string) ([]byte, error) {
	if len(hash) < 4 {
		return nil, fmt.Errorf("invalid hash: %s", hash)
	}
	prefix := hash[:2]
	objPath := filepath.Join(s.ObjectsDir(), prefix, hash)
	data, err := os.ReadFile(objPath)
	if err != nil {
		return nil, fmt.Errorf("read object %s: %w", hash, err)
	}
	return data, nil
}

// WriteSymlinkObject stores a symlink target as a content-addressed object.
func (s *Store) WriteSymlinkObject(target string) (string, error) {
	return s.WriteObject([]byte(target))
}

// ReadSymlinkObject reads a symlink target from an object hash.
func (s *Store) ReadSymlinkObject(hash string) (string, error) {
	data, err := s.ReadObject(hash)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// CollectGarbage removes objects not referenced by any checkpoint manifest.
// Returns the number of objects deleted and bytes reclaimed.
func (s *Store) CollectGarbage() (int, int64, error) {
	// Collect all referenced hashes
	referenced := make(map[string]bool)
	checkpoints, err := s.ListCheckpoints()
	if err != nil {
		return 0, 0, fmt.Errorf("list checkpoints for GC: %w", err)
	}
	for _, cp := range checkpoints {
		for _, entry := range cp.Files {
			if entry.SHA256 != "" {
				referenced[entry.SHA256] = true
			}
		}
	}

	// Scan objects directory
	var deletedCount int
	var deletedBytes int64

	prefixDirs, err := os.ReadDir(s.ObjectsDir())
	if err != nil {
		return 0, 0, fmt.Errorf("read objects dir: %w", err)
	}

	for _, prefixDir := range prefixDirs {
		if !prefixDir.IsDir() {
			continue
		}
		prefixPath := filepath.Join(s.ObjectsDir(), prefixDir.Name())

		objFiles, err := os.ReadDir(prefixPath)
		if err != nil {
			continue
		}

		for _, objFile := range objFiles {
			hash := objFile.Name()
			if referenced[hash] {
				continue
			}

			objPath := filepath.Join(prefixPath, hash)
			info, err := objFile.Info()
			if err != nil {
				continue
			}

			if err := os.Remove(objPath); err == nil {
				deletedCount++
				deletedBytes += info.Size()
			}
		}

		// Remove empty prefix directory
		if remaining, err := os.ReadDir(prefixPath); err == nil && len(remaining) == 0 {
			os.Remove(prefixPath)
		}
	}

	return deletedCount, deletedBytes, nil
}

// writeJSONAtomic writes JSON data to a file atomically using temp file + rename.
func writeJSONAtomic(path string, v interface{}) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create dir for atomic write: %w", err)
	}

	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal JSON: %w", err)
	}

	tmpPath := fmt.Sprintf("%s.%d.%s.tmp", path, os.Getpid(), randomHex(4))
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o644)
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	defer f.Close()

	if _, err := f.Write(data); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("write temp file: %w", err)
	}

	if err := f.Sync(); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("sync temp file: %w", err)
	}

	if err := os.Rename(tmpPath, path); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("rename temp file: %w", err)
	}

	return nil
}

// readJSONFile reads and unmarshals JSON from a file.
func readJSONFile(path string, v interface{}) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

// ComputeStateHash computes a hash of the sorted file entries for dedup.
func ComputeStateHash(files map[string]FileEntry) string {
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	h := sha256.New()
	for _, p := range paths {
		entry := files[p]
		fmt.Fprintf(h, "%s\t%s\t%d\n", p, entry.FileIdentity(), entry.Size)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// CreateCheckpointID generates a human-readable checkpoint ID.
func CreateCheckpointID(label string) string {
	now := time.Now()
	timePart := now.Format("150405")

	var slug string
	if label != "" {
		slug = slugify(label)
		if len(slug) > 32 {
			slug = slug[:32]
		}
	}

	if slug != "" {
		return fmt.Sprintf("cp-%s-%s-%s", timePart, slug, randomHex(2))
	}
	return fmt.Sprintf("cp-%s-%s", timePart, randomHex(3))
}

// slugify converts a label to a URL-safe slug.
func slugify(s string) string {
	s = strings.ToLower(s)
	s = regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	return s
}

// randomHex generates a random hex string of the given byte length.
func randomHex(bytes int) string {
	b := make([]byte, bytes)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// RequireSafeCheckpointID validates a checkpoint ID to prevent path traversal.
func RequireSafeCheckpointID(id string) error {
	if !safeCheckpointIDPattern.MatchString(id) {
		return fmt.Errorf("invalid checkpoint ID: %q contains unsafe characters", id)
	}
	return nil
}

// ResolveWorkspacePath ensures a relative path stays within the workspace root.
func ResolveWorkspacePath(workspaceRoot, relPath string) (string, error) {
	clean := filepath.Clean(relPath)
	if strings.HasPrefix(clean, "..") || filepath.IsAbs(clean) {
		return "", fmt.Errorf("path %q escapes workspace root", relPath)
	}
	return filepath.Join(workspaceRoot, clean), nil
}

// CopyFile copies a file from src to dst with the given mode.
func CopyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	// Write to temp file first, then rename for atomicity.
	tmpDst := dst + ".tmp"
	out, err := os.OpenFile(tmpDst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}

	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmpDst)
		return err
	}
	out.Close()

	if err := os.Rename(tmpDst, dst); err != nil {
		os.Remove(tmpDst)
		return err
	}

	return nil
}

// IsDir returns true if the path exists and is a directory.
func IsDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// IsGitRepo checks if the given directory is inside a Git repository.
func IsGitRepo(dir string) bool {
	// Check for .git directory or file (worktrees)
	gitPath := filepath.Join(dir, ".git")
	_, err := os.Stat(gitPath)
	return err == nil
}
