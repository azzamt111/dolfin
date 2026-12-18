package enbase

// StoredRow is the persisted representation of a single table record.
// Columns marked encrypted: true in schema.yaml are stored as AES-256-GCM
// ciphertext strings ("enc:v1:...") and never plaintext.
type StoredRow struct {
	RowID  int64             `json:"row_id,omitempty"`
	Scope  string            `json:"scope"`
	Fields map[string]string `json:"fields"`
}

// StorageBackend is the pluggable persistence boundary between the enbase
// engine (encryption, schema validation, cardinality, audit log) and the
// underlying storage driver:
//   - Stage A: LocalFileStore (pure-Go encrypted file store, enbase/data.enbase)
//   - Stage B: PostgresStore (PostgreSQL / modified PostgreSQL driver)
type StorageBackend interface {
	Init(tables []string) error
	PutRow(table string, row StoredRow) error
	ScanRows(table string, scope string) ([]StoredRow, error)
	UpdateRows(table string, scope string, match func(row StoredRow) bool, apply func(row StoredRow) (StoredRow, error)) (int, error)
	RowCount(table string) (int, error)
	Close() error
}

// AuditPersister is optionally implemented by storage backends (such as
// PostgresStore) that persist DOL's append-only audit trail A directly into
// durable database storage (_enbase_audit_log).
type AuditPersister interface {
	AppendAudit(ev AuditEvent) error
}
