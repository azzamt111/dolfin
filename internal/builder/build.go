package builder

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"dolfin"
	"dolfin/internal/dol"
	"dolfin/internal/element"
	"dolfin/internal/enbase"
)

// BuildOptions controls `dolfin build` compilation targets.
type BuildOptions struct {
	BuildLinux bool   // Also cross-compile static linux/amd64 binary for Docker/VPS
	GoBin      string // Optional explicit path to go executable
}

// BuildResult summarizes all paired artifacts generated under cmd/build/.
type BuildResult struct {
	BuildUUID     string
	BuildDir      string
	HostBinary    string
	LinuxBinary   string
	FrontendHTML  string
	Dockerfile    string
	DockerCompose string
	PageCount     int
	CellCount     int
}

// BuildProject validates the DOL-Fin application at projectDir, generates Go
// code internally, invokes `go build`, and writes paired backend/frontend +
// Docker artifacts into <projectDir>/cmd/build/.
func BuildProject(projectDir string, opts BuildOptions) (*BuildResult, error) {
	cfg, err := enbase.LoadConfig(projectDir)
	if err != nil {
		return nil, err
	}
	schema, err := enbase.LoadSchema(projectDir)
	if err != nil {
		return nil, err
	}

	pages, totalCells, err := collectAndValidatePages(projectDir, schema)
	if err != nil {
		return nil, err
	}

	buildUUID, err := newBuildUUID()
	if err != nil {
		return nil, err
	}

	mainGoBytes, err := GenerateMainGo(buildUUID, pages)
	if err != nil {
		return nil, err
	}

	// Stage self-contained temporary Go build workspace from embedded runtime + generated main.go.
	tmpWorkDir, err := os.MkdirTemp("", "dolfin-build-*")
	if err != nil {
		return nil, fmt.Errorf("dolfin build: failed creating temp build dir: %w", err)
	}
	defer os.RemoveAll(tmpWorkDir)

	if err := extractEmbeddedRuntime(tmpWorkDir); err != nil {
		return nil, err
	}
	genMainPath := filepath.Join(tmpWorkDir, "cmd", "app", "main.go")
	if err := os.MkdirAll(filepath.Dir(genMainPath), 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(genMainPath, mainGoBytes, 0o644); err != nil {
		return nil, fmt.Errorf("dolfin build: failed writing generated main.go: %w", err)
	}

	// Prepare clean cmd/build/ directory structure.
	buildDir := filepath.Join(projectDir, "cmd", "build")
	if err := os.RemoveAll(buildDir); err != nil {
		return nil, fmt.Errorf("dolfin build: failed cleaning %q: %w", buildDir, err)
	}
	backendDir := filepath.Join(buildDir, "backend")
	frontendDir := filepath.Join(buildDir, "frontend")
	enbaseOutDir := filepath.Join(buildDir, "enbase")
	for _, dir := range []string{backendDir, frontendDir, enbaseOutDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("dolfin build: failed creating %q: %w", dir, err)
		}
	}

	goBin := resolveGoBinary(opts.GoBin)

	// 1. Compile host-native Go binary.
	hostBinaryName := "app_" + buildUUID
	if runtime.GOOS == "windows" {
		hostBinaryName += ".exe"
	}
	hostBinaryPath := filepath.Join(backendDir, hostBinaryName)
	if err := runGoBuild(goBin, tmpWorkDir, hostBinaryPath, nil); err != nil {
		return nil, fmt.Errorf("dolfin build (host binary): %w", err)
	}

	// 2. Optionally cross-compile static linux/amd64 binary for Docker/VPS.
	linuxBinaryPath := ""
	if opts.BuildLinux {
		linuxBinaryPath = filepath.Join(backendDir, "app_"+buildUUID+"_linux")
		extraEnv := []string{"CGO_ENABLED=0", "GOOS=linux", "GOARCH=amd64"}
		if err := runGoBuild(goBin, tmpWorkDir, linuxBinaryPath, extraEnv); err != nil {
			return nil, fmt.Errorf("dolfin build (linux/amd64 binary): %w", err)
		}
	}

	// 3. Emit paired single-HTML multi-page frontend bundle.
	pageMap := make(map[string]string, len(pages))
	for _, p := range pages {
		pageMap[p.Route] = p.HTML
	}
	bundleHTML := element.BuildPageBundle(buildUUID, pageMap)
	frontendPath := filepath.Join(frontendDir, "app_"+buildUUID+".html")
	if err := os.WriteFile(frontendPath, []byte(bundleHTML), 0o644); err != nil {
		return nil, fmt.Errorf("dolfin build: failed writing frontend bundle: %w", err)
	}

	// 4. Snapshot non-secret enbase config & schema for self-contained VPS deployment.
	for _, name := range []string{"enbase.yaml", "schema.yaml"} {
		srcBytes, err := os.ReadFile(filepath.Join(projectDir, "enbase", name))
		if err != nil {
			return nil, fmt.Errorf("dolfin build: failed reading enbase/%s: %w", name, err)
		}
		if err := os.WriteFile(filepath.Join(enbaseOutDir, name), srcBytes, 0o644); err != nil {
			return nil, fmt.Errorf("dolfin build: failed writing build enbase/%s: %w", name, err)
		}
	}

	// 5. Emit Dockerfile and mode-aware docker-compose.yaml.
	appName := filepath.Base(projectDir)
	dockerfilePath := filepath.Join(buildDir, "Dockerfile")
	if err := os.WriteFile(dockerfilePath, []byte(GenerateDockerfile(buildUUID)), 0o644); err != nil {
		return nil, fmt.Errorf("dolfin build: failed writing Dockerfile: %w", err)
	}
	composePath := filepath.Join(buildDir, "docker-compose.yaml")
	if err := os.WriteFile(composePath, []byte(GenerateDockerCompose(appName, buildUUID, cfg)), 0o644); err != nil {
		return nil, fmt.Errorf("dolfin build: failed writing docker-compose.yaml: %w", err)
	}

	return &BuildResult{
		BuildUUID:     buildUUID,
		BuildDir:      buildDir,
		HostBinary:    hostBinaryPath,
		LinuxBinary:   linuxBinaryPath,
		FrontendHTML:  frontendPath,
		Dockerfile:    dockerfilePath,
		DockerCompose: composePath,
		PageCount:     len(pages),
		CellCount:     totalCells,
	}, nil
}

