package dol

import (
	"strings"
	"testing"

	"dolfin/internal/element"
	"dolfin/internal/enbase"
)

func testSchemaAndLoginIndex(t *testing.T) (*enbase.Schema, *element.PageIndex) {
	t.Helper()
	schema, err := enbase.ParseSchema(`tables:
  loans:
    columns:
      id:        { type: string,  primary_key: true }
      amount:    { type: decimal, encrypted: true }
      status:    { type: string,  encrypted: true }
      createdAt: { type: string,  encrypted: false }
`)
	if err != nil {
		t.Fatalf("ParseSchema: %v", err)
	}

	rawHTML := `<!DOCTYPE html>
<html><body>
  <form id="login_form">
    <input id="email_input" type="email" form="login_form" />
    <input id="password_input" type="password" form="login_form" />
    <p id="login_error"></p>
    <button id="login_button" type="button" form="login_form">Sign In</button>
  </form>
  <input id="outside_input" type="text" />
  <span id="loan_amount"></span>
  <button id="approve_loan" type="button">Approve</button>
</body></html>`
	idx, err := element.ParsePageIndex(rawHTML)
	if err != nil {
		t.Fatalf("ParsePageIndex: %v", err)
	}
	return schema, idx
}

func TestValidateLoanAmountAndBuildSignedDolfReceipt(t *testing.T) {
	schema, idx := testSchemaAndLoginIndex(t)
	src := `import enbase as en
import element
import middleware as md

element.get("loan_amount").onRender(() {
     md.getUserSession().forwardAs(userSession);
     en.decrypt(userSession).loans.amount.where(createdAt).is(time.now).forwardAs(loansAmountData);
     loansAmountData.trim().render();
});
`
	astFile, err := Parse("loan_amount.dol", src)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	doc, err := ValidateAndBuildFlow(astFile, ValidateOptions{
		Route:     "/loans_page/[userID]",
		PageIndex: idx,
		Schema:    schema,
	})
	if err != nil {
		t.Fatalf("ValidateAndBuildFlow failed: %v", err)
	}

	if doc.Format != DOLFlowFormat || doc.ElementID != "loan_amount" || len(doc.Hooks) != 1 {
		t.Fatalf("unexpected FlowDoc header: %+v", doc)
	}

	hf := doc.Hooks[0]
	// Pure mutation steps: md -> userSession; en -> decrypt -> loans.amount.where(createdAt).is(time.now) -> loansAmountData -> trim() -> render
	if len(hf.Nodes) != 8 || len(hf.Edges) != 7 {
		t.Fatalf("expected 8 mutation nodes and 7 edges, got nodes=%d edges=%d (%+v)", len(hf.Nodes), len(hf.Edges), hf.Nodes)
	}
	if hf.Nodes[0].Op != "md" || hf.Nodes[1].Op != "userSession" || !hf.Nodes[1].Redacted {
		t.Fatalf("unexpected md -> userSession mutation steps: %+v", hf.Nodes[:2])
	}
	if hf.Nodes[4].SourceTable != "loans" || hf.Nodes[4].SourceColumn != "amount" {
		t.Fatalf("expected loans.amount provenance on query node, got %s.%s", hf.Nodes[4].SourceTable, hf.Nodes[4].SourceColumn)
	}
	if hf.Nodes[7].Op != "render" || hf.Nodes[7].Target != "#loan_amount" {
		t.Fatalf("unexpected terminal sink node: %+v", hf.Nodes[7])
	}

	// Verify cross-lane input edge: s2 (userSession) -> s4 (decrypt)
	foundDropEdge := false
	for _, e := range hf.Edges {
		if e.From == "s2" && e.To == "s4" && e.Var == "userSession" && e.Kind == "input" {
			foundDropEdge = true
		}
	}
	if !foundDropEdge {
		t.Fatalf("expected input edge s2 --(userSession)--> s4, got %+v", hf.Edges)
	}

	// Runtime value injection must mask redacted bindings and preserve financial values.
	doc.SetRuntimeValue("onRender", "userSession", "raw-secret-token")
	doc.SetRuntimeValue("onRender", "loansAmountData", "125000.50")
	doc.SetRuntimeValue("onRender", "#loan_amount", "125000.50")

	if doc.Hooks[0].Nodes[1].Value != "[REDACTED]" {
		t.Fatalf("expected userSession value to be [REDACTED], got %q", doc.Hooks[0].Nodes[1].Value)
	}
	if doc.Hooks[0].Nodes[5].Value != "125000.50" {
		t.Fatalf("expected loansAmountData value 125000.50, got %q", doc.Hooks[0].Nodes[5].Value)
	}

	// Sign and verify cryptographic receipt.
	if err := doc.SignReceipt("receipt-signing-key"); err != nil {
		t.Fatalf("SignReceipt failed: %v", err)
	}
	if !doc.VerifyReceipt("receipt-signing-key") {
		t.Fatalf("VerifyReceipt failed on valid receipt")
	}
	if doc.VerifyReceipt("wrong-key") {
		t.Fatalf("VerifyReceipt unexpectedly succeeded with wrong key")
	}

	// Tampering with a value must invalidate the signature.
	doc.Hooks[0].Nodes[5].Value = "999999.99"
	if doc.VerifyReceipt("receipt-signing-key") {
		t.Fatalf("VerifyReceipt failed to detect tampered value")
	}
}

