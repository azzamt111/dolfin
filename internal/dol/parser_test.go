package dol

import (
	"strings"
	"testing"
)

func TestParseLoanAmountCell(t *testing.T) {
	src := `import enbase as en
import element
import middleware as md

// This is the field [loan_amount] that renders the data live from backend.
element.get("loan_amount").onRender(() {
     md.getUserSession().forwardAs(userSession);
     en.decrypt(userSession).loans.amount.where(createdAt).is(time.now).forwardAs(loansAmountData);
     loansAmountData.trim().render();
});
`
	f, err := Parse("loan_amount.dol", src)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	if len(f.Imports) != 3 {
		t.Fatalf("expected 3 imports, got %d", len(f.Imports))
	}
	if f.Imports[0].Module != "enbase" || f.Imports[0].LocalName() != "en" {
		t.Fatalf("unexpected import[0]: %+v", f.Imports[0])
	}
	if f.Imports[1].Module != "element" || f.Imports[1].LocalName() != "element" {
		t.Fatalf("unexpected import[1]: %+v", f.Imports[1])
	}
	if f.Imports[2].Module != "middleware" || f.Imports[2].LocalName() != "md" {
		t.Fatalf("unexpected import[2]: %+v", f.Imports[2])
	}

	if len(f.Hooks) != 1 {
		t.Fatalf("expected 1 hook, got %d", len(f.Hooks))
	}
	h := f.Hooks[0]
	if h.ElementID != "loan_amount" || h.HookName != "onRender" || h.FormID != "" {
		t.Fatalf("unexpected hook header: %+v", h)
	}
	if len(h.Statements) != 3 {
		t.Fatalf("expected 3 pipeline statements, got %d", len(h.Statements))
	}

	// Verify statement 2 chain: en.decrypt(userSession).loans.amount.where(createdAt).is(time.now).forwardAs(loansAmountData)
	stmt2Chain, ok := h.Statements[1].Chain()
	if !ok {
		t.Fatalf("expected statement 2 to be a ChainExpr")
	}
	wantSteps := []string{"decrypt", "loans", "amount", "where", "is", "forwardAs"}
	if len(stmt2Chain.Steps) != len(wantSteps) {
		t.Fatalf("expected %d steps, got %d", len(wantSteps), len(stmt2Chain.Steps))
	}
	for i, want := range wantSteps {
		if stmt2Chain.Steps[i].StepName() != want {
			t.Fatalf("step %d: expected %q, got %q", i, want, stmt2Chain.Steps[i].StepName())
		}
	}

	// Verify statement 3 terminal sink is .render()
	stmt3Chain, ok := h.Statements[2].Chain()
	if !ok {
		t.Fatalf("expected statement 3 to be a ChainExpr")
	}
	lastCall, ok := stmt3Chain.LastCall()
	if !ok || lastCall.Name != "render" || len(lastCall.Args) != 0 {
		t.Fatalf("expected terminal .render(), got %+v", lastCall)
	}
}

func TestParseLoginButtonDualHooksAndFormFlag(t *testing.T) {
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
	f, err := Parse("login_button.dol", src)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	if len(f.Hooks) != 2 {
		t.Fatalf("expected 2 hooks (onRender + onClick), got %d", len(f.Hooks))
	}
	if f.Hooks[0].HookName != "onRender" || f.Hooks[0].FormID != "" {
		t.Fatalf("unexpected hook[0]: %+v", f.Hooks[0])
	}
	if f.Hooks[1].HookName != "onClick" || f.Hooks[1].FormID != "login_form" {
		t.Fatalf("unexpected hook[1]: %+v", f.Hooks[1])
	}
	if len(f.Hooks[1].Statements) != 5 {
		t.Fatalf("expected 5 statements in onClick, got %d", len(f.Hooks[1].Statements))
	}

	// Verify auth chain steps: authenticate -> onFail -> logAudit -> forwardToElement -> forwardAs
	authChain, ok := f.Hooks[1].Statements[2].Chain()
	if !ok {
		t.Fatalf("expected auth statement to be a ChainExpr")
	}
	wantAuthSteps := []string{"authenticate", "onFail", "logAudit", "forwardToElement", "forwardAs"}
	if len(authChain.Steps) != len(wantAuthSteps) {
		t.Fatalf("expected %d auth steps, got %d", len(wantAuthSteps), len(authChain.Steps))
	}
	for i, want := range wantAuthSteps {
		if authChain.Steps[i].StepName() != want {
			t.Fatalf("auth step %d: expected %q, got %q", i, want, authChain.Steps[i].StepName())
		}
	}
}

