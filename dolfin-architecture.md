# DOL-Fin Architecture Specification

> **Status:** Draft — developed chapter-by-chapter.
> **Research Basis:** [paper.pdf](./paper.pdf) (*Data Oriented Language (DOL): A Strict, Forward-Only Dataflow Paradigm for Auditable Financial Computation*).

---

## Chapter 1: Application Model, Project Structure & Core Grammar

### 1.1 High-Level Concept

**DOL-Fin** (`dolfin`) is the compiler and web framework for **DOL (Data Oriented Language)**. It combines file-system routed server-side rendering (inspired by Next.js) with DOL's strict, forward-only, auditable dataflow model.

In a DOL-Fin application:
- Every **page/route** is represented by a directory under `app/`.
- Every page directory contains an **`index.html`** file defining the UI markup.
- Every **data-driven UI element** on that page (such as a displayed field, metric, or button action) is backed by its **own dedicated `.dol` file** in the same directory.
- Each `.dol` file declares a single, linear, immutable data pipeline from backend sources to that specific HTML element.
- At build time, `dolfin` validates all `.dol` cells, builds their static data-lineage DAGs, generates Go code internally, and compiles the entire application into a **single native binary** (no runtime interpretation of `.dol` files).

---

### 1.2 CLI Scaffolding & Project Layout

A developer initializes a new application with:

```bash
dolfin create my_app
```

This generates the following directory layout:

```text
my_app/
├── .env.example
├── .gitignore
├── cmd/
├── enbase/
│   └── enbase.yaml
└── app/
    ├── home_page/
    │   ├── user_name.dol
    │   ├── user_address.dol
    │   └── index.html
    └── loans_page/
        └── [userID]/
            ├── loan_amount.dol
            ├── loan_rate.dol
            ├── ...
            └── index.html
```

Key structural conventions:
- **`.env.example` & `.gitignore`**: Template for environment-provided secrets (such as `ENBASE_PASSWORD` and `ENBASE_MASTER_KEY`), with `.env` and `cmd/build/` excluded from version control.
- **`cmd/`**: Application entrypoint and bootstrap layer for compiling the single native Go binary.
- **`enbase/enbase.yaml`**: Configuration manifest declaring which `enbase` instance the application targets (`local`, `online`, or a live `enbase` in a specific namespace) and which environment variables supply its credentials.
- **`app/`**: File-system routing root.
  - Static route segments map directly to directory names (e.g., `app/home_page/`).
  - Dynamic route segments use bracket syntax (e.g., `app/loans_page/[userID]/`).
- **Co-located UI and Data Cells**: `index.html` owns the presentation markup, while each sibling `.dol` file owns the backend-to-frontend dataflow for a single UI element on that page.

---

### 1.3 Core `.dol` Cell Grammar

Each `.dol` file binds one HTML element from its sibling `index.html` to a strict, top-to-bottom data pipeline.

#### Example: `app/loans_page/[userID]/loan_amount.dol`

```dol
import enbase as en
import element
import middleware as md

// This is the field [loan_amount] that renders the data live from backend.
element.get("loan_amount").onRender(() {
     md.getUserSession().forwardAs(userSession);
     en.decrypt(userSession).loans.amount.where(createdAt).is(time.now).forwardAs(loansAmountData);
     loansAmountData.trim().render();
});
```

#### Grammar Components

1. **Module Imports**
   - Syntax: `import <module>` or `import <module> as <alias>`
   - Provides controlled access to framework capabilities without allowing user-defined functions or arbitrary libraries.
   - Example built-in / framework modules shown above:
     - `element` — references and binds to elements in the page's `index.html`.
     - `middleware` (`md`) — accesses request/session context (e.g., `md.getUserSession()`).
     - `enbase` (`en`) — encrypted database / data-access layer (e.g., `en.decrypt(userSession)...`).

2. **Element Binding & Lifecycle Hook**
   - Syntax: `element.get("<element_id>").onRender(() { <pipeline_statements> });`
   - Looks up a target element in the sibling `index.html` (analogous in ergonomics to DOM selection in JavaScript, but resolved/compiled by `dolfin`).
   - Attaches the pipeline to a lifecycle trigger (`onRender` for initial/server render; `onClick` for button execution — see Chapter 3).
   - **Note on DOL Invariant 2.1 (No User-Defined Functions):** The `() { ... }` block is a structural lifecycle handler for the cell—not a named, callable, or reusable subroutine. Control flow inside remains strictly flat and linear.

