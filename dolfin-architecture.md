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
│   ├── enbase.yaml
│   └── schema.yaml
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
- **`enbase/enbase.yaml` & `enbase/schema.yaml`**: Configuration manifest declaring which `enbase` instance the application targets (`local`, `online`, or a live `enbase` in a specific namespace), which environment variables supply its credentials, and the typed encrypted table/column schema validated by the compiler.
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
│       ├── Dockerfile                # Minimal container image bundling backend + frontend + enbase config
│       ├── docker-compose.yaml       # Instant VPS stack (app + optional local PostgreSQL enbase service)
│       ├── backend/
│       │   ├── app_<uuid>[.exe]      # Host-native Go binary (for local execution)
│       │   └── app_<uuid>_linux      # Static linux/amd64 Go binary (CGO_ENABLED=0) for Docker/VPS
│       ├── frontend/
│       │   └── app_<uuid>.html       # Compiled frontend HTML artifact paired by the same UUID
│       └── enbase/
│           ├── enbase.yaml           # Snapshot of non-secret enbase config for self-contained deployment
│           └── schema.yaml           # Snapshot of typed enbase schema
├── enbase/
│   ├── enbase.yaml
│   └── schema.yaml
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

### 2.4 Instant VPS Deployment (`Dockerfile` & `docker-compose.yaml`)

Because Go supports zero-dependency static cross-compilation (`CGO_ENABLED=0 GOOS=linux GOARCH=amd64`), `dolfin build` makes `cmd/build/` a **self-contained VPS deployment bundle** by also generating `Dockerfile` and `docker-compose.yaml`:

- **`cmd/build/Dockerfile`:**
  - Uses a minimal base image (`alpine:3.21` or `gcr.io/distroless/static-debian12`)—**no Go toolchain or `.dol` source files are needed on the VPS**.
  - Copies only `backend/app_<uuid>_linux`, `frontend/app_<uuid>.html`, and `enbase/{enbase.yaml,schema.yaml}`.
  - **Never bakes `.env` or secrets into the image.** All credentials (`ENBASE_PASSWORD`, `ENBASE_MASTER_KEY`, `DOLFIN_SESSION_SECRET`, `ENBASE_API_KEY`) are supplied at container runtime.
- **`cmd/build/docker-compose.yaml`:**
  - Launches the compiled DOL-Fin application container (`app`, exposing HTTP port `8080`, reading `.env` on the VPS).
  - **Mode-aware database provisioning:**
    - When `enbase.mode: local` with `driver: postgres`, `docker-compose.yaml` automatically includes the companion `enbase` PostgreSQL service (`postgres:17-alpine`) with a persistent named volume (`enbase_data`), healthcheck, and internal network wired to `ENBASE_PASSWORD`.
    - When `enbase.mode: online` or `namespace`, `docker-compose.yaml` runs the app container alone and connects directly to the external/namespaced `enbase` endpoint.

#### VPS Deployment Workflow

```bash
# 1. Build locally or in CI
dolfin build

# 2. Copy cmd/build/ to the VPS, place your production .env beside docker-compose.yaml, and start
docker compose up -d --build
```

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

