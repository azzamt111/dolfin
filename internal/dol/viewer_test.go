package dol

import (
	"strings"
	"testing"
)

func TestRenderDolfViewerHTMLProducesVisualFlowAndEscapesXSS(t *testing.T) {
	doc := &FlowDoc{
		Format:     DOLFlowFormat,
		Route:      "/loans_page/[userID]",
		ElementID:  "loan_amount",
		SourceFile: "app/loans_page/[userID]/loan_amount.dol",
		Hooks: []HookFlow{
			{
				Hook: "onRender",
				Nodes: []FlowNode{
					{ID: "n1", Kind: "source", Binding: "userSession", Expr: "md.getUserSession().forwardAs(userSession)", Redacted: true, Value: "[REDACTED]", Line: 6},
					{ID: "n2", Kind: "query", Binding: "loansAmountData", Expr: "en.decrypt(userSession).loans.amount.where(createdAt).is(time.now).forwardAs(loansAmountData)", SourceTable: "loans", SourceColumn: "amount", Value: "250000.00", Line: 7},
					{ID: "n3", Kind: "sink", Binding: "#loan_amount", Expr: "loansAmountData.trim().render()", Value: `<script>alert("xss")</script>`, Line: 8},
				},
				Edges: []FlowEdge{
					{From: "n1", To: "n2", Var: "userSession"},
					{From: "n2", To: "n3", Var: "loansAmountData"},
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
		`n1 → n2 (userSession)`,
		`n2 → n3 (loansAmountData)`,
		`class="val-redacted">REDACTED</span>`,
		`class="val-live">250000.00</span>`,
		`&lt;script&gt;alert(&#34;xss&#34;)&lt;/script&gt;`,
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