3. **Linear Forwarding Statements**
   - Syntax: `<source_or_binding>.<transform_chain>.forwardAs(<identifier>);`
   - Values flow strictly left-to-right and top-to-bottom.
   - `.forwardAs(<identifier>)` creates a single-assignment, immutable binding scoped to the cell (re-binding an existing identifier is a compile-time error).
   - Supports chained declarative queries (e.g., `.where(createdAt).is(time.now)`) and built-in data accessors/transforms.

4. **Terminal Sink (`.render()`)**
   - Syntax: `<binding_or_expression>.render();`
   - Terminates the pipeline and renders the final value into the bound HTML element (`"loan_amount"`).
   - Serves as the UI/SSR counterpart to `forwardToResponseAs` from the DOL paper.

5. **Comments**
   - Single-line comments begin with `//`.

---

### 1.4 Alignment with DOL Core Invariants

| DOL Invariant (`paper.pdf`) | How It Maps to DOL-Fin (`my_app`) |
| --- | --- |
| **2.1 No Subroutine Abstraction** | No user functions, loops, or macros inside `.dol` files; each file is one flat element-binding pipeline. |
| **2.2 Single-Assignment Immutability** | Every intermediate value is bound once via `.forwardAs(name)` and cannot be reassigned. |
| **2.3 Strict Numeric Discipline** | Financial values (such as `loans.amount`, `loan_rate`) use arbitrary-precision fixed-point decimals ($\mathbb{D}$) with explicit rounding. |
| **2.4 Intrinsic Provenance Graph** | Because each element's logic is isolated in its own linear `.dol` file, the compiler constructs a complete static DAG per UI element and per page prior to Go code generation. |

---

## Chapter 2: Build Pipeline & Artifact Layout (`dolfin build`)

### 2.1 Build Command

From inside an application root (`my_app/`), the developer compiles the project with:

```bash
dolfin build
```

`dolfin` parses and validates all `.dol` cells and page templates under `app/`, generates Go code internally, compiles the backend via the Go toolchain, and emits paired backend and frontend build artifacts under `cmd/build/`.

### 2.2 Generated Build Directory Structure

After running `dolfin build`, the application directory becomes:

```text
my_app/
├── cmd/
│   └── build/
│       ├── backend/
│       │   └── app_<uuid>[.exe]      # Go-compiled native backend binary (OS-dependent extension)
│       └── frontend/
│           └── app_<uuid>.html       # Compiled frontend HTML artifact paired by the same UUID
├── enbase/
│   └── enbase.yaml
└── app/
    ├── home_page/
    │   ├── user_name.dol
    │   ├── user_address.dol
    │   └── index.html
    └── loans_page/
        └── [userID]/
            ├── loan_amount.dol
            ├── loan_rate.dol
            ├── ...
            └── index.html
```

### 2.3 Build Artifact Conventions

- **Paired Build UUID (`app_<uuid>`):** Each build generates a unique identifier (e.g., `app_98n98un9854...`) shared between the `backend/` and `frontend/` outputs, tightly pairing the compiled server binary with its exact corresponding HTML artifact for reproducible deployments and audit traceability.
- **Backend Binary Extension (Go Toolchain Convention):**
  - When `dolfin` invokes the Go compiler (`go build`) to produce a native executable:
    - **Windows:** `.exe` (e.g., `app_<uuid>.exe`)
    - **Linux / macOS:** no extension (e.g., `app_<uuid>`)
  - *(Note: If `dolfin` also persists intermediate generated Go source prior to `go build`, Go requires `.go` for compilable source files; for the final compiled native binary, OS-native naming—`.exe` on Windows and extensionless on Unix—is standard and directly runnable without a wrapper.)*
- **Frontend Output (`cmd/build/frontend/app_<uuid>.html`):** Holds the compiled/processed HTML artifact paired with the backend build.

---

## Chapter 3: Button & Interactive Element Grammar (`onClick` & `onRender`)

### 3.1 Separating Display (`onRender`) from Execution (`onClick`)

Buttons follow the same single-file, element-bound, linear dataflow model as display fields, with two distinct lifecycle hooks:

- **`onRender(() { ... });`** — Executed **only on page load / reload**. Controls the **presentation and display state** of the button when the page loads (e.g., button label/text, color, style, visibility/enabled state derived from backend data). Optional if the button's appearance is entirely static in `index.html`.
- **`onClick(() { ... });`** — Executed when the user clicks the button (does **not** re-run `onRender`). All backend actions flow strictly forward, top-to-bottom, using immutable `.forwardAs(...)` bindings. Because `onClick` executes backend operations rather than rendering itself, **`.render()` is not recognized inside `onClick`** (a compile-time error). If a button needs to display its execution result in a field on the page, it explicitly forwards the value with **`.forwardToElement("<element_id>");`**, which renders that value into the target element.

