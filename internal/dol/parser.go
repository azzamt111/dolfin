package dol

import (
	"fmt"
	"os"
)

var prohibitedKeywords = map[string]string{
	"func":     "user-defined functions are prohibited in DOL (Invariant 2.1)",
	"function": "user-defined functions are prohibited in DOL (Invariant 2.1)",
	"for":      "loops are prohibited in DOL (Invariant 2.1)",
	"while":    "loops are prohibited in DOL (Invariant 2.1)",
	"if":       "imperative if/else branching is prohibited in DOL; use declarative .match() or .onFail() (Invariant 2.1)",
	"else":     "imperative if/else branching is prohibited in DOL (Invariant 2.1)",
	"class":    "classes and composite structs are prohibited in DOL (Invariant 2.1)",
	"struct":   "custom structs are prohibited in DOL (Invariant 2.1)",
	"var":      "mutable variables are prohibited in DOL; use .forwardAs(<ident>) (Invariant 2.2)",
	"let":      "variable declarations are prohibited in DOL; use .forwardAs(<ident>) (Invariant 2.2)",
	"const":    "variable declarations are prohibited in DOL; use .forwardAs(<ident>) (Invariant 2.2)",
	"return":   "return statements are prohibited in DOL; use .render() or .forwardToElement(<id>)",
}

// Parser parses lexed DOL tokens into a File AST.
type Parser struct {
	file   string
	tokens []Token
	pos    int
}

// Parse lexes and parses DOL source text into an AST File.
func Parse(filePath, src string) (*File, error) {
	tokens, err := NewLexer(filePath, src).Tokenize()
	if err != nil {
		return nil, err
	}
	p := &Parser{
		file:   filePath,
		tokens: tokens,
	}
	return p.parseFile()
}

// ParseFile reads and parses a .dol file from disk.
func ParseFile(filePath string) (*File, error) {
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return nil, fmt.Errorf("dol parse: failed to read %q: %w", filePath, err)
	}
	return Parse(filePath, string(raw))
}

func (p *Parser) parseFile() (*File, error) {
	f := &File{Path: p.file}

	// Parse leading import declarations.
	for p.cur().Kind == TokenImport {
		imp, err := p.parseImport()
		if err != nil {
			return nil, err
		}
		f.Imports = append(f.Imports, imp)
	}

	// Parse one or more top-level element hooks.
	for p.cur().Kind != TokenEOF {
		if p.cur().Kind == TokenImport {
			return nil, p.errAt(p.cur().Pos, "import declarations must appear at the top of the .dol file")
		}
		if err := p.checkProhibitedKeyword(p.cur()); err != nil {
			return nil, err
		}
		hook, err := p.parseElementHook()
		if err != nil {
			return nil, err
		}
		f.Hooks = append(f.Hooks, hook)
	}

	if len(f.Hooks) == 0 {
		return nil, p.errAt(p.cur().Pos, "expected at least one element.get(...).onRender/onClick hook")
	}

	return f, nil
}

func (p *Parser) parseImport() (ImportDecl, error) {
	startTok := p.advance() // consume 'import'
	modTok, err := p.expect(TokenIdent, "module name after 'import'")
	if err != nil {
		return ImportDecl{}, err
	}

	decl := ImportDecl{
		Pos:    startTok.Pos,
		Module: modTok.Literal,
	}

	if p.cur().Kind == TokenAs {
		p.advance() // consume 'as'
		aliasTok, err := p.expect(TokenIdent, "alias identifier after 'as'")
		if err != nil {
			return ImportDecl{}, err
		}
		decl.Alias = aliasTok.Literal
	}

	// Optional trailing semicolon on import statements.
	if p.cur().Kind == TokenSemicolon {
		p.advance()
	}

	return decl, nil
}