func TestValidateLoginButtonFormAndRedaction(t *testing.T) {
	schema, idx := testSchemaAndLoginIndex(t)
	src := `import element
import enbase as en
import middleware as md

element.get("login_button").onRender(() {
     "Sign In".render();
});

element.get("login_button").form("login_form").onClick(() {
     element.get("email_input").value().trim().forwardAs(userEmail);
     element.get("password_input").value().forwardAs(rawPassword);

     md.authenticate(en, userEmail, rawPassword)
          .onFail("Invalid email or password")
          .logAudit("Failed login attempt")
          .forwardToElement("login_error")
          .forwardAs(userSession);

     md.setSession(userSession);
     md.redirect("/home_page");
});
`
	astFile, err := Parse("login_button.dol", src)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	doc, err := ValidateAndBuildFlow(astFile, ValidateOptions{
		Route:     "/login_page",
		PageIndex: idx,
		Schema:    schema,
	})
	if err != nil {
		t.Fatalf("ValidateAndBuildFlow failed: %v", err)
	}
	if len(doc.Hooks) != 2 {
		t.Fatalf("expected 2 hooks, got %d", len(doc.Hooks))
	}
	clickHook := doc.Hooks[1]
	if clickHook.FormID != "login_form" || len(clickHook.FormFields) != 2 || len(clickHook.ForwardTargets) != 1 {
		t.Fatalf("unexpected click hook metadata: %+v", clickHook)
	}
	// rawPassword binding node must be redacted automatically.
	foundRedactedPass := false
	for _, n := range clickHook.Nodes {
		if n.Binding == "rawPassword" && n.Redacted {
			foundRedactedPass = true
		}
	}
	if !foundRedactedPass {
		t.Fatalf("expected rawPassword binding node to be automatically redacted: %+v", clickHook.Nodes)
	}
}

func TestValidateRejectsInvariantSchemaAndHTMLViolations(t *testing.T) {
	schema, idx := testSchemaAndLoginIndex(t)

	cases := []struct {
		name    string
		src     string
		wantErr string
	}{
		{
			name: "duplicate forwardAs binding (Invariant 2.2)",
			src: `import element
import middleware as md
element.get("loan_amount").onRender(() {
     md.getUserSession().forwardAs(x);
     md.getUserSession().forwardAs(x);
     x.render();
});`,
			wantErr: "single-assignment violation",
		},
		{
			name: "render inside onClick is prohibited",
			src: `import element
element.get("approve_loan").onClick(() {
     "nope".render();
});`,
			wantErr: ".render() is prohibited inside onClick",
		},
		{
			name: "forwardToElement inside onRender is prohibited",
			src: `import element
element.get("loan_amount").onRender(() {
     "nope".forwardToElement("login_error");
});`,
			wantErr: ".forwardToElement(...) is only valid inside onClick",
		},
		{
			name: "unknown enbase table",
			src: `import element
import enbase as en
import middleware as md
element.get("loan_amount").onRender(() {
     md.getUserSession().forwardAs(userSession);
     en.decrypt(userSession).ghost_table.amount.forwardAs(v);
     v.render();
});`,
			wantErr: `unknown enbase table "ghost_table"`,
		},
		{
			name: "unknown enbase column",
			src: `import element
import enbase as en
import middleware as md
element.get("loan_amount").onRender(() {
     md.getUserSession().forwardAs(userSession);
     en.decrypt(userSession).loans.nonExistent.forwardAs(v);
     v.render();
});`,
			wantErr: `unknown column "nonExistent"`,
		},
		{
			name: "unknown enbase where filter column",
			src: `import element
import enbase as en
import middleware as md
element.get("loan_amount").onRender(() {
     md.getUserSession().forwardAs(userSession);
     en.decrypt(userSession).loans.amount.where(bogusCol).is("x").forwardAs(v);
     v.render();
});`,
			wantErr: `unknown filter column "bogusCol"`,
		},
		{
			name: "reading form field not belonging to form",
			src: `import element
element.get("login_button").form("login_form").onClick(() {
     element.get("outside_input").value().forwardAs(v);
     v.forwardToElement("login_error");
});`,
			wantErr: `does not have form="login_form"`,
		},
		{
			name: "forwardToElement to missing HTML element",
			src: `import element
element.get("approve_loan").onClick(() {
     "ok".forwardToElement("missing_target");
});`,
			wantErr: `id "missing_target" not found`,
		},
		{
			name: "unbound variable reference",
			src: `import element
element.get("loan_amount").onRender(() {
     ghostVar.trim().render();
});`,
			wantErr: `unbound identifier "ghostVar"`,
		},
		{
			name: "missing enbase import",
			src: `import element
import middleware as md
element.get("loan_amount").onRender(() {
     md.getUserSession().forwardAs(userSession);
     en.decrypt(userSession).loans.amount.forwardAs(v);
     v.render();
});`,
			wantErr: `unbound identifier "en"`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			astFile, err := Parse(tc.name+".dol", tc.src)
			if err != nil {
				t.Fatalf("unexpected parse error: %v", err)
			}
			_, err = ValidateAndBuildFlow(astFile, ValidateOptions{
				Route:     "/test",
				PageIndex: idx,
				Schema:    schema,
			})
			if err == nil {
				t.Fatalf("expected validation error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got: %v", tc.wantErr, err)
			}
		})
	}
}
