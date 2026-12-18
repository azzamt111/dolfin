package middleware

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dolfin/internal/enbase"
)

func setupMiddlewareProject(t *testing.T) (string, *enbase.Engine, *Manager) {
	t.Helper()
	dir := t.TempDir()

	enbaseDir := filepath.Join(dir, "enbase")
	if err := os.MkdirAll(enbaseDir, 0o755); err != nil {
		t.Fatalf("mkdir enbase: %v", err)
	}

	enbaseYAML := `enbase:
  mode: local
  master_key_env: ENBASE_MASTER_KEY

  local:
    driver: file
    host: 127.0.0.1
    port: 5432
    database: auth_test_enbase
    user: dolfin_dev
    password_env: ENBASE_PASSWORD
`
	if err := os.WriteFile(filepath.Join(enbaseDir, "enbase.yaml"), []byte(enbaseYAML), 0o644); err != nil {
		t.Fatalf("write enbase.yaml: %v", err)
	}

	schemaYAML := `tables:
  auth_users:
    columns:
      id:           { type: string, primary_key: true }
      tenantId:     { type: string, encrypted: false }
      email:        { type: string, encrypted: false }
      passwordHash: { type: string, encrypted: true }

  loans:
    columns:
      id:        { type: string,  primary_key: true }
      amount:    { type: decimal, encrypted: true }
      createdAt: { type: string,  encrypted: false }
`
	if err := os.WriteFile(filepath.Join(enbaseDir, "schema.yaml"), []byte(schemaYAML), 0o644); err != nil {
		t.Fatalf("write schema.yaml: %v", err)
	}

	dotEnv := "ENBASE_PASSWORD=dev-pass\nENBASE_MASTER_KEY=dev-master-key\nDOLFIN_SESSION_SECRET=dev-session-secret-01\n"
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(dotEnv), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}

	t.Setenv("ENBASE_PASSWORD", "")
	t.Setenv("ENBASE_MASTER_KEY", "")
	t.Setenv("DOLFIN_SESSION_SECRET", "")

	eng, err := enbase.Open(dir)
	if err != nil {
		t.Fatalf("enbase.Open failed: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close() })

	if err := eng.InitStorage(); err != nil {
		t.Fatalf("InitStorage failed: %v", err)
	}

	mgr, err := OpenFromProject(dir, DefaultConfig())
	if err != nil {
		t.Fatalf("OpenFromProject failed: %v", err)
	}
	return dir, eng, mgr
}

func TestSessionIssueCookieBearerAndTamperExpiry(t *testing.T) {
	mgr, err := NewManager("signing-secret-xyz", DefaultConfig())
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}

	fixedNow := time.Date(2026, 12, 19, 8, 0, 0, 0, time.UTC)
	mgr.now = func() time.Time { return fixedNow }

	sess, err := mgr.IssueSession("alice", "bank_a")
	if err != nil {
		t.Fatalf("IssueSession failed: %v", err)
	}

	// SetSession writes an HttpOnly cookie.
	rec := httptest.NewRecorder()
	if err := mgr.SetSession(rec, sess); err != nil {
		t.Fatalf("SetSession failed: %v", err)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != DefaultCookieName || !cookies[0].HttpOnly {
		t.Fatalf("expected 1 HttpOnly %s cookie, got %+v", DefaultCookieName, cookies)
	}

	// Cookie extraction round-trip.
	reqCookie := httptest.NewRequest(http.MethodGet, "/home_page", nil)
	reqCookie.AddCookie(cookies[0])
	got, err := mgr.GetUserSession(reqCookie)
	if err != nil {
		t.Fatalf("GetUserSession (cookie) failed: %v", err)
	}
	if got.UserID != "alice" || got.TenantID != "bank_a" {
		t.Fatalf("unexpected session: %+v", got)
	}

	// Bearer header extraction round-trip.
	reqBearer := httptest.NewRequest(http.MethodGet, "/home_page", nil)
	reqBearer.Header.Set("Authorization", "Bearer "+sess.Token)
	gotBearer, err := mgr.GetUserSession(reqBearer)
	if err != nil || gotBearer.UserID != "alice" {
		t.Fatalf("GetUserSession (bearer) failed: %+v err=%v", gotBearer, err)
	}

	// Missing token -> ErrMissingSession.
	reqEmpty := httptest.NewRequest(http.MethodGet, "/home_page", nil)
	if _, err := mgr.GetUserSession(reqEmpty); !errors.Is(err, ErrMissingSession) {
		t.Fatalf("expected ErrMissingSession, got %v", err)
	}

	// Tampered token -> ErrInvalidSession.
	reqTampered := httptest.NewRequest(http.MethodGet, "/home_page", nil)
	reqTampered.Header.Set("Authorization", "Bearer "+sess.Token+"tamper")
	if _, err := mgr.GetUserSession(reqTampered); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("expected ErrInvalidSession for tampered token, got %v", err)
	}

	// Expired token -> ErrExpiredSession.
	mgr.now = func() time.Time { return fixedNow.Add(25 * time.Hour) }
	if _, err := mgr.GetUserSession(reqCookie); !errors.Is(err, ErrExpiredSession) {
		t.Fatalf("expected ErrExpiredSession after TTL, got %v", err)
	}
}

