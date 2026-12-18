package enbase

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setupTestProject(t *testing.T, masterKey, password string) string {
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
    host: 127.0.0.1
    port: 5432
    database: test_enbase
    user: dolfin_dev
    password_env: ENBASE_PASSWORD
`
	if err := os.WriteFile(filepath.Join(enbaseDir, "enbase.yaml"), []byte(enbaseYAML), 0o644); err != nil {
		t.Fatalf("write enbase.yaml: %v", err)
	}

	schemaYAML := `tables:
  users:
    columns:
      id:      { type: string,  primary_key: true }
      name:    { type: string,  encrypted: true }
      address: { type: string,  encrypted: true }

  loans:
    columns:
      id:        { type: string,  primary_key: true }
      amount:    { type: decimal, encrypted: true }
      rate:      { type: decimal, encrypted: true }
      status:    { type: string,  encrypted: true }
      createdAt: { type: string,  encrypted: false }
`
	if err := os.WriteFile(filepath.Join(enbaseDir, "schema.yaml"), []byte(schemaYAML), 0o644); err != nil {
		t.Fatalf("write schema.yaml: %v", err)
	}

	dotEnv := "ENBASE_PASSWORD=" + password + "\nENBASE_MASTER_KEY=" + masterKey + "\n"
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(dotEnv), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}

	// Ensure host process env does not shadow test .env values.
	t.Setenv("ENBASE_PASSWORD", "")
	t.Setenv("ENBASE_MASTER_KEY", "")

	return dir
}

func TestStageAEncryptedPersistenceAndSessionScope(t *testing.T) {
	dir := setupTestProject(t, "super-secret-master-key-01", "dev-pass-01")

	eng, err := Open(dir)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer eng.Close()

	if err := eng.InitStorage(); err != nil {
		t.Fatalf("InitStorage failed: %v", err)
	}

	alice := Session{UserID: "user-1", TenantID: "bank-a"}
	view, err := eng.Decrypt(alice)
	if err != nil {
		t.Fatalf("Decrypt failed: %v", err)
	}

	if err := view.Insert("loans", map[string]string{
		"id":        "loan-100",
		"amount":    "125000.50",
		"rate":      "0.0425",
		"status":    "ACTIVE",
		"createdAt": "2026-12-19",
	}); err != nil {
		t.Fatalf("Insert failed: %v", err)
	}

	// Verify sensitive values are NOT stored in plaintext on disk.
	diskBytes, err := os.ReadFile(filepath.Join(dir, "enbase", "data.enbase"))
	if err != nil {
		t.Fatalf("read data.enbase: %v", err)
	}
	diskText := string(diskBytes)
	if strings.Contains(diskText, "125000.50") || strings.Contains(diskText, "0.0425") || strings.Contains(diskText, "ACTIVE") {
		t.Fatalf("encrypted column plaintext leaked to data.enbase:\n%s", diskText)
	}
	if !strings.Contains(diskText, "enc:v1:") {
		t.Fatalf("expected AES-256-GCM enc:v1: ciphertext in data.enbase")
	}

	// Re-open engine from disk to verify persistence and decryption round-trip.
	eng2, err := Open(dir)
	if err != nil {
		t.Fatalf("re-Open failed: %v", err)
	}
	defer eng2.Close()

	view2, err := eng2.Decrypt(alice)
	if err != nil {
		t.Fatalf("Decrypt after reload failed: %v", err)
	}
	amount, err := view2.Table("loans").Column("amount").Where("createdAt", "2026-12-19").Scalar()
	if err != nil {
		t.Fatalf("Scalar query failed: %v", err)
	}
	if amount != "125000.50" {
		t.Fatalf("expected exact decimal 125000.50, got %q", amount)
	}

	// Another user session must not see Alice's rows.
	bob := Session{UserID: "user-2", TenantID: "bank-a"}
	bobView, err := eng2.Decrypt(bob)
	if err != nil {
		t.Fatalf("Bob Decrypt failed: %v", err)
	}
	if _, err := bobView.Table("loans").Column("amount").Where("createdAt", "2026-12-19").Scalar(); !errors.Is(err, ErrEmpty) {
		t.Fatalf("expected ErrEmpty for Bob's isolated scope, got %v", err)
	}
}

func TestWrongMasterKeyAndTamperingFailDecryption(t *testing.T) {
	dir := setupTestProject(t, "key-alpha", "dev-pass")
	eng, err := Open(dir)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}

	session := Session{UserID: "u1", TenantID: "t1"}
	view, err := eng.Decrypt(session)
	if err != nil {
		t.Fatalf("Decrypt failed: %v", err)
	}
	if err := view.Insert("loans", map[string]string{
		"id":        "loan-1",
		"amount":    "5000.00",
		"rate":      "0.05",
		"status":    "PENDING",
		"createdAt": "2026-12-19",
	}); err != nil {
		t.Fatalf("Insert failed: %v", err)
	}

	// Open with a different master key and verify decryption is rejected.
	t.Setenv("ENBASE_MASTER_KEY", "wrong-master-key")
	wrongEng, err := Open(dir)
	if err != nil {
		t.Fatalf("Open with wrong key failed: %v", err)
	}
	wrongView, err := wrongEng.Decrypt(session)
	if err != nil {
		t.Fatalf("Decrypt failed: %v", err)
	}
	if _, err := wrongView.Table("loans").Column("amount").Where("createdAt", "2026-12-19").Scalar(); err == nil {
		t.Fatalf("expected decryption failure with wrong master key, got nil")
	}

	// Verify GCM AAD rejects cross-column ciphertext swapping.
	c, err := NewCipher("key-alpha")
	if err != nil {
		t.Fatalf("NewCipher: %v", err)
	}
	ct, err := c.EncryptField("t1:u1", "loans", "amount", "5000.00")
	if err != nil {
		t.Fatalf("EncryptField: %v", err)
	}
	if _, err := c.DecryptField("t1:u1", "loans", "rate", ct); err == nil {
		t.Fatalf("expected AAD authentication failure when decrypting amount ciphertext as rate")
	}
}

func TestStrictDecimalCardinalityFallbackAuditAndUpdate(t *testing.T) {
	dir := setupTestProject(t, "master-key-123", "pass-123")
	eng, err := Open(dir)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	session := Session{UserID: "u9", TenantID: "t9"}
	view, err := eng.Decrypt(session)
	if err != nil {
		t.Fatalf("Decrypt failed: %v", err)
	}

	// Reject binary/scientific float notation for decimal columns.
	if err := view.Insert("loans", map[string]string{
		"id":        "bad-float",
		"amount":    "1.5e5",
		"createdAt": "2026-12-19",
	}); err == nil {
		t.Fatalf("expected exact decimal validation error for 1.5e5")
	}

	// Fallback-Audit on empty sentinel (bottom).
	fallbackVal, err := view.Table("loans").Column("amount").Where("createdAt", "2026-12-19").ScalarOrDefault(
		"0.00",
		"Loan lookup missed; defaulted to 0.00",
	)
	if err != nil {
		t.Fatalf("ScalarOrDefault failed: %v", err)
	}
	if fallbackVal != "0.00" {
		t.Fatalf("expected fallback 0.00, got %q", fallbackVal)
	}

	// Verify audit trail captured FALLBACK_AUDIT.
	foundFallbackAudit := false
	for _, ev := range eng.AuditLog() {
		if ev.Action == "FALLBACK_AUDIT" && ev.FallbackValue == "0.00" && ev.Column == "amount" {
			foundFallbackAudit = true
		}
	}
	if !foundFallbackAudit {
		t.Fatalf("expected FALLBACK_AUDIT event in audit log, got: %+v", eng.AuditLog())
	}

	// Insert two matching rows and verify deterministic cardinality violation.
	for _, id := range []string{"l1", "l2"} {
		if err := view.Insert("loans", map[string]string{
			"id":        id,
			"amount":    "1000.00",
			"status":    "PENDING",
			"createdAt": "2026-12-19",
		}); err != nil {
			t.Fatalf("Insert %s failed: %v", id, err)
		}
	}
	if _, err := view.Table("loans").Column("amount").Where("createdAt", "2026-12-19").Scalar(); !errors.Is(err, ErrCardinalityViolation) {
		t.Fatalf("expected ErrCardinalityViolation for 2 matching rows, got %v", err)
	}

	// Verify onClick-style Update modifies matching row and preserves encryption.
	updated, err := view.Table("loans").Where("id", "l1").Update(map[string]string{
		"status": "APPROVED",
		"amount": "1500.25",
	})
	if err != nil {
		t.Fatalf("Update failed: %v", err)
	}
	if updated != 1 {
		t.Fatalf("expected 1 updated row, got %d", updated)
	}

	gotStatus, err := view.Table("loans").Column("status").Where("id", "l1").Scalar()
	if err != nil {
		t.Fatalf("query updated status failed: %v", err)
	}
	if gotStatus != "APPROVED" {
		t.Fatalf("expected APPROVED, got %q", gotStatus)
	}
}
