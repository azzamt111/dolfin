package enbase

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
)

func TestBuildPostgresDSNAllModes(t *testing.T) {
	localDSN, err := BuildPostgresDSN(&Config{
		Mode: ModeLocal,
		Local: LocalConfig{
			Driver:   "postgres",
			Host:     "127.0.0.1",
			Port:     5432,
			Database: "my_app_enbase",
			User:     "dolfin_dev",
			SSLMode:  "disable",
		},
	}, &ResolvedSecrets{Password: "p@ss/word"})
	if err != nil {
		t.Fatalf("local DSN failed: %v", err)
	}
	if !strings.Contains(localDSN, "postgres://dolfin_dev:p%40ss%2Fword@127.0.0.1:5432/my_app_enbase?sslmode=disable") {
		t.Fatalf("unexpected local DSN: %s", localDSN)
	}

	nsDSN, err := BuildPostgresDSN(&Config{
		Mode: ModeNamespace,
		Namespace: NamespaceConfig{
			Name:    "finance-prod",
			Service: "enbase-primary",
			Port:    5432,
			SSLMode: "require",
		},
	}, &ResolvedSecrets{User: "svc_user", Password: "secret"})
	if err != nil {
		t.Fatalf("namespace DSN failed: %v", err)
	}
	wantNS := "postgres://svc_user:secret@enbase-primary.finance-prod.svc.cluster.local:5432/finance-prod_enbase?sslmode=require"
	if nsDSN != wantNS {
		t.Fatalf("expected %q, got %q", wantNS, nsDSN)
	}

	onlineDSN, err := BuildPostgresDSN(&Config{
		Mode: ModeOnline,
		Online: OnlineConfig{
			Endpoint:  "enbase.cloud.example:6432",
			ProjectID: "proj_99",
			SSLMode:   "require",
		},
	}, &ResolvedSecrets{APIKey: "tok_123"})
	if err != nil {
		t.Fatalf("online DSN failed: %v", err)
	}
	wantOnline := "postgres://proj_99:tok_123@enbase.cloud.example:6432/proj_99?sslmode=require"
	if onlineDSN != wantOnline {
		t.Fatalf("expected %q, got %q", wantOnline, onlineDSN)
	}
}

func TestBuildCreateTableSQLMapsEncryptedToBYTEAAndDecimalToNUMERIC(t *testing.T) {
	schema, err := ParseSchema(`tables:
  loans:
    columns:
      id:        { type: string,  primary_key: true }
      amount:    { type: decimal, encrypted: true }
      fee:       { type: decimal, encrypted: false }
      active:    { type: bool,    encrypted: false }
      createdAt: { type: string,  encrypted: false }
`)
	if err != nil {
		t.Fatalf("ParseSchema failed: %v", err)
	}

	createSQL, indexSQL, err := BuildCreateTableSQL(schema.Tables["loans"])
	if err != nil {
		t.Fatalf("BuildCreateTableSQL failed: %v", err)
	}

	for _, want := range []string{
		`CREATE TABLE IF NOT EXISTS "loans"`,
		`_enbase_row_id BIGSERIAL PRIMARY KEY`,
		`_enbase_scope TEXT NOT NULL`,
		`"id" TEXT`,
		`"amount" BYTEA`,
		`"fee" NUMERIC`,
		`"active" BOOLEAN`,
		`"createdAt" TEXT`,
	} {
		if !strings.Contains(createSQL, want) {
			t.Fatalf("createSQL missing %q:\n%s", want, createSQL)
		}
	}
	if !strings.Contains(indexSQL, `CREATE INDEX IF NOT EXISTS "idx_loans_enbase_scope" ON "loans" (_enbase_scope)`) {
		t.Fatalf("unexpected indexSQL: %s", indexSQL)
	}

	// Verify identifier injection is rejected.
	if _, _, err := BuildCreateTableSQL(TableSchema{
		Name: "loans; DROP TABLE users",
		Columns: map[string]ColumnSchema{
			"id": {Name: "id", Type: TypeString},
		},
	}); err == nil {
		t.Fatalf("expected SQL identifier rejection for malicious table name")
	}
}

// --- Minimal in-process PostgreSQL SQL driver mock for deterministic Stage B tests ---

