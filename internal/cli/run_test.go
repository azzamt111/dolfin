package cli

import (
	"bytes"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEndToEndCLIBuildRunAndAuditInspection(t *testing.T) {
	origDir, err := os.Getwd()
	if err != nil {
		t.Fatalf("os.Getwd: %v", err)
	}
	base := t.TempDir()

	// 1. dolfin create demo_bank
	root, err := CreateApp(base, "demo_bank")
	if err != nil {
		t.Fatalf("CreateApp: %v", err)
	}
	dotEnv := "ENBASE_PASSWORD=dev-pass\nENBASE_MASTER_KEY=dev-master-key\nDOLFIN_SESSION_SECRET=dev-session-secret\n"
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte(dotEnv), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}
	t.Setenv("ENBASE_PASSWORD", "")
	t.Setenv("ENBASE_MASTER_KEY", "")
	t.Setenv("DOLFIN_SESSION_SECRET", "")

	if err := os.Chdir(root); err != nil {
		t.Fatalf("os.Chdir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(origDir) })

	// 2. dolfin enbase init
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"enbase", "init"}, &stdout, &stderr); code != 0 {
		t.Fatalf("dolfin enbase init failed (%d): %s", code, stderr.String())
	}

	// 3. dolfin check
	stdout.Reset()
	stderr.Reset()
	if code := Run([]string{"check"}, &stdout, &stderr); code != 0 {
		t.Fatalf("dolfin check failed (%d): %s", code, stderr.String())
	}

	// 4. dolfin build --no-linux
	stdout.Reset()
	stderr.Reset()
	if code := Run([]string{"build", "--no-linux"}, &stdout, &stderr); code != 0 {
		t.Fatalf("dolfin build failed (%d): %s", code, stderr.String())
	}

	artifacts, err := FindBuiltArtifacts(root)
	if err != nil {
		t.Fatalf("FindBuiltArtifacts failed: %v", err)
	}

	// 5. Launch built backend binary and exercise live login + SSR + `dolfin audit`!
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve port: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	cmd := exec.Command(artifacts.HostBinary)
	cmd.Dir = root
	cmd.Env = append(os.Environ(),
		"DOLFIN_ADDR="+addr,
		"DOLFIN_PROJECT_DIR="+root,
		"DOLFIN_FRONTEND_FILE="+artifacts.FrontendHTML,
	)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start compiled app: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})

	baseURL := "http://" + addr
	client := &http.Client{
		Timeout: 5 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	// Wait for server readiness.
	ready := false
	for i := 0; i < 40; i++ {
		if resp, err := client.Get(baseURL + "/login_page"); err == nil {
			_ = resp.Body.Close()
			ready = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !ready {
		t.Fatalf("compiled server did not become ready at %s", baseURL)
	}

	// Login via compiled login_button.dol onClick endpoint.
	loginReq, _ := http.NewRequest(http.MethodPost, baseURL+"/_dolfin/click/login_page/login_button",
		strings.NewReader(`{"fields":{"email_input":"demo@dolfin.local","password_input":"demo1234"}}`))
	loginReq.Header.Set("Content-Type", "application/json")
	loginReq.Header.Set("X-Dolfin-Action", "1")
	loginResp, err := client.Do(loginReq)
	if err != nil {
		t.Fatalf("login POST failed: %v", err)
	}
	cookies := loginResp.Cookies()
	_ = loginResp.Body.Close()
	if len(cookies) == 0 {
		t.Fatalf("expected session cookie from login")
	}

	// Trigger live onRender on /loans_page/demo_user.
	loanReq, _ := http.NewRequest(http.MethodGet, baseURL+"/loans_page/demo_user", nil)
	loanReq.AddCookie(cookies[0])
	loanResp, err := client.Do(loanReq)
	if err != nil {
		t.Fatalf("GET /loans_page/demo_user failed: %v", err)
	}
	_ = loanResp.Body.Close()
	if loanResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on /loans_page/demo_user, got %d", loanResp.StatusCode)
	}

	// 6. Run `dolfin audit --url <baseURL> loans_page__userID_/loan_amount`!
	stdout.Reset()
	stderr.Reset()
	if code := Run([]string{"audit", "--url", baseURL, "loans_page__userID_/loan_amount"}, &stdout, &stderr); code != 0 {
		t.Fatalf("dolfin audit failed (%d): %s", code, stderr.String())
	}

	auditReport := stdout.String()
	for _, want := range []string{
		"DOL-Flow Receipt (dolf-v1)",
		"Element:   #loan_amount",
		"Integrity: VALID (HMAC-SHA256 verified)",
		`=> "[REDACTED]"`,
		`[enbase:loans.amount]`,
		`=> "250000.00"`,
		"n1 --(userSession)--> n2",
		"n2 --(loansAmountData)--> n3",
		"Audit Trail A",
	} {
		if !strings.Contains(auditReport, want) {
			t.Fatalf("dolfin audit report missing %q:\n%s", want, auditReport)
		}
	}

	// 7. Verify live visual HTML viewer endpoint /_dolfin/audit/view/... AND `dolfin audit --html` export!
	viewResp, err := client.Get(baseURL + "/_dolfin/audit/view/loans_page__userID_/loan_amount")
	if err != nil {
		t.Fatalf("GET visual audit viewer failed: %v", err)
	}
	viewBody := new(bytes.Buffer)
	_, _ = viewBody.ReadFrom(viewResp.Body)
	_ = viewResp.Body.Close()
	if viewResp.StatusCode != http.StatusOK || !strings.Contains(viewBody.String(), "enbase: loans.amount") || !strings.Contains(viewBody.String(), "250000.00") {
		t.Fatalf("unexpected visual viewer response (%d)", viewResp.StatusCode)
	}

	htmlOutPath := filepath.Join(root, "loan_amount_audit.html")
	stdout.Reset()
	stderr.Reset()
	if code := Run([]string{"audit", "--url", baseURL, "--html", htmlOutPath, "loans_page__userID_/loan_amount"}, &stdout, &stderr); code != 0 {
		t.Fatalf("dolfin audit --html failed (%d): %s", code, stderr.String())
	}
	exportedHTML, err := os.ReadFile(htmlOutPath)
	if err != nil {
		t.Fatalf("read exported viewer HTML: %v", err)
	}
	if !strings.Contains(string(exportedHTML), "DOL-Flow (.dolf)") || !strings.Contains(string(exportedHTML), "n1 → n2 (userSession)") {
		t.Fatalf("exported visual HTML viewer missing expected flow content")
	}
}
