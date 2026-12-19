package dol

// File is the root AST node produced by parsing a single .dol file.
type File struct {
	Path    string
	Imports []ImportDecl
	Hooks   []ElementHook
}

// ImportDecl represents `import <Module>` or `import <Module> as <Alias>`.
type ImportDecl struct {
	Pos    Position
	Module string
	Alias  string
}

// LocalName returns the alias if specified, otherwise the module name.
func (d ImportDecl) LocalName() string {
	if d.Alias != "" {
		return d.Alias
	}
	return d.Module
}

// ElementHook represents a top-level lifecycle binding:
//
//	element.get("<ElementID>")[.form("<FormID>")].(onRender|onClick)(() { ... });
type ElementHook struct {
	Pos        Position
	Receiver   string // e.g., "element" (or its alias)
	ElementID  string
	FormID     string // non-empty when .form("<id>") is present
	HookName   string // "onRender" or "onClick"
	Statements []PipelineStmt
}

// PipelineStmt is one semicolon-terminated linear dataflow statement inside a hook.
type PipelineStmt struct {
	Pos  Position
	Expr Expr
}

// Chain returns the statement expression as a *ChainExpr if it is a chained pipeline.
func (s PipelineStmt) Chain() (*ChainExpr, bool) {
	c, ok := s.Expr.(*ChainExpr)
	return c, ok
}

// Expr is implemented by all DOL expression AST nodes.
type Expr interface {
	exprNode()
	Position() Position
}

// IdentExpr represents an identifier reference (e.g., userSession, loansAmountData, md).
type IdentExpr struct {
	Pos  Position
	Name string
}

func (*IdentExpr) exprNode()          {}
func (e *IdentExpr) Position() Position { return e.Pos }

// StringLit represents a UTF-8 string literal (e.g., "Invalid email or password").
type StringLit struct {
	Pos   Position
	Value string
}

func (*StringLit) exprNode()          {}
func (e *StringLit) Position() Position { return e.Pos }

// DecimalLit represents an exact arbitrary-precision decimal literal stored as raw text
// (never converted to float64, upholding DOL Invariant 2.3).
type DecimalLit struct {
	Pos Position
	Raw string
}

func (*DecimalLit) exprNode()          {}
func (e *DecimalLit) Position() Position { return e.Pos }

// BoolLit represents a boolean literal (`true` or `false`).
type BoolLit struct {
	Pos   Position
	Value bool
}

func (*BoolLit) exprNode()          {}
func (e *BoolLit) Position() Position { return e.Pos }

// UnaryExpr represents a unary arithmetic prefix expression (e.g., `-0.50`).
type UnaryExpr struct {
	Pos Position
	Op  TokenKind
	X   Expr
}

func (*UnaryExpr) exprNode()          {}
func (e *UnaryExpr) Position() Position { return e.Pos }

// BinaryExpr represents an infix arithmetic expression (e.g., `1 - discount`).
type BinaryExpr struct {
	Pos   Position
	Left  Expr
	Op    TokenKind
	Right Expr
}

func (*BinaryExpr) exprNode()          {}
func (e *BinaryExpr) Position() Position { return e.Pos }

// ChainStep is one `.prop` or `.method(args...)` step in a ChainExpr.
type ChainStep interface {
	chainStepNode()
	Position() Position
	StepName() string
}

// PropStep represents field/table/column traversal (e.g., `.loans`, `.amount`, `.now`).
type PropStep struct {
	Pos  Position
	Name string
}

func (*PropStep) chainStepNode()      {}
func (s *PropStep) Position() Position { return s.Pos }
func (s *PropStep) StepName() string   { return s.Name }

// CallStep represents a method/operator invocation in a pipeline chain
// (e.g., `.decrypt(userSession)`, `.where(createdAt)`, `.forwardAs(x)`, `.render()`).
type CallStep struct {
	Pos  Position
	Name string
	Args []Expr
}

func (*CallStep) chainStepNode()      {}
func (s *CallStep) Position() Position { return s.Pos }
func (s *CallStep) StepName() string   { return s.Name }

// ChainExpr represents a linear left-to-right dataflow pipeline:
// Root followed by one or more PropStep / CallStep segments.
type ChainExpr struct {
	Pos   Position
	Root  Expr
	Steps []ChainStep
}

func (*ChainExpr) exprNode()          {}
func (e *ChainExpr) Position() Position { return e.Pos }

// LastCall returns the final CallStep of a pipeline chain, if present.
func (e *ChainExpr) LastCall() (*CallStep, bool) {
	if len(e.Steps) == 0 {
		return nil, false
	}
	call, ok := e.Steps[len(e.Steps)-1].(*CallStep)
	return call, ok
}
