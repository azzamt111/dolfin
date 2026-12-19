package dol

import "fmt"

// Position tracks a 1-based line and column location in a .dol source file.
type Position struct {
	Line   int
	Column int
}

func (p Position) String() string {
	return fmt.Sprintf("%d:%d", p.Line, p.Column)
}

// TokenKind identifies lexical token categories in DOL.
type TokenKind string

const (
	TokenEOF     TokenKind = "EOF"
	TokenIllegal TokenKind = "ILLEGAL"

	// Literals & identifiers
	TokenIdent   TokenKind = "IDENT"
	TokenString  TokenKind = "STRING"
	TokenDecimal TokenKind = "DECIMAL"
	TokenBool    TokenKind = "BOOL"

	// Keywords
	TokenImport TokenKind = "import"
	TokenAs     TokenKind = "as"

	// Delimiters & operators
	TokenDot       TokenKind = "."
	TokenComma     TokenKind = ","
	TokenSemicolon TokenKind = ";"
	TokenLParen    TokenKind = "("
	TokenRParen    TokenKind = ")"
	TokenLBrace    TokenKind = "{"
	TokenRBrace    TokenKind = "}"
	TokenPlus      TokenKind = "+"
	TokenMinus     TokenKind = "-"
	TokenStar      TokenKind = "*"
	TokenSlash     TokenKind = "/"
)

// Token represents a single lexed unit with source position.
type Token struct {
	Kind    TokenKind
	Literal string
	Pos     Position
}

// SyntaxError represents a compile-time lexical or parse error with exact position.
type SyntaxError struct {
	File    string
	Pos     Position
	Message string
}

func (e *SyntaxError) Error() string {
	if e.File != "" {
		return fmt.Sprintf("%s:%s: %s", e.File, e.Pos, e.Message)
	}
	return fmt.Sprintf("%s: %s", e.Pos, e.Message)
}