Both hooks bind to the same HTML element in the sibling `index.html` via `element.get("<button_id>")`, but compile into **separate, isolated DAGs**—one for render-time display derivation and one for click-time execution. Bindings created via `.forwardAs(...)` inside `onRender` do not leak into `onClick` (and vice versa), preserving single-assignment determinism per event.

### 3.2 Button `.dol` Example

#### Sibling `index.html`

```html
<button id="approve_loan"></button>
```

#### Button Cell: `approve_loan.dol`

```dol
import enbase as en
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
```

### 3.3 Hook Comparison: Display Fields vs. Buttons

| Element Kind | `onRender(() { ... });` (load / reload only) | `onClick(() { ... });` (user click) | Allowed Terminal UI Sink |
| --- | --- | --- | --- |
| **Display Field** (e.g., `loan_amount.dol`) | Renders live backend value into the element on page load/reload | Not applicable | `.render();` inside `onRender` |
| **Button** (e.g., `approve_loan.dol`) | Controls button display (label, color, style, state) on load/reload — optional if static | Executes the button's backend action pipeline on click | `.render();` inside `onRender`; `.forwardToElement("<id>");` (or backend action) inside `onClick` |

### 3.4 Grammar Summary for Element Hooks

```ebnf
program         = { import_stmt } { element_hook } ;
import_stmt     = "import" IDENT [ "as" IDENT ] ;

element_hook    = "element" "." "get" "(" STRING ")" "." hook_name "(" "(" ")" "{" { pipeline_stmt } "}" ")" ";" ;
hook_name       = "onRender" | "onClick" ;

pipeline_stmt   = expr ";" ;
```

Key compiler rules for hooks:
1. **Same-file single-element ownership:** Every `element.get("<id>")` block inside a `.dol` file must target the same element ID present in the sibling `index.html`.
2. **At most one hook of each kind per element:** A button `.dol` file may declare at most one `onRender` block and at most one `onClick` block (preventing ambiguous or split execution graphs).
3. **Strict per-hook immutability:** Each hook has its own immutable environment store $\Sigma$ and append-only audit log $\mathcal{A}$, upholding DOL Invariants 2.1–2.4 for both rendering and interactive actions.
4. **Hook-specific sinks & lifecycle rules:**
   - `onRender(() { ... });` executes **only on page load / reload** and terminates with `.render();` to populate its own bound element.
   - `onClick(() { ... });` executes on click and **forbids `.render()`** at compile time. To push an execution result to a field on the page without reloading, it uses `.forwardToElement("<element_id>");`.
   - Every target `<element_id>` passed to `.forwardToElement(...)` is verified at compile time against the sibling `index.html` and recorded as an explicit cross-element edge in the page provenance DAG.

---

## Chapter 4: Enbase — Built-In Encrypted Database Architecture

### 4.1 Overview & Purpose

**`enbase`** (**Encrypted Database**) is DOL-Fin's built-in, **modified PostgreSQL** database engine, dedicated exclusively to applications built with the DOL-Fin framework.

Rather than exposing raw SQL strings or general-purpose ORMs to application developers, DOL-Fin binds `.dol` cells directly to `enbase` through the `enbase` module (`import enbase as en`). This ensures that encryption boundaries, schema lineage, exact decimal storage, and regulatory audit trails are enforced end-to-end across both the compiler and the storage engine.

### 4.2 Session-Gated Decryption Model

In `.dol` source files, reading or acting on `enbase` data requires an explicit session-scoped decryption entry point:

```dol
import enbase as en
import element
import middleware as md

element.get("loan_amount").onRender(() {
     md.getUserSession().forwardAs(userSession);
     en.decrypt(userSession).loans.amount.where(createdAt).is(time.now).forwardAs(loansAmountData);
     loansAmountData.trim().render();
});
```

Architecturally, `en.decrypt(userSession)` establishes three guarantees:
1. **Explicit Authorization & Decryption Scope:** Every database access in a `.dol` file visibly declares which session context unlocks the encrypted records, placing access control directly inside the static provenance DAG.
2. **Encryption at Rest (Modified PostgreSQL Layer):** Sensitive financial columns and records are stored encrypted inside `enbase`; plaintext access is mediated only through verified DOL-Fin session contexts and never via unguarded ad-hoc queries.
3. **Zero Raw SQL in User Code:** Developers never write SQL strings in `.dol` files, eliminating SQL injection vectors and keeping every table/column dependency statically inspectable at compile time.

### 4.3 Query Compilation, Cardinality & Numeric Discipline

When `dolfin build` compiles `.dol` cells targeting `enbase`:

