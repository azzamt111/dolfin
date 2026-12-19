package dolfin

import "embed"

// EmbeddedRuntime bundles DOL-Fin's Go runtime packages and module manifest
// directly into the dolfin CLI binary so `dolfin build` can compile any
// application project standalone from anywhere on disk.
//
//go:embed go.mod go.sum internal/dol/*.go internal/element/*.go internal/enbase/*.go internal/middleware/*.go
var EmbeddedRuntime embed.FS
