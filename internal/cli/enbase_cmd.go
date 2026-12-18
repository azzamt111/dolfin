package cli

import (
	"fmt"
	"io"
	"os"
	"sort"
	"time"

	"dolfin/internal/enbase"
	"dolfin/internal/middleware"
)

func runEnbase(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printEnbaseUsage(stdout)
		return 0
	}

	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(stderr, "dolfin enbase: failed to resolve working directory: %v\n", err)
		return 1
	}

	switch args[0] {
	case "init":
		return runEnbaseInit(cwd, stdout, stderr)
	case "status":
		return runEnbaseStatus(cwd, stdout, stderr)
	case "help", "-h", "--help":
		printEnbaseUsage(stdout)
		return 0
	default:
		fmt.Fprintf(stderr, "dolfin enbase: unknown subcommand %q\n\n", args[0])
		printEnbaseUsage(stderr)
		return 1
	}
}

func runEnbaseInit(projectDir string, stdout, stderr io.Writer) int {
	eng, err := enbase.Open(projectDir)
	if err != nil {
		fmt.Fprintf(stderr, "dolfin enbase init: %v\n", err)
		return 1
	}
	defer eng.Close()

	if err := eng.InitStorage(); err != nil {
		fmt.Fprintf(stderr, "dolfin enbase init: %v\n", err)
		return 1
	}

	// Seed starter encrypted prototype records if tables exist and are currently empty.
	demoSession := enbase.Session{
		UserID:   "demo_user",
		TenantID: "default",
		Token:    "prototype-local-session",
	}
	view, err := eng.Decrypt(demoSession)
	if err != nil {
		fmt.Fprintf(stderr, "dolfin enbase init: %v\n", err)
		return 1
	}

	seeded := 0
	if _, hasAuth := eng.Schema.Tables[middleware.AuthTableName]; hasAuth {
		if count, err := eng.RowCount(middleware.AuthTableName); err == nil && count == 0 {
			if err := middleware.RegisterUser(eng, "default", "demo_user", "demo@dolfin.local", "demo1234"); err != nil {
				fmt.Fprintf(stderr, "dolfin enbase init: failed seeding auth_users: %v\n", err)
				return 1
			}
			seeded++
		}
	}

	if _, hasUsers := eng.Schema.Tables["users"]; hasUsers {
		if count, err := eng.RowCount("users"); err == nil && count == 0 {
			if err := view.Insert("users", map[string]string{
				"id":      "demo_user",
				"name":    "Demo User",
				"address": "123 Ledger Ave",
			}); err != nil {
				fmt.Fprintf(stderr, "dolfin enbase init: failed seeding users: %v\n", err)
				return 1
			}
			seeded++
		}
	}

	if _, hasLoans := eng.Schema.Tables["loans"]; hasLoans {
		if count, err := eng.RowCount("loans"); err == nil && count == 0 {
			today := time.Now().UTC().Format("2006-01-02")
			if err := view.Insert("loans", map[string]string{
				"id":        "loan_001",
				"userId":    "demo_user",
				"amount":    "250000.00",
				"rate":      "0.0450",
				"status":    "ACTIVE",
				"createdAt": today,
			}); err != nil {
				fmt.Fprintf(stderr, "dolfin enbase init: failed seeding loans: %v\n", err)
				return 1
			}
			seeded++
		}
	}

	fmt.Fprintf(stdout, "Initialized enbase store (%s)\n", eng.BackendLabel())
	if eng.Config.Mode == enbase.ModeLocal && eng.Config.Local.Driver == "file" {
		fmt.Fprintf(stdout, "data file: %s\n", eng.Config.Local.DataFile)
	}
	if seeded > 0 {
		fmt.Fprintf(stdout, "Seeded %d encrypted prototype record(s) (scope: default:demo_user)\n", seeded)
	}
	return 0
}

func runEnbaseStatus(projectDir string, stdout, stderr io.Writer) int {
	cfg, err := enbase.LoadConfig(projectDir)
	if err != nil {
		fmt.Fprintf(stderr, "dolfin enbase status: %v\n", err)
		return 1
	}
	schema, err := enbase.LoadSchema(projectDir)
	if err != nil {
		fmt.Fprintf(stderr, "dolfin enbase status: %v\n", err)
		return 1
	}
	if _, err := enbase.ResolveSecrets(projectDir, cfg); err != nil {
		fmt.Fprintf(stderr, "dolfin enbase status: %v\n", err)
		return 1
	}

	fmt.Fprintf(stdout, "enbase mode: %s\n", cfg.Mode)
	fmt.Fprintf(stdout, "encryption key env: %s (resolved)\n", cfg.MasterKeyEnv)

	tableNames := make([]string, 0, len(schema.Tables))
	for name := range schema.Tables {
		tableNames = append(tableNames, name)
	}
	sort.Strings(tableNames)

	eng, err := enbase.Open(projectDir)
	if err != nil {
		fmt.Fprintf(stderr, "dolfin enbase status: %v\n", err)
		return 1
	}
	defer eng.Close()

	fmt.Fprintf(stdout, "storage backend: %s\n", eng.BackendLabel())
	if cfg.Mode == enbase.ModeLocal && cfg.Local.Driver == "file" {
		fmt.Fprintf(stdout, "local data file: %s\n", cfg.Local.DataFile)
	}
	fmt.Fprintln(stdout, "tables:")
	for _, name := range tableNames {
		tbl := schema.Tables[name]
		encCols := 0
		for _, c := range tbl.Columns {
			if c.Encrypted {
				encCols++
			}
		}
		rows, _ := eng.RowCount(name)
		fmt.Fprintf(stdout, "  - %s (%d columns, %d encrypted, %d rows)\n", name, len(tbl.Columns), encCols, rows)
	}
	return 0
}

func printEnbaseUsage(w io.Writer) {
	fmt.Fprintln(w, "Usage:")
	fmt.Fprintln(w, "  dolfin enbase init     Initialize local encrypted enbase storage from schema.yaml")
	fmt.Fprintln(w, "  dolfin enbase status   Validate enbase.yaml, schema.yaml, env secrets, and store status")
}
