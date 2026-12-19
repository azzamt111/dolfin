package builder

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dolfin/internal/dol"
	"dolfin/internal/element"
	"dolfin/internal/enbase"
	"dolfin/internal/middleware"
)

func TestGenerateDockerArtifactsModeAware(t *testing.T) {
	df := GenerateDockerfile("abc123")
	if !strings.Contains(df, "COPY backend/app_abc123_linux") || !strings.Contains(df, "COPY frontend/app_abc123.html") {
		t.Fatalf("Dockerfile missing expected paired artifacts:\n%s", df)
	}
	if strings.Contains(df, ".env") {
		t.Fatalf("Dockerfile must never bake .env secrets into the image:\n%s", df)
	}

	composePG := GenerateDockerCompose("my_app", "abc123", &enbase.Config{
		Mode: enbase.ModeLocal,
		Local: enbase.LocalConfig{
			Driver:      "postgres",
			User:        "dolfin_dev",
			Database:    "my_app_enbase",
			PasswordEnv: "ENBASE_PASSWORD",
		},
	})
	for _, want := range []string{"image: postgres:17-alpine", "ENBASE_HOST=enbase", "POSTGRES_PASSWORD: ${ENBASE_PASSWORD}", "enbase_data:"} {
		if !strings.Contains(composePG, want) {
			t.Fatalf("local+postgres docker-compose missing %q:\n%s", want, composePG)
		}
	}

	composeOnline := GenerateDockerCompose("my_app", "abc123", &enbase.Config{Mode: enbase.ModeOnline})
	if strings.Contains(composeOnline, "postgres:17-alpine") {
		t.Fatalf("online mode docker-compose should not provision local postgres:\n%s", composeOnline)
	}
}

func setupBuildableApp(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "my_app")

	files := map[string]string{
		".env": "ENBASE_PASSWORD=test-pass\nENBASE_MASTER_KEY=test-master-key\nDOLFIN_SESSION_SECRET=test-session-secret\n",
		"enbase/enbase.yaml": `enbase:
  mode: local
  master_key_env: ENBASE_MASTER_KEY

  local:
    driver: file
    host: 127.0.0.1
    port: 5432
    database: my_app_enbase
    user: dolfin_dev
    password_env: ENBASE_PASSWORD
`,
		"enbase/schema.yaml": `tables:
  auth_users:
    columns:
      id:           { type: string,  primary_key: true }
      tenantId:     { type: string,  encrypted: false }
      email:        { type: string,  encrypted: false }
      passwordHash: { type: string,  encrypted: true }

  users:
    columns:
      id:        { type: string,  primary_key: true }
      name:      { type: string,  encrypted: true }
      address:   { type: string,  encrypted: true }

  loans:
    columns:
      id:        { type: string,  primary_key: true }
      userId:    { type: string,  encrypted: false }
      amount:    { type: decimal, encrypted: true }
      rate:      { type: decimal, encrypted: true }
      status:    { type: string,  encrypted: true }
      createdAt: { type: string,  encrypted: false }
`,
		"app/login_page/index.html": `<!DOCTYPE html>
<html><body>
  <form id="login_form">
    <input id="email_input" type="email" form="login_form" placeholder="Email" />
    <input id="password_input" type="password" form="login_form" placeholder="Password" />
    <p id="login_error"></p>
    <button id="login_button" type="button" form="login_form">Sign In</button>
  </form>
</body></html>`,
		"app/login_page/email_input.dol": `import element
element.get("email_input").onRender(() {
     "Enter your email".render();
});`,
		"app/login_page/login_button.dol": `import element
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
});`,
		"app/home_page/index.html": `<!DOCTYPE html>
<html><body>
  <h1>Welcome, <span id="user_name"></span></h1>
  <p>Address: <span id="user_address"></span></p>
</body></html>`,
		"app/home_page/user_name.dol": `import enbase as en
import element
import middleware as md
element.get("user_name").onRender(() {
     md.getUserSession().forwardAs(userSession);
     en.decrypt(userSession).users.name.forwardAs(userNameData);
     userNameData.trim().render();
});`,
		"app/home_page/user_address.dol": `import enbase as en
import element
import middleware as md
element.get("user_address").onRender(() {
     md.getUserSession().forwardAs(userSession);
     en.decrypt(userSession).users.address.forwardAs(userAddressData);
     userAddressData.trim().render();
});`,
		"app/loans_page/[userID]/index.html": `<!DOCTYPE html>
<html><body>
  <p>Amount: <span id="loan_amount"></span></p>
  <p>Rate: <span id="loan_rate"></span></p>
</body></html>`,
		"app/loans_page/[userID]/loan_amount.dol": `import enbase as en
import element
import middleware as md
element.get("loan_amount").onRender(() {
     md.getUserSession().forwardAs(userSession);
     en.decrypt(userSession).loans.amount.where(createdAt).is(time.now).forwardAs(loansAmountData);
     loansAmountData.trim().render();
});`,
		"app/loans_page/[userID]/loan_rate.dol": `import enbase as en
import element
import middleware as md
element.get("loan_rate").onRender(() {
     md.getUserSession().forwardAs(userSession);
     en.decrypt(userSession).loans.rate.where(createdAt).is(time.now).forwardAs(loanRateData);
     loanRateData.trim().render();
});`,
	}

	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", full, err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", full, err)
		}
	}

	// Seed encrypted local enbase data (user + loan + login credentials).
	t.Setenv("ENBASE_PASSWORD", "")
	t.Setenv("ENBASE_MASTER_KEY", "")
	t.Setenv("DOLFIN_SESSION_SECRET", "")

	eng, err := enbase.Open(root)
	if err != nil {
		t.Fatalf("enbase.Open: %v", err)
	}
	defer eng.Close()
	if err := eng.InitStorage(); err != nil {
		t.Fatalf("InitStorage: %v", err)
	}
	if err := middleware.RegisterUser(eng, "default", "demo_user", "demo@dolfin.local", "demo1234"); err != nil {
		t.Fatalf("RegisterUser: %v", err)
	}
	view, err := eng.Decrypt(enbase.Session{UserID: "demo_user", TenantID: "default", Token: "seed"})
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}
	if err := view.Insert("users", map[string]string{
		"id":      "demo_user",
		"name":    "Demo User",
		"address": "123 Ledger Ave",
	}); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	today := time.Now().UTC().Format("2006-01-02")
	if err := view.Insert("loans", map[string]string{
		"id":        "loan_001",
		"userId":    "demo_user",
		"amount":    "250000.00",
		"rate":      "0.0450",
		"status":    "ACTIVE",
		"createdAt": today,
	}); err != nil {
		t.Fatalf("insert loan: %v", err)
	}

	return root
}

