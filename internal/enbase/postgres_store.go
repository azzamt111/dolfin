package enbase

import (
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	_ "github.com/lib/pq"
)

const (
	pgRowIDCol   = "_enbase_row_id"
	pgScopeCol   = "_enbase_scope"
	pgAuditTable = "_enbase_audit_log"
)

var validSQLIdent = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

// PostgresStore implements Stage B of enbase (StorageBackend + AuditPersister)
// over PostgreSQL. Encrypted columns map to BYTEA; unencrypted decimal columns
// map to exact PostgreSQL NUMERIC (never IEEE 754 float).
type PostgresStore struct {
	db     *sql.DB
	schema *Schema
}

// OpenPostgresStore connects to PostgreSQL using dsn, pings the server, and
// returns a ready Stage B PostgresStore.
func OpenPostgresStore(dsn string, schema *Schema) (*PostgresStore, error) {
	if schema == nil {
		return nil, errors.New("postgres enbase store: schema is required")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, fmt.Errorf("postgres enbase store: open failed: %w", err)
	}
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("postgres enbase store: connection ping failed: %w", err)
	}
	return &PostgresStore{db: db, schema: schema}, nil
}

// NewPostgresStoreWithDB wraps an existing *sql.DB (useful for custom pools or
// deterministic mock-driver unit tests).
func NewPostgresStoreWithDB(db *sql.DB, schema *Schema) (*PostgresStore, error) {
	if db == nil {
		return nil, errors.New("postgres enbase store: db is required")
	}
	if schema == nil {
		return nil, errors.New("postgres enbase store: schema is required")
	}
	return &PostgresStore{db: db, schema: schema}, nil
}

// BuildPostgresDSN constructs a PostgreSQL connection URI from enbase.yaml and
// environment-resolved secrets for local, namespace, or online modes.
func BuildPostgresDSN(cfg *Config, secrets *ResolvedSecrets) (string, error) {
	if cfg == nil || secrets == nil {
		return "", errors.New("enbase postgres dsn: config and secrets are required")
	}

	switch cfg.Mode {
	case ModeLocal:
		host := cfg.Local.Host
		if host == "" {
			host = "127.0.0.1"
		}
		port := cfg.Local.Port
		if port == 0 {
			port = 5432
		}
		if strings.TrimSpace(cfg.Local.Database) == "" {
			return "", errors.New("enbase.yaml: local.database is required for postgres driver")
		}
		user := cfg.Local.User
		if user == "" {
			user = "postgres"
		}
		sslMode := cfg.Local.SSLMode
		if sslMode == "" {
			sslMode = "disable"
		}
		return formatPostgresURI(user, secrets.Password, host, port, cfg.Local.Database, sslMode), nil

	case ModeNamespace:
		if strings.TrimSpace(cfg.Namespace.Name) == "" || strings.TrimSpace(cfg.Namespace.Service) == "" {
			return "", errors.New("enbase.yaml: namespace.name and namespace.service are required")
		}
		host := cfg.Namespace.Service
		if !strings.Contains(host, ".") {
			host = fmt.Sprintf("%s.%s.svc.cluster.local", cfg.Namespace.Service, cfg.Namespace.Name)
		}
		port := cfg.Namespace.Port
		if port == 0 {
			port = 5432
		}
		dbName := cfg.Namespace.Database
		if dbName == "" {
			dbName = cfg.Namespace.Name + "_enbase"
		}
		user := secrets.User
		if user == "" {
			user = "enbase"
		}
		sslMode := cfg.Namespace.SSLMode
		if sslMode == "" {
			sslMode = "require"
		}
		return formatPostgresURI(user, secrets.Password, host, port, dbName, sslMode), nil

	case ModeOnline:
		endpoint := strings.TrimSpace(cfg.Online.Endpoint)
		if endpoint == "" {
			return "", errors.New("enbase.yaml: online.endpoint is required")
		}
		if strings.HasPrefix(endpoint, "postgres://") || strings.HasPrefix(endpoint, "postgresql://") {
			u, err := url.Parse(endpoint)
			if err != nil {
				return "", fmt.Errorf("enbase.yaml: invalid online.endpoint URI: %w", err)
			}
			if u.User == nil {
				user := cfg.Online.ProjectID
				if user == "" {
					user = "enbase"
				}
				u.User = url.UserPassword(user, secrets.APIKey)
			}
			q := u.Query()
			if q.Get("sslmode") == "" {
				sslMode := cfg.Online.SSLMode
				if sslMode == "" {
					sslMode = "require"
				}
				q.Set("sslmode", sslMode)
				u.RawQuery = q.Encode()
			}
			return u.String(), nil
		}

		// Bare host[:port] endpoint for hosted enbase PostgreSQL gateway.
		host, portStr, err := net.SplitHostPort(endpoint)
		port := 5432
		if err != nil {
			host = endpoint
		} else if p, convErr := strconv.Atoi(portStr); convErr == nil {
			port = p
		}
		dbName := cfg.Online.ProjectID
		if dbName == "" {
			dbName = "enbase"
		}
		sslMode := cfg.Online.SSLMode
		if sslMode == "" {
			sslMode = "require"
		}
		return formatPostgresURI(dbName, secrets.APIKey, host, port, dbName, sslMode), nil

	default:
		return "", fmt.Errorf("enbase postgres dsn: unsupported mode %q", cfg.Mode)
	}
}

