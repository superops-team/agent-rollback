package rollback

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// WorkspaceFile represents a file discovered in the workspace.
type WorkspaceFile struct {
	Path  string
	Type  string // "file" or "symlink"
	Mode  os.FileMode
	Size  int64
	Target string // symlink target
}

type fileEnumerator interface {
	ListWorkspaceFiles(workspaceRoot string) ([]WorkspaceFile, error)
}

type defaultFileEnumerator struct{}

func (defaultFileEnumerator) ListWorkspaceFiles(workspaceRoot string) ([]WorkspaceFile, error) {
	return ListWorkspaceFiles(workspaceRoot)
}

// ListWorkspaceFiles enumerates all tracked files in the workspace.
// It uses `git ls-files` when inside a Git repo, otherwise falls back to filesystem walk.
func ListWorkspaceFiles(workspaceRoot string) ([]WorkspaceFile, error) {
	if IsGitRepo(workspaceRoot) {
		return listGitFiles(workspaceRoot)
	}
	return listFSFiles(workspaceRoot)
}

// listGitFiles uses `git ls-files` to enumerate tracked and untracked files.
func listGitFiles(workspaceRoot string) ([]WorkspaceFile, error) {
	// Get tracked and untracked (cached + others), respecting .gitignore
	cmd := exec.Command("git", "ls-files", "-co", "--exclude-standard", "-z")
	cmd.Dir = workspaceRoot

	output, err := cmd.Output()
	if err != nil {
		// Fall back to filesystem walk if git fails
		return listFSFiles(workspaceRoot)
	}

	if len(output) == 0 {
		return nil, nil
	}

	// Split on null bytes
	entries := bytes.Split(output, []byte{0})
	// Last entry may be empty due to trailing null
	if len(entries) > 0 && len(entries[len(entries)-1]) == 0 {
		entries = entries[:len(entries)-1]
	}

	var files []WorkspaceFile
	for _, entry := range entries {
		relPath := string(entry)
		if relPath == "" {
			continue
		}

		// Skip excluded directories
		parts := strings.Split(relPath, string(filepath.Separator))
		if isExcluded(parts) {
			continue
		}

		fullPath := filepath.Join(workspaceRoot, relPath)
		info, err := os.Lstat(fullPath)
		if err != nil {
			continue
		}

		wf := WorkspaceFile{
			Path: relPath,
			Mode: info.Mode(),
		}

		if info.Mode()&os.ModeSymlink != 0 {
			wf.Type = "symlink"
			target, err := os.Readlink(fullPath)
			if err == nil {
				wf.Target = target
			}
		} else if info.Mode().IsRegular() {
			wf.Type = "file"
			wf.Size = info.Size()
		} else {
			continue // skip special files
		}

		files = append(files, wf)
	}

	return files, nil
}

// listFSFiles recursively walks the filesystem to enumerate files.
func listFSFiles(workspaceRoot string) ([]WorkspaceFile, error) {
	var files []WorkspaceFile

	err := filepath.WalkDir(workspaceRoot, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil // skip errors
		}

		relPath, err := filepath.Rel(workspaceRoot, path)
		if err != nil {
			return nil
		}

		// Skip root
		if relPath == "." {
			return nil
		}

		// Check excluded directories
		parts := strings.Split(relPath, string(filepath.Separator))
		if isExcluded(parts) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		info, err := d.Info()
		if err != nil {
			return nil
		}

		if info.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(path)
			if err != nil {
				return nil
			}
			files = append(files, WorkspaceFile{
				Path:   relPath,
				Type:   "symlink",
				Mode:   info.Mode(),
				Target: target,
			})
		} else if info.Mode().IsRegular() {
			files = append(files, WorkspaceFile{
				Path: relPath,
				Type: "file",
				Mode: info.Mode(),
				Size: info.Size(),
			})
		}

		return nil
	})

	if err != nil {
		return nil, fmt.Errorf("walk workspace: %w", err)
	}

	return files, nil
}

// isExcluded checks if any path component is in the exclude list.
func isExcluded(parts []string) bool {
	for _, part := range parts {
		if DefaultExcludeDirs[part] {
			return true
		}
	}
	return false
}

// ReadFileContent reads the content of a workspace file.
func ReadFileContent(workspaceRoot, relPath string) ([]byte, error) {
	fullPath, err := ResolveWorkspacePath(workspaceRoot, relPath)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(fullPath)
}

// ReadSymlink reads the target of a workspace symlink.
func ReadSymlink(workspaceRoot, relPath string) (string, error) {
	fullPath, err := ResolveWorkspacePath(workspaceRoot, relPath)
	if err != nil {
		return "", err
	}
	return os.Readlink(fullPath)
}

// DeleteFile removes a file or symlink from the workspace.
func DeleteFile(workspaceRoot, relPath string) error {
	fullPath, err := ResolveWorkspacePath(workspaceRoot, relPath)
	if err != nil {
		return err
	}
	return os.Remove(fullPath)
}

// WriteFile writes content to a workspace file atomically.
func WriteFile(workspaceRoot, relPath string, data []byte, mode os.FileMode) error {
	fullPath, err := ResolveWorkspacePath(workspaceRoot, relPath)
	if err != nil {
		return err
	}

	dir := filepath.Dir(fullPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	tmpPath := fullPath + ".rollback-tmp"
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}

	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(tmpPath)
		return err
	}
	f.Close()

	if err := os.Rename(tmpPath, fullPath); err != nil {
		os.Remove(tmpPath)
		return err
	}

	return nil
}

// CreateSymlink creates a symlink in the workspace.
func CreateSymlink(workspaceRoot, relPath, target string) error {
	fullPath, err := ResolveWorkspacePath(workspaceRoot, relPath)
	if err != nil {
		return err
	}

	dir := filepath.Dir(fullPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	os.Remove(fullPath) // remove existing if any
	return os.Symlink(target, fullPath)
}

// CurrentWorkspaceFiles returns a sorted list of current workspace files as a map.
func CurrentWorkspaceFiles(workspaceRoot string) (map[string]FileEntry, error) {
	files, err := ListWorkspaceFiles(workspaceRoot)
	if err != nil {
		return nil, err
	}

	result := make(map[string]FileEntry, len(files))
	for _, f := range files {
		entry := FileEntry{
			Type: f.Type,
			Mode: uint32(f.Mode & 0o777),
		}

		if f.Type == "file" {
			data, err := ReadFileContent(workspaceRoot, f.Path)
			if err != nil {
				continue
			}
			hash := sha256Sum(data)
			entry.SHA256 = hash
			entry.Size = int64(len(data))
		} else if f.Type == "symlink" {
			entry.Target = f.Target
		}

		result[f.Path] = entry
	}

	return result, nil
}

// sha256Sum computes SHA-256 hash of data.
func sha256Sum(data []byte) string {
	h := sha256.Sum256(data)
	return hexEncode(h[:])
}

func hexEncode(b []byte) string {
	const hexTable = "0123456789abcdef"
	out := make([]byte, len(b)*2)
	for i, v := range b {
		out[i*2] = hexTable[v>>4]
		out[i*2+1] = hexTable[v&0x0f]
	}
	return string(out)
}

// SortPaths returns paths sorted alphabetically.
func SortPaths(paths []string) []string {
	sort.Strings(paths)
	return paths
}
