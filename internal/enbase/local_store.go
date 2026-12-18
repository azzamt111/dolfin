package enbase

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

const stageAFileFormat = "dolfin-enbase-stage-a-v1"

type localDiskPayload struct {
	Format string                 `json:"format"`
	Tables map[string][]StoredRow `json:"tables"`
}

// LocalFileStore implements StorageBackend for Stage A prototyping by
// persisting encrypted rows to enbase/data.enbase.
type LocalFileStore struct {
	mu     sync.RWMutex
	path   string
	tables map[string][]StoredRow
}

// OpenLocalFileStore loads an existing Stage A data file or prepares a new one.
func OpenLocalFileStore(path string) (*LocalFileStore, error) {
	store := &LocalFileStore{
		path:   path,
		tables: make(map[string][]StoredRow),
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return store, nil
		}
		return nil, fmt.Errorf("local enbase store: failed to read %q: %w", path, err)
	}

	var payload localDiskPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("local enbase store: corrupted file %q: %w", path, err)
	}
	if payload.Format != stageAFileFormat {
		return nil, fmt.Errorf("local enbase store: unsupported file format %q", payload.Format)
	}
	if payload.Tables != nil {
		store.tables = payload.Tables
	}
	return store, nil
}

func (s *LocalFileStore) Init(tables []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, t := range tables {
		if _, exists := s.tables[t]; !exists {
			s.tables[t] = []StoredRow{}
		}
	}
	return s.flushLocked()
}

func (s *LocalFileStore) PutRow(table string, row StoredRow) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	copied := cloneStoredRow(row)
	s.tables[table] = append(s.tables[table], copied)
	return s.flushLocked()
}

func (s *LocalFileStore) ScanRows(table string, scope string) ([]StoredRow, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	rows := s.tables[table]
	out := make([]StoredRow, 0, len(rows))
	for _, r := range rows {
		if r.Scope == scope {
			out = append(out, cloneStoredRow(r))
		}
	}
	return out, nil
}

func (s *LocalFileStore) UpdateRows(
	table string,
	scope string,
	match func(row StoredRow) bool,
	apply func(row StoredRow) (StoredRow, error),
) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rows := s.tables[table]
	updated := 0
	for i := range rows {
		if rows[i].Scope != scope {
			continue
		}
		if !match(rows[i]) {
			continue
		}
		next, err := apply(cloneStoredRow(rows[i]))
		if err != nil {
			return 0, err
		}
		rows[i] = next
		updated++
	}
	s.tables[table] = rows
	if updated > 0 {
		if err := s.flushLocked(); err != nil {
			return 0, err
		}
	}
	return updated, nil
}

func (s *LocalFileStore) RowCount(table string) (int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.tables[table]), nil
}

func (s *LocalFileStore) Close() error {
	return nil
}

func (s *LocalFileStore) flushLocked() error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return fmt.Errorf("local enbase store: failed creating directory: %w", err)
	}

	payload := localDiskPayload{
		Format: stageAFileFormat,
		Tables: s.tables,
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return fmt.Errorf("local enbase store: marshal failed: %w", err)
	}
	data = append(data, '\n')

	tmpPath := s.path + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0o600); err != nil {
		return fmt.Errorf("local enbase store: temp write failed: %w", err)
	}
	if err := os.Rename(tmpPath, s.path); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("local enbase store: atomic rename failed: %w", err)
	}
	return nil
}

func cloneStoredRow(row StoredRow) StoredRow {
	fields := make(map[string]string, len(row.Fields))
	for k, v := range row.Fields {
		fields[k] = v
	}
	return StoredRow{
		Scope:  row.Scope,
		Fields: fields,
	}
}
