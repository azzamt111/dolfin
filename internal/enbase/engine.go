package enbase

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	// ErrUnauthorizedSession indicates an empty or unauthenticated Session was passed to Decrypt.
	ErrUnauthorizedSession = errors.New("enbase: unauthorized or empty userSession")
	// ErrEmpty corresponds to DOL's empty sentinel (bottom) when a scalar lookup yields zero rows.
	ErrEmpty = errors.New("enbase: empty result (0 rows)")
	// ErrCardinalityViolation indicates a scalar lookup returned more than one row.
	ErrCardinalityViolation = errors.New("enbase: cardinality violation (multiple rows matched scalar query)")
)

// Session represents an authenticated request session supplied by middleware (md.getUserSession()).
type Session struct {
	UserID   string
	TenantID string
	Token    string
}

// Scope derives the deterministic isolation scope key for AES-256-GCM key derivation and row filtering.
func (s Session) Scope() (string, error) {
	if strings.TrimSpace(s.UserID) == "" || strings.TrimSpace(s.TenantID) == "" {
		return "", ErrUnauthorizedSession
	}
	return s.TenantID + ":" + s.UserID, nil
}

// AuditEvent is an immutable entry appended to DOL's regulatory audit trail A.
type AuditEvent struct {
	Timestamp     time.Time
	Action        string
	Scope         string
	Table         string
	Column        string
	FallbackValue string
	Message       string
}

// Engine coordinates schema validation, AES-256-GCM encryption, storage access,
// deterministic cardinality enforcement, and append-only audit logging.
type Engine struct {
	Config  *Config
	Schema  *Schema
	cipher  *Cipher
	store   StorageBackend
	auditMu sync.Mutex
	audit   []AuditEvent
}

// Open initializes an enbase Engine from <projectDir>/enbase/{enbase.yaml,schema.yaml}
// and environment / .env secrets.
func Open(projectDir string) (*Engine, error) {
	cfg, err := LoadConfig(projectDir)
	if err != nil {
		return nil, err
	}
	schema, err := LoadSchema(projectDir)
	if err != nil {
		return nil, err
	}
	secrets, err := ResolveSecrets(projectDir, cfg)
	if err != nil {
		return nil, err
	}
	c, err := NewCipher(secrets.MasterKey)
	if err != nil {
		return nil, err
	}

	var store StorageBackend
	switch cfg.Mode {
	case ModeLocal:
		if cfg.Local.Driver == "postgres" {
			dsn, err := BuildPostgresDSN(cfg, secrets)
			if err != nil {
				return nil, err
			}
			store, err = OpenPostgresStore(dsn, schema)
			if err != nil {
				return nil, err
			}
		} else {
			store, err = OpenLocalFileStore(cfg.Local.DataFile)
			if err != nil {
				return nil, err
			}
		}
	case ModeOnline, ModeNamespace:
		dsn, err := BuildPostgresDSN(cfg, secrets)
		if err != nil {
			return nil, err
		}
		store, err = OpenPostgresStore(dsn, schema)
		if err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("unsupported enbase mode %q", cfg.Mode)
	}

	return NewEngine(cfg, schema, c, store), nil
}

// NewEngine constructs an Engine from pre-built components (enabling custom
// storage backends and deterministic tests).
func NewEngine(cfg *Config, schema *Schema, cipher *Cipher, store StorageBackend) *Engine {
	return &Engine{
		Config: cfg,
		Schema: schema,
		cipher: cipher,
		store:  store,
	}
}

// BackendLabel describes the active storage backend for diagnostics and CLI output.
func (e *Engine) BackendLabel() string {
	switch e.store.(type) {
	case *PostgresStore:
		return "postgres (Stage B)"
	case *LocalFileStore:
		return "local-file (Stage A)"
	default:
		return "custom"
	}
}

// InitStorage creates/initializes the underlying storage for all declared schema tables.
func (e *Engine) InitStorage() error {
	names := make([]string, 0, len(e.Schema.Tables))
	for name := range e.Schema.Tables {
		names = append(names, name)
	}
	sort.Strings(names)
	return e.store.Init(names)
}

// RowCount returns the persisted row count for a table.
func (e *Engine) RowCount(table string) (int, error) {
	if _, ok := e.Schema.Tables[table]; !ok {
		return 0, fmt.Errorf("enbase: unknown table %q", table)
	}
	return e.store.RowCount(table)
}

// Close releases storage resources.
func (e *Engine) Close() error {
	return e.store.Close()
}

