package dol

import (
	"strings"
	"testing"
)

func TestRenderDolfViewerHTMLProducesGraphicalFlowAndEscapesXSS(t *testing.T) {
	doc := &FlowDoc{
		Format:     DOLFlowFormat,
		Route:      "/loans_page/[userID]",
		ElementID:  "loan_amount",
		SourceFile: "app/loans_page/[userID]/loan_amount.dol",
		Hooks: []HookFlow{
			{
				Hook: "onRender",
				Nodes: []FlowNode{
					{ID: "s1", Op: "md", Role: "module"},
					{ID: "s2", Op: "userSession", Role: "binding", Binding: "userSession", Redacted: true, Value: "[REDACTED]"},
					{ID: "s3", Op: "en", Role: "module"},
					{ID: "s4", Op: "decrypt", Role: "op"},
					{ID: "s5", Op: "loans.amount.where(createdAt).is(time.now)", Role: "query", SourceTable: "loans", SourceColumn: "amount"},
					{ID: "s6", Op: "loansAmountData", Role: "binding", Binding: "loansAmountData", Value: "250000.00"},
					{ID: "s7", Op: "trim()", Role: "transform"},
					{ID: "s8", Op: "render", Role: "sink", Binding: "#loan_amount", Target: "#loan_amount", Value: `<script>alert("xss")</script>`},
				},
				Edges: []FlowEdge{
					{From: "s1", To: "s2", Kind: "flow"},
					{From: "s3", To: "s4", Kind: "flow"},
					{From: "s2", To: "s4", Var: "userSession", Kind: "input"},
					{From: "s4", To: "s5", Kind: "flow"},
					{From: "s5", To: "s6", Kind: "flow"},
					{From: "s6", To: "s7", Kind: "flow"},
					{From: "s7", To: "s8", Kind: "flow"},
				},
			},
		},
		AuditLog: []AuditEntry{
			{Timestamp: "2026-12-19T00:47:49Z", Action: "QUERY", Scope: "default:demo_user", Table: "loans", Column: "amount", Message: "resolved scalar column value"},
		},
	}
	if err := doc.SignReceipt("viewer-test-secret"); err != nil {
		t.Fatalf("SignReceipt: %v", err)
	}

	out := RenderDolfViewerHTML(doc)
	for _, want := range []string{
		`<!DOCTYPE html>`,
		`<title>DOL-Flow (.dolf) — #loan_amount</title>`,
		`enbase: loans.amount`,
		`renderHookSVG`,
		`arrowFlow`,
		`arrowIn`,
		`250000.00`,
		`\u003cscript\u003e`,
		`hmac-sha256:`,
		`Export .dolf`,
		`Raw .dolf JSON`,
		`resolved scalar column value`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("RenderDolfViewerHTML missing %q", want)
		}
	}
	if strings.Contains(out, `<script>alert("xss")</script>`) {
		t.Fatalf("RenderDolfViewerHTML failed to escape XSS payload")
	}
}
