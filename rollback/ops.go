package rollback

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
)

// Operation represents a single entry in the operations log.
type Operation struct {
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"createdAt"`
	Type      string    `json:"type"` // checkpoint.created, checkpoint.restored, checkpoint.pinned, etc.
	Details   OpDetails `json:"details"`
}

// OpDetails holds operation-specific details.
type OpDetails struct {
	CheckpointID         string   `json:"checkpointId,omitempty"`
	PreviousCheckpointID string   `json:"previousCheckpointId,omitempty"`
	StateHash            string   `json:"stateHash,omitempty"`
	Metadata             Metadata `json:"metadata,omitempty"`
	Paths                []string `json:"paths,omitempty"`
}

// OpsLog manages the append-only operations log (ops.jsonl).
type OpsLog struct {
	path string
	mu   sync.Mutex
}

// NewOpsLog creates a new OpsLog for the given path.
func NewOpsLog(path string) *OpsLog {
	return &OpsLog{path: path}
}

// Append adds an operation to the log.
func (l *OpsLog) Append(op Operation) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if op.ID == "" {
		op.ID = generateOpID()
	}
	if op.CreatedAt.IsZero() {
		op.CreatedAt = time.Now().UTC()
	}

	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("open ops log: %w", err)
	}
	defer f.Close()

	data, err := json.Marshal(op)
	if err != nil {
		return fmt.Errorf("marshal operation: %w", err)
	}

	if _, err := f.Write(append(data, '\n')); err != nil {
		return fmt.Errorf("write operation: %w", err)
	}

	return nil
}

// List returns all operations from the log, newest first.
func (l *OpsLog) List() ([]Operation, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	data, err := os.ReadFile(l.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read ops log: %w", err)
	}

	if len(data) == 0 {
		return nil, nil
	}

	lines := strings.Split(string(data), "\n")
	var ops []Operation
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var op Operation
		if err := json.Unmarshal([]byte(line), &op); err != nil {
			continue // skip corrupt lines
		}
		ops = append(ops, op)
	}

	// Reverse to newest first
	for i, j := 0, len(ops)-1; i < j; i, j = i+1, j-1 {
		ops[i], ops[j] = ops[j], ops[i]
	}

	return ops, nil
}

// Get retrieves a specific operation by ID.
func (l *OpsLog) Get(id string) (*Operation, error) {
	ops, err := l.List()
	if err != nil {
		return nil, err
	}

	for _, op := range ops {
		if op.ID == id {
			return &op, nil
		}
	}
	return nil, fmt.Errorf("operation %s not found", id)
}

// ListByType returns operations of a specific type.
func (l *OpsLog) ListByType(opType string) ([]Operation, error) {
	ops, err := l.List()
	if err != nil {
		return nil, err
	}

	var filtered []Operation
	for _, op := range ops {
		if op.Type == opType {
			filtered = append(filtered, op)
		}
	}
	return filtered, nil
}

// generateOpID generates a unique operation ID.
func generateOpID() string {
	now := time.Now().UTC()
	b := make([]byte, 3)
	rand.Read(b)
	return fmt.Sprintf("op-%s-%s", now.Format("20060102150405"), hex.EncodeToString(b))
}

// Store-level operation methods

func (s *Store) appendOpNoLock(op Operation) error {
	l := NewOpsLog(s.OpsLogPath())
	return l.Append(op)
}

// AppendOp adds an operation to the store's operation log.
func (s *Store) AppendOp(op Operation) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.appendOpNoLock(op)
}

// ListOps returns all operations from the store's operation log.
func (s *Store) ListOps() ([]Operation, error) {
	l := NewOpsLog(s.OpsLogPath())
	return l.List()
}

// GetOp retrieves a specific operation by ID.
func (s *Store) GetOp(id string) (*Operation, error) {
	l := NewOpsLog(s.OpsLogPath())
	return l.Get(id)
}

// FormatOpsLog formats operations for display.
func FormatOpsLog(ops []Operation, now time.Time) string {
	if len(ops) == 0 {
		return "No operations recorded."
	}

	lines := make([]string, 0, len(ops)+1)
	lines = append(lines, fmt.Sprintf("%d operation(s):", len(ops)))
	for _, op := range ops {
		ago := now.Sub(op.CreatedAt)
		detail := op.Details.CheckpointID
		if detail == "" {
			detail = op.ID
		}
		lines = append(lines, fmt.Sprintf("  %s  %s  %s",
			op.ID,
			formatDuration(ago),
			detail,
		))
	}
	return strings.Join(lines, "\n")
}