// AuditLog returns a defensive copy of the append-only audit log A.
func (e *Engine) AuditLog() []AuditEvent {
	e.auditMu.Lock()
	defer e.auditMu.Unlock()
	out := make([]AuditEvent, len(e.audit))
	copy(out, e.audit)
	return out
}

// RecordAudit appends an immutable event to DOL's regulatory audit trail A
// (and persists it durably when backed by Stage B PostgresStore).
func (e *Engine) RecordAudit(ev AuditEvent) {
	e.recordAudit(ev)
}

func (e *Engine) recordAudit(ev AuditEvent) {
	e.auditMu.Lock()
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}
	e.audit = append(e.audit, ev)
	e.auditMu.Unlock()

	if persister, ok := e.store.(AuditPersister); ok {
		_ = persister.AppendAudit(ev)
	}
}

// Decrypt unlocks a session-scoped DecryptedView (mirroring en.decrypt(userSession) in .dol).
func (e *Engine) Decrypt(session Session) (*DecryptedView, error) {
	scope, err := session.Scope()
	if err != nil {
		return nil, err
	}
	e.recordAudit(AuditEvent{
		Action:  "DECRYPT",
		Scope:   scope,
		Message: "unlocked session-scoped enbase view",
	})
	return &DecryptedView{
		engine: e,
		scope:  scope,
	}, nil
}

// DecryptedView executes typed, session-scoped encrypted reads and writes.
type DecryptedView struct {
	engine *Engine
	scope  string
}

// Insert validates values against schema.yaml, encrypts encrypted: true columns
// with AES-256-GCM bound to (scope, table, column), and persists the row.
func (v *DecryptedView) Insert(table string, values map[string]string) error {
	tbl, ok := v.engine.Schema.Tables[table]
	if !ok {
		return fmt.Errorf("enbase: unknown table %q", table)
	}

	fields := make(map[string]string, len(values))
	for colName, rawVal := range values {
		colSchema, exists := tbl.Columns[colName]
		if !exists {
			return fmt.Errorf("enbase: unknown column %q in table %q", colName, table)
		}
		if err := ValidateValue(colSchema.Type, rawVal); err != nil {
			return fmt.Errorf("enbase: table %q column %q: %w", table, colName, err)
		}
		if colSchema.Encrypted {
			enc, err := v.engine.cipher.EncryptField(v.scope, table, colName, rawVal)
			if err != nil {
				return err
			}
			fields[colName] = enc
		} else {
			fields[colName] = rawVal
		}
	}

	if err := v.engine.store.PutRow(table, StoredRow{Scope: v.scope, Fields: fields}); err != nil {
		return err
	}
	v.engine.recordAudit(AuditEvent{
		Action:  "INSERT",
		Scope:   v.scope,
		Table:   table,
		Message: "inserted encrypted record",
	})
	return nil
}

// Table starts a typed query pipeline for table (mirroring en.decrypt(userSession).<table>).
func (v *DecryptedView) Table(table string) *TableQuery {
	return &TableQuery{
		view:  v,
		table: table,
	}
}

type whereClause struct {
	column string
	value  string
}

// TableQuery mirrors DOL's declarative .<table>.<column>.where(<col>).is(<val>) chain.
type TableQuery struct {
	view    *DecryptedView
	table   string
	column  string
	filters []whereClause
}

// Column selects the target column to read.
func (q *TableQuery) Column(column string) *TableQuery {
	q.column = column
	return q
}

// Where appends a deterministic equality filter (.where(col).is(val)).
func (q *TableQuery) Where(column, value string) *TableQuery {
	q.filters = append(q.filters, whereClause{column: column, value: value})
	return q
}

// Scalar executes the query and enforces strict DOL scalar cardinality:
// 0 rows -> ErrEmpty (bottom), 1 row -> decrypted value, >1 rows -> ErrCardinalityViolation.
func (q *TableQuery) Scalar() (string, error) {
	tbl, ok := q.view.engine.Schema.Tables[q.table]
	if !ok {
		return "", fmt.Errorf("enbase: unknown table %q", q.table)
	}
	colSchema, ok := tbl.Columns[q.column]
	if !ok {
		return "", fmt.Errorf("enbase: unknown column %q in table %q", q.column, q.table)
	}
	for _, f := range q.filters {
		if _, exists := tbl.Columns[f.column]; !exists {
			return "", fmt.Errorf("enbase: unknown filter column %q in table %q", f.column, q.table)
		}
	}

	rows, err := q.view.engine.store.ScanRows(q.table, q.view.scope)
	if err != nil {
		return "", err
	}

	var matched []StoredRow
	for _, row := range rows {
		ok, err := q.matchesRow(tbl, row)
		if err != nil {
			return "", err
		}
		if ok {
			matched = append(matched, row)
		}
	}

	if len(matched) == 0 {
		return "", ErrEmpty
	}
	if len(matched) > 1 {
		return "", fmt.Errorf("%w: table %q column %q matched %d rows", ErrCardinalityViolation, q.table, q.column, len(matched))
	}

	storedVal, exists := matched[0].Fields[q.column]
	if !exists {
		return "", ErrEmpty
	}

	val := storedVal
	if colSchema.Encrypted {
		val, err = q.view.engine.cipher.DecryptField(q.view.scope, q.table, q.column, storedVal)
		if err != nil {
			return "", err
		}
	}

	q.view.engine.recordAudit(AuditEvent{
		Action:  "QUERY",
		Scope:   q.view.scope,
		Table:   q.table,
		Column:  q.column,
		Message: "resolved scalar column value",
	})
	return val, nil
}

