package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"dolfin/internal/dol"
	"dolfin/internal/element"
	"dolfin/internal/enbase"
)

func runCheck(args []string, stdout, stderr io.Writer) int {
	printDolf := false
	for _, a := range args {
		switch a {
		case "--dolf":
			printDolf = true
		case "-h", "--help":
			fmt.Fprintln(stdout, "Usage: dolfin check [--dolf]")
			fmt.Fprintln(stdout, "  Validates enbase config/schema, HTML element bindings, .dol invariants, and builds .dolf DAGs.")
			return 0
		default:
			fmt.Fprintf(stderr, "dolfin check: unknown flag %q\n", a)
			return 1
		}
	}

	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(stderr, "dolfin check: failed to resolve working directory: %v\n", err)
		return 1
	}

	flows, err := CheckProject(cwd)
	if err != nil {
		fmt.Fprintf(stderr, "dolfin check failed:\n  %v\n", err)
		return 1
	}

	fmt.Fprintf(stdout, "dolfin check passed: validated %d .dol cell(s) and generated .dolf provenance DAGs\n", len(flows))
	for _, flow := range flows {
		hookNames := make([]string, 0, len(flow.Hooks))
		nodeTotal := 0
		edgeTotal := 0
		for _, h := range flow.Hooks {
			hookNames = append(hookNames, h.Hook)
			nodeTotal += len(h.Nodes)
			edgeTotal += len(h.Edges)
		}
		fmt.Fprintf(stdout, "  [OK] %s #%s (%s) — %d nodes, %d edges\n",
			flow.Route, flow.ElementID, strings.Join(hookNames, "+"), nodeTotal, edgeTotal)
		if printDolf {
			pretty, _ := json.MarshalIndent(flow, "       ", "  ")
			fmt.Fprintf(stdout, "       %s\n", string(pretty))
		}
	}
	return 0
}

// CheckProject validates an entire DOL-Fin application directory (enbase config,
// schema.yaml, sibling index.html files, and every .dol cell) and returns all
// validated .dolf FlowDocs in deterministic route order.
func CheckProject(projectDir string) ([]*dol.FlowDoc, error) {
	if _, err := enbase.LoadConfig(projectDir); err != nil {
		return nil, err
	}
	schema, err := enbase.LoadSchema(projectDir)
	if err != nil {
		return nil, err
	}

	appDir := filepath.Join(projectDir, "app")
	if _, err := os.Stat(appDir); err != nil {
		return nil, fmt.Errorf("missing app/ directory at %q: %w", appDir, err)
	}

	var pageDirs []string
	err = filepath.WalkDir(appDir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			indexPath := filepath.Join(path, "index.html")
			if _, statErr := os.Stat(indexPath); statErr == nil {
				pageDirs = append(pageDirs, path)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(pageDirs)

	if len(pageDirs) == 0 {
		return nil, fmt.Errorf("no pages (index.html) found under %q", appDir)
	}

	var allFlows []*dol.FlowDoc
	for _, pageDir := range pageDirs {
		relDir, err := filepath.Rel(appDir, pageDir)
		if err != nil {
			return nil, err
		}
		route := "/" + filepath.ToSlash(relDir)

		rawHTML, err := os.ReadFile(filepath.Join(pageDir, "index.html"))
		if err != nil {
			return nil, fmt.Errorf("failed reading %s/index.html: %w", route, err)
		}
		pageIdx, err := element.ParsePageIndex(string(rawHTML))
		if err != nil {
			return nil, fmt.Errorf("%s/index.html: %w", route, err)
		}

		entries, err := os.ReadDir(pageDir)
		if err != nil {
			return nil, err
		}

		seenElements := make(map[string]string)
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".dol") {
				continue
			}
			dolPath := filepath.Join(pageDir, entry.Name())
			relFile, _ := filepath.Rel(projectDir, dolPath)
			astFile, err := dol.ParseFile(dolPath)
			if err != nil {
				return nil, err
			}
			astFile.Path = filepath.ToSlash(relFile)

			flow, err := dol.ValidateAndBuildFlow(astFile, dol.ValidateOptions{
				Route:     route,
				PageIndex: pageIdx,
				Schema:    schema,
			})
			if err != nil {
				return nil, err
			}
			if prev, dup := seenElements[flow.ElementID]; dup {
				return nil, fmt.Errorf("%s: element %q is already owned by %s (1 .dol file per element)", astFile.Path, flow.ElementID, prev)
			}
			seenElements[flow.ElementID] = astFile.Path
			allFlows = append(allFlows, flow)
		}
	}

	return allFlows, nil
}