func TestBuildProjectEndToEndAndLiveCompiledBinary(t *testing.T) {
	root := setupBuildableApp(t)

	res, err := BuildProject(root, BuildOptions{BuildLinux: true})
	if err != nil {
		t.Fatalf("BuildProject failed: %v", err)
	}

	// 1. Verify all paired build artifacts exist.
	for _, p := range []string{res.HostBinary, res.LinuxBinary, res.FrontendHTML, res.Dockerfile, res.DockerCompose} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("expected artifact %q to exist: %v", p, err)
		}
	}

	// Verify Linux binary is a real ELF executable.
	elfHeader := make([]byte, 4)
	f, err := os.Open(res.LinuxBinary)
	if err != nil {
		t.Fatalf("open linux binary: %v", err)
	}
	_, _ = io.ReadFull(f, elfHeader)
	_ = f.Close()
	if string(elfHeader) != "\x7fELF" {
		t.Fatalf("expected ELF header on linux binary, got %x", elfHeader)
	}

	// Verify paired frontend HTML bundle parses cleanly into all 3 routes.
	rawBundle, err := os.ReadFile(res.FrontendHTML)
	if err != nil {
		t.Fatalf("read frontend bundle: %v", err)
	}
	bundlePages, err := element.ParsePageBundle(string(rawBundle))
	if err != nil || len(bundlePages) != 3 {
		t.Fatalf("expected 3 bundled pages, got %d (err=%v)", len(bundlePages), err)
	}

	// 2. Launch the compiled host binary on an ephemeral localhost port and test live HTTP flow!
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve free port: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	srvCmd := exec.Command(res.HostBinary)
	srvCmd.Dir = root
	srvCmd.Env = append(os.Environ(),
		"DOLFIN_ADDR="+addr,
		"DOLFIN_PROJECT_DIR="+root,
		"DOLFIN_FRONTEND_FILE="+res.FrontendHTML,
	)
	var srvLogs bytes.Buffer
	srvCmd.Stdout = &srvLogs
	srvCmd.Stderr = &srvLogs
	if err := srvCmd.Start(); err != nil {
		t.Fatalf("failed starting compiled app binary: %v", err)
	}
	t.Cleanup(func() {
		_ = srvCmd.Process.Kill()
		_ = srvCmd.Wait()
	})

	baseURL := "http://" + addr
	client := &http.Client{
		Timeout: 5 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	// Wait until server accepts connections.
	var loginResp *http.Response
	for i := 0; i < 40; i++ {
		resp, err := client.Get(baseURL + "/login_page")
		if err == nil {
			loginResp = resp
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if loginResp == nil {
		t.Fatalf("compiled server did not start on %s; logs:\n%s", addr, srvLogs.String())
	}
	loginHTMLBytes, _ := io.ReadAll(loginResp.Body)
	_ = loginResp.Body.Close()
	loginHTML := string(loginHTMLBytes)
	if loginResp.StatusCode != http.StatusOK || !strings.Contains(loginHTML, `placeholder="Enter your email"`) || !strings.Contains(loginHTML, `data-dol-audit="/_dolfin/audit/login_page/login_button"`) {
		t.Fatalf("unexpected /login_page response (status %d):\n%s", loginResp.StatusCode, loginHTML)
	}

	// Test failed login -> .onFail().logAudit().forwardToElement("login_error")
	badLoginReq, _ := http.NewRequest(http.MethodPost, baseURL+"/_dolfin/click/login_page/login_button",
		strings.NewReader(`{"fields":{"email_input":"demo@dolfin.local","password_input":"wrongpass"}}`))
	badLoginReq.Header.Set("Content-Type", "application/json")
	badLoginReq.Header.Set("X-Dolfin-Action", "1")
	badLoginResp, err := client.Do(badLoginReq)
	if err != nil {
		t.Fatalf("failed login request error: %v", err)
	}
	var badAct element.ActionResponse
	_ = json.NewDecoder(badLoginResp.Body).Decode(&badAct)
	_ = badLoginResp.Body.Close()
	if badAct.Updates["login_error"] != "Invalid email or password" {
		t.Fatalf("expected login_error update, got %+v", badAct)
	}

	// Test successful login -> sets HttpOnly dolfin_session cookie + redirect to /home_page
	okLoginReq, _ := http.NewRequest(http.MethodPost, baseURL+"/_dolfin/click/login_page/login_button",
		strings.NewReader(`{"fields":{"email_input":"demo@dolfin.local","password_input":"demo1234"}}`))
	okLoginReq.Header.Set("Content-Type", "application/json")
	okLoginReq.Header.Set("X-Dolfin-Action", "1")
	okLoginResp, err := client.Do(okLoginReq)
	if err != nil {
		t.Fatalf("ok login request error: %v", err)
	}
	var okAct element.ActionResponse
	_ = json.NewDecoder(okLoginResp.Body).Decode(&okAct)
	cookies := okLoginResp.Cookies()
	_ = okLoginResp.Body.Close()
	if okAct.Redirect != "/home_page" || len(cookies) == 0 {
		t.Fatalf("expected redirect=/home_page and session cookie, got act=%+v cookies=%+v", okAct, cookies)
	}

	// Test authenticated SSR on /home_page
	homeReq, _ := http.NewRequest(http.MethodGet, baseURL+"/home_page", nil)
	homeReq.AddCookie(cookies[0])
	homeResp, err := client.Do(homeReq)
	if err != nil {
		t.Fatalf("GET /home_page error: %v", err)
	}
	homeBodyBytes, _ := io.ReadAll(homeResp.Body)
	_ = homeResp.Body.Close()
	homeBody := string(homeBodyBytes)
	if homeResp.StatusCode != http.StatusOK || !strings.Contains(homeBody, ">Demo User</span>") || !strings.Contains(homeBody, ">123 Ledger Ave</span>") {
		t.Fatalf("unexpected /home_page SSR output (status %d):\n%s", homeResp.StatusCode, homeBody)
	}

	// Test authenticated SSR on dynamic route /loans_page/demo_user
	loanReq, _ := http.NewRequest(http.MethodGet, baseURL+"/loans_page/demo_user", nil)
	loanReq.AddCookie(cookies[0])
	loanResp, err := client.Do(loanReq)
	if err != nil {
		t.Fatalf("GET /loans_page/demo_user error: %v", err)
	}
	loanBodyBytes, _ := io.ReadAll(loanResp.Body)
	_ = loanResp.Body.Close()
	loanBody := string(loanBodyBytes)
	if loanResp.StatusCode != http.StatusOK || !strings.Contains(loanBody, ">250000.00</span>") || !strings.Contains(loanBody, ">0.0450</span>") {
		t.Fatalf("unexpected /loans_page/demo_user SSR output (status %d):\n%s", loanResp.StatusCode, loanBody)
	}

	// Test right-click [Audit] endpoint -> signed .dolf receipt with redacted session + live decimal value!
	auditResp, err := client.Get(baseURL + "/_dolfin/audit/loans_page__userID_/loan_amount")
	if err != nil {
		t.Fatalf("GET audit endpoint error: %v", err)
	}
	var receipt dol.FlowDoc
	_ = json.NewDecoder(auditResp.Body).Decode(&receipt)
	_ = auditResp.Body.Close()
	if auditResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on audit endpoint, got %d", auditResp.StatusCode)
	}
	if receipt.Format != dol.DOLFlowFormat || receipt.ElementID != "loan_amount" {
		t.Fatalf("unexpected receipt header: %+v", receipt)
	}
	if !receipt.VerifyReceipt("test-session-secret") {
		t.Fatalf("receipt HMAC-SHA256 signature failed verification: %+v", receipt)
	}
	if len(receipt.Hooks) == 0 || len(receipt.Hooks[0].Nodes) < 3 {
		t.Fatalf("unexpected receipt nodes: %+v", receipt.Hooks)
	}
	if receipt.Hooks[0].Nodes[0].Value != "[REDACTED]" {
		t.Fatalf("expected redacted userSession in live receipt, got %q", receipt.Hooks[0].Nodes[0].Value)
	}
	if receipt.Hooks[0].Nodes[1].Value != "250000.00" {
		t.Fatalf("expected live loan amount 250000.00 in receipt, got %q", receipt.Hooks[0].Nodes[1].Value)
	}
	_ = fmt.Sprint(srvLogs.String())
}
