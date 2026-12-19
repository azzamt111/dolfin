package dol

import (
	"fmt"
	"strings"
	"unicode"
)

// Lexer tokenizes DOL source text while tracking 1-based line and column positions.
type Lexer struct {
	file   string
	src    string
	offset int
	line   int
	col    int
}

// NewLexer creates a Lexer for a .dol source file.
func NewLexer(file, src string) *Lexer {
	return &Lexer{
		file: file,
		src:  src,
		line: 1,
		col:  1,
	}
}

// Tokenize scans the entire source into a slice ending with TokenEOF.
func (l *Lexer) Tokenize() ([]Token, error) {
	var tokens []Token
	for {
		tok, err := l.NextToken()
		if err != nil {
			return nil, err
		}
		tokens = append(tokens, tok)
		if tok.Kind == TokenEOF {
			return tokens, nil
		}
	}
}

// NextToken returns the next non-whitespace, non-comment token.
func (l *Lexer) NextToken() (Token, error) {
	l.skipWhitespaceAndComments()

	if l.offset >= len(l.src) {
		return Token{Kind: TokenEOF, Pos: l.pos()}, nil
	}

	pos := l.pos()
	ch := l.src[l.offset]

	switch ch {
	case '.':
		l.advance()
		return Token{Kind: TokenDot, Literal: ".", Pos: pos}, nil
	case ',':
		l.advance()
		return Token{Kind: TokenComma, Literal: ",", Pos: pos}, nil
	case ';':
		l.advance()
		return Token{Kind: TokenSemicolon, Literal: ";", Pos: pos}, nil
	case '(':
		l.advance()
		return Token{Kind: TokenLParen, Literal: "(", Pos: pos}, nil
	case ')':
		l.advance()
		return Token{Kind: TokenRParen, Literal: ")", Pos: pos}, nil
	case '{':
		l.advance()
		return Token{Kind: TokenLBrace, Literal: "{", Pos: pos}, nil
	case '}':
		l.advance()
		return Token{Kind: TokenRBrace, Literal: "}", Pos: pos}, nil
	case '+':
		l.advance()
		return Token{Kind: TokenPlus, Literal: "+", Pos: pos}, nil
	case '-':
		l.advance()
		return Token{Kind: TokenMinus, Literal: "-", Pos: pos}, nil
	case '*':
		l.advance()
		return Token{Kind: TokenStar, Literal: "*", Pos: pos}, nil
	case '/':
		l.advance()
		return Token{Kind: TokenSlash, Literal: "/", Pos: pos}, nil
	case '"':
		return l.readString(pos)
	}

	if isDigit(ch) {
		return l.readDecimal(pos)
	}
	if isIdentStart(ch) {
		return l.readIdentOrKeyword(pos), nil
	}

	return Token{}, &SyntaxError{
		File:    l.file,
		Pos:     pos,
		Message: fmt.Sprintf("unexpected character %q", ch),
	}
}

func (l *Lexer) pos() Position {
	return Position{Line: l.line, Column: l.col}
}

func (l *Lexer) advance() byte {
	ch := l.src[l.offset]
	l.offset++
	if ch == '\n' {
		l.line++
		l.col = 1
	} else {
		l.col++
	}
	return ch
}

func (l *Lexer) peek() byte {
	if l.offset >= len(l.src) {
		return 0
	}
	return l.src[l.offset]
}

func (l *Lexer) peekNext() byte {
	if l.offset+1 >= len(l.src) {
		return 0
	}
	return l.src[l.offset+1]
}

func (l *Lexer) skipWhitespaceAndComments() {
	for l.offset < len(l.src) {
		ch := l.peek()
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
			l.advance()
			continue
		}
		if ch == '/' && l.peekNext() == '/' {
			for l.offset < len(l.src) && l.peek() != '\n' {
				l.advance()
			}
			continue
		}
		break
	}
}

func (l *Lexer) readString(startPos Position) (Token, error) {
	l.advance() // consume opening '"'
	var b strings.Builder
	for l.offset < len(l.src) {
		ch := l.advance()
		if ch == '"' {
			return Token{Kind: TokenString, Literal: b.String(), Pos: startPos}, nil
		}
		if ch == '\n' {
			return Token{}, &SyntaxError{
				File:    l.file,
				Pos:     startPos,
				Message: "unterminated string literal",
			}
		}
		if ch == '\\' {
			if l.offset >= len(l.src) {
				return Token{}, &SyntaxError{
					File:    l.file,
					Pos:     startPos,
					Message: "unterminated escape sequence in string literal",
				}
			}
			esc := l.advance()
			switch esc {
			case '"':
				b.WriteByte('"')
			case '\\':
				b.WriteByte('\\')
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			default:
				return Token{}, &SyntaxError{
					File:    l.file,
					Pos:     l.pos(),
					Message: fmt.Sprintf("unsupported escape sequence \\%c", esc),
				}
			}
			continue
		}
		b.WriteByte(ch)
	}
	return Token{}, &SyntaxError{
		File:    l.file,
		Pos:     startPos,
		Message: "unterminated string literal",
	}
}

func (l *Lexer) readDecimal(startPos Position) (Token, error) {
	start := l.offset
	for l.offset < len(l.src) && isDigit(l.peek()) {
		l.advance()
	}
	if l.peek() == '.' && isDigit(l.peekNext()) {
		l.advance() // consume '.'
		for l.offset < len(l.src) && isDigit(l.peek()) {
			l.advance()
		}
	}
	// Reject scientific/float notation (e.g., 1e5) per DOL Invariant 2.3.
	if l.peek() == 'e' || l.peek() == 'E' {
		return Token{}, &SyntaxError{
			File:    l.file,
			Pos:     startPos,
			Message: "scientific float notation is prohibited in DOL; use exact fixed-point decimals",
		}
	}
	return Token{
		Kind:    TokenDecimal,
		Literal: l.src[start:l.offset],
		Pos:     startPos,
	}, nil
}

func (l *Lexer) readIdentOrKeyword(startPos Position) Token {
	start := l.offset
	for l.offset < len(l.src) && isIdentPart(l.peek()) {
		l.advance()
	}
	lit := l.src[start:l.offset]
	switch lit {
	case "import":
		return Token{Kind: TokenImport, Literal: lit, Pos: startPos}
	case "as":
		return Token{Kind: TokenAs, Literal: lit, Pos: startPos}
	case "true", "false":
		return Token{Kind: TokenBool, Literal: lit, Pos: startPos}
	default:
		return Token{Kind: TokenIdent, Literal: lit, Pos: startPos}
	}
}

func isDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func isIdentStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_' || unicode.IsLetter(rune(b))
}

func isIdentPart(b byte) bool {
	return isIdentStart(b) || isDigit(b)
}
