package enbase

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

// ColumnType mirrors DOL's strictly typed semantic domain V = D U S U B.
// IEEE 754 binary floats are intentionally unsupported.
type ColumnType string

const (
	TypeDecimal ColumnType = "decimal"
	TypeString  ColumnType = "string"
	TypeBool    ColumnType = "bool"
)

var exactDecimalPattern = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)

// ColumnSchema defines a single typed column inside an enbase table.
type ColumnSchema struct {
	Name       string
	Type       ColumnType
	PrimaryKey bool
	Encrypted  bool
}

// TableSchema defines a single table in enbase/schema.yaml.
type TableSchema struct {
	Name        string
	Columns     map[string]ColumnSchema
	ColumnOrder []string
}

// Schema holds all declared tables for compile-time and runtime validation.
type Schema struct {
	Tables map[string]TableSchema
}

// LoadSchema reads and validates <projectDir>/enbase/schema.yaml.
func LoadSchema(projectDir string) (*Schema, error) {
	path := filepath.Join(projectDir, "enbase", "schema.yaml")
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read %q: %w", path, err)
	}
	return ParseSchema(string(raw))
}

// ParseSchema parses schema.yaml content supporting both inline flow maps
// (`amount: { type: decimal, encrypted: true }`) and multi-line block maps.
func ParseSchema(content string) (*Schema, error) {
	schema := &Schema{
		Tables: make(map[string]TableSchema),
	}

	inTables := false
	inColumns := false
	var currentTable string
	var currentColumn string

	scanner := bufio.NewScanner(strings.NewReader(content))
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := stripYAMLComment(scanner.Text())
		if strings.TrimSpace(line) == "" {
			continue
		}

		indent := countLeadingSpaces(line)
		trimmed := strings.TrimSpace(line)
		key, val, ok := splitYAMLKeyValue(trimmed)
		if !ok {
			return nil, fmt.Errorf("schema.yaml:%d: invalid entry %q", lineNo, trimmed)
		}

		switch indent {
		case 0:
			inTables = (key == "tables" && val == "")
			inColumns = false
			currentTable = ""
			currentColumn = ""
		case 2:
			if !inTables {
				continue
			}
			currentTable = key
			inColumns = false
			currentColumn = ""
			schema.Tables[currentTable] = TableSchema{
				Name:    currentTable,
				Columns: make(map[string]ColumnSchema),
			}
		case 4:
			if !inTables || currentTable == "" {
				continue
			}
			inColumns = (key == "columns" && val == "")
			currentColumn = ""
		case 6:
			if !inColumns || currentTable == "" {
				continue
			}
			currentColumn = key
			col := ColumnSchema{Name: key}
			if strings.HasPrefix(val, "{") && strings.HasSuffix(val, "}") {
				if err := parseInlineColumnAttrs(val, &col, lineNo); err != nil {
					return nil, err
				}
			}
			tbl := schema.Tables[currentTable]
			if _, exists := tbl.Columns[key]; !exists {
				tbl.ColumnOrder = append(tbl.ColumnOrder, key)
			}
			tbl.Columns[key] = col
			schema.Tables[currentTable] = tbl
		default:
			if indent >= 8 && inColumns && currentTable != "" && currentColumn != "" {
				tbl := schema.Tables[currentTable]
				col := tbl.Columns[currentColumn]
				if err := applyColumnAttr(key, unquoteYAML(val), &col, lineNo); err != nil {
					return nil, err
				}
				tbl.Columns[currentColumn] = col
				schema.Tables[currentTable] = tbl
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("failed scanning schema.yaml: %w", err)
	}

	if len(schema.Tables) == 0 {
		return nil, fmt.Errorf("schema.yaml: at least one table must be declared")
	}

	for tableName, tbl := range schema.Tables {
		if len(tbl.Columns) == 0 {
			return nil, fmt.Errorf("schema.yaml: table %q declares no columns", tableName)
		}
		for colName, col := range tbl.Columns {
			if err := validateColumnType(col.Type); err != nil {
				return nil, fmt.Errorf("schema.yaml: table %q column %q: %w", tableName, colName, err)
			}
		}
	}

	return schema, nil
}

func parseInlineColumnAttrs(flow string, col *ColumnSchema, lineNo int) error {
	inner := strings.TrimSpace(flow[1 : len(flow)-1])
	if inner == "" {
		return nil
	}
	parts := strings.Split(inner, ",")
	for _, part := range parts {
		k, v, ok := splitYAMLKeyValue(strings.TrimSpace(part))
		if !ok {
			return fmt.Errorf("schema.yaml:%d: invalid inline attribute %q", lineNo, part)
		}
		if err := applyColumnAttr(k, unquoteYAML(v), col, lineNo); err != nil {
			return err
		}
	}
	return nil
}

func applyColumnAttr(key, val string, col *ColumnSchema, lineNo int) error {
	switch key {
	case "type":
		col.Type = ColumnType(val)
	case "encrypted":
		b, err := parseBoolStrict(val)
		if err != nil {
			return fmt.Errorf("schema.yaml:%d: invalid encrypted flag %q", lineNo, val)
		}
		col.Encrypted = b
	case "primary_key":
		b, err := parseBoolStrict(val)
		if err != nil {
			return fmt.Errorf("schema.yaml:%d: invalid primary_key flag %q", lineNo, val)
		}
		col.PrimaryKey = b
	default:
		return fmt.Errorf("schema.yaml:%d: unknown column attribute %q", lineNo, key)
	}
	return nil
}

func parseBoolStrict(v string) (bool, error) {
	switch v {
	case "true":
		return true, nil
	case "false":
		return false, nil
	default:
		return false, fmt.Errorf("expected true or false, got %q", v)
	}
}

func validateColumnType(t ColumnType) error {
	switch t {
	case TypeDecimal, TypeString, TypeBool:
		return nil
	default:
		return fmt.Errorf("unsupported column type %q (allowed: decimal, string, bool)", t)
	}
}

// ValidateValue enforces DOL's strict type discipline for a column value.
func ValidateValue(colType ColumnType, raw string) error {
	switch colType {
	case TypeDecimal:
		if !exactDecimalPattern.MatchString(raw) {
			return fmt.Errorf("invalid exact decimal %q (must match -?[0-9]+(.[0-9]+)? without binary float notation)", raw)
		}
		return nil
	case TypeBool:
		if raw != "true" && raw != "false" {
			return fmt.Errorf("invalid bool %q (must be \"true\" or \"false\")", raw)
		}
		return nil
	case TypeString:
		if !utf8.ValidString(raw) {
			return fmt.Errorf("invalid UTF-8 string")
		}
		return nil
	default:
		return fmt.Errorf("unknown column type %q", colType)
	}
}
