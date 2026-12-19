package element

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

const sampleLoginHTML = `<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="UTF-8" />
  <title>Login</title>
</head>
<body>
  <main>
    <h1>Sign In</h1>
    <form id="login_form">
      <input id="email_input" type="email" form="login_form" placeholder="Email" />
      <input id="password_input" type="password" form="login_form" placeholder="Password" />
      <p id="login_error"></p>
      <button id="login_button" type="button" form="login_form">Sign In</button>
    </form>
    <input id="unrelated_search" type="text" placeholder="Search" />
    <span id="loan_amount"></span>
  </main>
</body>
</html>`

func TestParsePageIndexAndFormValidation(t *testing.T) {
	idx, err := ParsePageIndex(sampleLoginHTML)
	if err != nil {
		t.Fatalf("ParsePageIndex failed: %v", err)
	}

	if !idx.HasElement("email_input") || !idx.HasElement("login_button") || !idx.HasElement("loan_amount") {
		t.Fatalf("missing expected elements in PageIndex: %+v", idx.Elements)
	}

	if idx.Elements["email_input"].FormID != "login_form" {
		t.Fatalf("expected email_input FormID=login_form, got %q", idx.Elements["email_input"].FormID)
	}
	if idx.Elements["unrelated_search"].FormID != "" {
		t.Fatalf("expected unrelated_search FormID empty, got %q", idx.Elements["unrelated_search"].FormID)
	}

	// Valid hook checks.
	if err := idx.ValidateHook("loan_amount", "onRender", ""); err != nil {
		t.Fatalf("expected loan_amount onRender valid: %v", err)
	}
	if err := idx.ValidateHook("login_button", "onRender", ""); err != nil {
		t.Fatalf("expected login_button onRender valid: %v", err)
	}
	if err := idx.ValidateHook("login_button", "onClick", "login_form"); err != nil {
		t.Fatalf("expected login_button.form(login_form).onClick valid: %v", err)
	}
	if err := idx.ValidateFormField("login_form", "email_input"); err != nil {
		t.Fatalf("expected email_input valid in login_form: %v", err)
	}
	if err := idx.ValidateForwardTarget("login_error"); err != nil {
		t.Fatalf("expected login_error valid forward target: %v", err)
	}

	// Invalid hook checks.
	if err := idx.ValidateHook("loan_amount", "onClick", ""); err == nil {
		t.Fatalf("expected onClick on <span> to be rejected")
	}
	if err := idx.ValidateHook("login_button", "onRender", "login_form"); err == nil {
		t.Fatalf("expected .form() on onRender to be rejected")
	}
	if err := idx.ValidateFormField("login_form", "unrelated_search"); err == nil {
		t.Fatalf("expected unflagged input to fail ValidateFormField")
	}
	if err := idx.ValidateFormField("", "email_input"); err == nil {
		t.Fatalf("expected reading .value() without .form() to be rejected")
	}
	if err := idx.ValidateForwardTarget("non_existent_id"); err == nil {
		t.Fatalf("expected unknown forward target to be rejected")
	}

	// Duplicate IDs must be rejected at compile time.
	dupHTML := `<div><span id="dup"></span><p id="dup"></p></div>`
	if _, err := ParsePageIndex(dupHTML); err == nil {
		t.Fatalf("expected duplicate id error")
	}
}