- **Typed Table & Column Traversal:** Chained paths such as `.loans.amount` or `.users.address` are validated against the application's `enbase` schema before Go code generation.
- **Declarative Filtering:** Chained `.where(<column>).is(<expr>)` clauses compile into deterministic, strictly parameterized queries executed against `enbase`.
- **Deterministic Cardinality & Audited Fallbacks:**
  - When a `.dol` pipeline expects a scalar value, `enbase` enforces strict cardinality: returning zero records ($\bot$) or multiple ambiguous records raises a deterministic violation unless explicitly guarded with `.orDefault(<value>).logAudit("<message>")`.
  - When `.orDefault(...)` triggers on $\bot$, the fallback value and diagnostic message are atomically appended to the audit log $\mathcal{A}$ (per `paper.pdf` Rule `Fallback-Audit`).
- **Exact Financial Numeric Mapping:** Monetary columns in `enbase` map exclusively to PostgreSQL's exact fixed-point `NUMERIC` / `DECIMAL` storage—aligned with DOL's arbitrary-precision decimal domain ($\mathbb{D}$)—prohibiting IEEE 754 floating-point drift.

### 4.4 Hook Integration & DAG Execution

| Hook Context | `enbase` Role | Execution Characteristics |
| --- | --- | --- |
| **`onRender(() { ... });`** (load / reload) | Read-only encrypted queries feeding `.render();` | Independent `enbase` lookups with no mutual DAG edges can be scheduled concurrently by the compiled Go backend with deterministic join semantics (`paper.pdf` Section 6). |
| **`onClick(() { ... });`** (button click) | Transactional encrypted reads & writes/actions (optionally followed by `.forwardToElement("<id>");`) | Runs atomically with full provenance and append-only audit trail logging ($\mathcal{A}$). |

### 4.5 Division of Responsibilities

```text
[.dol Cell]  ──(dolfin build)──►  [Compiled Go Backend: app_<uuid>]  ──►  [enbase (Modified PostgreSQL)]
  │                                  │                                       │
  ├─ Declares en.decrypt(session)    ├─ Emits typed parameterized queries    ├─ Stores encrypted data at rest
  ├─ Declares table/column lineage   ├─ Enforces DAG order & parallel I/O    ├─ Executes modified-PG crypto/auth hooks
  └─ Declares .where/.orDefault      └─ Captures audit log A & receipts      └─ Guarantees exact NUMERIC & ACID durability
```

- **Prototype note:** During early `dolfin` prototype chops, the compiler and runtime will target a clean `enbase` adapter interface (allowing an in-memory / local PostgreSQL stub first) before layering on the custom modified-PostgreSQL storage and encryption engine.

### 4.6 Enbase Configuration (`enbase/enbase.yaml`)

Every project generated by `dolfin create <app_name>` includes a boilerplate `enbase/enbase.yaml` configuration file. This decouples `.dol` dataflow files from deployment topology: developers write identical `import enbase as en` pipelines regardless of where `enbase` is hosted, and choose the target database in `enbase/enbase.yaml`.

Supported `enbase` target modes:
- **`local`** — Connects to a local built-in `enbase` instance on the developer's machine (default for local development).
- **`online`** — Connects to a hosted / cloud-managed online `enbase` service.
- **`namespace`** — Connects to a live `enbase` instance running inside a specific deployment namespace (e.g., a Kubernetes or platform namespace such as `finance-prod` or `staging`).

#### Boilerplate Example (`enbase/enbase.yaml`)

```yaml
# enbase/enbase.yaml — DOL-Fin Encrypted Database configuration
enbase:
  # Target mode: "local" | "online" | "namespace"
  mode: local
  master_key_env: ENBASE_MASTER_KEY

  local:
    host: 127.0.0.1
    port: 5432
    database: my_app_enbase
    user: dolfin_dev
    password_env: ENBASE_PASSWORD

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
```

#### Environment-Backed Credential Rule

- **No plaintext secrets in YAML, `.dol`, or binaries:** `enbase/enbase.yaml` only names the environment variable keys (`password_env`, `api_key_env`, `master_key_env`, `user_env`).
- **Local development:** Developers copy `.env.example` to `.env` (gitignored) and populate `ENBASE_PASSWORD` and `ENBASE_MASTER_KEY`.
- **Online & Namespace deployments:** The compiled Go backend (`cmd/build/backend/app_<uuid>`) reads the referenced environment variables (or mounted `password_file`) at startup from the host/Kubernetes secret store—never baking credentials into the binary.
- At build time (`dolfin build`), the compiler validates `enbase/enbase.yaml` structure and target mode before generating the Go backend.




