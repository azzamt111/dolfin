package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"dolfin/internal/dol"
	"dolfin/internal/enbase"
)

func runAudit(args []string, stdout, stderr io.Writer) int {
	baseURL := "http://127.0.0.1:8080"
	target := ""
	printJSON := false
	htmlOut := ""

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--url":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "dolfin audit: --url requires a base URL (e.g. http://127.0.0.1:8080)")
				return 1
			}
			i++
			baseURL = strings.TrimRight(args[i], "/")
		case "--html":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "dolfin audit: --html requires an output HTML file path (e.g. --html loan_amount.audit.html)")
				return 1
			}
			i++
			htmlOut = args[i]
		case "--json":
			printJSON = true
		case "-h", "--help":
			fmt.Fprintln(stdout, "Usage: dolfin audit [--url http://127.0.0.1:8080] [--json] [--html out.html] <route_key>/<element_id>")
			fmt.Fprintln(stdout, "  Fetches a live signed .dolf execution receipt, verifies its HMAC-SHA256 signature, and prints the DAG + audit log.")
			fmt.Fprintln(stdout, "  Use --html <file> to generate a standalone visual HTML viewer for the .dolf flow.")
			fmt.Fprintln(stdout, "  Example: dolfin audit --html loan_amount.html loans_page__userID_/loan_amount")
			return 0
		default:
			if strings.HasPrefix(args[i], "-") {
				fmt.Fprintf(stderr, "dolfin audit: unknown flag %q\n", args[i])
				return 1
			}
			target = strings.TrimPrefix(args[i], "/")
		}
	}

	if target == "" {
		fmt.Fprintln(stderr, "Usage: dolfin audit [--url http://127.0.0.1:8080] [--json] [--html out.html] <route_key>/<element_id>")
		return 1
	}

	endpoint := baseURL + "/_dolfin/audit/" + target
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(endpoint)
	if err != nil {
		fmt.Fprintf(stderr, "dolfin audit: request to %s failed: %v\n", endpoint, err)
		return 1
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		fmt.Fprintf(stderr, "dolfin audit: server returned %d: %s\n", resp.StatusCode, strings.TrimSpace(string(body)))
		return 1
	}

	var doc dol.FlowDoc
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		fmt.Fprintf(stderr, "dolfin audit: failed decoding .dolf receipt: %v\n", err)
		return 1
	}

	if htmlOut != "" {
		viewerHTML := dol.RenderDolfViewerHTML(&doc)
		if err := os.WriteFile(htmlOut, []byte(viewerHTML), 0o644); err != nil {
			fmt.Fprintf(stderr, "dolfin audit: failed writing visual HTML viewer %q: %v\n", htmlOut, err)
			return 1
		}
		fmt.Fprintf(stdout, "Generated visual .dolf HTML viewer at %s\n", htmlOut)
		return 0
	}

	if printJSON {
		pretty, _ := json.MarshalIndent(doc, "", "  ")
		fmt.Fprintln(stdout, string(pretty))
		return 0
	}

	// Attempt local signature verification using DOLFIN_SESSION_SECRET from env or .env.
	verifyStatus := "unverified (DOLFIN_SESSION_SECRET not found in env/.env)"
	if secret := resolveLocalReceiptSecret(); secret != "" {
		if doc.VerifyReceipt(secret) {
			verifyStatus = "VALID (HMAC-SHA256 verified)"
		} else {
			verifyStatus = "INVALID (signature mismatch or tampered receipt!)"
		}
	}

	PrintFlowReceipt(stdout, &doc, verifyStatus)
	if strings.HasPrefix(verifyStatus, "INVALID") {
		return 1
	}
	return 0
}

// PrintFlowReceipt renders a human-readable evaluated DAG and audit trail report.
func PrintFlowReceipt(w io.Writer, doc *dol.FlowDoc, verifyStatus string) {
	fmt.Fprintf(w, "DOL-Flow Receipt (%s)\n", doc.Format)
	fmt.Fprintf(w, "  Route:     %s\n", doc.Route)
	fmt.Fprintf(w, "  Element:   #%s\n", doc.ElementID)
	fmt.Fprintf(w, "  Source:    %s\n", doc.SourceFile)
	fmt.Fprintf(w, "  Signature: %s\n", doc.ReceiptSignature)
	fmt.Fprintf(w, "  Integrity: %s\n", verifyStatus)

	for _, h := range doc.Hooks {
		fmt.Fprintf(w, "\n  Hook: %s", h.Hook)
		if h.FormID != "" {
			fmt.Fprintf(w, " (form=%q)", h.FormID)
		}
		fmt.Fprintln(w)
		fmt.Fprintln(w, "    Steps:")
		for _, n := range h.Nodes {
			valPart := ""
			if n.Value != "" {
				valPart = fmt.Sprintf(" => %q", n.Value)
			}
			srcPart := ""
			if n.SourceTable != "" {
				srcPart = fmt.Sprintf(" [enbase:%s.%s]", n.SourceTable, n.SourceColumn)
			}
			targetPart := ""
			if n.Target != "" {
				targetPart = fmt.Sprintf(" (%s)", n.Target)
			}
			fmt.Fprintf(w, "      - %s [%s] %s%s%s%s\n", n.ID, n.Role, n.Op, targetPart, srcPart, valPart)
		}
		if len(h.Edges) > 0 {
			fmt.Fprintln(w, "    Edges:")
			for _, e := range h.Edges {
				if e.Var != "" {
					fmt.Fprintf(w, "      - %s --(%s)--> %s\n", e.From, e.Var, e.To)
				} else {
					fmt.Fprintf(w, "      - %s ---> %s\n", e.From, e.To)
				}
			}
		}
	}

	fmt.Fprintf(w, "\n  Audit Trail A (%d event(s)):\n", len(doc.AuditLog))
	for _, ev := range doc.AuditLog {
		fmt.Fprintf(w, "    - [%s] %s scope=%s", ev.Timestamp, ev.Action, ev.Scope)
		if ev.Table != "" {
			fmt.Fprintf(w, " table=%s", ev.Table)
		}
		if ev.Column != "" {
			fmt.Fprintf(w, " col=%s", ev.Column)
		}
		if ev.FallbackValue != "" {
			fmt.Fprintf(w, " fallback=%q", ev.FallbackValue)
		}
		if ev.Message != "" {
			fmt.Fprintf(w, " msg=%q", ev.Message)
		}
		fmt.Fprintln(w)
	}
}

func resolveLocalReceiptSecret() string {
	if s := strings.TrimSpace(os.Getenv("DOLFIN_SESSION_SECRET")); s != "" {
		return s
	}
	cwd, err := os.Getwd()
	if err != nil {
		return ""
	}
	envMap, err := enbase.LoadDotEnv(filepath.Join(cwd, ".env"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(envMap["DOLFIN_SESSION_SECRET"])
}
