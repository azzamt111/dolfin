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
├── cmd/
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
- **`cmd/`**: Application entrypoint and bootstrap layer for compiling the single native Go binary.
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
     loansAmountData.trim().render()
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
   - Attaches the pipeline to a lifecycle trigger (`onRender` for initial/server render; interactive hooks for buttons/actions to be specified in later chapters).
   - **Note on DOL Invariant 2.1 (No User-Defined Functions):** The `() { ... }` block is a structural lifecycle handler for the cell—not a named, callable, or reusable subroutine. Control flow inside remains strictly flat and linear.

3. **Linear Forwarding Statements**
   - Syntax: `<source_or_binding>.<transform_chain>.forwardAs(<identifier>);`
   - Values flow strictly left-to-right and top-to-bottom.
   - `.forwardAs(<identifier>)` creates a single-assignment, immutable binding scoped to the cell (re-binding an existing identifier is a compile-time error).
   - Supports chained declarative queries (e.g., `.where(createdAt).is(time.now)`) and built-in data accessors/transforms.

4. **Terminal Sink (`.render()`)**
   - Syntax: `<binding_or_expression>.render()`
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