type mockPGState struct {
	mu            sync.Mutex
	tables        map[string][]mockPGRow
	nextID        map[string]int64
	auditRows     [][]driver.Value
	executedDDL   []string
	txBeginCount  int
	txCommitCount int
}

type mockPGRow struct {
	rowID  int64
	scope  string
	fields map[string]driver.Value
}

type mockPGDriver struct {
	state *mockPGState
}

func (d *mockPGDriver) Open(name string) (driver.Conn, error) {
	return &mockPGConn{state: d.state}, nil
}

type mockPGConn struct {
	state *mockPGState
}

func (c *mockPGConn) Prepare(query string) (driver.Stmt, error) {
	return nil, errors.New("prepare not used")
}

func (c *mockPGConn) Close() error { return nil }

func (c *mockPGConn) Begin() (driver.Tx, error) {
	c.state.mu.Lock()
	c.state.txBeginCount++
	c.state.mu.Unlock()
	return &mockPGTx{state: c.state}, nil
}

type mockPGTx struct {
	state *mockPGState
}

func (tx *mockPGTx) Commit() error {
	tx.state.mu.Lock()
	tx.state.txCommitCount++
	tx.state.mu.Unlock()
	return nil
}

func (tx *mockPGTx) Rollback() error { return nil }

var (
	reInsert = regexp.MustCompile(`^INSERT INTO "([^"]+)" \(([^)]+)\) VALUES \(([^)]+)\)$`)
	reSelect = regexp.MustCompile(`^SELECT (.+) FROM "([^"]+)" WHERE _enbase_scope = \$1 ORDER BY _enbase_row_id ASC( FOR UPDATE)?$`)
	reUpdate = regexp.MustCompile(`^UPDATE "([^"]+)" SET (.+) WHERE _enbase_row_id = \$\d+ AND _enbase_scope = \$\d+$`)
	reCount  = regexp.MustCompile(`^SELECT COUNT\(\*\) FROM "([^"]+)"$`)
)

func (c *mockPGConn) Exec(query string, args []driver.Value) (driver.Result, error) {
	c.state.mu.Lock()
	defer c.state.mu.Unlock()

	if strings.HasPrefix(query, "CREATE TABLE") || strings.HasPrefix(query, "CREATE INDEX") {
		c.state.executedDDL = append(c.state.executedDDL, query)
		return driver.RowsAffected(0), nil
	}

	if strings.HasPrefix(query, `INSERT INTO "_enbase_audit_log"`) {
		copied := make([]driver.Value, len(args))
		copy(copied, args)
		c.state.auditRows = append(c.state.auditRows, copied)
		return driver.RowsAffected(1), nil
	}

	if m := reInsert.FindStringSubmatch(query); m != nil {
		table := m[1]
		cols := splitTrimIdent(m[2])
		c.state.nextID[table]++
		row := mockPGRow{
			rowID:  c.state.nextID[table],
			fields: make(map[string]driver.Value),
		}
		for i, col := range cols {
			if col == pgScopeCol {
				row.scope = args[i].(string)
			} else {
				row.fields[col] = args[i]
			}
		}
		c.state.tables[table] = append(c.state.tables[table], row)
		return driver.RowsAffected(1), nil
	}

	if m := reUpdate.FindStringSubmatch(query); m != nil {
		table := m[1]
		setParts := strings.Split(m[2], ",")
		rowID := args[len(args)-2].(int64)
		scope := args[len(args)-1].(string)

		rows := c.state.tables[table]
		for i := range rows {
			if rows[i].rowID == rowID && rows[i].scope == scope {
				for j, part := range setParts {
					col := strings.Trim(strings.TrimSpace(strings.Split(part, "=")[0]), `"`)
					rows[i].fields[col] = args[j]
				}
				c.state.tables[table] = rows
				return driver.RowsAffected(1), nil
			}
		}
		return driver.RowsAffected(0), nil
	}

	return nil, fmt.Errorf("mockPGConn.Exec: unhandled query %q", query)
}