element_hook    = "element" "." "get" "(" STRING ")" [ "." "form" "(" STRING ")" ] "." hook_name "(" "(" ")" "{" { pipeline_stmt } "}" ")" ";" ;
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
    driver: file          # "postgres" (Stage B) | "file" (Stage A local prototype)
    host: 127.0.0.1
    port: 5432
    database: my_app_enbase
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
```

#### Environment-Backed Credential Rule

- **No plaintext secrets in YAML, `.dol`, or binaries:** `enbase/enbase.yaml` only names the environment variable keys (`password_env`, `api_key_env`, `master_key_env`, `user_env`).
- **Local development:** Developers copy `.env.example` to `.env` (gitignored) and populate `ENBASE_PASSWORD` and `ENBASE_MASTER_KEY`.
- **Online & Namespace deployments:** The compiled Go backend (`cmd/build/backend/app_<uuid>`) reads the referenced environment variables (or mounted `password_file`) at startup from the host/Kubernetes secret store—never baking credentials into the binary.
- At build time (`dolfin build`), the compiler validates `enbase/enbase.yaml` structure and target mode before generating the Go backend.

### 4.7 Schema Definition (`enbase/schema.yaml`)

Alongside `enbase/enbase.yaml`, each application declares its typed tables, columns, and encryption policies in **`enbase/schema.yaml`**. The `dolfin` compiler uses this schema to statically validate every `.<table>.<column>` reference in `.dol` files prior to code generation.

```yaml
# enbase/schema.yaml — Typed encrypted schema for DOL-Fin
tables:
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
```

Supported primitive column types align directly with DOL's semantic domain $\mathcal{V} = \mathbb{D} \cup \mathbb{S} \cup \mathbb{B} \cup \{\bot\}$ (`decimal`, `string`, `bool`—never IEEE 754 binary floats).

### 4.8 Prototypical Engine Contract (`internal/enbase/`)

To keep the compiler, generated Go backend (`app_<uuid>`), and storage engine cleanly decoupled, `dolfin` implements a unified `enbase` engine contract under `internal/enbase/`:

1. **Config & Env Resolution (`enbase.Open`):** Loads `enbase/enbase.yaml` and `enbase/schema.yaml`, and resolves credentials (`ENBASE_PASSWORD`, `ENBASE_MASTER_KEY`, `ENBASE_API_KEY`) from `.env` or host environment variables.
2. **Session-Scoped AES-256-GCM Encryption (`db.Decrypt(userSession)`):**
   - Validates the active `userSession` and derives a session/tenant-scoped decryption context from `ENBASE_MASTER_KEY`.
   - Columns marked `encrypted: true` are stored exclusively as authenticated ciphertext (AES-256-GCM nonce + ciphertext) at rest and decrypted only inside an authorized `Decrypt(userSession)` scope.
3. **DOL-Native Typed Query API (Zero Raw SQL):**
   - Exposes chained query builders mirroring `.dol` syntax (`Decrypt(session).Table("loans").Column("amount").Where("createdAt", ...)`).
   - Enforces **strict scalar cardinality**: 0 matches returns the empty sentinel $\bot$ (`ErrEmpty`, eligible for `.orDefault(...).logAudit(...)`); >1 matches raises a deterministic `ErrCardinalityViolation`.
   - Enforces **exact decimal values ($\mathbb{D}$)** for all `decimal` columns.
4. **Append-Only Audit Hook ($\mathcal{A}$):** Every `Decrypt`, query, write/mutation, and fallback event emits a structured, timestamped audit record.

### 4.9 Two-Stage Storage Evolution & CLI Commands

`internal/enbase/` uses a pluggable `StorageBackend` interface (`PutRow`, `ScanRows`, `UpdateRow`) behind the same engine contract so development proceeds cleanly chop-by-chop without throwing away code when transitioning to PostgreSQL:

- **Stage A — Embedded Local Encrypted Prototype *(Selected for Prototype)*:**
  - Pure-Go local encrypted file store (`enbase/data.enbase`, gitignored) using only the Go standard library (`crypto/aes`, `crypto/cipher`, `crypto/sha256`, `crypto/rand`).
  - Real AES-256-GCM encryption at rest with per-value random 96-bit nonces and authenticated associated data (AAD binding ciphertext to its `tenant/user + table + column`), schema validation from `enbase/schema.yaml`, exact decimal enforcement, strict scalar cardinality, and append-only audit logging ($\mathcal{A}$).
  - Requires zero external services so `dolfin` and sample apps can be developed, tested, and verified end-to-end immediately.
- **Stage B — PostgreSQL-Backed `enbase` (`postgres_store.go`) & Modified PostgreSQL Evolution *(Implemented)*:**
  - Implements `StorageBackend` + `AuditPersister` over PostgreSQL (`github.com/lib/pq`) for `local` (`driver: postgres`), `online`, and `namespace` modes.
  - Maps `encrypted: true` columns to **`BYTEA`** (storing raw AES-256-GCM ciphertext bytes), unencrypted `decimal` columns to exact **`NUMERIC`**, and persists DOL's append-only audit log $\mathcal{A}$ into **`_enbase_audit_log`** with ACID `sql.Tx` updates (`SELECT ... FOR UPDATE`).
  - Evolves cleanly into DOL-Fin's dedicated modified PostgreSQL engine (custom extensions / storage hooks) without changing `.dol` syntax, `enbase/enbase.yaml`, or `enbase/schema.yaml`.

#### Prototype Package Layout (`internal/enbase/`)

```text
internal/enbase/
├── config.go               # Loads enbase/enbase.yaml + .env / env vars (ENBASE_PASSWORD, ENBASE_MASTER_KEY)
├── schema.go               # Loads enbase/schema.yaml; validates table/column names & types (decimal|string|bool)
├── crypto.go               # AES-256-GCM column encryption with random nonces + session-scoped key derivation
├── store.go                # Pluggable StorageBackend & AuditPersister interfaces
├── local_store.go          # Stage A on-disk encrypted store (enbase/data.enbase)
├── postgres_store.go       # Stage B PostgreSQL store (BYTEA, NUMERIC, ACID tx, _enbase_audit_log)
├── engine.go               # Open(), Decrypt(session), Table().Column().Where().Scalar()/Update(), audit log A
├── enbase_test.go          # Stage A tests (ciphertext-on-disk, wrong-key, cardinality, decimals & audit trail)
└── postgres_store_test.go  # Stage B DDL, DSN, mock-driver ACID/BYTEA/audit tests + live PG integration test
```

#### `dolfin enbase` CLI Commands

- `dolfin enbase init` — Initializes local encrypted `enbase/data.enbase` storage from `enbase/enbase.yaml` and `enbase/schema.yaml` (and seeds sample encrypted `users` and `loans` records for prototyping).
- `dolfin enbase status` — Validates `enbase/enbase.yaml`, `enbase/schema.yaml`, required env vars, and verifies storage connectivity + decryption key health.

---

## Chapter 5: Middleware, Form-Flagged Inputs & Login Page Grammar

### 5.1 Form-Flagged Execution Model (No `onSubmit`)

Text fields in DOL-Fin do **not** declare an `onSubmit` hook. Splitting form submission across multiple text-field `.dol` files would fragment a single business action across separate graphs.

Instead:
- **Text fields** use `onRender(() { ... });` **only** if they require dynamic display/placeholder/style/prefill on page load or reload (otherwise no `.dol` file is required for a static input).
- **Form submission** is flagged using HTML's `form="<form_id>"` attribute in `index.html` and `.form("<form_id>")` on the executing button in `.dol`.
- The entire form execution runs linearly inside **one single `onClick(() { ... });` DAG** owned by the submit button.

### 5.2 Login Page Layout & HTML (`app/login_page/`)

```text
app/
└── login_page/
    ├── index.html
    ├── email_input.dol       # Optional: display/placeholder on load/reload only (onRender)
    ├── password_input.dol    # Optional: display/placeholder on load/reload only (onRender)
    └── login_button.dol      # Form-flagged button: executes authentication & session issuance in onClick