func (p *Parser) parseElementHook() (ElementHook, error) {
	recvTok, err := p.expect(TokenIdent, "element module identifier (e.g. 'element')")
	if err != nil {
		return ElementHook{}, err
	}
	if _, err := p.expect(TokenDot, "'.' after element identifier"); err != nil {
		return ElementHook{}, err
	}
	getTok, err := p.expect(TokenIdent, "'get'")
	if err != nil {
		return ElementHook{}, err
	}
	if getTok.Literal != "get" {
		return ElementHook{}, p.errAt(getTok.Pos, fmt.Sprintf("expected 'get' after '%s.', got %q", recvTok.Literal, getTok.Literal))
	}
	if _, err := p.expect(TokenLParen, "'(' after 'get'"); err != nil {
		return ElementHook{}, err
	}
	idTok, err := p.expect(TokenString, "element ID string literal")
	if err != nil {
		return ElementHook{}, err
	}
	if _, err := p.expect(TokenRParen, "')' after element ID"); err != nil {
		return ElementHook{}, err
	}

	hook := ElementHook{
		Pos:       recvTok.Pos,
		Receiver:  recvTok.Literal,
		ElementID: idTok.Literal,
	}

	if _, err := p.expect(TokenDot, "'.' before hook or form flag"); err != nil {
		return ElementHook{}, err
	}
	nextTok, err := p.expect(TokenIdent, "'onRender', 'onClick', or 'form'")
	if err != nil {
		return ElementHook{}, err
	}

	// Optional .form("<form_id>") before .onClick(...)
	if nextTok.Literal == "form" {
		if _, err := p.expect(TokenLParen, "'(' after 'form'"); err != nil {
			return ElementHook{}, err
		}
		formTok, err := p.expect(TokenString, "form ID string literal")
		if err != nil {
			return ElementHook{}, err
		}
		if _, err := p.expect(TokenRParen, "')' after form ID"); err != nil {
			return ElementHook{}, err
		}
		hook.FormID = formTok.Literal

		if _, err := p.expect(TokenDot, "'.' after form(...)"); err != nil {
			return ElementHook{}, err
		}
		nextTok, err = p.expect(TokenIdent, "'onClick' after form(...)")
		if err != nil {
			return ElementHook{}, err
		}
	}

	if nextTok.Literal != "onRender" && nextTok.Literal != "onClick" {
		if nextTok.Literal == "onSubmit" {
			return ElementHook{}, p.errAt(nextTok.Pos, `unsupported hook "onSubmit": DOL-Fin does not use onSubmit; use .form("<form_id>").onClick(() { ... }); on the button`)
		}
		return ElementHook{}, p.errAt(nextTok.Pos, fmt.Sprintf("unsupported hook %q: expected \"onRender\" or \"onClick\"", nextTok.Literal))
	}
	hook.HookName = nextTok.Literal

	// Parse `(() { <statements> });`
	if _, err := p.expect(TokenLParen, fmt.Sprintf("'(' after '%s'", hook.HookName)); err != nil {
		return ElementHook{}, err
	}
	if _, err := p.expect(TokenLParen, "'(' starting handler block '() {'"); err != nil {
		return ElementHook{}, err
	}
	if _, err := p.expect(TokenRParen, "')' closing empty handler parameter list '() {'"); err != nil {
		return ElementHook{}, err
	}
	if _, err := p.expect(TokenLBrace, "'{' starting pipeline block"); err != nil {
		return ElementHook{}, err
	}

	for p.cur().Kind != TokenRBrace && p.cur().Kind != TokenEOF {
		if err := p.checkProhibitedKeyword(p.cur()); err != nil {
			return ElementHook{}, err
		}
		stmtPos := p.cur().Pos
		expr, err := p.parseExpr()
		if err != nil {
			return ElementHook{}, err
		}
		if _, err := p.expect(TokenSemicolon, "';' terminating pipeline statement"); err != nil {
			return ElementHook{}, err
		}
		hook.Statements = append(hook.Statements, PipelineStmt{
			Pos:  stmtPos,
			Expr: expr,
		})
	}

	if _, err := p.expect(TokenRBrace, "'}' closing pipeline block"); err != nil {
		return ElementHook{}, err
	}
	if _, err := p.expect(TokenRParen, fmt.Sprintf("')' closing %s(...)", hook.HookName)); err != nil {
		return ElementHook{}, err
	}
	if _, err := p.expect(TokenSemicolon, fmt.Sprintf("';' terminating %s(() { ... });", hook.HookName)); err != nil {
		return ElementHook{}, err
	}

	return hook, nil
}

func (p *Parser) parseExpr() (Expr, error) {
	return p.parseAddSub()
}

func (p *Parser) parseAddSub() (Expr, error) {
	left, err := p.parseMulDiv()
	if err != nil {
		return nil, err
	}
	for p.cur().Kind == TokenPlus || p.cur().Kind == TokenMinus {
		opTok := p.advance()
		right, err := p.parseMulDiv()
		if err != nil {
			return nil, err
		}
		left = &BinaryExpr{
			Pos:   opTok.Pos,
			Left:  left,
			Op:    opTok.Kind,
			Right: right,
		}
	}
	return left, nil
}