func collectAndValidatePages(projectDir string, schema *enbase.Schema) ([]CompiledPage, int, error) {
	appDir := filepath.Join(projectDir, "app")
	if _, err := os.Stat(appDir); err != nil {
		return nil, 0, fmt.Errorf("missing app/ directory at %q: %w", appDir, err)
	}

	var pageDirs []string
	err := filepath.WalkDir(appDir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if _, statErr := os.Stat(filepath.Join(path, "index.html")); statErr == nil {
				pageDirs = append(pageDirs, path)
			}
		}
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	sort.Strings(pageDirs)
	if len(pageDirs) == 0 {
		return nil, 0, fmt.Errorf("no pages (index.html) found under %q", appDir)
	}

	var pages []CompiledPage
	totalCells := 0

	for _, pageDir := range pageDirs {
		relDir, err := filepath.Rel(appDir, pageDir)
		if err != nil {
			return nil, 0, err
		}
		route := "/" + filepath.ToSlash(relDir)

		rawHTMLBytes, err := os.ReadFile(filepath.Join(pageDir, "index.html"))
		if err != nil {
			return nil, 0, fmt.Errorf("failed reading %s/index.html: %w", route, err)
		}
		rawHTML := string(rawHTMLBytes)
		pageIdx, err := element.ParsePageIndex(rawHTML)
		if err != nil {
			return nil, 0, fmt.Errorf("%s/index.html: %w", route, err)
		}

		entries, err := os.ReadDir(pageDir)
		if err != nil {
			return nil, 0, err
		}

		var cells []CompiledCell
		seenElements := make(map[string]string)

		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".dol") {
				continue
			}
			dolPath := filepath.Join(pageDir, entry.Name())
			relFile, _ := filepath.Rel(projectDir, dolPath)

			astFile, err := dol.ParseFile(dolPath)
			if err != nil {
				return nil, 0, err
			}
			astFile.Path = filepath.ToSlash(relFile)

			flow, err := dol.ValidateAndBuildFlow(astFile, dol.ValidateOptions{
				Route:     route,
				PageIndex: pageIdx,
				Schema:    schema,
			})
			if err != nil {
				return nil, 0, err
			}
			if prev, dup := seenElements[flow.ElementID]; dup {
				return nil, 0, fmt.Errorf("%s: element %q is already owned by %s", astFile.Path, flow.ElementID, prev)
			}
			seenElements[flow.ElementID] = astFile.Path

			cells = append(cells, CompiledCell{
				Route: route,
				AST:   astFile,
				Flow:  flow,
			})
			totalCells++
		}

		pages = append(pages, CompiledPage{
			Route: route,
			HTML:  rawHTML,
			Cells: cells,
		})
	}

	return pages, totalCells, nil
}

func extractEmbeddedRuntime(dstDir string) error {
	return fs.WalkDir(dolfin.EmbeddedRuntime, ".", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == "." {
			return nil
		}
		if strings.HasSuffix(path, "_test.go") {
			return nil
		}
		target := filepath.Join(dstDir, filepath.FromSlash(path))
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := dolfin.EmbeddedRuntime.ReadFile(path)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}

func runGoBuild(goBin, workDir, outBinary string, extraEnv []string) error {
	cmd := exec.Command(goBin, "build", "-trimpath", "-o", outBinary, "./cmd/app")
	cmd.Dir = workDir
	cmd.Env = append(os.Environ(), extraEnv...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("go build failed: %w\n%s", err, string(output))
	}
	return nil
}

func resolveGoBinary(explicit string) string {
	if strings.TrimSpace(explicit) != "" {
		return explicit
	}
	if p, err := exec.LookPath("go"); err == nil {
		return p
	}
	if runtime.GOOS == "windows" {
		fallback := `C:\Program Files\Go\bin\go.exe`
		if _, err := os.Stat(fallback); err == nil {
			return fallback
		}
	}
	return "go"
}

func newBuildUUID() (string, error) {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("failed generating build UUID: %w", err)
	}
	return hex.EncodeToString(buf), nil
}
