package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCreateAppScaffoldsExpectedTree(t *testing.T) {
	base := t.TempDir()

	root, err := CreateApp(base, "my_app")
	if err != nil {
		t.Fatalf("CreateApp returned unexpected error: %v", err)
	}

	expectedDirs := []string{
		filepath.Join(root, "cmd"),
		filepath.Join(root, "enbase"),
		filepath.Join(root, "app", "home_page"),
		filepath.Join(root, "app", "loans_page", "[userID]"),
	}
	for _, dir := range expectedDirs {
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatalf("expected directory %q to exist: %v", dir, err)
		}
		if !info.IsDir() {
			t.Fatalf("expected %q to be a directory", dir)
		}
	}

	expectedFiles := []string{
		filepath.Join(root, ".env.example"),
		filepath.Join(root, ".gitignore"),
		filepath.Join(root, "enbase", "enbase.yaml"),
		filepath.Join(root, "app", "home_page", "user_name.dol"),
		filepath.Join(root, "app", "home_page", "user_address.dol"),
		filepath.Join(root, "app", "home_page", "index.html"),
		filepath.Join(root, "app", "loans_page", "[userID]", "loan_amount.dol"),
		filepath.Join(root, "app", "loans_page", "[userID]", "loan_rate.dol"),
		filepath.Join(root, "app", "loans_page", "[userID]", "index.html"),
	}
	for _, file := range expectedFiles {
		if _, err := os.Stat(file); err != nil {
			t.Fatalf("expected file %q to exist: %v", file, err)
		}
	}

	loanAmountBytes, err := os.ReadFile(filepath.Join(root, "app", "loans_page", "[userID]", "loan_amount.dol"))
	if err != nil {
		t.Fatalf("failed reading loan_amount.dol: %v", err)
	}
	loanAmount := string(loanAmountBytes)
	if !strings.Contains(loanAmount, `element.get("loan_amount").onRender(() {`) {
		t.Fatalf("loan_amount.dol missing expected onRender hook:\n%s", loanAmount)
	}
	if !strings.Contains(loanAmount, "loansAmountData.trim().render();") {
		t.Fatalf("loan_amount.dol missing semicolon on render():\n%s", loanAmount)
	}
	if !strings.Contains(loanAmount, "});") {
		t.Fatalf("loan_amount.dol missing closing semicolon on onRender:\n%s", loanAmount)
	}

	loansHTMLBytes, err := os.ReadFile(filepath.Join(root, "app", "loans_page", "[userID]", "index.html"))
	if err != nil {
		t.Fatalf("failed reading loans index.html: %v", err)
	}
	if !strings.Contains(string(loansHTMLBytes), `id="loan_amount"`) {
		t.Fatalf("loans index.html missing id=\"loan_amount\"")
	}

	enbaseBytes, err := os.ReadFile(filepath.Join(root, "enbase", "enbase.yaml"))
	if err != nil {
		t.Fatalf("failed reading enbase.yaml: %v", err)
	}
	enbaseYAML := string(enbaseBytes)
	for _, want := range []string{
		"mode: local",
		"master_key_env: ENBASE_MASTER_KEY",
		"database: my_app_enbase",
		"password_env: ENBASE_PASSWORD",
		"api_key_env: ENBASE_API_KEY",
		"namespace:",
	} {
		if !strings.Contains(enbaseYAML, want) {
			t.Fatalf("enbase.yaml missing %q:\n%s", want, enbaseYAML)
		}
	}
}

func TestCreateAppRejectsInvalidNames(t *testing.T) {
	base := t.TempDir()
	invalidNames := []string{"", "../escape", "my app", "123app", "nested/app", "."}

	for _, name := range invalidNames {
		if _, err := CreateApp(base, name); err == nil {
			t.Errorf("expected error for invalid app name %q, got nil", name)
		}
	}
}

func TestCreateAppRejectsExistingDirectory(t *testing.T) {
	base := t.TempDir()

	if _, err := CreateApp(base, "my_app"); err != nil {
		t.Fatalf("first CreateApp failed: %v", err)
	}
	if _, err := CreateApp(base, "my_app"); err == nil {
		t.Fatalf("expected error when creating into existing directory, got nil")
	}
}

func TestRunCLI(t *testing.T) {
	origDir, err := os.Getwd()
	if err != nil {
		t.Fatalf("os.Getwd failed: %v", err)
	}
	tmp := t.TempDir()
	if err := os.Chdir(tmp); err != nil {
		t.Fatalf("os.Chdir failed: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(origDir) })

	var stdout, stderr bytes.Buffer
	code := Run([]string{"create", "demo_app"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("expected exit code 0, got %d (stderr: %s)", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Created DOL-Fin application") {
		t.Fatalf("unexpected stdout: %s", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := Run([]string{"unknown"}, &stdout, &stderr); code == 0 {
		t.Fatalf("expected non-zero exit code for unknown command")
	}
}