func (p *Parser) parseMulDiv() (Expr, error) {
	left, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	for p.cur().Kind == TokenStar || p.cur().Kind == TokenSlash {
		opTok := p.advance()
		right, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		left = &BinaryExpr{
			Pos:   opTok.Pos,
			Left:  left,
			Op:    opTok.Kind,
			Right: right,
		}
	}
	return left, nil
}

func (p *Parser) parseUnary() (Expr, error) {
	if p.cur().Kind == TokenMinus || p.cur().Kind == TokenPlus {
		opTok := p.advance()
		x, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		return &UnaryExpr{Pos: opTok.Pos, Op: opTok.Kind, X: x}, nil
	}
	return p.parseChain()
}

func (p *Parser) parseChain() (Expr, error) {
	root, err := p.parsePrimary()
	if err != nil {
		return nil, err
	}
	if p.cur().Kind != TokenDot {
		return root, nil
	}

	chain := &ChainExpr{
		Pos:  root.Position(),
		Root: root,
	}

	for p.cur().Kind == TokenDot {
		p.advance() // consume '.'
		nameTok, err := p.expect(TokenIdent, "property or method identifier after '.'")
		if err != nil {
			return nil, err
		}
		if p.cur().Kind == TokenLParen {
			p.advance() // consume '('
			var args []Expr
			if p.cur().Kind != TokenRParen {
				for {
					arg, err := p.parseExpr()
					if err != nil {
						return nil, err
					}
					args = append(args, arg)
					if p.cur().Kind != TokenComma {
						break
					}
					p.advance() // consume ','
					// Allow optional trailing comma inside multi-line calls like .match(...,)
					if p.cur().Kind == TokenRParen {
						break
					}
				}
			}
			if _, err := p.expect(TokenRParen, fmt.Sprintf("')' closing call .%s(...)", nameTok.Literal)); err != nil {
				return nil, err
			}
			chain.Steps = append(chain.Steps, &CallStep{
				Pos:  nameTok.Pos,
				Name: nameTok.Literal,
				Args: args,
			})
		} else {
			chain.Steps = append(chain.Steps, &PropStep{
				Pos:  nameTok.Pos,
				Name: nameTok.Literal,
			})
		}
	}

	return chain, nil
}

func (p *Parser) parsePrimary() (Expr, error) {
	tok := p.cur()
	switch tok.Kind {
	case TokenIdent:
		if err := p.checkProhibitedKeyword(tok); err != nil {
			return nil, err
		}
		p.advance()
		return &IdentExpr{Pos: tok.Pos, Name: tok.Literal}, nil
	case TokenString:
		p.advance()
		return &StringLit{Pos: tok.Pos, Value: tok.Literal}, nil
	case TokenDecimal:
		p.advance()
		return &DecimalLit{Pos: tok.Pos, Raw: tok.Literal}, nil
	case TokenBool:
		p.advance()
		return &BoolLit{Pos: tok.Pos, Value: tok.Literal == "true"}, nil
	case TokenLParen:
		p.advance()
		inner, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(TokenRParen, "')' closing parenthesized expression"); err != nil {
			return nil, err
		}
		return inner, nil
	default:
		return nil, p.errAt(tok.Pos, fmt.Sprintf("unexpected token %s (%q) in expression", tok.Kind, tok.Literal))
	}
}

func (p *Parser) checkProhibitedKeyword(tok Token) error {
	if tok.Kind != TokenIdent {
		return nil
	}
	if reason, bad := prohibitedKeywords[tok.Literal]; bad {
		return p.errAt(tok.Pos, fmt.Sprintf("prohibited keyword %q: %s", tok.Literal, reason))
	}
	return nil
}

func (p *Parser) cur() Token {
	if p.pos >= len(p.tokens) {
		return Token{Kind: TokenEOF}
	}
	return p.tokens[p.pos]
}

func (p *Parser) advance() Token {
	tok := p.cur()
	if p.pos < len(p.tokens) {
		p.pos++
	}
	return tok
}

func (p *Parser) expect(kind TokenKind, desc string) (Token, error) {
	tok := p.cur()
	if tok.Kind != kind {
		return Token{}, p.errAt(tok.Pos, fmt.Sprintf("expected %s, got %s (%q)", desc, tok.Kind, tok.Literal))
	}
	return p.advance(), nil
}

func (p *Parser) errAt(pos Position, msg string) error {
	return &SyntaxError{
		File:    p.file,
		Pos:     pos,
		Message: msg,
	}
}