func TestRenderHTMLInjectsEscapedValuesAndClientBridge(t *testing.T) {
	ctx := NewRenderContext()
	ctx.Render("loan_amount", "125000.50")
	ctx.Render("login_button", "Sign In Now")
	ctx.SetStyle("login_button", "background: #0a7; color: white")
	ctx.Render("email_input", `Enter "work" <email>`)
	ctx.Render("login_error", `<script>alert("xss")</script>`)

	bindings := []ClickBinding{
		{
			ButtonID: "login_button",
			FormID:   "login_form",
			Endpoint: "/_dolfin/click/login_page/login_button",
		},
	}

	out, err := RenderHTML(sampleLoginHTML, ctx, bindings)
	if err != nil {
		t.Fatalf("RenderHTML failed: %v", err)
	}

	for _, want := range []string{
		`<span id="loan_amount">125000.50</span>`,
		`style="background: #0a7; color: white">Sign In Now</button>`,
		`placeholder="Enter &#34;work&#34; &lt;email&gt;"`,
		`<p id="login_error">&lt;script&gt;alert(&#34;xss&#34;)&lt;/script&gt;</p>`,
		`<script data-dolfin-bridge>`,
		`"buttonId":"login_button"`,
		`"formId":"login_form"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("rendered HTML missing %q:\n%s", want, out)
		}
	}

	// Raw unescaped XSS payload must never appear.
	if strings.Contains(out, `<script>alert("xss")</script>`) {
		t.Fatalf("XSS payload was not escaped:\n%s", out)
	}
}

func TestRenderHTMLWithAuditAnnotationsAndContextMenuBridge(t *testing.T) {
	ctx := NewRenderContext()
	ctx.Render("loan_amount", "250000.00")

	out, err := RenderHTMLWithConfig(sampleLoginHTML, ctx, BridgeConfig{
		Clicks: []ClickBinding{
			{ButtonID: "login_button", FormID: "login_form", Endpoint: "/_dolfin/click/login_page/login_button"},
		},
		Audits: []AuditBinding{
			{ElementID: "loan_amount", Endpoint: "/_dolfin/audit/loans_page/loan_amount"},
			{ElementID: "login_button", Endpoint: "/_dolfin/audit/login_page/login_button"},
		},
	})
	if err != nil {
		t.Fatalf("RenderHTMLWithConfig failed: %v", err)
	}

	for _, want := range []string{
		`data-dol-audit="/_dolfin/audit/loans_page/loan_amount">250000.00</span>`,
		`data-dol-audit="/_dolfin/audit/login_page/login_button"`,
		`'[Audit]'`,
		`'Open Full Viewer'`,
		`/_dolfin/audit/view/`,
		`data-dolfin-audit-menu`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("rendered audit HTML missing %q:\n%s", want, out)
		}
	}
}

func TestActionContextValueAndForwardToElement(t *testing.T) {
	// 1. JSON click payload from client bridge.
	jsonBody := `{"fields":{"email_input":"alice@bank.example","password_input":"secret123","unrelated_search":"sneaky"}}`
	req := httptest.NewRequest(http.MethodPost, "/_dolfin/click/login_page/login_button", strings.NewReader(jsonBody))
	req.Header.Set("Content-Type", "application/json")

	act, err := NewActionContext(req, "login_form", []string{"email_input", "password_input"})
	if err != nil {
		t.Fatalf("NewActionContext (JSON) failed: %v", err)
	}

	email, err := act.Value("email_input")
	if err != nil || email != "alice@bank.example" {
		t.Fatalf("expected alice@bank.example, got %q (err=%v)", email, err)
	}
	if _, err := act.Value("unrelated_search"); err == nil {
		t.Fatalf("expected error when reading field outside allowed form fields")
	}

	act.ForwardToElement("loans_amount", "250000.00")
	act.ForwardToElement("login_error", "")

	rec := httptest.NewRecorder()
	if err := act.WriteResponse(rec); err != nil {
		t.Fatalf("WriteResponse failed: %v", err)
	}
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("unexpected status/header: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}

	var parsed ActionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &parsed); err != nil {
		t.Fatalf("unmarshal ActionResponse failed: %v", err)
	}
	if parsed.Updates["loans_amount"] != "250000.00" {
		t.Fatalf("expected loans_amount update 250000.00, got %+v", parsed.Updates)
	}

	// 2. Form-urlencoded fallback payload.
	formVals := url.Values{}
	formVals.Set("email_input", "bob@bank.example")
	reqForm := httptest.NewRequest(http.MethodPost, "/_dolfin/click/login_page/login_button", strings.NewReader(formVals.Encode()))
	reqForm.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	actForm, err := NewActionContext(reqForm, "login_form", []string{"email_input"})
	if err != nil {
		t.Fatalf("NewActionContext (form) failed: %v", err)
	}
	gotBob, err := actForm.Value("email_input")
	if err != nil || gotBob != "bob@bank.example" {
		t.Fatalf("expected bob@bank.example, got %q (err=%v)", gotBob, err)
	}
}
