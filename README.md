# DOL-Fin

DOL (Data Oriented Language) is a forward-only, immutable dataflow language for
auditable financial computation. DOL-Fin is the compiler and framework that
implements the language. Its command-line tool is named `dolfin`.

This is the source repository for the DOL language and DOL-Fin framework,
including the language specification, compiler, Go code-generation backend,
runtime, server-side rendering, and audit tooling. Applications built with
DOL-Fin live in their own application repositories. For example, `my_app` is
an application that consumes this framework; it is not this repository.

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

## Implementation status

The language and framework are in early development. `paper.pdf` is the
research basis for the dataflow model. Compiler, runtime, and framework source
are developed in this repository; DOL-Fin application projects are separate.
