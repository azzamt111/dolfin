package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var validAppName = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]*$`)

type templateFile struct {
	relPath string
	content string
}

// CreateApp scaffolds a new DOL-Fin application directory under baseDir.
func CreateApp(baseDir, appName string) (string, error) {
	if !validAppName.MatchString(appName) {
		return "", fmt.Errorf("invalid app name %q: must start with a letter and contain only letters, digits, '_' or '-'", appName)
	}

	root := filepath.Join(baseDir, appName)
	if _, err := os.Stat(root); err == nil {
		return "", fmt.Errorf("directory %q already exists", root)
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("cannot inspect %q: %w", root, err)
	}

	dirs := []string{
		filepath.Join(root, "cmd"),
		filepath.Join(root, "enbase"),
		filepath.Join(root, "app", "login_page"),
		filepath.Join(root, "app", "home_page"),
		filepath.Join(root, "app", "loans_page", "[userID]"),
	}
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", fmt.Errorf("failed to create directory %q: %w", dir, err)
		}
	}

	for _, file := range starterTemplates(appName) {
		fullPath := filepath.Join(root, file.relPath)
		if err := os.WriteFile(fullPath, []byte(file.content), 0o644); err != nil {
			return "", fmt.Errorf("failed to write %q: %w", fullPath, err)
		}
	}

	return root, nil
}

func starterTemplates(appName string) []templateFile {
	return []templateFile{
		{
			relPath: ".env.example",
			content: `# Copy to .env (gitignored) and fill in your local secrets.
ENBASE_PASSWORD=change_me_local_password
ENBASE_MASTER_KEY=change_me_local_master_key
DOLFIN_SESSION_SECRET=change_me_local_session_secret
ENBASE_API_KEY=
ENBASE_USER=
`,
		},
		{
			relPath: ".gitignore",
			content: `.env
cmd/build/
enbase/data.enbase
`,
		},
		{
			relPath: filepath.Join("enbase", "enbase.yaml"),
			content: strings.ReplaceAll(`# enbase/enbase.yaml - DOL-Fin Encrypted Database configuration
enbase:
  # Target mode: "local" | "online" | "namespace"
  mode: local
  master_key_env: ENBASE_MASTER_KEY

  local:
    # Storage driver: "postgres" (Stage B PostgreSQL) | "file" (Stage A embedded file)
    driver: file
    host: 127.0.0.1
    port: 5432
    database: {{APP_NAME}}_enbase
    user: dolfin_dev
    password_env: ENBASE_PASSWORD
    sslmode: disable

  online:
    endpoint: ""          # e.g. https://enbase.example.com
    project_id: ""
    api_key_env: ENBASE_API_KEY

  namespace:
    name: ""              # e.g. finance-prod
    service: ""           # e.g. enbase-primary
    port: 5432
    user_env: ENBASE_USER
    password_env: ENBASE_PASSWORD
    password_file: ""     # optional mounted secret file (e.g. /run/secrets/enbase_password)
`, "{{APP_NAME}}", appName),
		},
		{
			relPath: filepath.Join("enbase", "schema.yaml"),
			content: `# enbase/schema.yaml - Typed encrypted schema for DOL-Fin
tables:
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
		},
		{
			relPath: filepath.Join("app", "login_page", "email_input.dol"),
			content: `import element

// Optional: controls display/placeholder on page load / reload only (no onSubmit).
element.get("email_input").onRender(() {
     "Enter your email".render();
});
`,
		},
		{
			relPath: filepath.Join("app", "login_page", "login_button.dol"),
			content: `import element
import enbase as en
import middleware as md

// Optional: controls button display on page load / reload only.
element.get("login_button").onRender(() {
     "Sign In".render();
});

// Execution pipeline: .form("login_form") binds all fields flagged with form="login_form".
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
`,
		},
		{
			relPath: filepath.Join("app", "login_page", "index.html"),
			content: strings.ReplaceAll(`<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="UTF-8" />
  <title>Login - {{APP_NAME}}</title>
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
  </main>
</body>
</html>
`, "{{APP_NAME}}", appName),
		},
		{
			relPath: filepath.Join("app", "home_page", "user_name.dol"),
			content: `import enbase as en
import element
import middleware as md

// Renders the authenticated user's display name into #user_name.
element.get("user_name").onRender(() {
     md.getUserSession().forwardAs(userSession);
     en.decrypt(userSession).users.name.forwardAs(userNameData);
     userNameData.trim().render();
});
`,
		},
		{
			relPath: filepath.Join("app", "home_page", "user_address.dol"),
			content: `import enbase as en
import element
import middleware as md

// Renders the authenticated user's address into #user_address.
element.get("user_address").onRender(() {
     md.getUserSession().forwardAs(userSession);
     en.decrypt(userSession).users.address.forwardAs(userAddressData);
     userAddressData.trim().render();
});
`,
		},
		{
			relPath: filepath.Join("app", "home_page", "index.html"),
			content: strings.ReplaceAll(`<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="UTF-8" />
  <title>Home - {{APP_NAME}}</title>
</head>
<body>
  <main>
    <h1>Welcome, <span id="user_name"></span></h1>
    <p>Address: <span id="user_address"></span></p>
    <p><a href="/loans_page/demo_user">View My Loans</a></p>
  </main>
</body>
</html>
`, "{{APP_NAME}}", appName),
		},
		{
			relPath: filepath.Join("app", "loans_page", "[userID]", "loan_amount.dol"),
			content: `import enbase as en
import element
import middleware as md

// This is the field [loan_amount] that renders the data live from backend.
element.get("loan_amount").onRender(() {
     md.getUserSession().forwardAs(userSession);
     en.decrypt(userSession).loans.amount.where(createdAt).is(time.now).forwardAs(loansAmountData);
     loansAmountData.trim().render();
});
`,
		},
		{
			relPath: filepath.Join("app", "loans_page", "[userID]", "loan_rate.dol"),
			content: `import enbase as en
import element
import middleware as md

// Renders the active loan interest rate into #loan_rate.
element.get("loan_rate").onRender(() {
     md.getUserSession().forwardAs(userSession);
     en.decrypt(userSession).loans.rate.where(createdAt).is(time.now).forwardAs(loanRateData);
     loanRateData.trim().render();
});
`,
		},
		{
			relPath: filepath.Join("app", "loans_page", "[userID]", "index.html"),
			content: strings.ReplaceAll(`<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="UTF-8" />
  <title>Loans - {{APP_NAME}}</title>
</head>
<body>
  <main>
    <h1>Loan Summary</h1>
    <p>Loan Amount: <span id="loan_amount"></span></p>
    <p>Loan Rate: <span id="loan_rate"></span></p>
    <p><a href="/home_page">Back to Home</a></p>
  </main>
</body>
</html>
`, "{{APP_NAME}}", appName),
		},
	}
}