func formatPostgresURI(user, password, host string, port int, database, sslMode string) string {
	u := &url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(user, password),
		Host:   net.JoinHostPort(host, strconv.Itoa(port)),
		Path:   "/" + database,
	}
	q := u.Query()
	q.Set("sslmode", sslMode)
	u.RawQuery = q.Encode()
	return u.String()
}

// BuildAuditTableSQL returns the DDL for DOL's durable append-only audit log table.
func BuildAuditTableSQL() string {
	return `CREATE TABLE IF NOT EXISTS "` + pgAuditTable + `" (
	id BIGSERIAL PRIMARY KEY,
	recorded_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	action TEXT NOT NULL,
	scope TEXT NOT NULL,
	table_name TEXT NOT NULL DEFAULT '',
	column_name TEXT NOT NULL DEFAULT '',
	fallback_value TEXT NOT NULL DEFAULT '',
	message TEXT NOT NULL DEFAULT ''
)`
}

// BuildCreateTableSQL generates the PostgreSQL DDL and scope index DDL for tbl.
// Encrypted columns map to BYTEA; unencrypted decimals map to exact NUMERIC.
func BuildCreateTableSQL(tbl TableSchema) (string, string, error) {
	qTable, err := quoteIdent(tbl.Name)
	if err != nil {
		return "", "", err
	}

	colDefs := []string{
		fmt.Sprintf("%s BIGSERIAL PRIMARY KEY", pgRowIDCol),
		fmt.Sprintf("%s TEXT NOT NULL", pgScopeCol),
	}

	for _, colName := range orderedColumns(tbl) {
		col := tbl.Columns[colName]
		qCol, err := quoteIdent(col.Name)
		if err != nil {
			return "", "", err
		}
		pgType, err := postgresColumnType(col)
		if err != nil {
			return "", "", err
		}
		colDefs = append(colDefs, fmt.Sprintf("%s %s", qCol, pgType))
	}

	createSQL := fmt.Sprintf("CREATE TABLE IF NOT EXISTS %s (\n\t%s\n)", qTable, strings.Join(colDefs, ",\n\t"))

	idxName, err := quoteIdent("idx_" + tbl.Name + "_enbase_scope")
	if err != nil {
		return "", "", err
	}
	indexSQL := fmt.Sprintf("CREATE INDEX IF NOT EXISTS %s ON %s (%s)", idxName, qTable, pgScopeCol)
	return createSQL, indexSQL, nil
}

func (s *PostgresStore) Init(tables []string) error {
	if _, err := s.db.Exec(BuildAuditTableSQL()); err != nil {
		return fmt.Errorf("postgres enbase init audit table: %w", err)
	}

	for _, tableName := range tables {
		tbl, ok := s.schema.Tables[tableName]
		if !ok {
			return fmt.Errorf("postgres enbase init: unknown schema table %q", tableName)
		}
		createSQL, indexSQL, err := BuildCreateTableSQL(tbl)
		if err != nil {
			return err
		}
		if _, err := s.db.Exec(createSQL); err != nil {
			return fmt.Errorf("postgres enbase init table %q: %w", tableName, err)
		}
		if _, err := s.db.Exec(indexSQL); err != nil {
			return fmt.Errorf("postgres enbase init index for %q: %w", tableName, err)
		}
	}
	return nil
}