```

#### `app/login_page/index.html`

```html
<!DOCTYPE html>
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
  </main>
</body>
</html>
```

### 5.3 Login Page `.dol` Grammar

#### Optional Text Field (`app/login_page/email_input.dol`)

```dol
import element

// Optional: controls display/placeholder on page load / reload only (no onSubmit).
element.get("email_input").onRender(() {
     "Enter your email".render();
});
```

#### Form-Flagged Login Button (`app/login_page/login_button.dol`)

```dol
import element
import enbase as en
import middleware as md

// Optional: controls button display (label, color, style) on page load / reload only.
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
```

### 5.4 Compile-Time Rules for Forms & Authentication

1. **Form Flag Validation:** `.form("<form_id>")` is only valid on `.onClick(() { ... });` (not on `.onRender`). The compiler verifies that the bound button and every `element.get("<field_id>").value()` read inside `onClick` exist in the sibling `index.html` and belong to `<form_id>`.
2. **Short-Circuit Audited Failure (No `if/else`):** `.onFail("<user_message>").logAudit("<audit_message>").forwardToElement("<target_id>")` preserves DOL's flat control flow—on authentication failure it halts downstream statements, appends an `AUTH_FAILED` event to $\mathcal{A}$, and renders the failure message into `#login_error` without a full page reload.
3. **Credential Hygiene:** Sensitive inputs (e.g., `rawPassword`) are passed into `md.authenticate(...)` for constant-time hashed verification inside `middleware`/`enbase`, and are never written to $\mathcal{A}$ or forwarded to UI elements.

### 5.5 Middleware Architecture (`internal/middleware/`)

The built-in `middleware` module (`import middleware as md`) bridges HTTP requests and `enbase`'s session-gated decryption (`en.decrypt(userSession)`):

```text
internal/middleware/
├── config.go           # Resolves DOLFIN_SESSION_SECRET from env / .env (+ cookie name & TTL)
├── session.go          # HMAC-SHA256 signed tokens: IssueSession, SetSessionCookie, GetUserSession(req) -> enbase.Session
├── auth.go             # Credential hashing/verification & Authenticate(en, email, password) -> enbase.Session
└── middleware_test.go  # Verifies cookie/Bearer extraction, tampering/expiry rejection, auth & enbase.Decrypt handoff
```