func TestParsePaperConstructsArithmeticMatchAndOrDefault(t *testing.T) {
	src := `import element
import enbase as en
import middleware as md

element.get("final_price").onRender(() {
     md.getUserSession().forwardAs(userSession);
     en.decrypt(userSession).discounts.rate.where(email).is(userEmail).forwardAs(discount)
          .orDefault(0.0)
          .logAudit("Discount lookup missed; defaulted to 0.0");
     rawVolume.match(
          when.lessThan(100000).forwardAs(baseRate),
          when.between(100000, 500000).forwardAs(tier1Rate),
          when.greaterThan(500000).forwardAs(tier2Rate)
     ).forwardAs(appliedRate);
     loanVolume.mult(unitPrice).mult(1 - discount).render();
});
`
	f, err := Parse("final_price.dol", src)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if len(f.Hooks) != 1 || len(f.Hooks[0].Statements) != 4 {
		t.Fatalf("unexpected AST shape: hooks=%d stmts=%d", len(f.Hooks), len(f.Hooks[0].Statements))
	}
}

func TestParseApproveLoanDualHooksAndForwardToElement(t *testing.T) {
	src := `import enbase as en
import element
import middleware as md

// Display pipeline: runs only on page load / reload to derive button display.
element.get("approve_loan").onRender(() {
     md.getUserSession().forwardAs(userSession);
     en.decrypt(userSession).loans.status.where(createdAt).is(time.now).forwardAs(loanStatus);
     loanStatus.trim().render();
});

// Execution pipeline: runs on click (no .render()); forwards result to a target field if needed.
element.get("approve_loan").onClick(() {
     md.getUserSession().forwardAs(userSession);
     en.decrypt(userSession).loans.where(createdAt).is(time.now).approve().forwardAs(updatedAmount);
     updatedAmount.trim().forwardToElement("loans_amount");
});
`
	f, err := Parse("approve_loan.dol", src)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if len(f.Hooks) != 2 {
		t.Fatalf("expected 2 hooks, got %d", len(f.Hooks))
	}
	clickChain, ok := f.Hooks[1].Statements[2].Chain()
	if !ok {
		t.Fatalf("expected ChainExpr on forwardToElement statement")
	}
	lastCall, ok := clickChain.LastCall()
	if !ok || lastCall.Name != "forwardToElement" || len(lastCall.Args) != 1 {
		t.Fatalf("expected terminal .forwardToElement(\"loans_amount\"), got %+v", lastCall)
	}
	argStr, ok := lastCall.Args[0].(*StringLit)
	if !ok || argStr.Value != "loans_amount" {
		t.Fatalf("expected StringLit \"loans_amount\", got %+v", lastCall.Args[0])
	}
}

func TestParserRejectsInvalidAndProhibitedSyntax(t *testing.T) {
	cases := []struct {
		name    string
		src     string
		wantErr string
	}{
		{
			name: "missing semicolon on onRender",
			src: `import element
element.get("loan_amount").onRender(() {
     "100".render();
})`,
			wantErr: "terminating onRender",
		},
		{
			name: "missing semicolon on render statement",
			src: `import element
element.get("loan_amount").onRender(() {
     "100".render()
});`,
			wantErr: "terminating pipeline statement",
		},
		{
			name: "unsupported onSubmit hook",
			src: `import element
element.get("email_input").onSubmit(() {
     "bad".render();
});`,
			wantErr: `unsupported hook "onSubmit"`,
		},
		{
			name: "prohibited function declaration",
			src: `import element
func helper() {}`,
			wantErr: `prohibited keyword "func"`,
		},
		{
			name: "prohibited if statement inside hook",
			src: `import element
element.get("x").onRender(() {
     if x;
});`,
			wantErr: `prohibited keyword "if"`,
		},
		{
			name: "prohibited scientific float literal",
			src: `import element
element.get("x").onRender(() {
     amount.mult(1.5e5).render();
});`,
			wantErr: "scientific float notation is prohibited",
		},
		{
			name: "unterminated string",
			src: `import element
element.get("x).onRender(() {});`,
			wantErr: "unterminated string literal",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse(tc.name+".dol", tc.src)
			if err == nil {
				t.Fatalf("expected syntax error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got: %v", tc.wantErr, err)
			}
		})
	}
}
