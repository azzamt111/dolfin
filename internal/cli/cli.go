package cli

import (
	"fmt"
	"io"
	"os"
)

// Version identifies the current DOL-Fin prototype CLI release.
const Version = "0.1.0-prototype"

// Run executes the dolfin CLI command and returns a process exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stdout)
		return 0
	}

	switch args[0] {
	case "create":
		if len(args) != 2 {
			fmt.Fprintln(stderr, "Usage: dolfin create <app_name>")
			return 1
		}
		cwd, err := os.Getwd()
		if err != nil {
			fmt.Fprintf(stderr, "dolfin: failed to resolve working directory: %v\n", err)
			return 1
		}
		targetDir, err := CreateApp(cwd, args[1])
		if err != nil {
			fmt.Fprintf(stderr, "dolfin create: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "Created DOL-Fin application at %s\n", targetDir)
		fmt.Fprintf(stdout, "\nNext steps:\n  cd %s\n", args[1])
		return 0

	case "run":
		return runApp(args[1:], stdout, stderr)

	case "audit":
		return runAudit(args[1:], stdout, stderr)

	case "build":
		return runBuild(args[1:], stdout, stderr)

	case "check":
		return runCheck(args[1:], stdout, stderr)

	case "enbase":
		return runEnbase(args[1:], stdout, stderr)

	case "version", "-v", "--version":
		fmt.Fprintf(stdout, "dolfin %s\n", Version)
		return 0

	case "help", "-h", "--help":
		printUsage(stdout)
		return 0

	default:
		fmt.Fprintf(stderr, "dolfin: unknown command %q\n\n", args[0])
		printUsage(stderr)
		return 1
	}
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, "dolfin — DOL (Data Oriented Language) compiler and framework CLI")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Usage:")
	fmt.Fprintln(w, "  dolfin create <app_name>   Scaffold a new DOL-Fin application")
	fmt.Fprintln(w, "  dolfin check [--dolf]      Validate .dol cells, schema, HTML bindings, and .dolf DAGs")
	fmt.Fprintln(w, "  dolfin build [--no-linux]  Compile app into cmd/build/ (Go binary + HTML + Docker)")
	fmt.Fprintln(w, "  dolfin run [--addr ...]    Run the compiled backend binary & serve paired frontend HTML")
	fmt.Fprintln(w, "  dolfin audit <key>         Fetch and verify a live signed .dolf receipt from a running app")
	fmt.Fprintln(w, "  dolfin enbase <command>    Manage local enbase storage (init, status)")
	fmt.Fprintln(w, "  dolfin version             Print the dolfin version")
	fmt.Fprintln(w, "  dolfin help                Show this help message")
}