Key runtime responsibilities:
- **`md.getUserSession()`:** Extracts the session token from the `dolfin_session` (`HttpOnly; SameSite=Lax`) cookie or `Authorization: Bearer <token>` header, verifies its HMAC-SHA256 signature using `DOLFIN_SESSION_SECRET` (from `.env` / host environment—never hardcoded), checks expiration, and returns a verified `enbase.Session{UserID, TenantID, Token}`.
- **`md.authenticate(en, email, rawPassword)`:** Verifies credentials against `enbase` using salted password hashing and constant-time comparison, returning an authenticated `enbase.Session` (or an authentication failure eligible for `.onFail(...).logAudit(...).forwardToElement(...)`).
- **`md.setSession(userSession)`:** Signs the session token and attaches the `HttpOnly` cookie to the HTTP response.
- **`md.redirect("<route>")`:** Instructs the response/runtime to navigate to the target compiled route (triggering the destination page's `onRender` cells).

---

## Chapter 6: `element` Module — HTML Indexing, SSR Rendering & Click Bridge

### 6.1 Dual-Phase Role of `import element`

The built-in `element` module (`internal/element/`) operates across two distinct phases of a DOL-Fin application:

1. **Compile Time (`dolfin build`):** Parses each page's sibling `index.html` into a static `PageIndex` to verify every `element.get("<id>")`, `.form("<form_id>")`, `element.get("<field>").value()`, and `.forwardToElement("<target_id>")` reference before emitting Go code.
2. **Runtime (`cmd/build/backend/app_<uuid>`):** Injects XSS-safe SSR values for `onRender` cells on page load/reload, extracts form-flagged input values for `onClick` handlers, and returns DOM patch payloads for `.forwardToElement("<id>")` without reloading the page.

### 6.2 Prototype Package Layout (`internal/element/`)

```text
internal/element/
├── html_index.go     # Parses index.html -> PageIndex (IDs, tags, form="..." membership, static checks)
├── render.go         # RenderContext (.render() for onRender) + XSS-safe SSR HTML injection
├── action.go         # ActionContext (.value() for form inputs + .forwardToElement(id) JSON patch output)
├── bridge.go         # Tiny client script wiring onClick buttons + form="<id>" -> fetch -> DOM patches/redirect
└── element_test.go   # Verifies HTML indexing, form-flag checks, SSR injection/XSS escaping & click patches
```

### 6.3 Compile-Time Static Guarantees (`PageIndex`)

- **Unique Element IDs:** Duplicate `id="..."` attributes inside the same `index.html` are rejected at compile time.
- **Hook & Form Membership Checks:**
  - `onRender` may target any indexed element (`span`, `p`, `button`, `input`, etc.) and cannot attach `.form(...)`.
  - `onClick` targets interactive elements (such as `<button>`). When `.form("<form_id>")` is attached, both the button and every `element.get("<field>").value()` inside `onClick` must belong to `<form_id>` (via `form="<form_id>"` or nesting inside `<form id="<form_id>">`).
  - Every `.forwardToElement("<target_id>")` target must exist in the sibling `index.html`.

### 6.4 Runtime Separation (`RenderContext` vs. `ActionContext`)

- **`RenderContext` (`onRender` — load/reload only):** Thread-safe collector allowing independent `onRender` DAG cells to run concurrently and write their `.render()` outputs. `RenderHTML` escapes all values via `html.EscapeString` (preventing XSS by default) and injects them into matching `#<id>` elements (inner text for container/button elements, `placeholder` for `<input>` elements).
- **`ActionContext` (`onClick` — button click only):** Intentionally **does not expose `.Render()`**. Reads form-flagged inputs via `.Value("<field_id>")` (restricted strictly to allowed form fields) and queues target DOM updates via `.ForwardToElement("<target_id>", val)`, serialized as `{"updates": {"<target_id>": "..."}}`.
- **Client Bridge (`bridge.go`):** Automatically injected before `</body>` on pages containing `onClick` buttons. Intercepts clicks, collects `form="<form_id>"` fields, `POST`s with `X-Dolfin-Action: 1`, and applies `updates` via `el.textContent` (never `innerHTML`) or navigates on `redirect`.

---

## Chapter 7: Built-In UI Auditability & `.dolf` (DOL-Flow) Provenance Inspector

### 7.1 Per-Element Auditability in the Running UI

In alignment with `paper.pdf` (Invariant 2.4 *Intrinsic Provenance Graph* and Section 6 *Cryptographic Execution Receipts*), every `.dol`-backed UI element—display field, cell, or button—carries built-in provenance auditability:

1. **Compile-Time Provenance Extraction (`internal/dol/`):**
   - For every `.dol` file, the semantic validator constructs the static Directed Acyclic Graph $G = (V, E)$ of all sources, transformations, `.where(...).is(...)` filters, immutable `.forwardAs(...)` bindings, `.orDefault().logAudit()` fallbacks, `.forwardToElement(...)` targets, and `.render()` sinks.
   - Serializes each element's variable flow into the **`.dolf` (DOL-Flow)** format (`dolf-v1`), laying the foundation for dedicated `.dolf` inspection tooling.
2. **Automatic HTML Tagging (`data-dol-audit`):**
   - During SSR rendering (`internal/element/render.go`), every bound element is automatically annotated with `data-dol-audit="/_dolfin/audit/<route>/<element_id>"`—requiring zero extra markup from application developers.
3. **Frontend Right-Click `[Audit]` Menu (`internal/element/bridge.go`):**
   - Right-clicking any `[data-dol-audit]` element opens a lightweight context menu featuring **`[Audit]`**.
   - Clicking **`[Audit]`** fetches the element's live `.dolf` execution receipt from the Go backend and opens an inline **DOL-Flow Inspector** modal displaying:
     - Step-by-step variable flow (`nodes` and `edges`) for `onRender` and/or `onClick`,
     - Originating `enbase` table/column lineage,
     - Append-only audit log entries ($\mathcal{A}$) recorded during execution,
     - Cryptographic receipt signature (`hmac-sha256:...`) and an **Export `.dolf`** download action.

### 7.2 `.dolf` (DOL-Flow `dolf-v1`) Pure Mutation-Graph Schema

A `.dolf` file stores **only the structured atomic mutation steps and directed edges**—never raw `.dol` script rows—so external auditors and the graphical HTML viewer (`/_dolfin/audit/view/...`) can render the exact left-to-right dataflow circuit without parsing `.dol` source code:

```text
[md] ──► [userSession] ───────┐
                              ▼
[en] ──► [decrypt] ──► [loans.amount.where(createdAt).is(time.now)] ──► [loansAmountData] ──► [trim()] ──► [render #loan_amount]
```

```json
{
  "format": "dolf-v1",
  "route": "/loans_page/[userID]",
  "elementId": "loan_amount",
  "sourceFile": "app/loans_page/[userID]/loan_amount.dol",
  "hooks": [
    {
      "hook": "onRender",
      "nodes": [
        { "id": "s1", "op": "md", "role": "module" },
        { "id": "s2", "op": "userSession", "role": "binding", "binding": "userSession", "redacted": true, "value": "[REDACTED]" },
        { "id": "s3", "op": "en", "role": "module" },
        { "id": "s4", "op": "decrypt", "role": "op" },
        { "id": "s5", "op": "loans.amount.where(createdAt).is(time.now)", "role": "query", "sourceTable": "loans", "sourceColumn": "amount" },
        { "id": "s6", "op": "loansAmountData", "role": "binding", "binding": "loansAmountData", "value": "250000.00" },
        { "id": "s7", "op": "trim()", "role": "transform" },
        { "id": "s8", "op": "render", "role": "sink", "binding": "#loan_amount", "target": "#loan_amount", "value": "250000.00" }
      ],
      "edges": [
        { "from": "s1", "to": "s2", "kind": "flow" },
        { "from": "s3", "to": "s4", "kind": "flow" },
        { "from": "s2", "to": "s4", "var": "userSession", "kind": "input" },
        { "from": "s4", "to": "s5", "kind": "flow" },
        { "from": "s5", "to": "s6", "kind": "flow" },
        { "from": "s6", "to": "s7", "kind": "flow" },
        { "from": "s7", "to": "s8", "kind": "flow" }
      ]
    }
  ],
  "auditLog": [],
  "receiptSignature": "hmac-sha256:..."
}
```

### 7.3 Security & Compliance Safeguards

- **Automatic Redaction:** Sensitive bindings (passwords, password hashes, raw session tokens, secrets) are always marked `redacted: true` and rendered as `[REDACTED]` in live `.dolf` receipts so provenance edges remain transparent without exposing credentials.
- **Cryptographic Receipts:** Receipts are signed via HMAC-SHA256 over their canonical `.dolf` payload (`SignReceipt` / `VerifyReceipt`) so external auditors can detect tampering.
- **CLI Verification (`dolfin check`):** Validates all `.dol` files across `app/` against `enbase/enbase.yaml`, `enbase/schema.yaml`, and sibling `index.html` files, building and verifying every element's `.dolf` provenance DAG before `dolfin build`.








