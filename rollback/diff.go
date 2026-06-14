package rollback

import (
	"bytes"
	"fmt"
	"io"
	"strings"
)

const (
	maxPatchBytes      = 1024 * 1024
	maxPatchLines      = 20000
	maxPatchComplexity = 2_000_000
)

// Hunk represents a single hunk in a unified diff.
type Hunk struct {
	OldStart int
	OldCount int
	NewStart int
	NewCount int
	Lines    []DiffLine
}

// DiffLine represents a single line in a diff.
type DiffLine struct {
	Type    string // " ", "+", "-"
	Content string
}

// UnifiedDiff generates a unified diff between two byte slices.
func UnifiedDiff(oldPath, newPath string, oldData, newData []byte) string {
	oldLines := splitLines(oldData)
	newLines := splitLines(newData)

	hunks := computeHunks(oldLines, newLines)

	var buf bytes.Buffer
	fmt.Fprintf(&buf, "--- %s\n", oldPath)
	fmt.Fprintf(&buf, "+++ %s\n", newPath)

	for _, hunk := range hunks {
		fmt.Fprintf(&buf, "@@ -%d,%d +%d,%d @@\n",
			hunk.OldStart, hunk.OldCount,
			hunk.NewStart, hunk.NewCount,
		)
		for _, line := range hunk.Lines {
			fmt.Fprintf(&buf, "%s%s\n", line.Type, line.Content)
		}
	}

	return buf.String()
}

// FileDiff generates a unified diff between two file entries in the store.
func (s *Store) FileDiff(oldPath, newPath string, oldEntry, newEntry *FileEntry) string {
	var oldData, newData []byte
	var err error

	if oldEntry != nil && oldEntry.Type == "file" && oldEntry.SHA256 != "" {
		oldData, err = s.ReadObject(oldEntry.SHA256)
		if err != nil {
			return fmt.Sprintf("--- Error reading old file: %s\n", err)
		}
	}

	if newEntry != nil && newEntry.Type == "file" && newEntry.SHA256 != "" {
		newData, err = s.ReadObject(newEntry.SHA256)
		if err != nil {
			return fmt.Sprintf("--- Error reading new file: %s\n", err)
		}
	}

	if reason := patchSkipReason(oldData, newData); reason != "" {
		return fmt.Sprintf("Patch skipped for %s: %s\n", newPath, reason)
	}

	return UnifiedDiff(oldPath, newPath, oldData, newData)
}

func patchSkipReason(oldData, newData []byte) string {
	if len(oldData) > maxPatchBytes || len(newData) > maxPatchBytes {
		return "exceeds maxPatchBytes"
	}
	oldLineCount := countLines(oldData)
	newLineCount := countLines(newData)
	if oldLineCount > maxPatchLines || newLineCount > maxPatchLines {
		return "exceeds maxPatchLines"
	}
	if oldLineCount*newLineCount > maxPatchComplexity {
		return "exceeds maxPatchComplexity"
	}
	if IsBinary(oldData) || IsBinary(newData) {
		return "binary patch output is not supported"
	}
	return ""
}

func countLines(data []byte) int {
	if len(data) == 0 {
		return 0
	}
	lines := bytes.Count(data, []byte{'\n'})
	if data[len(data)-1] != '\n' {
		lines++
	}
	return lines
}

// FullPatch generates a full unified diff patch for all changes between two checkpoints.
func (s *Store) FullPatch(from, to *Manifest) string {
	diffs := DiffManifests(from, to)
	var buf bytes.Buffer

	for _, d := range diffs {
		buf.WriteString(s.FileDiff(d.Path, d.Path, d.Before, d.After))
		if buf.Len() > 0 {
			buf.WriteByte('\n')
		}
	}

	return buf.String()
}

// splitLines splits data into lines, keeping line endings.
func splitLines(data []byte) []string {
	if len(data) == 0 {
		return []string{""}
	}

	var lines []string
	for len(data) > 0 {
		idx := bytes.IndexByte(data, '\n')
		if idx == -1 {
			lines = append(lines, string(data))
			break
		}
		lines = append(lines, string(data[:idx]))
		data = data[idx+1:]
	}

	if len(lines) == 0 {
		lines = []string{""}
	}

	return lines
}

