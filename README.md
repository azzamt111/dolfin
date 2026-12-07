# DOL and DOL-Fin

DOL (Data Oriented Language) is a proposed forward-only, immutable dataflow
language. DOL-Fin is its finance-focused compiler and server-side framework.
The command-line tool is named `dolfin`.

## Language direction

Each `.dol` file declares one typed data cell. Values flow from request,
configuration, database, or earlier cells through explicit transformations.
Bindings are immutable. User-authored DOL has no functions, loops, macros, or
mutable variables. The compiler builds the data dependency graph and its audit
lineage.

Financial values use exact decimal arithmetic with explicit rounding. Missing
financial inputs use explicit defaults that produce audit events.

## Compiler direction

The planned `dolfin` compiler validates DOL source, generates Go internally,
and invokes the Go toolchain to produce one native application binary. The
runtime does not interpret `.dol` files, and each `.dol` file is not compiled
into a separate binary.

## Project status

This repository is a starter. The language architecture and initial grammar
are being designed; compiler and runtime implementation have not started.