// ScalarOrDefault implements DOL's Rule (Fallback-Audit): recovers from ErrEmpty (bottom)
// by injecting fallback and atomically appending a FALLBACK_AUDIT event to A.
func (q *TableQuery) ScalarOrDefault(fallback, auditMessage string) (string, error) {
	val, err := q.Scalar()
	if err == nil {
		return val, nil
	}
	if !errors.Is(err, ErrEmpty) {
		return "", err
	}

	if tbl, ok := q.view.engine.Schema.Tables[q.table]; ok {
		if col, ok := tbl.Columns[q.column]; ok {
			if err := ValidateValue(col.Type, fallback); err != nil {
				return "", fmt.Errorf("enbase: invalid fallback value for %s.%s: %w", q.table, q.column, err)
			}
		}
	}

	q.view.engine.recordAudit(AuditEvent{
		Action:        "FALLBACK_AUDIT",
		Scope:         q.view.scope,
		Table:         q.table,
		Column:        q.column,
		FallbackValue: fallback,
		Message:       auditMessage,
	})
	return fallback, nil
}

// Update updates matching rows (used by button onClick execution pipelines),
// validating types and re-encrypting encrypted columns with fresh random nonces.
func (q *TableQuery) Update(updates map[string]string) (int, error) {
	tbl, ok := q.view.engine.Schema.Tables[q.table]
	if !ok {
		return 0, fmt.Errorf("enbase: unknown table %q", q.table)
	}
	for colName, rawVal := range updates {
		colSchema, exists := tbl.Columns[colName]
		if !exists {
			return 0, fmt.Errorf("enbase: unknown column %q in table %q", colName, q.table)
		}
		if err := ValidateValue(colSchema.Type, rawVal); err != nil {
			return 0, fmt.Errorf("enbase: table %q column %q: %w", q.table, colName, err)
		}
	}

	var matchErr error
	count, err := q.view.engine.store.UpdateRows(
		q.table,
		q.view.scope,
		func(row StoredRow) bool {
			if matchErr != nil {
				return false
			}
			ok, err := q.matchesRow(tbl, row)
			if err != nil {
				matchErr = err
				return false
			}
			return ok
		},
		func(row StoredRow) (StoredRow, error) {
			for colName, rawVal := range updates {
				colSchema := tbl.Columns[colName]
				if colSchema.Encrypted {
					enc, err := q.view.engine.cipher.EncryptField(q.view.scope, q.table, colName, rawVal)
					if err != nil {
						return StoredRow{}, err
					}
					row.Fields[colName] = enc
				} else {
					row.Fields[colName] = rawVal
				}
			}
			return row, nil
		},
	)
	if matchErr != nil {
		return 0, matchErr
	}
	if err != nil {
		return 0, err
	}

	q.view.engine.recordAudit(AuditEvent{
		Action:  "UPDATE",
		Scope:   q.view.scope,
		Table:   q.table,
		Message: fmt.Sprintf("updated %d record(s)", count),
	})
	return count, nil
}

func (q *TableQuery) matchesRow(tbl TableSchema, row StoredRow) (bool, error) {
	for _, f := range q.filters {
		storedVal, exists := row.Fields[f.column]
		if !exists {
			return false, nil
		}
		colSchema := tbl.Columns[f.column]
		actual := storedVal
		if colSchema.Encrypted {
			dec, err := q.view.engine.cipher.DecryptField(q.view.scope, q.table, f.column, storedVal)
			if err != nil {
				return false, err
			}
			actual = dec
		}
		if actual != f.value {
			return false, nil
		}
	}
	return true, nil
}