func (s *PostgresStore) PutRow(table string, row StoredRow) error {
	tbl, ok := s.schema.Tables[table]
	if !ok {
		return fmt.Errorf("postgres enbase insert: unknown table %q", table)
	}
	qTable, err := quoteIdent(table)
	if err != nil {
		return err
	}

	cols := []string{pgScopeCol}
	placeholders := []string{"$1"}
	args := []any{row.Scope}

	for _, colName := range orderedColumns(tbl) {
		val, present := row.Fields[colName]
		if !present {
			continue
		}
		qCol, err := quoteIdent(colName)
		if err != nil {
			return err
		}
		argVal, err := encodePGParam(tbl.Columns[colName], val)
		if err != nil {
			return err
		}
		cols = append(cols, qCol)
		args = append(args, argVal)
		placeholders = append(placeholders, fmt.Sprintf("$%d", len(args)))
	}

	query := fmt.Sprintf(
		"INSERT INTO %s (%s) VALUES (%s)",
		qTable,
		strings.Join(cols, ", "),
		strings.Join(placeholders, ", "),
	)
	if _, err := s.db.Exec(query, args...); err != nil {
		return fmt.Errorf("postgres enbase insert %q: %w", table, err)
	}
	return nil
}

func (s *PostgresStore) ScanRows(table string, scope string) ([]StoredRow, error) {
	tbl, ok := s.schema.Tables[table]
	if !ok {
		return nil, fmt.Errorf("postgres enbase scan: unknown table %q", table)
	}
	return s.scanWithQuerier(s.db, tbl, scope, false)
}