func (c *mockPGConn) Query(query string, args []driver.Value) (driver.Rows, error) {
	c.state.mu.Lock()
	defer c.state.mu.Unlock()

	if m := reCount.FindStringSubmatch(query); m != nil {
		table := m[1]
		return &mockPGRows{
			cols: []string{"count"},
			data: [][]driver.Value{{int64(len(c.state.tables[table]))}},
		}, nil
	}

	if m := reSelect.FindStringSubmatch(query); m != nil {
		cols := splitTrimIdent(m[1])
		table := m[2]
		scope := args[0].(string)
		var out [][]driver.Value
		for _, row := range c.state.tables[table] {
			if row.scope != scope {
				continue
			}
			vals := make([]driver.Value, len(cols))
			for i, col := range cols {
				if col == pgRowIDCol {
					vals[i] = row.rowID
				} else {
					vals[i] = row.fields[col]
				}
			}
			out = append(out, vals)
		}
		return &mockPGRows{cols: cols, data: out}, nil
	}

	return nil, fmt.Errorf("mockPGConn.Query: unhandled query %q", query)
}

type mockPGRows struct {
	cols []string
	data [][]driver.Value
	idx  int
}

func (r *mockPGRows) Columns() []string { return r.cols }
func (r *mockPGRows) Close() error      { return nil }
func (r *mockPGRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.data) {
		return io.EOF
	}
	copy(dest, r.data[r.idx])
	r.idx++
	return nil
}

func splitTrimIdent(csv string) []string {
	parts := strings.Split(csv, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		out = append(out, strings.Trim(strings.TrimSpace(p), `"`))
	}
	return out
}

func TestPostgresStoreEndToEndWithEngineAndSQLDriver(t *testing.T) {
	state := &mockPGState{
		tables: make(map[string][]mockPGRow),
		nextID: make(map[string]int64),
	}
	driverName := "mock_enbase_pg_e2e"
	sql.Register(driverName, &mockPGDriver{state: state})

	db, err := sql.Open(driverName, "mock://enbase")
	if err != nil {
		t.Fatalf("sql.Open mock failed: %v", err)
	}

	schema, err := ParseSchema(`tables:
  loans:
    columns:
      id:        { type: string,  primary_key: true }
      amount:    { type: decimal, encrypted: true }
      fee:       { type: decimal, encrypted: false }
      status:    { type: string,  encrypted: true }
      createdAt: { type: string,  encrypted: false }
`)
	if err != nil {
		t.Fatalf("ParseSchema failed: %v", err)
	}

	store, err := NewPostgresStoreWithDB(db, schema)
	if err != nil {
		t.Fatalf("NewPostgresStoreWithDB failed: %v", err)
	}
	cipher, err := NewCipher("stage-b-master-key")
	if err != nil {
		t.Fatalf("NewCipher failed: %v", err)
	}

	eng := NewEngine(&Config{Mode: ModeLocal, Local: LocalConfig{Driver: "postgres"}}, schema, cipher, store)
	defer eng.Close()

	if eng.BackendLabel() != "postgres (Stage B)" {
		t.Fatalf("expected postgres (Stage B) label, got %q", eng.BackendLabel())
	}

	if err := eng.InitStorage(); err != nil {
		t.Fatalf("InitStorage failed: %v", err)
	}
	if len(state.executedDDL) != 3 { // _enbase_audit_log + loans table + loans scope index
		t.Fatalf("expected 3 DDL statements, got %d", len(state.executedDDL))
	}

	session := Session{UserID: "u42", TenantID: "bank_x"}
	view, err := eng.Decrypt(session)
	if err != nil {
		t.Fatalf("Decrypt failed: %v", err)
	}

	if err := view.Insert("loans", map[string]string{
		"id":        "ln-1",
		"amount":    "500000.75",
		"fee":       "125.50",
		"status":    "PENDING",
		"createdAt": "2026-12-19",
	}); err != nil {
		t.Fatalf("Insert failed: %v", err)
	}

	// Verify encrypted BYTEA column stored ciphertext bytes (not plaintext) and unencrypted decimal stored exact NUMERIC string.
	stored := state.tables["loans"][0]
	amountBytes, ok := stored.fields["amount"].([]byte)
	if !ok {
		t.Fatalf("expected encrypted amount to bind as []byte (BYTEA), got %T", stored.fields["amount"])
	}
	if !strings.HasPrefix(string(amountBytes), "enc:v1:") || strings.Contains(string(amountBytes), "500000.75") {
		t.Fatalf("encrypted amount BYTEA did not contain ciphertext: %q", string(amountBytes))
	}
	if stored.fields["fee"] != "125.50" {
		t.Fatalf("expected unencrypted NUMERIC fee '125.50', got %v", stored.fields["fee"])
	}

	// Verify decrypted Scalar read matches exact decimal.
	gotAmount, err := view.Table("loans").Column("amount").Where("createdAt", "2026-12-19").Scalar()
	if err != nil {
		t.Fatalf("Scalar failed: %v", err)
	}
	if gotAmount != "500000.75" {
		t.Fatalf("expected 500000.75, got %q", gotAmount)
	}

	// Verify transactional Update runs inside sql.Tx and re-encrypts status.
	updated, err := view.Table("loans").Where("id", "ln-1").Update(map[string]string{"status": "APPROVED"})
	if err != nil {
		t.Fatalf("Update failed: %v", err)
	}
	if updated != 1 || state.txBeginCount != 1 || state.txCommitCount != 1 {
		t.Fatalf("expected 1 ACID tx update, got updated=%d begin=%d commit=%d", updated, state.txBeginCount, state.txCommitCount)
	}
	gotStatus, err := view.Table("loans").Column("status").Where("id", "ln-1").Scalar()
	if err != nil || gotStatus != "APPROVED" {
		t.Fatalf("expected APPROVED after update, got %q (err=%v)", gotStatus, err)
	}

	// Verify Fallback-Audit persists into PostgreSQL _enbase_audit_log.
	fb, err := view.Table("loans").Column("amount").Where("createdAt", "2099-01-01").ScalarOrDefault("0.00", "no loan for date")
	if err != nil || fb != "0.00" {
		t.Fatalf("ScalarOrDefault failed: val=%q err=%v", fb, err)
	}
	if len(state.auditRows) == 0 {
		t.Fatalf("expected durable audit rows in _enbase_audit_log")
	}
	foundFallback := false
	for _, r := range state.auditRows {
		if r[1] == "FALLBACK_AUDIT" && r[5] == "0.00" {
			foundFallback = true
		}
	}
	if !foundFallback {
		t.Fatalf("expected FALLBACK_AUDIT persisted to _enbase_audit_log, got %+v", state.auditRows)
	}

	count, err := eng.RowCount("loans")
	if err != nil || count != 1 {
		t.Fatalf("expected RowCount=1, got %d (err=%v)", count, err)
	}
}