func TestAuthenticateAndEnbaseDecryptHandoff(t *testing.T) {
	dir, eng, mgr := setupMiddlewareProject(t)

	rawPass := "UltraSecret!2026"
	if err := RegisterUser(eng, "bank_1", "user_7", "Alice@Bank.Example", rawPass); err != nil {
		t.Fatalf("RegisterUser failed: %v", err)
	}

	// Seed an encrypted loan owned by (bank_1, user_7).
	aliceScope := enbase.Session{UserID: "user_7", TenantID: "bank_1", Token: "seed"}
	seedView, err := eng.Decrypt(aliceScope)
	if err != nil {
		t.Fatalf("seed Decrypt failed: %v", err)
	}
	if err := seedView.Insert("loans", map[string]string{
		"id":        "ln-77",
		"amount":    "125000.50",
		"createdAt": "2026-12-19",
	}); err != nil {
		t.Fatalf("seed loan insert failed: %v", err)
	}

	// Verify raw password never appears on disk in data.enbase.
	diskBytes, err := os.ReadFile(filepath.Join(dir, "enbase", "data.enbase"))
	if err != nil {
		t.Fatalf("read data.enbase: %v", err)
	}
	if strings.Contains(string(diskBytes), rawPass) {
		t.Fatalf("raw password leaked into enbase/data.enbase")
	}

	// Simulate login_button.dol: md.authenticate(en, email, rawPass) -> md.setSession(userSession).
	userSession, failAction, err := mgr.AuthenticateOrFail(
		eng,
		"  alice@bank.example  ",
		rawPass,
		"Invalid email or password",
		"Failed login attempt",
		"login_error",
	)
	if err != nil || failAction != nil {
		t.Fatalf("expected successful auth, got failAction=%+v err=%v", failAction, err)
	}

	rec := httptest.NewRecorder()
	if err := mgr.SetSession(rec, userSession); err != nil {
		t.Fatalf("SetSession failed: %v", err)
	}

	// Simulate subsequent request to loans_page: md.getUserSession() -> en.decrypt(userSession).
	req := httptest.NewRequest(http.MethodGet, "/loans_page/user_7", nil)
	req.AddCookie(rec.Result().Cookies()[0])

	verifiedSession, err := mgr.GetUserSession(req)
	if err != nil {
		t.Fatalf("GetUserSession failed: %v", err)
	}
	view, err := eng.Decrypt(verifiedSession)
	if err != nil {
		t.Fatalf("enbase.Decrypt with middleware session failed: %v", err)
	}
	amount, err := view.Table("loans").Column("amount").Where("createdAt", "2026-12-19").Scalar()
	if err != nil {
		t.Fatalf("loan query failed: %v", err)
	}
	if amount != "125000.50" {
		t.Fatalf("expected exact decimal 125000.50, got %q", amount)
	}
}

func TestAuthenticateOrFailLogsAuditWithoutLeakingPassword(t *testing.T) {
	_, eng, mgr := setupMiddlewareProject(t)

	if err := RegisterUser(eng, "bank_1", "user_7", "alice@bank.example", "RightPass123"); err != nil {
		t.Fatalf("RegisterUser failed: %v", err)
	}

	wrongPass := "WrongSecretGuess999"
	_, failAction, err := mgr.AuthenticateOrFail(
		eng,
		"alice@bank.example",
		wrongPass,
		"Invalid email or password",
		"Failed login attempt",
		"login_error",
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if failAction == nil || failAction.ElementID != "login_error" || failAction.Message != "Invalid email or password" {
		t.Fatalf("unexpected failAction: %+v", failAction)
	}

	foundAudit := false
	for _, ev := range eng.AuditLog() {
		if strings.Contains(ev.Message, wrongPass) || strings.Contains(ev.FallbackValue, wrongPass) {
			t.Fatalf("audit log leaked raw password: %+v", ev)
		}
		if ev.Action == "AUTH_FAILED" && ev.Column == "login_error" && ev.Message == "Failed login attempt" {
			foundAudit = true
		}
	}
	if !foundAudit {
		t.Fatalf("expected AUTH_FAILED audit entry, got %+v", eng.AuditLog())
	}
}

func TestRedirectStandardAndAjax(t *testing.T) {
	mgr, err := NewManager("secret-redirect", DefaultConfig())
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}

	// Standard browser redirect.
	rec1 := httptest.NewRecorder()
	req1 := httptest.NewRequest(http.MethodPost, "/login_page", nil)
	mgr.Redirect(rec1, req1, "/home_page")
	if rec1.Code != http.StatusSeeOther || rec1.Header().Get("Location") != "/home_page" {
		t.Fatalf("expected 303 -> /home_page, got %d %q", rec1.Code, rec1.Header().Get("Location"))
	}

	// AJAX onClick redirect.
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPost, "/_dolfin/click/login_button", nil)
	req2.Header.Set("X-Dolfin-Action", "1")
	mgr.Redirect(rec2, req2, "/home_page")
	if rec2.Code != http.StatusOK || rec2.Header().Get("X-Dolfin-Redirect") != "/home_page" || !strings.Contains(rec2.Body.String(), `"/home_page"`) {
		t.Fatalf("unexpected AJAX redirect response: code=%d header=%q body=%q", rec2.Code, rec2.Header().Get("X-Dolfin-Redirect"), rec2.Body.String())
	}
}
