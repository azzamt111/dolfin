package cli

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"dolfin/internal/builder"
)

// BuiltArtifacts locates the paired host binary and compiled frontend bundle
// emitted by `dolfin build` under <projectDir>/cmd/build/.
type BuiltArtifacts struct {
	BuildUUID    string
	HostBinary   string
	FrontendHTML string
}

// FindBuiltArtifacts discovers the paired app_<uuid> host binary and HTML bundle.
func FindBuiltArtifacts(projectDir string) (*BuiltArtifacts, error) {
	backendDir := filepath.Join(projectDir, "cmd", "build", "backend")
	frontendDir := filepath.Join(projectDir, "cmd", "build", "frontend")

	entries, err := os.ReadDir(backendDir)
	if err != nil {
		return nil, fmt.Errorf("no build found under %q (run `dolfin build` first): %w", backendDir, err)
	}

	var hostBin string
	var uuid string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasPrefix(name, "app_") {
			continue
		}
		if strings.HasSuffix(name, "_linux") {
			continue
		}
		if runtime.GOOS == "windows" {
			if !strings.HasSuffix(name, ".exe") {
				continue
			}
			uuid = strings.TrimSuffix(strings.TrimPrefix(name, "app_"), ".exe")
		} else {
			if strings.HasSuffix(name, ".exe") {
				continue
			}
			uuid = strings.TrimPrefix(name, "app_")
		}
		hostBin = filepath.Join(backendDir, name)
		break
	}

	if hostBin == "" || uuid == "" {
		return nil, fmt.Errorf("no host binary found in %q (run `dolfin build` first)", backendDir)
	}

	frontendPath := filepath.Join(frontendDir, "app_"+uuid+".html")
	if _, err := os.Stat(frontendPath); err != nil {
		return nil, fmt.Errorf("paired frontend bundle %q missing: %w", frontendPath, err)
	}

	return &BuiltArtifacts{
		BuildUUID:    uuid,
		HostBinary:   hostBin,
		FrontendHTML: frontendPath,
	}, nil
}

func runApp(args []string, stdout, stderr io.Writer) int {
	addr := "127.0.0.1:8080"
	forceBuild := false

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--build":
			forceBuild = true
		case "--addr":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "dolfin run: --addr requires a value (e.g. --addr 127.0.0.1:8080)")
				return 1
			}
			i++
			addr = args[i]
		case "-h", "--help":
			fmt.Fprintln(stdout, "Usage: dolfin run [--addr 127.0.0.1:8080] [--build]")
			fmt.Fprintln(stdout, "  Runs the compiled cmd/build/backend/app_<uuid> binary and serves frontend/app_<uuid>.html.")
			return 0
		default:
			fmt.Fprintf(stderr, "dolfin run: unknown flag %q\n", args[i])
			return 1
		}
	}

	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(stderr, "dolfin run: failed resolving working directory: %v\n", err)
		return 1
	}

	artifacts, err := FindBuiltArtifacts(cwd)
	if err != nil || forceBuild {
		fmt.Fprintln(stdout, "Building DOL-Fin application before run...")
		res, buildErr := builder.BuildProject(cwd, builder.BuildOptions{BuildLinux: false})
		if buildErr != nil {
			fmt.Fprintf(stderr, "dolfin run: build failed:\n  %v\n", buildErr)
			return 1
		}
		artifacts = &BuiltArtifacts{
			BuildUUID:    res.BuildUUID,
			HostBinary:   res.HostBinary,
			FrontendHTML: res.FrontendHTML,
		}
	}

	displayURL := addr
	if strings.HasPrefix(displayURL, ":") {
		displayURL = "127.0.0.1" + displayURL
	}

	fmt.Fprintf(stdout, "Starting DOL-Fin app_%s\n", artifacts.BuildUUID)
	fmt.Fprintf(stdout, "  Binary:   %s\n", artifacts.HostBinary)
	fmt.Fprintf(stdout, "  Frontend: %s\n", artifacts.FrontendHTML)
	fmt.Fprintf(stdout, "  URL:      http://%s/login_page\n", displayURL)
	fmt.Fprintln(stdout, "  Tip:      Right-click any bound field or button in the browser and choose [Audit] to inspect its .dolf flow.")

	cmd := exec.Command(artifacts.HostBinary)
	cmd.Dir = cwd
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.Env = append(os.Environ(),
		"DOLFIN_ADDR="+addr,
		"DOLFIN_PROJECT_DIR="+cwd,
		"DOLFIN_FRONTEND_FILE="+artifacts.FrontendHTML,
	)
	if err := cmd.Run(); err != nil {
		fmt.Fprintf(stderr, "dolfin run: process exited with error: %v\n", err)
		return 1
	}
	return 0
}