// TestPostgresStoreLiveIntegration verifies Stage B against a real PostgreSQL
// server when ENBASE_TEST_PG_DSN is set.
func TestPostgresStoreLiveIntegration(t *testing.T) {
	dsn := os.Getenv("ENBASE_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("ENBASE_TEST_PG_DSN not set; skipping live PostgreSQL integration test")
	}

	schema, err := ParseSchema(`tables:
  dolfin_stageb_smoke:
    columns:
      id:        { type: string,  primary_key: true }
      amount:    { type: decimal, encrypted: true }
      createdAt: { type: string,  encrypted: false }
`)
	if err != nil {
		t.Fatalf("ParseSchema: %v", err)
	}

	store, err := OpenPostgresStore(dsn, schema)
	if err != nil {
		t.Fatalf("OpenPostgresStore: %v", err)
	}
	defer store.Close()

	cipher, err := NewCipher("live-pg-test-master-key")
	if err != nil {
		t.Fatalf("NewCipher: %v", err)
	}
	eng := NewEngine(&Config{Mode: ModeLocal, Local: LocalConfig{Driver: "postgres"}}, schema, cipher, store)
	if err := eng.InitStorage(); err != nil {
		t.Fatalf("InitStorage: %v", err)
	}

	session := Session{UserID: "live_u1", TenantID: "live_t1"}
	view, err := eng.Decrypt(session)
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}
	if err := view.Insert("dolfin_stageb_smoke", map[string]string{
		"id":        "smoke-1",
		"amount":    "9999.95",
		"createdAt": "2026-12-19",
	}); err != nil {
		t.Fatalf("Insert: %v", err)
	}
	got, err := view.Table("dolfin_stageb_smoke").Column("amount").Where("id", "smoke-1").Scalar()
	if err != nil || got != "9999.95" {
		t.Fatalf("expected 9999.95 from live PostgreSQL, got %q (err=%v)", got, err)
	}
}