// computeHunks computes diff hunks using the LCS algorithm.
func computeHunks(oldLines, newLines []string) []Hunk {
	n, m := len(oldLines), len(newLines)

	// Build LCS table
	lcs := buildLCSTable(oldLines, newLines)

	// Trace back to find diff lines
	var diffLines []DiffLine
	i, j := n, m
	for i > 0 || j > 0 {
		if i > 0 && j > 0 && oldLines[i-1] == newLines[j-1] {
			diffLines = append([]DiffLine{{Type: " ", Content: oldLines[i-1]}}, diffLines...)
			i--
			j--
		} else if j > 0 && (i == 0 || lcs[i][j-1] >= lcs[i-1][j]) {
			diffLines = append([]DiffLine{{Type: "+", Content: newLines[j-1]}}, diffLines...)
			j--
		} else if i > 0 {
			diffLines = append([]DiffLine{{Type: "-", Content: oldLines[i-1]}}, diffLines...)
			i--
		}
	}

	// Group into hunks with 3-line context
	hunks := groupIntoHunks(diffLines)
	return hunks
}

// buildLCSTable builds the longest common subsequence table.
func buildLCSTable(oldLines, newLines []string) [][]int {
	n, m := len(oldLines), len(newLines)
	table := make([][]int, n+1)
	for i := range table {
		table[i] = make([]int, m+1)
	}

	for i := 1; i <= n; i++ {
		for j := 1; j <= m; j++ {
			if oldLines[i-1] == newLines[j-1] {
				table[i][j] = table[i-1][j-1] + 1
			} else if table[i-1][j] >= table[i][j-1] {
				table[i][j] = table[i-1][j]
			} else {
				table[i][j] = table[i][j-1]
			}
		}
	}

	return table
}

// groupIntoHunks groups diff lines into hunks with context.
func groupIntoHunks(lines []DiffLine) []Hunk {
	const contextSize = 3

	// Find change positions
	changeIndices := []int{}
	for i, line := range lines {
		if line.Type != " " {
			changeIndices = append(changeIndices, i)
		}
	}

	if len(changeIndices) == 0 {
		return nil
	}

	// Merge nearby changes into hunks
	var hunks []Hunk
	start := 0

	for start < len(changeIndices) {
		// Find the end of this group (merge changes within 2*contextSize)
		end := start
		for end+1 < len(changeIndices) &&
			changeIndices[end+1]-changeIndices[end] <= 2*contextSize {
			end++
		}

		// Calculate hunk boundaries with context
		hunkStart := changeIndices[start] - contextSize
		if hunkStart < 0 {
			hunkStart = 0
		}

		hunkEnd := changeIndices[end] + contextSize + 1
		if hunkEnd > len(lines) {
			hunkEnd = len(lines)
		}

		// Extract hunk lines
		hunkLines := lines[hunkStart:hunkEnd]

		// Calculate line numbers
		oldStart := 1
		newStart := 1
		for i := 0; i < hunkStart; i++ {
			if lines[i].Type == " " || lines[i].Type == "-" {
				oldStart++
			}
			if lines[i].Type == " " || lines[i].Type == "+" {
				newStart++
			}
		}

		oldCount := 0
		newCount := 0
		for _, l := range hunkLines {
			if l.Type == " " || l.Type == "-" {
				oldCount++
			}
			if l.Type == " " || l.Type == "+" {
				newCount++
			}
		}

		hunks = append(hunks, Hunk{
			OldStart: oldStart,
			OldCount: oldCount,
			NewStart: newStart,
			NewCount: newCount,
			Lines:    hunkLines,
		})

		start = end + 1
	}

	return hunks
}

// StreamDiff writes a diff between two byte streams.
func StreamDiff(w io.Writer, oldPath, newPath string, oldData, newData []byte) error {
	_, err := fmt.Fprintf(w, "%s", UnifiedDiff(oldPath, newPath, oldData, newData))
	return err
}

// IsBinary checks if data appears to be binary content.
func IsBinary(data []byte) bool {
	const maxCheck = 8192
	checkLen := len(data)
	if checkLen > maxCheck {
		checkLen = maxCheck
	}
	for i := 0; i < checkLen; i++ {
		b := data[i]
		if b == 0 {
			return true
		}
		if b < 0x20 && b != '\n' && b != '\r' && b != '\t' {
			return true
		}
	}
	return false
}

// FormatDiffForFile formats a diff for a single file.
func FormatDiffForFile(d DiffEntry, patch string) string {
	var buf strings.Builder
	switch d.Change {
	case "added":
		buf.WriteString(fmt.Sprintf("+++ %s (added)\n", d.Path))
	case "deleted":
		buf.WriteString(fmt.Sprintf("--- %s (deleted)\n", d.Path))
	case "modified":
		buf.WriteString(fmt.Sprintf("--- %s\n+++ %s\n", d.Path, d.Path))
	}
	if patch != "" {
		buf.WriteString(patch)
	}
	return buf.String()
}