func (s *PostgresStore) UpdateRows(
	table string,
	scope string,
	match func(row StoredRow) bool,
	apply func(row StoredRow) (StoredRow, error),
) (int, error) {
	tbl, ok := s.schema.Tables[table]
	if !ok {
		return 0, fmt.Errorf("postgres enbase update: unknown table %q", table)
	}
	qTable, err := quoteIdent(table)
	if err != nil {
		return 0, err
	}

	tx, err := s.db.Begin()
	if err != nil {
		return 0, fmt.Errorf("postgres enbase begin tx: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	rows, err := s.scanWithQuerier(tx, tbl, scope, true)
	if err != nil {
		return 0, err
	}

	colOrder := orderedColumns(tbl)
	updated := 0
	for _, row := range rows {
		if !match(row) {
			continue
		}
		next, err := apply(cloneStoredRow(row))
		if err != nil {
			return 0, err
		}

		setClauses := make([]string, 0, len(colOrder))
		args := make([]any, 0, len(colOrder)+2)
		for _, colName := range colOrder {
			val, present := next.Fields[colName]
			if !present {
				continue
			}
			qCol, err := quoteIdent(colName)
			if err != nil {
				return 0, err
			}
			argVal, err := encodePGParam(tbl.Columns[colName], val)
			if err != nil {
				return 0, err
			}
			args = append(args, argVal)
			setClauses = append(setClauses, fmt.Sprintf("%s = $%d", qCol, len(args)))
		}
		if len(setClauses) == 0 {
			continue
		}

		args = append(args, row.RowID, scope)
		query := fmt.Sprintf(
			"UPDATE %s SET %s WHERE %s = $%d AND %s = $%d",
			qTable,
			strings.Join(setClauses, ", "),
			pgRowIDCol,
			len(args)-1,
			pgScopeCol,
			len(args),
		)
		if _, err := tx.Exec(query, args...); err != nil {
			return 0, fmt.Errorf("postgres enbase update %q row %d: %w", table, row.RowID, err)
		}
		updated++
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("postgres enbase commit tx: %w", err)
	}
	committed = true
	return updated, nil
}

func (s *PostgresStore) RowCount(table string) (int, error) {
	if _, ok := s.schema.Tables[table]; !ok {
		return 0, fmt.Errorf("postgres enbase count: unknown table %q", table)
	}
	qTable, err := quoteIdent(table)
	if err != nil {
		return 0, err
	}
	var count int
	if err := s.db.QueryRow(fmt.Sprintf("SELECT COUNT(*) FROM %s", qTable)).Scan(&count); err != nil {
		return 0, fmt.Errorf("postgres enbase count %q: %w", table, err)
	}
	return count, nil
}

// AppendAudit persists an immutable audit record to _enbase_audit_log.
func (s *PostgresStore) AppendAudit(ev AuditEvent) error {
	query := `INSERT INTO "` + pgAuditTable + `" (recorded_at, action, scope, table_name, column_name, fallback_value, message) VALUES ($1, $2, $3, $4, $5, $6, $7)`
	_, err := s.db.Exec(query, ev.Timestamp, ev.Action, ev.Scope, ev.Table, ev.Column, ev.FallbackValue, ev.Message)
	if err != nil {
		return fmt.Errorf("postgres enbase audit insert: %w", err)
	}
	return nil
}

func (s *PostgresStore) Close() error {
	return s.db.Close()
}

type sqlQuerier interface {
	Query(query string, args ...any) (*sql.Rows, error)
}

func (s *PostgresStore) scanWithQuerier(q sqlQuerier, tbl TableSchema, scope string, forUpdate bool) ([]StoredRow, error) {
	qTable, err := quoteIdent(tbl.Name)
	if err != nil {
		return nil, err
	}

	colOrder := orderedColumns(tbl)
	selectCols := make([]string, 0, len(colOrder)+1)
	selectCols = append(selectCols, pgRowIDCol)
	for _, colName := range colOrder {
		qCol, err := quoteIdent(colName)
		if err != nil {
			return nil, err
		}
		selectCols = append(selectCols, qCol)
	}

	query := fmt.Sprintf(
		"SELECT %s FROM %s WHERE %s = $1 ORDER BY %s ASC",
		strings.Join(selectCols, ", "),
		qTable,
		pgScopeCol,
		pgRowIDCol,
	)
	if forUpdate {
		query += " FOR UPDATE"
	}

	rows, err := q.Query(query, scope)
	if err != nil {
		return nil, fmt.Errorf("postgres enbase scan %q: %w", tbl.Name, err)
	}
	defer rows.Close()

	var result []StoredRow
	for rows.Next() {
		var rowID int64
		rawVals := make([]any, len(colOrder))
		scanDest := make([]any, len(colOrder)+1)
		scanDest[0] = &rowID
		for i := range colOrder {
			scanDest[i+1] = &rawVals[i]
		}
		if err := rows.Scan(scanDest...); err != nil {
			return nil, fmt.Errorf("postgres enbase scan row %q: %w", tbl.Name, err)
		}

		fields := make(map[string]string, len(colOrder))
		for i, colName := range colOrder {
			if rawVals[i] == nil {
				continue
			}
			fields[colName] = decodePGValue(rawVals[i])
		}
		result = append(result, StoredRow{
			RowID:  rowID,
			Scope:  scope,
			Fields: fields,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres enbase scan rows %q: %w", tbl.Name, err)
	}
	return result, nil
}

func orderedColumns(tbl TableSchema) []string {
	if len(tbl.ColumnOrder) == len(tbl.Columns) {
		return tbl.ColumnOrder
	}
	out := make([]string, 0, len(tbl.Columns))
	for name := range tbl.Columns {
		out = append(out, name)
	}
	return out
}

func quoteIdent(ident string) (string, error) {
	if !validSQLIdent.MatchString(ident) {
		return "", fmt.Errorf("enbase postgres: invalid SQL identifier %q", ident)
	}
	return `"` + ident + `"`, nil
}

func postgresColumnType(col ColumnSchema) (string, error) {
	if col.Encrypted {
		return "BYTEA", nil
	}
	switch col.Type {
	case TypeDecimal:
		return "NUMERIC", nil
	case TypeString:
		return "TEXT", nil
	case TypeBool:
		return "BOOLEAN", nil
	default:
		return "", fmt.Errorf("enbase postgres: unsupported column type %q", col.Type)
	}
}

func encodePGParam(col ColumnSchema, val string) (any, error) {
	if col.Encrypted {
		return []byte(val), nil
	}
	if col.Type == TypeBool {
		return parseBoolStrict(val)
	}
	return val, nil
}

func decodePGValue(raw any) string {
	switch v := raw.(type) {
	case []byte:
		return string(v)
	case string:
		return v
	case bool:
		if v {
			return "true"
		}
		return "false"
	default:
		return fmt.Sprint(v)
	}
}
