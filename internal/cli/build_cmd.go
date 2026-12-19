package cli

import (
	"fmt"
	"io"
	"os"

	"dolfin/internal/builder"
)

func runBuild(args []string, stdout, stderr io.Writer) int {
	opts := builder.BuildOptions{
		BuildLinux: true,
	}
	for _, a := range args {
		switch a {
		case "--no-linux":
			opts.BuildLinux = false
		case "-h", "--help":
			fmt.Fprintln(stdout, "Usage: dolfin build [--no-linux]")
			fmt.Fprintln(stdout, "  Validates .dol cells, generates Go internally, and emits paired artifacts under cmd/build/.")
			return 0
		default:
			fmt.Fprintf(stderr, "dolfin build: unknown flag %q\n", a)
			return 1
		}
	}

	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(stderr, "dolfin build: failed resolving working directory: %v\n", err)
		return 1
	}

	res, err := builder.BuildProject(cwd, opts)
	if err != nil {
		fmt.Fprintf(stderr, "dolfin build failed:\n  %v\n", err)
		return 1
	}

	fmt.Fprintf(stdout, "Built DOL-Fin application (app_%s)\n", res.BuildUUID)
	fmt.Fprintf(stdout, "  Pages:          %d (%d .dol cells)\n", res.PageCount, res.CellCount)
	fmt.Fprintf(stdout, "  Backend (host): %s\n", res.HostBinary)
	if res.LinuxBinary != "" {
		fmt.Fprintf(stdout, "  Backend (VPS):  %s\n", res.LinuxBinary)
	}
	fmt.Fprintf(stdout, "  Frontend HTML:  %s\n", res.FrontendHTML)
	fmt.Fprintf(stdout, "  Dockerfile:     %s\n", res.Dockerfile)
	fmt.Fprintf(stdout, "  Compose:        %s\n", res.DockerCompose)
	return 0
}
