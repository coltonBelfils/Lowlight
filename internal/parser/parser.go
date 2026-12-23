// Package parser implements a recursive-descent and Pratt expression parser for Lowlight v1.0.
package parser

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"lowlight/internal/ast"
	"lowlight/internal/diag"
	"lowlight/internal/lexer"
	"lowlight/internal/token"
)

// Parser parses a slice of tokens into an ast.File.
type Parser struct {
	file                  string
	toks                  []token.Token
	pos                   int
	rep                   *diag.Reporter
	inMatchArm            int   // > 0 when parsing the body of a `match` arm (for contextual `default:` detection)
	matchStack            []int // stack of scrutinee counts for enclosing match expressions
	suppressTopLabelColon bool  // true at top level of `[...]`/`#[...]`, map keys, or match patterns/conditions before `:`
	depth                 int   // current nesting of expressions, types, blocks, and patterns
	tooDeep               bool  // the nesting limit was hit; parsing has skipped to EOF
}

// maxNestDepth bounds how deeply expressions, types, blocks, and patterns may nest. Deeper input
// gets one clean error instead of overflowing the stack here or in later recursive passes.
const maxNestDepth = 512

// enterNest counts one level of nesting and reports whether the limit has been passed. On the
// first overrun it reports the error and skips to EOF so the unwinding callers add no cascade.
// Callers always `defer p.leaveNest()`.
func (p *Parser) enterNest() bool {
	p.depth++
	if p.depth <= maxNestDepth && !p.tooDeep {
		return false
	}
	if !p.tooDeep {
		p.tooDeep = true
		p.rep.ErrorWithHint(p.cur().Span, fmt.Sprintf("nested too deeply (more than %d levels)", maxNestDepth),
			"split the expression, type, or block into smaller named pieces")
		p.pos = len(p.toks) - 1
		// Every caller still unwinding would now report its own missing closer at EOF; send
		// those to a reporter nobody reads so the nesting error stands alone.
		p.rep = diag.NewReporter()
	}
	return true
}

func (p *Parser) leaveNest() { p.depth-- }

// funcKeyword consumes `fn` or `cl` before a function literal's or type's parameter list and
// reports whether it was `cl`. Without either, it reports the error and parses on as a closure.
func (p *Parser) funcKeyword(what string) bool {
	switch p.cur().Kind {
	case token.KwFn:
		p.advance()
		return false
	case token.KwCl:
		p.advance()
		return true
	}
	p.missingFuncKeyword(what)
	return true
}

// declFuncKeyword consumes the `fn` that starts a method, extern function, or interface method
// signature, which is always a function rather than a closure.
func (p *Parser) declFuncKeyword(what string) {
	switch p.cur().Kind {
	case token.KwFn:
		p.advance()
		return
	case token.KwCl:
		tk := p.advance()
		p.rep.Errorf(tk.Span, "a %s is written `fn(...)`: it can't capture variables, so it isn't a closure (`cl`)", what)
		return
	}
	p.missingFuncKeyword(what)
}

// missingFuncKeyword reports a function literal, type, or signature written without `fn`/`cl`.
func (p *Parser) missingFuncKeyword(what string) {
	p.rep.ErrorWithHint(p.cur().Span, fmt.Sprintf("a %s starts with `fn` or `cl`", what),
		"write `fn(...)` for a function that captures nothing, or `cl(...)` for a closure")
}

// ParseFile lexes and parses a Lowlight source string into an AST.
func ParseFile(filename, src string, rep *diag.Reporter) *ast.File {
	f, _ := ParseFileWithComments(filename, src, rep)
	return f
}

// ParseFileWithComments lexes and parses a Lowlight source string into an AST
// while returning all non-doc and doc comments preserved by the lexer.
func ParseFileWithComments(filename, src string, rep *diag.Reporter) (*ast.File, []lexer.Comment) {
	rep.AddSource(filename, src)
	toks, comments := lexer.LexWithComments(filename, src, rep)
	p := &Parser{
		file: filename,
		toks: toks,
		rep:  rep,
	}
	f := p.parseFile()
	attachDocComments(f, comments)
	return f, comments
}

func (p *Parser) cur() token.Token {
	if p.pos >= len(p.toks) {
		return p.toks[len(p.toks)-1]
	}
	return p.toks[p.pos]
}

func (p *Parser) peekAt(delta int) token.Token {
	idx := p.pos + delta
	if idx < 0 {
		idx = 0
	}
	if idx >= len(p.toks) {
		return p.toks[len(p.toks)-1]
	}
	return p.toks[idx]
}

func (p *Parser) advance() token.Token {
	tk := p.cur()
	if p.pos < len(p.toks)-1 {
		p.pos++
	}
	return tk
}

func (p *Parser) match(kinds ...token.Kind) (token.Token, bool) {
	c := p.cur()
	for _, k := range kinds {
		if c.Kind == k {
			return p.advance(), true
		}
	}
	return token.Token{}, false
}

func (p *Parser) expect(k token.Kind, context string) token.Token {
	if p.cur().Kind == k {
		return p.advance()
	}
	got := p.cur()
	if k == token.Colon && got.Kind == token.LBrace {
		p.rep.Report(diag.Diagnostic{
			Severity: diag.Error,
			Span:     got.Span,
			Message:  fmt.Sprintf("expected %s %s, got %s (%q)", k.String(), context, got.Kind.String(), got.Text),
			Hint:     "Lowlight requires `:` before `{` blocks",
			Data:     map[string]string{"kind": "insert_colon"},
		})
	} else {
		p.rep.Errorf(got.Span, "expected %s %s, got %s (%q)", k.String(), context, got.Kind.String(), got.Text)
	}
	// Preserve boundary/clause tokens so enclosing rules and subsequent
	// declarations can still recover instead of cascading across the file.
	if isSyncToken(got.Kind) {
		return token.Token{Kind: k, Span: diag.Span{Start: got.Span.Start, End: got.Span.Start}}
	}
	return p.advance()
}

func isSyncToken(k token.Kind) bool {
	switch k {
	case token.EOF,
		token.Semi,
		token.Comma,
		token.Colon,
		token.Assign,
		token.LParen,
		token.RParen,
		token.LBracket,
		token.RBracket,
		token.HashBrack,
		token.PlusBrack,
		token.LBrace,
		token.RBrace,
		token.At,
		token.InterpMid,
		token.InterpEnd,
		token.KwImport,
		token.KwExtern,
		token.KwFn,
		token.KwCl,
		token.KwDefine,
		token.KwStruct,
		token.KwEnum,
		token.KwInterface,
		token.KwBind,
		token.KwConst,
		token.KwLet,
		token.KwComptime,
		token.KwIf,
		token.KwElse,
		token.KwFor,
		token.KwWhile,
		token.KwIn,
		token.KwMatch,
		token.KwWhen,
		token.KwFunc,
		token.KwAs,
		token.KwUnsafe,
		token.KwUnpack:
		return true
	default:
		return false
	}
}

func (p *Parser) skipSemis() {
	for p.cur().Kind == token.Semi {
		p.advance()
	}
}

func (p *Parser) checkTrailingComma(openTok, closeTok token.Token, itemCount int, lastItemEnd diag.Pos, hadTrailingComma bool, what string) {
	if closeTok.Text == "" || itemCount < 2 {
		return
	}
	if closeTok.Span.Start.Line > openTok.Span.Start.Line && closeTok.Span.Start.Line > lastItemEnd.Line && !hadTrailingComma {
		p.rep.ErrorWithHint(
			diag.Span{Start: lastItemEnd, End: lastItemEnd},
			"missing trailing comma in multiline "+what,
			"multiline [...] and (...) lists with 2 or more items require a trailing comma on the final item",
		)
	}
}

// -----------------------------------------------------------------------------
// File & Top-Level Declarations
// -----------------------------------------------------------------------------

func (p *Parser) parseFile() *ast.File {
	start := p.cur().Span.Start
	var decls []ast.Decl
	p.skipSemis()
	for p.cur().Kind != token.EOF {
		d := p.parseTopDecl()
		if d != nil {
			decls = append(decls, d)
		}
		p.skipSemis()
	}
	end := p.cur().Span.End
	return &ast.File{
		Path:  p.file,
		Decls: decls,
		Span:  diag.Span{Start: start, End: end},
	}
}

func (p *Parser) parseAttributes() []ast.Attribute {
	var attrs []ast.Attribute
	for p.cur().Kind == token.At {
		atTok := p.advance() // consume '@'
		nameTok := p.expect(token.Ident, "attribute name after `@`")
		var args []string
		end := nameTok.Span.End
		if p.cur().Kind == token.LParen {
			p.advance() // consume '('
			parseAttrVal := func() string {
				switch p.cur().Kind {
				case token.StringLit:
					return p.advance().Text
				case token.Ident:
					var sb strings.Builder
					sb.WriteString(p.advance().Text)
					for p.cur().Kind == token.Dot && p.peekAt(1).Kind == token.Ident {
						p.advance() // consume '.'
						sb.WriteByte('.')
						sb.WriteString(p.advance().Text)
					}
					return sb.String()
				case token.Minus:
					if p.peekAt(1).Kind == token.IntLit || p.peekAt(1).Kind == token.FloatLit {
						p.advance()
						return "-" + p.advance().Text
					}
					return p.advance().Text
				default:
					return p.advance().Text
				}
			}
			for {
				p.skipSemis()
				if p.cur().Kind == token.RParen || p.cur().Kind == token.EOF {
					break
				}
				var argVal string
				if p.cur().Kind == token.Ident && p.peekAt(1).Kind == token.Colon {
					key := p.advance().Text
					p.advance() // consume ':'
					p.skipSemis()
					if p.cur().Kind != token.EOF && p.cur().Kind != token.RParen && p.cur().Kind != token.Comma {
						argVal = key + ": " + parseAttrVal()
					} else {
						p.rep.Errorf(p.cur().Span, "expected value after `%s:` in `@%s` attribute", key, nameTok.Text)
						argVal = key + ":"
					}
				} else {
					argVal = parseAttrVal()
				}
				if p.cur().Kind == token.KwWhen {
					argVal += p.parseAttrCondition(nameTok.Text)
				}
				args = append(args, argVal)
				p.skipSemis()
				if p.cur().Kind == token.Comma {
					p.advance()
				} else {
					break
				}
			}
			p.skipSemis()
			rParen := p.expect(token.RParen, "to close attribute argument list")
			end = rParen.Span.End
		}
		attrs = append(attrs, ast.Attribute{
			Name: nameTok.Text,
			Args: args,
			Span: diag.Span{Start: atTok.Span.Start, End: end},
		})
		p.skipSemis()
	}
	return attrs
}

// parseAttrCondition parses the ` when T: A + B` after an `@unsafe_guarantee` property and returns
// it in that canonical spelling.
func (p *Parser) parseAttrCondition(attr string) string {
	when := p.advance()
	if attr != "unsafe_guarantee" {
		p.rep.Errorf(when.Span, "`when` is only allowed in `@unsafe_guarantee`, not `@%s`", attr)
	}
	out := " when " + p.expect(token.Ident, "type parameter name after `when`").Text
	p.expect(token.Colon, "after the type parameter name")
	out += ": " + p.expect(token.Ident, "type property").Text
	for p.cur().Kind == token.Plus {
		p.advance()
		out += " + " + p.expect(token.Ident, "type property").Text
	}
	return out
}

func (p *Parser) parseTopDecl() ast.Decl {
	attrs := p.parseAttributes()
	var decl ast.Decl
	switch p.cur().Kind {
	case token.KwImport:
		decl = p.parseImportDecl()
	case token.KwExtern:
		decl = p.parseExternDecl()
	case token.KwDefine:
		decl = p.parseDefineDecl()
	case token.KwBind, token.KwConst, token.KwLet:
		decl = p.parseTopVarOrMethodDecl()
	case token.KwComptime:
		if len(attrs) > 0 {
			p.rep.Errorf(attrs[0].Span, "attributes cannot be attached directly to a top-level `comptime if` or `comptime assert`; place attributes on declarations inside `comptime if`")
			attrs = nil
		}
		if nx := p.peekAt(1); nx.Kind == token.Ident && nx.Text == "assert" {
			decl = p.parseTopComptimeAssertDecl()
		} else {
			decl = p.parseTopComptimeIfDecl()
		}
	default:
		if len(attrs) > 0 {
			p.rep.Errorf(attrs[0].Span, "attributes must be attached to a declaration (`define`, `bind`, `const`, `let`, `extern`, or `import`)")
		}
		bad := p.advance()
		p.rep.Errorf(bad.Span, "expected top-level declaration (`import`, `extern`, `define`, `bind`, `const`, `let`, or `comptime`), got %s (%q)", bad.Kind.String(), bad.Text)
		p.syncToStmtBoundary()
		return nil
	}
	if len(attrs) > 0 && decl != nil {
		if ad, ok := decl.(ast.AttributedDecl); ok {
			ad.SetAttributes(attrs)
		}
	}
	return decl
}

func (p *Parser) parseTopComptimeAssertDecl() ast.Decl {
	kw := p.expect(token.KwComptime, "in top-level `comptime assert`")
	call := p.parseExpr()
	span := diag.Span{Start: kw.Span.Start, End: call.GetSpan().End}
	if c, ok := call.(*ast.CallExpr); ok {
		if id, ok := c.Callee.(*ast.IdentExpr); ok && id.Name == "assert" {
			return &ast.TopComptimeAssertDecl{Call: call, Span: span}
		}
	}
	p.rep.Errorf(span, "expected `assert(cond)` or `assert(cond, message)` after top-level `comptime`")
	return nil
}

func (p *Parser) parseTopComptimeIfDecl() *ast.TopComptimeIfDecl {
	startTok := p.expect(token.KwComptime, "in top-level `comptime if`")
	if p.cur().Kind != token.KwIf {
		p.rep.Errorf(p.cur().Span, "expected `if` or `assert` after top-level `comptime`")
		p.syncToStmtBoundary()
		return &ast.TopComptimeIfDecl{Span: startTok.Span}
	}
	return p.parseTopComptimeIfBody(startTok.Span.Start)
}

func (p *Parser) parseTopComptimeIfBody(startPos diag.Pos) *ast.TopComptimeIfDecl {
	p.expect(token.KwIf, "in top-level `comptime if`")
	p.expect(token.LParen, "after `comptime if`")
	cond := p.parseExpr()
	p.expect(token.RParen, "closing `comptime if (...)` condition")
	p.expect(token.Colon, "before `comptime if` declaration body")

	thenDecls, thenBraced, thenSpan, endPos := p.parseTopComptimeDeclsBranch()
	node := &ast.TopComptimeIfDecl{
		Cond:       cond,
		ThenDecls:  thenDecls,
		ThenBraced: thenBraced,
		ThenSpan:   thenSpan,
		Span:       diag.Span{Start: startPos, End: endPos},
	}

	if p.cur().Kind == token.KwElse {
		p.advance() // `else`
		if p.cur().Kind == token.KwComptime {
			ctTok := p.advance()
			node.ElseIf = p.parseTopComptimeIfBody(ctTok.Span.Start)
			node.Span.End = node.ElseIf.Span.End
		} else if p.cur().Kind == token.KwIf {
			p.rep.ErrorWithHint(
				p.cur().Span,
				"expected `else comptime if` in top-level compile-time conditional chain",
				"write `else comptime if (...)` to continue a `comptime if` chain",
			)
			node.ElseIf = p.parseTopComptimeIfBody(p.cur().Span.Start)
			node.Span.End = node.ElseIf.Span.End
		} else {
			p.expect(token.Colon, "after `else`")
			elseDecls, elseBraced, elseSpan, elseEnd := p.parseTopComptimeDeclsBranch()
			node.ElseDecls = elseDecls
			node.ElseBraced = elseBraced
			node.ElseSpan = elseSpan
			node.HasElse = true
			node.Span.End = elseEnd
		}
	}
	return node
}

func (p *Parser) parseTopComptimeDeclsBranch() ([]ast.Decl, bool, diag.Span, diag.Pos) {
	if p.cur().Kind == token.LBrace {
		openBrace := p.advance() // `{`
		p.skipSemis()
		var decls []ast.Decl
		for p.cur().Kind != token.RBrace && p.cur().Kind != token.EOF {
			prevPos := p.pos
			d := p.parseTopDecl()
			if d != nil {
				decls = append(decls, d)
			} else if p.pos == prevPos {
				p.advance()
			}
			p.skipSemis()
		}
		closeBrace := p.expect(token.RBrace, "closing `comptime if` block `}`")
		sp := diag.Span{Start: openBrace.Span.Start, End: closeBrace.Span.End}
		return decls, true, sp, closeBrace.Span.End
	}
	d := p.parseTopDecl()
	if d == nil {
		pos := p.cur().Span.Start
		return nil, false, diag.Span{Start: pos, End: pos}, pos
	}
	sp := d.GetSpan()
	return []ast.Decl{d}, false, sp, sp.End
}

func (p *Parser) syncToStmtBoundary() {
	for p.cur().Kind != token.EOF && p.cur().Kind != token.Semi && p.cur().Kind != token.RBrace {
		p.advance()
	}
}

func (p *Parser) parseImportDecl() *ast.ImportDecl {
	kw := p.expect(token.KwImport, "in import")
	pathTok := p.expect(token.StringLit, "after `import`")
	alias := ""
	end := pathTok.Span.End
	if _, ok := p.match(token.KwAs); ok {
		alTok := p.expect(token.Ident, "after `as` in import")
		alias = alTok.Text
		end = alTok.Span.End
	}
	return &ast.ImportDecl{
		Path:  pathTok.Text,
		Alias: alias,
		Span:  diag.Span{Start: kw.Span.Start, End: end},
	}
}

func (p *Parser) parseExternDecl() ast.Decl {
	kw := p.expect(token.KwExtern, "in extern")
	if p.cur().Kind == token.StringLit && p.peekAt(1).Kind != token.KwAs {
		hdr := p.advance()
		return &ast.ExternHeaderDecl{
			Header: hdr.Text,
			Span:   diag.Span{Start: kw.Span.Start, End: hdr.Span.End},
		}
	}
	var nameTok token.Token
	if p.cur().Kind == token.Ident || p.cur().Kind == token.StringLit || (p.cur().Kind >= token.KwLet && p.cur().Kind <= token.KwImport) {
		nameTok = p.advance()
	} else {
		nameTok = p.expect(token.Ident, "function name after `extern`")
	}
	alias := ""
	if _, ok := p.match(token.KwAs); ok {
		alias = p.expect(token.Ident, "alias identifier after `as`").Text
	} else if nameTok.Kind >= token.KwLet && nameTok.Kind <= token.KwImport {
		p.rep.Errorf(nameTok.Span, "reserved keyword %q requires an alias: `extern %s as <alias>: ...`", nameTok.Text, nameTok.Text)
	}
	p.expect(token.Colon, "after extern function name")
	p.declFuncKeyword("extern function")
	params, endPos := p.parseParamList(true)
	var ret ast.TypeExpr
	if p.canStartSigReturnType(false) {
		ret = p.parseRetType()
		endPos = ret.GetSpan().End
	}
	return &ast.ExternFnDecl{
		Name:   nameTok.Text,
		Alias:  alias,
		Params: params,
		Ret:    ret,
		Span:   diag.Span{Start: kw.Span.Start, End: endPos},
	}
}

func (p *Parser) parseDefineDecl() ast.Decl {
	kw := p.expect(token.KwDefine, "in define")
	packed := false
	if p.cur().Kind == token.Ident && p.cur().Text == "packed" && p.peekAt(1).Kind == token.Ident {
		packed = true
		p.advance()
	}

	nameTok := p.expect(token.Ident, "type name after `define`")
	var tparams []ast.TypeParam
	if p.cur().Kind == token.LBracket && p.looksLikeTypeParamsInDefine() {
		tparams = p.parseTypeParams()
	}

	// `scoped` is contextual: `define Name[T] scoped struct [...]` marks a borrowing type (§7.6).
	scoped := false
	if p.cur().Kind == token.Ident && p.cur().Text == "scoped" && p.defineKindAt(1) {
		scoped = true
		p.advance()
	}

	// `result` is contextual: `define Name[T] result [...]`.
	if p.cur().Kind == token.Ident && p.cur().Text == "result" && p.peekAt(1).Kind == token.LBracket {
		return markScoped(p.parseEnumBody(kw, nameTok, tparams, packed, true), scoped)
	}
	if scoped && p.cur().Kind != token.KwStruct && p.cur().Kind != token.KwEnum {
		p.rep.Errorf(p.cur().Span, "only a struct, enum, or result can be declared `scoped`")
	}

	switch p.cur().Kind {
	case token.KwStruct:
		p.advance()
		openBr := p.expect(token.LBracket, "after `struct`")
		var fields []ast.StructField
		var lastEnd diag.Pos
		hadComma := false
		for p.cur().Kind != token.RBracket && p.cur().Kind != token.EOF {
			fAttrs := p.parseAttributes()
			if len(fAttrs) > 0 && (p.cur().Kind == token.RBracket || p.cur().Kind == token.EOF) {
				p.rep.Errorf(fAttrs[0].Span, "expected struct field after attribute")
				break
			}
			fStart := p.cur().Span.Start
			var fname string
			isOpt := false
			if p.cur().Kind == token.OptIdent {
				isOpt = true
				fname = p.advance().Text
			} else {
				fname = p.expect(token.Ident, "struct field name").Text
			}
			p.expect(token.Colon, "after struct field name")
			fty := p.parseTypeExpr()
			fEnd := fty.GetSpan().End
			var defExpr ast.Expr
			if _, ok := p.match(token.Assign); ok {
				defExpr = p.parseExpr()
				fEnd = defExpr.GetSpan().End
			}
			fields = append(fields, ast.StructField{
				Name:       fname,
				IsOpt:      isOpt,
				Type:       fty,
				Default:    defExpr,
				Attributes: fAttrs,
				Span:       diag.Span{Start: fStart, End: fEnd},
			})
			lastEnd = fEnd
			if _, ok := p.match(token.Comma); ok {
				hadComma = true
			} else {
				hadComma = false
				break
			}
		}
		closeBr := p.expect(token.RBracket, "closing struct definition")
		if len(fields) > 0 {
			p.checkTrailingComma(openBr, closeBr, len(fields), lastEnd, hadComma, "struct definition")
		}
		return &ast.StructDecl{
			Name:       nameTok.Text,
			Packed:     packed,
			Scoped:     scoped,
			TypeParams: tparams,
			Fields:     fields,
			Span:       diag.Span{Start: kw.Span.Start, End: closeBr.Span.End},
		}

	case token.KwEnum:
		return markScoped(p.parseEnumBody(kw, nameTok, tparams, packed, false), scoped)

	case token.KwInterface:
		if packed {
			p.rep.Errorf(kw.Span, "interfaces do not support `packed`")
		}
		p.advance()
		openBr := p.expect(token.LBracket, "after `interface`")
		var methods []ast.InterfaceMethod
		var lastEnd diag.Pos
		hadComma := false
		for p.cur().Kind != token.RBracket && p.cur().Kind != token.EOF {
			mTok := p.expect(token.Ident, "interface method name")
			p.expect(token.Colon, "after interface method name")
			p.declFuncKeyword("interface method")
			recvMode, _, params, mEnd := p.parseMethodParams()
			var ret ast.TypeExpr
			if p.canStartSigReturnType(true) {
				ret = p.parseRetType()
				mEnd = ret.GetSpan().End
			}
			methods = append(methods, ast.InterfaceMethod{
				Name:     mTok.Text,
				RecvMode: recvMode,
				Params:   params,
				Ret:      ret,
				Span:     diag.Span{Start: mTok.Span.Start, End: mEnd},
			})
			lastEnd = mEnd
			if _, ok := p.match(token.Comma); ok {
				hadComma = true
			} else {
				hadComma = false
				break
			}
		}
		closeBr := p.expect(token.RBracket, "closing interface definition")
		if len(methods) > 0 {
			p.checkTrailingComma(openBr, closeBr, len(methods), lastEnd, hadComma, "interface definition")
		}
		return &ast.InterfaceDecl{
			Name:       nameTok.Text,
			TypeParams: tparams,
			Methods:    methods,
			Span:       diag.Span{Start: kw.Span.Start, End: closeBr.Span.End},
		}

	default:
		// Distinct derived type: `define UserID int`
		base := p.parseTypeExpr()
		return &ast.DistinctTypeDecl{
			Name: nameTok.Text,
			Base: base,
			Span: diag.Span{Start: kw.Span.Start, End: base.GetSpan().End},
		}
	}
}

func (p *Parser) parseStructDefFields(ctx string) ([]ast.StructField, diag.Pos) {
	openBr := p.expect(token.LBracket, "opening "+ctx+" `[`")
	var fields []ast.StructField
	var lastEnd diag.Pos
	hadComma := false
	for p.cur().Kind != token.RBracket && p.cur().Kind != token.EOF {
		fAttrs := p.parseAttributes()
		if len(fAttrs) > 0 && (p.cur().Kind == token.RBracket || p.cur().Kind == token.EOF) {
			p.rep.Errorf(fAttrs[0].Span, "expected struct field after attribute")
			break
		}
		fStart := p.cur().Span.Start
		var fname string
		isOpt := false
		if p.cur().Kind == token.OptIdent {
			isOpt = true
			fname = p.advance().Text
		} else {
			fname = p.expect(token.Ident, "field name").Text
		}
		p.expect(token.Colon, "after field name")
		fty := p.parseTypeExpr()
		fEnd := fty.GetSpan().End
		var defExpr ast.Expr
		if _, ok := p.match(token.Assign); ok {
			defExpr = p.parseExpr()
			fEnd = defExpr.GetSpan().End
		}
		fields = append(fields, ast.StructField{
			Name:       fname,
			IsOpt:      isOpt,
			Type:       fty,
			Default:    defExpr,
			Attributes: fAttrs,
			Span:       diag.Span{Start: fStart, End: fEnd},
		})
		lastEnd = fEnd
		if _, ok := p.match(token.Comma); ok {
			hadComma = true
		} else {
			hadComma = false
			break
		}
	}
	closeBr := p.expect(token.RBracket, "closing "+ctx)
	if len(fields) > 0 {
		p.checkTrailingComma(openBr, closeBr, len(fields), lastEnd, hadComma, ctx)
	}
	return fields, closeBr.Span.End
}

// parseEnumBody parses the remainder of `define Name[T] enum [...]` or `define Name[T] result [...]`
// starting at the `enum` keyword or the contextual `result` word.
func (p *Parser) parseEnumBody(kw, nameTok token.Token, tparams []ast.TypeParam, packed, isResult bool) ast.Decl {
	kindLabel := "enum"
	if isResult {
		kindLabel = "result"
	}
	if packed {
		p.rep.Errorf(kw.Span, "`packed` modifier is only valid on `struct` definitions")
	}
	p.advance()
	var baseTy ast.TypeExpr
	if !isResult && p.cur().Kind == token.Ident {
		btTok := p.advance()
		baseTy = &ast.NamedType{Name: btTok.Text, Span: btTok.Span}
	}
	openBr := p.expect(token.LBracket, "opening "+kindLabel+" members `[`")
	var variants []ast.EnumVariant
	var lastEnd diag.Pos
	hadComma := false
	hasPayloads := false
	for p.cur().Kind != token.RBracket && p.cur().Kind != token.EOF {
		vAttrs := p.parseAttributes()
		if len(vAttrs) > 0 && (p.cur().Kind == token.RBracket || p.cur().Kind == token.EOF) {
			p.rep.Errorf(vAttrs[0].Span, "expected "+kindLabel+" variant after attribute")
			break
		}
		vTok := p.expect(token.Ident, kindLabel+" variant name")
		vEnd := vTok.Span.End
		var valExpr ast.Expr
		var payloadTy ast.TypeExpr
		if _, ok := p.match(token.Assign); ok {
			valExpr = p.parseExpr()
			vEnd = valExpr.GetSpan().End
		} else if _, ok := p.match(token.Colon); ok {
			hasPayloads = true
			payloadTy = p.parseTypeExpr()
			vEnd = payloadTy.GetSpan().End
		}
		variants = append(variants, ast.EnumVariant{
			Name:        vTok.Text,
			Value:       valExpr,
			PayloadType: payloadTy,
			Attributes:  vAttrs,
			Span:        diag.Span{Start: vTok.Span.Start, End: vEnd},
		})
		lastEnd = vEnd
		if _, ok := p.match(token.Comma); ok {
			hadComma = true
		} else {
			hadComma = false
			break
		}
	}
	closeBr := p.expect(token.RBracket, "closing "+kindLabel+" definition")
	if len(variants) > 0 {
		p.checkTrailingComma(openBr, closeBr, len(variants), lastEnd, hadComma, kindLabel+" definition")
	}
	if hasPayloads || len(tparams) > 0 || isResult {
		if baseTy != nil {
			p.rep.Errorf(baseTy.GetSpan(), "tagged or generic enums cannot specify an integer underlying type")
		}
		for _, v := range variants {
			if v.Value != nil {
				p.rep.Errorf(v.Value.GetSpan(), "tagged, generic, or result variants cannot specify `= value` discriminants")
			}
		}
	}
	return &ast.EnumDecl{
		Name:       nameTok.Text,
		TypeParams: tparams,
		BaseType:   baseTy,
		Variants:   variants,
		IsResult:   isResult,
		Span:       diag.Span{Start: kw.Span.Start, End: closeBr.Span.End},
	}
}

// defineKindAt reports whether the token at offset k starts a definition kind:
// `struct`, `enum`, `interface`, or the contextual `result [`.
func (p *Parser) defineKindAt(k int) bool {
	t := p.peekAt(k)
	switch t.Kind {
	case token.KwStruct, token.KwEnum, token.KwInterface:
		return true
	case token.Ident:
		return t.Text == "result" && p.peekAt(k+1).Kind == token.LBracket
	}
	return false
}

// markScoped records a `scoped` marker on a parsed enum or result declaration.
func markScoped(d ast.Decl, scoped bool) ast.Decl {
	if ed, ok := d.(*ast.EnumDecl); ok && scoped {
		ed.Scoped = true
	}
	return d
}

func (p *Parser) looksLikeTypeParamsInDefine() bool {
	// `define Name[T, ...]` is followed after `]` by `struct`, `enum`, `interface`, or a base type.
	// Note that `define Alias [int]` (distinct type over vector `[int]`) would have `[int]` at the end of the line (`Semi`/`EOF`)!
	depth := 0
	i := p.pos
	for i < len(p.toks) {
		k := p.toks[i].Kind
		if k == token.LBracket {
			depth++
		} else if k == token.RBracket {
			depth--
			if depth == 0 {
				next := token.EOF
				if i+1 < len(p.toks) {
					next = p.toks[i+1].Kind
				}
				if next == token.Ident && i+1 < len(p.toks) && (p.toks[i+1].Text == "result" || p.toks[i+1].Text == "scoped") {
					return true
				}
				return next == token.KwStruct || next == token.KwEnum || next == token.KwInterface
			}
		} else if k == token.EOF {
			break
		}
		i++
	}
	return false
}

func (p *Parser) parseTypeParams() []ast.TypeParam {
	openBr := p.expect(token.LBracket, "opening type parameters `[`")
	if closeBr, ok := p.match(token.RBracket); ok {
		p.rep.Errorf(diag.Span{Start: openBr.Span.Start, End: closeBr.Span.End}, "empty generic type parameter list `[]` is not allowed")
		return nil
	}
	var params []ast.TypeParam
	var lastEnd diag.Pos
	hadComma := false
	for p.cur().Kind != token.RBracket && p.cur().Kind != token.EOF {
		id := p.expect(token.Ident, "type parameter name")
		endPos := id.Span.End
		var bounds []string
		var isConst bool
		var constType ast.TypeExpr
		if _, ok := p.match(token.Colon); ok {
			if _, okConst := p.match(token.KwConst); okConst {
				isConst = true
				constType = p.parseTypeExpr()
				endPos = constType.GetSpan().End
			} else {
				b := p.expect(token.Ident, "interface bound name")
				bounds = append(bounds, b.Text)
				endPos = b.Span.End
				for p.cur().Kind == token.Plus {
					p.advance()
					b2 := p.expect(token.Ident, "interface bound name")
					bounds = append(bounds, b2.Text)
					endPos = b2.Span.End
				}
			}
		}
		params = append(params, ast.TypeParam{
			Name:      id.Text,
			IsConst:   isConst,
			ConstType: constType,
			Bounds:    bounds,
			Span:      diag.Span{Start: id.Span.Start, End: endPos},
		})
		lastEnd = endPos
		if _, ok := p.match(token.Comma); ok {
			hadComma = true
		} else {
			hadComma = false
			break
		}
	}
	closeBr := p.expect(token.RBracket, "closing type parameters `]`")
	if len(params) > 0 {
		p.checkTrailingComma(openBr, closeBr, len(params), lastEnd, hadComma, "type parameter list")
	}
	return params
}

func (p *Parser) parseTopVarOrMethodDecl() ast.Decl {
	kw := p.advance() // KwBind, KwConst, or KwLet
	isBind := kw.Kind == token.KwBind
	isConst := kw.Kind == token.KwConst

	// Check for namespaced method: `bind TypeName.method = ...`, `const TypeName.method = ...`, or `TypeName[A, B].method[C] = ...`
	if p.cur().Kind == token.Ident && (p.peekAt(1).Kind == token.Dot || (p.peekAt(1).Kind == token.LBracket && p.bracketFollowedByDot())) {
		if !isBind && !isConst {
			p.rep.ErrorWithHint(
				kw.Span,
				"methods must be declared with `bind` or `const`, not `let`",
				"write `bind Type.method = ...` or `const Type.method = ...` (use function-typed struct fields for runtime-swappable per-instance behavior)",
			)
		}
		recvMod := ""
		recvTok := p.advance()
		// Support package-qualified extension methods: `bind pkg.Type.method = ...` or `bind pkg.Type[T].method = ...`
		if p.cur().Kind == token.Dot && p.peekAt(1).Kind == token.Ident &&
			(p.peekAt(2).Kind == token.Dot || (p.peekAt(2).Kind == token.LBracket && p.bracketAtFollowedByDot(2))) {
			recvMod = recvTok.Text
			p.advance() // `.`
			recvTok = p.advance()
		}
		var recvTParams []string
		var recvTParamDecls []ast.TypeParam
		if p.cur().Kind == token.LBracket {
			tp := p.parseTypeParams()
			recvTParamDecls = tp
			for _, t := range tp {
				if len(t.Bounds) > 0 {
					p.rep.Errorf(t.Span, "interface bounds are not allowed on receiver type parameter `%s` (declare bounds on the type definition or the method's type parameters)", t.Name)
				}
				recvTParams = append(recvTParams, t.Name)
			}
		}
		p.expect(token.Dot, "in method declaration")
		mNameTok := p.expect(token.Ident, "method name after `.`")
		var methodTParams []ast.TypeParam
		if p.cur().Kind == token.LBracket {
			methodTParams = p.parseTypeParams()
		}
		p.expect(token.Assign, "after method name")
		p.declFuncKeyword("method")

		// Note: associated functions WITHOUT `self` (like `bind Arena.new = fn() Arena` or `bind Pool[T].new = fn() Pool[T]`)
		// are also super idiomatic! Let's check if the parameter list starts with `self` / `&self` / `own self`!
		if p.paramListStartsWithSelf() {
			recvMode, recvExplicitTy, params, _ := p.parseMethodParams()
			var ret ast.TypeExpr
			if p.cur().Kind != token.Colon && p.canStartHeaderType() {
				ret = p.parseRetType()
			}
			p.expect(token.Colon, "before method body")
			body := p.parseExpr()
			return &ast.MethodDecl{
				IsConst:            isConst,
				RecvModule:         recvMod,
				RecvType:           recvTok.Text,
				RecvTypeParams:     recvTParams,
				RecvTypeParamDecls: recvTParamDecls,
				Name:               mNameTok.Text,
				TypeParams:         methodTParams,
				RecvMode:           recvMode,
				RecvExplicitTy:     recvExplicitTy,
				Params:             params,
				Ret:                ret,
				Body:               body,
				Span:               diag.Span{Start: kw.Span.Start, End: body.GetSpan().End},
			}
		}

		// Associated static function on a type (`bind Arena.new = fn() Arena: { ... }` or `bind Pool[T].new = ...`):
		// Represented with RecvExplicitTy == nil and Name, or let's add IsStatic to MethodDecl?
		// Even simpler: let's parse `(params)[: Ret] body` as a FuncLit and store a static MethodDecl (RecvMode = -1)!
		params, _ := p.parseParamList(true)
		var ret ast.TypeExpr
		if p.cur().Kind != token.Colon && p.canStartHeaderType() {
			ret = p.parseRetType()
		}
		p.expect(token.Colon, "before method body")
		body := p.parseExpr()
		return &ast.MethodDecl{
			IsConst:            isConst,
			RecvModule:         recvMod,
			RecvType:           recvTok.Text,
			RecvTypeParams:     recvTParams,
			RecvTypeParamDecls: recvTParamDecls,
			Name:               mNameTok.Text,
			TypeParams:         methodTParams,
			RecvMode:           ast.ReceiverMode(-1), // associated static function (`Type.fn(...)`)
			Params:             params,
			Ret:                ret,
			Body:               body,
			Span:               diag.Span{Start: kw.Span.Start, End: body.GetSpan().End},
		}
	}

	// Regular or generic top-level `bind` / `let` declaration
	var name string
	isOpt := false
	if p.cur().Kind == token.OptIdent {
		isOpt = true
		name = p.advance().Text
	} else {
		name = p.expect(token.Ident, "variable or function name").Text
	}
	var tparams []ast.TypeParam
	if p.cur().Kind == token.LBracket {
		tparams = p.parseTypeParams()
	}
	var ty ast.TypeExpr
	if _, ok := p.match(token.Colon); ok {
		ty = p.parseTypeExpr()
	}
	p.expect(token.Assign, "in variable/function declaration")
	val := p.parseExpr()
	if lit, ok := val.(*ast.FuncLit); ok && (isBind || isConst) {
		// A top-level function captures nothing: it is an `fn`.
		if lit.Closure {
			p.rep.ErrorWithHint(lit.Span, "a top-level function is written `fn(...)`, not `cl(...)`",
				"a top-level function can't capture variables, so it is never a closure")
		}
	}
	return &ast.VarDecl{
		IsBind:     isBind,
		IsConst:    isConst,
		Name:       name,
		IsOptName:  isOpt,
		TypeParams: tparams,
		Type:       ty,
		Value:      val,
		Span:       diag.Span{Start: kw.Span.Start, End: val.GetSpan().End},
	}
}

func (p *Parser) bracketFollowedByDot() bool {
	return p.bracketAtFollowedByDot(1)
}

func (p *Parser) bracketAtFollowedByDot(offset int) bool {
	depth := 0
	for i := p.pos + offset; i < len(p.toks); i++ {
		k := p.toks[i].Kind
		if k == token.LBracket {
			depth++
		} else if k == token.RBracket {
			depth--
			if depth == 0 {
				return i+1 < len(p.toks) && p.toks[i+1].Kind == token.Dot
			}
		} else if k == token.EOF {
			return false
		}
	}
	return false
}

func (p *Parser) paramListStartsWithSelf() bool {
	if p.cur().Kind != token.LParen {
		return false
	}
	k1 := p.peekAt(1).Kind
	k2 := p.peekAt(2).Kind
	if k1 == token.KwSelf {
		return true
	}
	if (k1 == token.Amp || k1 == token.KwOwn) && k2 == token.KwSelf {
		return true
	}
	if p.typeModifierAt(1, "pin") && (k2 == token.KwSelf || ((k2 == token.Amp || k2 == token.KwOwn) && p.peekAt(3).Kind == token.KwSelf)) {
		return true
	}
	return false
}

// parseMethodParams parses `(self | &self | own self | self: T | self: &T | self: own T, rest...)`.
func (p *Parser) parseMethodParams() (ast.ReceiverMode, ast.TypeExpr, []ast.Param, diag.Pos) {
	openP := p.expect(token.LParen, "opening method parameters `(`")
	mode := ast.RecvRead
	var explicitTy ast.TypeExpr
	var lastEnd diag.Pos
	hadComma := false
	p.skipPin()

	switch p.cur().Kind {
	case token.Amp:
		p.advance()
		selfTok := p.expect(token.KwSelf, "after `&` in receiver")
		mode = ast.RecvMut
		lastEnd = selfTok.Span.End
	case token.KwOwn:
		p.advance()
		selfTok := p.expect(token.KwSelf, "after `own` in receiver")
		mode = ast.RecvOwn
		lastEnd = selfTok.Span.End
	case token.KwSelf:
		selfTok := p.advance()
		lastEnd = selfTok.Span.End
		if _, ok := p.match(token.Colon); ok {
			ty := p.parseTypeExpr()
			explicitTy = ty
			lastEnd = ty.GetSpan().End
			if mb, ok := ty.(*ast.MutBorrowType); ok {
				mode = ast.RecvMut
				explicitTy = mb.Elem
			} else if ow, ok := ty.(*ast.OwnType); ok {
				mode = ast.RecvOwn
				explicitTy = ow.Elem
			}
		}
	default:
		p.rep.Errorf(p.cur().Span, "interface and method definitions must declare `self`, `&self`, or `own self` as first parameter")
	}

	var params []ast.Param
	if _, ok := p.match(token.Comma); ok {
		hadComma = true
		for p.cur().Kind != token.RParen && p.cur().Kind != token.EOF {
			pr := p.parseSingleParam(true)
			params = append(params, pr)
			lastEnd = pr.Span.End
			if _, ok := p.match(token.Comma); ok {
				hadComma = true
			} else {
				hadComma = false
				break
			}
		}
	}

	closeP := p.expect(token.RParen, "closing method parameters `)`")
	p.checkTrailingComma(openP, closeP, 1+len(params), lastEnd, hadComma, "parameter list")
	return mode, explicitTy, params, closeP.Span.End
}

func (p *Parser) parseParamList(requireNames bool) ([]ast.Param, diag.Pos) {
	openP := p.expect(token.LParen, "opening parameter list `(`")
	var params []ast.Param
	var lastEnd diag.Pos
	hadComma := false
	for p.cur().Kind != token.RParen && p.cur().Kind != token.EOF {
		pr := p.parseSingleParam(requireNames)
		params = append(params, pr)
		lastEnd = pr.Span.End
		if _, ok := p.match(token.Comma); ok {
			hadComma = true
		} else {
			hadComma = false
			break
		}
	}
	closeP := p.expect(token.RParen, "closing parameter list `)`")
	if len(params) > 0 {
		p.checkTrailingComma(openP, closeP, len(params), lastEnd, hadComma, "parameter list")
	}
	return params, closeP.Span.End
}

func (p *Parser) parseSingleParam(requireName bool) ast.Param {
	start := p.cur().Span.Start
	if requireName || ((p.cur().Kind == token.Ident || p.cur().Kind == token.OptIdent) && p.peekAt(1).Kind == token.Colon) {
		isOpt := false
		var name string
		if p.cur().Kind == token.OptIdent {
			isOpt = true
			name = p.advance().Text
		} else {
			name = p.expect(token.Ident, "parameter name").Text
		}
		p.expect(token.Colon, "after parameter name")
		ty := p.parseTypeExpr()
		return ast.Param{
			Name:      name,
			IsOptName: isOpt,
			Type:      ty,
			Span:      diag.Span{Start: start, End: ty.GetSpan().End},
		}
	}
	ty := p.parseTypeExpr()
	return ast.Param{
		Type: ty,
		Span: ty.GetSpan(),
	}
}

// -----------------------------------------------------------------------------
// Type Expressions
// -----------------------------------------------------------------------------

func (p *Parser) canStartSigReturnType(stopOnIdentColon bool) bool {
	switch p.cur().Kind {
	case token.KwExtern:
		return p.peekAt(1).Kind == token.KwFn
	case token.KwSelfType, token.Question, token.LBracket, token.HashBrack, token.PlusBrack, token.LParen, token.KwFn, token.KwCl:
		return true
	case token.Ident:
		if stopOnIdentColon && p.peekAt(1).Kind == token.Colon {
			return false
		}
		return true
	default:
		return false
	}
}

func (p *Parser) hasTopLevelColonBeforeCloseBracket() bool {
	depth := 0
	for i := p.pos; i < len(p.toks); i++ {
		switch p.toks[i].Kind {
		case token.LParen, token.LBracket, token.HashBrack, token.PlusBrack, token.LBrace, token.InterpStart:
			depth++
		case token.RParen, token.RBrace, token.InterpEnd:
			if depth == 0 {
				return false
			}
			depth--
		case token.RBracket:
			if depth == 0 {
				return false
			}
			depth--
		case token.Colon:
			if depth == 0 {
				return true
			}
		case token.Semi:
			if depth == 0 {
				return false
			}
		case token.EOF:
			return false
		}
	}
	return false
}

func (p *Parser) canStartHeaderType() bool {
	switch p.cur().Kind {
	case token.KwExtern:
		return p.peekAt(1).Kind == token.KwFn
	case token.Ident, token.KwSelfType, token.Question, token.LBracket, token.HashBrack, token.PlusBrack, token.LParen, token.KwFn, token.KwCl:
		return true
	default:
		return false
	}
}

// skipPin reports and skips the mode word `pin`, which older code writes on parameters.
func (p *Parser) skipPin() {
	if !p.typeModifierAt(0, "pin") {
		return
	}
	tk := p.advance()
	p.rep.ErrorWithHint(tk.Span, "Lowlight has no `pin`: what a `scoped` result is borrowed from can't change while the result is in use",
		"leave out `pin`, and take `self` or `x: T` if the function only needs to read it, as `Arena.alloc` does")
}

// typeModifierAt reports whether the token at offset off is the contextual type modifier `word`
// (`scoped`, or the old `pin`): an identifier with that text followed by something that starts a type.
// `scoped[T]` written without a space is a generic type name, not a modifier.
func (p *Parser) typeModifierAt(off int, word string) bool {
	t := p.peekAt(off)
	if t.Kind != token.Ident || t.Text != word {
		return false
	}
	n := p.peekAt(off + 1)
	switch n.Kind {
	case token.Ident, token.KwSelfType, token.Question, token.HashBrack, token.PlusBrack, token.LParen,
		token.KwFn, token.KwCl, token.KwExtern, token.Amp, token.KwOwn, token.KwSelf:
		return true
	case token.LBracket:
		return n.Span.Start.Offset != t.Span.End.Offset
	}
	return false
}

// parseTypeExpr parses a Type: a type core with an optional `+ Sendable` / `+ Shareable` suffix.
func (p *Parser) parseTypeExpr() ast.TypeExpr { return p.parseType(true) }

// parseRetType parses the return type of a function with a body or a signature. It is a type core:
// a `+` suffix here needs parentheses.
func (p *Parser) parseRetType() ast.TypeExpr {
	ret := p.parseType(false)
	if p.atPropSuffix() {
		plus := p.cur().Span
		ret = p.parsePropSuffix(ret)
		p.rep.ErrorWithHint(diag.Span{Start: plus.Start, End: ret.GetSpan().End},
			"a type property on a return type needs parentheses",
			"write the return type as `(T + Sendable)`")
	}
	return ret
}

// atPropSuffix reports whether a `+ Sendable` / `+ Shareable` type suffix comes next.
func (p *Parser) atPropSuffix() bool { return p.propSuffixAt(0) }

func (p *Parser) propSuffixAt(off int) bool {
	n := p.peekAt(off + 1)
	return p.peekAt(off).Kind == token.Plus && n.Kind == token.Ident && (n.Text == "Sendable" || n.Text == "Shareable")
}

func (p *Parser) parsePropSuffix(elem ast.TypeExpr) ast.TypeExpr {
	if !p.atPropSuffix() {
		return elem
	}
	pt := &ast.PropType{Elem: elem, Span: elem.GetSpan()}
	for p.atPropSuffix() {
		p.advance()
		name := p.advance()
		pt.Props = append(pt.Props, ast.PropName{Name: name.Text, Span: name.Span})
		pt.Span.End = name.Span.End
	}
	return pt
}

// atParenType reports whether the `(` at the cursor opens a parenthesized type rather than the
// parameters of a function type written without `fn` / `cl`.
func (p *Parser) atParenType() bool {
	depth := 0
	for off := 0; ; off++ {
		switch p.peekAt(off).Kind {
		case token.LParen, token.LBracket, token.HashBrack, token.PlusBrack:
			depth++
		case token.RParen, token.RBracket:
			depth--
			if depth == 0 {
				if off == 1 {
					return false
				}
				switch p.peekAt(off + 1).Kind {
				case token.Ident, token.KwSelfType, token.Question, token.LBracket, token.HashBrack, token.PlusBrack, token.LParen, token.KwFn, token.KwCl:
					return false // `(int) int`
				}
				return true
			}
		case token.Comma, token.Colon:
			if depth == 1 {
				return false
			}
		case token.EOF, token.Semi, token.LBrace:
			return false
		case token.Plus:
			if depth == 1 && p.propSuffixAt(off) {
				return true
			}
		}
	}
}

// atSourceList reports whether the parser is at the list of `scoped(a, b) T`: names in parentheses, with
// a type after them. Otherwise the parentheses belong to the type itself, as in `scoped (cl() + Sendable)`.
func (p *Parser) atSourceList() bool {
	if p.cur().Kind != token.LParen {
		return false
	}
	for off := 1; ; off++ {
		switch p.peekAt(off).Kind {
		case token.Ident, token.OptIdent, token.KwSelf, token.Comma:
		case token.RParen:
			switch p.peekAt(off + 1).Kind {
			case token.Ident, token.KwSelfType, token.Question, token.LBracket, token.HashBrack, token.PlusBrack,
				token.LParen, token.KwFn, token.KwCl, token.KwExtern, token.Amp, token.KwOwn:
				return true
			}
			return false
		default:
			return false
		}
	}
}

// parseSourceList parses the `(a, b)` of `scoped(a, b) T`.
func (p *Parser) parseSourceList() []ast.SourceName {
	openP := p.advance()
	var names []ast.SourceName
	var lastEnd diag.Pos
	hadComma := true
	for p.cur().Kind != token.RParen {
		tk := p.advance()
		if tk.Kind == token.Comma {
			if hadComma {
				p.rep.Errorf(tk.Span, "expected the name of a parameter in `scoped(...)`")
			}
			hadComma = true
			continue
		}
		if !hadComma {
			p.rep.Errorf(tk.Span, "expected a comma between the names in `scoped(...)`")
		}
		names = append(names, ast.SourceName{Name: tk.Text, Span: tk.Span})
		lastEnd, hadComma = tk.Span.End, false
	}
	closeP := p.advance()
	if len(names) == 0 {
		p.rep.ErrorWithHint(diag.Span{Start: openP.Span.Start, End: closeP.Span.End}, "`scoped()` doesn't say what the value is borrowed from",
			"name the parameters, as in `scoped(a, b)`; `scoped` without a list means `self`")
	}
	p.checkTrailingComma(openP, closeP, len(names), lastEnd, hadComma, "`scoped(...)` list")
	return names
}

// parseType parses a type. With suffix it takes a `+` property suffix; without, it leaves the
// suffix for the type around it (`cl() Shape + Sendable` is a Sendable closure).
func (p *Parser) parseType(suffix bool) ast.TypeExpr {
	t := p.parseTypeCore(suffix)
	if suffix {
		t = p.parsePropSuffix(t)
	}
	return t
}

func (p *Parser) parseTypeCore(suffix bool) ast.TypeExpr {
	start := p.cur().Span.Start
	defer p.leaveNest()
	if p.enterNest() {
		return &ast.NamedType{Name: "<error>", Span: p.cur().Span}
	}
	p.skipPin()
	if p.typeModifierAt(0, "scoped") {
		p.advance()
		var sources []ast.SourceName
		if p.atSourceList() {
			sources = p.parseSourceList()
		}
		elem := p.parseType(suffix)
		return &ast.ScopedType{Sources: sources, Elem: elem, Span: diag.Span{Start: start, End: elem.GetSpan().End}}
	}
	switch p.cur().Kind {
	case token.Question:
		p.advance()
		elem := p.parseType(false)
		return &ast.OptionalType{
			Elem: elem,
			Span: diag.Span{Start: start, End: elem.GetSpan().End},
		}
	case token.Amp:
		p.advance()
		elem := p.parseType(suffix)
		return &ast.MutBorrowType{
			Elem: elem,
			Span: diag.Span{Start: start, End: elem.GetSpan().End},
		}
	case token.KwOwn:
		p.advance()
		elem := p.parseType(suffix)
		return &ast.OwnType{
			Elem: elem,
			Span: diag.Span{Start: start, End: elem.GetSpan().End},
		}
	case token.LBracket:
		openBr := p.advance()
		if closeBr, ok := p.match(token.RBracket); ok {
			span := diag.Span{Start: openBr.Span.Start, End: closeBr.Span.End}
			p.rep.ErrorWithHint(span,
				"untyped `[]` is not a valid type",
				"specify an element type like `[int]`, or omit the type annotation on `for` comprehensions to infer it")
			return &ast.NamedType{
				Name: "<error>",
				Span: span,
			}
		}
		// Could be `[T]` (VectorType) or `[N: T]` (StackArrayType).
		if p.hasTopLevelColonBeforeCloseBracket() {
			sizeExpr := p.parseExpr()
			p.expect(token.Colon, "in stack array type `[N: T]`")
			elem := p.parseTypeExpr()
			closeBr := p.expect(token.RBracket, "closing `[N: T]`")
			return &ast.StackArrayType{
				Size: sizeExpr,
				Elem: elem,
				Span: diag.Span{Start: openBr.Span.Start, End: closeBr.Span.End},
			}
		}
		elem := p.parseTypeExpr()
		closeBr := p.expect(token.RBracket, "closing `[T]`")
		return &ast.VectorType{
			Elem: elem,
			Span: diag.Span{Start: openBr.Span.Start, End: closeBr.Span.End},
		}
	case token.HashBrack:
		openHb := p.advance()
		first := p.parseTypeExpr()
		if _, ok := p.match(token.Colon); ok {
			val := p.parseTypeExpr()
			closeBr := p.expect(token.RBracket, "closing map type `#[K: V]`")
			return &ast.MapType{
				Key:   first,
				Value: val,
				Span:  diag.Span{Start: openHb.Span.Start, End: closeBr.Span.End},
			}
		}
		closeBr := p.expect(token.RBracket, "closing set type `#[T]`")
		return &ast.SetType{
			Elem: first,
			Span: diag.Span{Start: openHb.Span.Start, End: closeBr.Span.End},
		}
	case token.PlusBrack:
		openPb := p.advance()
		var elems []ast.TypeExpr
		var lastEnd diag.Pos
		hadComma := false
		for p.cur().Kind != token.RBracket && p.cur().Kind != token.EOF {
			elem := p.parseTypeExpr()
			elems = append(elems, elem)
			lastEnd = elem.GetSpan().End
			if _, ok := p.match(token.Comma); ok {
				hadComma = true
			} else {
				hadComma = false
				break
			}
		}
		closeBr := p.expect(token.RBracket, "closing tuple type `+[...]`")
		if len(elems) > 0 {
			p.checkTrailingComma(openPb, closeBr, len(elems), lastEnd, hadComma, "tuple type")
		}
		return &ast.TupleType{
			Elems: elems,
			Span:  diag.Span{Start: openPb.Span.Start, End: closeBr.Span.End},
		}
	case token.KwExtern:
		// `extern fn(params) Ret`: a C function pointer type.
		p.advance()
		if p.cur().Kind != token.KwFn {
			p.rep.Errorf(p.cur().Span, "expected `fn` after `extern` in a type (`extern fn(params) Ret`)")
		}
		ft, _ := p.parseType(false).(*ast.FuncType)
		if ft == nil {
			return &ast.NamedType{Name: "<invalid>", Span: diag.Span{Start: start, End: p.cur().Span.Start}}
		}
		ft.Extern = true
		ft.Span.Start = start
		return ft
	case token.LParen, token.KwFn, token.KwCl:
		if p.cur().Kind == token.LParen && p.atParenType() {
			p.advance()
			inner := p.parseTypeExpr()
			p.expect(token.RParen, "closing parenthesized type")
			return inner
		}
		closure := p.funcKeyword("function type")
		params, endPos := p.parseParamList(false)
		var ret ast.TypeExpr
		if p.canStartSigReturnType(false) {
			ret = p.parseType(false)
			endPos = ret.GetSpan().End
		}
		return &ast.FuncType{
			Params:  params,
			Ret:     ret,
			Closure: closure,
			Span:    diag.Span{Start: start, End: endPos},
		}
	case token.KwSelfType:
		tk := p.advance()
		return &ast.NamedType{
			Name: "Self",
			Span: tk.Span,
		}
	case token.Ident:
		id1 := p.advance()
		mod := ""
		name := id1.Text
		endPos := id1.Span.End
		if p.cur().Kind == token.Dot && p.peekAt(1).Kind == token.Ident {
			p.advance()
			id2 := p.advance()
			mod = name
			name = id2.Text
			endPos = id2.Span.End
		}
		var targs []ast.TypeExpr
		if p.cur().Kind == token.LBracket {
			openBr := p.advance()
			if closeBr, ok := p.match(token.RBracket); ok {
				p.rep.Errorf(diag.Span{Start: openBr.Span.Start, End: closeBr.Span.End}, "empty generic type argument list `[]` is not allowed")
				endPos = closeBr.Span.End
			} else {
				var lastEnd diag.Pos
				hadComma := false
				for p.cur().Kind != token.RBracket && p.cur().Kind != token.EOF {
					var ta ast.TypeExpr
					if len(targs) == 0 && name == "Array" && (mod == "" || mod == "core" || mod == "array") && p.cur().Kind == token.IntLit && p.peekAt(1).Kind == token.Comma {
						tk := p.advance()
						ta = &ast.NamedType{Name: tk.Text, Span: tk.Span}
					} else {
						ta = p.parseTypeOrConstArg()
					}
					targs = append(targs, ta)
					lastEnd = ta.GetSpan().End
					if _, ok := p.match(token.Comma); ok {
						hadComma = true
					} else {
						hadComma = false
						break
					}
				}
				closeBr := p.expect(token.RBracket, "closing generic type arguments `]`")
				if len(targs) > 0 {
					p.checkTrailingComma(openBr, closeBr, len(targs), lastEnd, hadComma, "type argument list")
				}
				endPos = closeBr.Span.End
			}
		}
		return &ast.NamedType{
			Module:   mod,
			Name:     name,
			TypeArgs: targs,
			Span:     diag.Span{Start: start, End: endPos},
		}
	default:
		bad := p.advance()
		p.rep.Errorf(bad.Span, "expected type, got %s (%q)", bad.Kind.String(), bad.Text)
		return &ast.NamedType{Name: "<error>", Span: bad.Span}
	}
}

// -----------------------------------------------------------------------------
// Blocks & Statements
// -----------------------------------------------------------------------------

func (p *Parser) parseBlockExpr(label string, isUnsafe bool, startPos diag.Pos) *ast.BlockExpr {
	defer p.leaveNest()
	if p.enterNest() {
		return &ast.BlockExpr{Label: label, Unsafe: isUnsafe, Span: p.cur().Span}
	}
	openBrace := p.expect(token.LBrace, "opening block `{`")
	if startPos.Line == 0 {
		startPos = openBrace.Span.Start
	}
	prevSuppress := p.suppressTopLabelColon
	p.suppressTopLabelColon = false

	var stmts []ast.Stmt
	var tail ast.Expr

	p.skipSemis()
	for p.cur().Kind != token.RBrace && p.cur().Kind != token.EOF {
		st := p.parseStmt()
		// Determine whether this statement is a trailing value expression!
		// It is a trailing value expression iff:
		// 1. It is an *ast.ExprStmt
		// 2. There is NO explicit semicolon after it (only AutoSemi or direct `}`), AND
		// 3. After skipping AutoSemi, the next token is `}`!
		if exprSt, ok := st.(*ast.ExprStmt); ok {
			explicitSemi := false
			for p.cur().Kind == token.Semi {
				if !p.cur().AutoSemi {
					explicitSemi = true
				}
				p.advance()
			}
			if !explicitSemi && p.cur().Kind == token.RBrace {
				tail = exprSt.Expr
				break
			}
			stmts = append(stmts, st)
			continue
		}
		if st != nil {
			stmts = append(stmts, st)
		}
		p.skipSemis()
	}

	closeBrace := p.expect(token.RBrace, "closing block `}`")
	p.suppressTopLabelColon = prevSuppress
	return &ast.BlockExpr{
		Label:  label,
		Unsafe: isUnsafe,
		Stmts:  stmts,
		Tail:   tail,
		Span:   diag.Span{Start: startPos, End: closeBrace.Span.End},
	}
}

func (p *Parser) isUnwindStart() bool {
	c := p.cur().Kind
	n1 := p.peekAt(1).Kind
	n2 := p.peekAt(2).Kind
	if c == token.Unwind {
		return true
	}
	if (c == token.KwIf || c == token.KwMatch || c == token.KwFor || c == token.KwWhile || c == token.KwFunc || c == token.Ident) && n1 == token.Unwind {
		return true
	}
	if c == token.Ident && p.cur().Text == "next" && n1 == token.Ident && n2 == token.Unwind {
		return true
	}
	return false
}

func (p *Parser) parseUnwindStmt() *ast.UnwindStmt {
	start := p.cur().Span.Start
	target := ast.UnwindBlock
	label := ""

	switch p.cur().Kind {
	case token.Unwind:
		p.advance()
		target = ast.UnwindBlock
	case token.KwIf:
		p.advance()
		p.expect(token.Unwind, "after `if`")
		target = ast.UnwindIf
	case token.KwMatch:
		p.advance()
		p.expect(token.Unwind, "after `match`")
		target = ast.UnwindMatch
	case token.KwFor:
		p.advance()
		p.expect(token.Unwind, "after `for`")
		target = ast.UnwindFor
	case token.KwWhile:
		p.advance()
		p.expect(token.Unwind, "after `while`")
		target = ast.UnwindWhile
	case token.KwFunc:
		p.advance()
		p.expect(token.Unwind, "after `func`")
		target = ast.UnwindFunc
	case token.Ident:
		tok := p.advance()
		if tok.Text == "next" {
			if p.cur().Kind == token.Ident {
				label = p.advance().Text
				p.expect(token.Unwind, "after `next <label>`")
				target = ast.UnwindNextLabel
			} else {
				p.expect(token.Unwind, "after `next`")
				target = ast.UnwindNext
			}
		} else {
			label = tok.Text
			p.expect(token.Unwind, "after label")
			target = ast.UnwindLabel
		}
	}

	endPos := p.peekAt(-1).Span.End
	var val ast.Expr
	if !p.isStmtEnd() {
		val = p.parseExpr()
		endPos = val.GetSpan().End
	}
	return &ast.UnwindStmt{
		Target: target,
		Label:  label,
		Value:  val,
		Span:   diag.Span{Start: start, End: endPos},
	}
}

func (p *Parser) isStmtEnd() bool {
	switch p.cur().Kind {
	case token.Semi, token.RBrace, token.RParen, token.RBracket, token.Comma, token.EOF, token.KwElse, token.KwWhen:
		return true
	case token.Ident:
		return p.inMatchArm > 0 && p.isMatchDefaultAt(p.pos, p.currentMatchScrutCount())
	default:
		return false
	}
}

func (p *Parser) parseStmt() ast.Stmt {
	if p.isUnwindStart() {
		return p.parseUnwindStmt()
	}

	switch p.cur().Kind {
	case token.KwLet, token.KwBind, token.KwConst:
		return p.parseVarStmt()
	case token.KwDefine:
		d := p.parseDefineDecl()
		return &ast.DeclStmt{Decl: d, Span: d.GetSpan()}
	default:
		expr := p.parseExpr()
		if as := p.tryParseAssignStmt(expr, true); as != nil {
			return as
		}
		return &ast.ExprStmt{
			Expr: expr,
			Span: expr.GetSpan(),
		}
	}
}

func isAssignOp(k token.Kind) bool {
	switch k {
	case token.Assign,
		token.PlusEq, token.MinusEq, token.StarEq, token.SlashEq, token.PercentEq,
		token.AmpEq, token.PipeEq, token.CaretEq, token.ShlEq, token.ShrEq:
		return true
	default:
		return false
	}
}

func (p *Parser) looksLikeMultiAssign() bool {
	depth := 0
	for i := p.pos; i < len(p.toks); i++ {
		k := p.toks[i].Kind
		if depth == 0 {
			if k == token.Assign {
				return true
			}
			switch k {
			case token.Semi, token.RBrace, token.RParen, token.RBracket,
				token.KwElse, token.KwWhen, token.Colon, token.EOF:
				return false
			case token.Ident:
				if p.inMatchArm > 0 && p.isMatchDefaultAt(i, p.currentMatchScrutCount()) {
					return false
				}
			}
		}
		switch k {
		case token.LParen, token.LBracket, token.HashBrack, token.PlusBrack, token.LBrace:
			depth++
		case token.RParen, token.RBracket, token.RBrace:
			if depth > 0 {
				depth--
			}
		}
	}
	return false
}

func (p *Parser) tryParseAssignStmt(expr ast.Expr, inStmtContext bool) *ast.AssignStmt {
	if p.cur().Kind == token.Comma && (inStmtContext || p.looksLikeMultiAssign()) {
		targets := []ast.Expr{expr}
		for {
			if _, ok := p.match(token.Comma); !ok {
				break
			}
			targets = append(targets, p.parseExpr())
		}
		p.expect(token.Assign, "after assignment targets")
		if _, ok := p.match(token.KwUnpack); !ok {
			p.rep.Errorf(p.cur().Span, "unpacking into multiple targets requires the 'unpack' keyword after '=' (e.g. 'x, y = unpack ...')")
		}
		val, fbUnwind := p.parseExprWithOptionalTopFallbackUnwind(true)
		endPos := val.GetSpan().End
		if fbUnwind != nil {
			endPos = fbUnwind.Span.End
		}
		return &ast.AssignStmt{
			Op:             token.Assign,
			IsUnpack:       true,
			Target:         expr,
			UnpackTargets:  targets,
			Value:          val,
			FallbackUnwind: fbUnwind,
			Span:           diag.Span{Start: expr.GetSpan().Start, End: endPos},
		}
	}
	if isAssignOp(p.cur().Kind) {
		op := p.advance().Kind
		isUnpack := false
		var unpackTargets []ast.Expr
		if op == token.Assign {
			if _, ok := p.match(token.KwUnpack); ok {
				isUnpack = true
				unpackTargets = []ast.Expr{expr}
			}
		}
		// Support `target = opt_expr ?? <UnwindStmt>` (Spec §5.8 / §6.7)
		val, fbUnwind := p.parseExprWithOptionalTopFallbackUnwind(op == token.Assign)
		endPos := val.GetSpan().End
		if fbUnwind != nil {
			endPos = fbUnwind.Span.End
		}
		// `&total += n`: the `&` marks a change to a captured variable in a scoped closure (§7.7).
		target := expr
		mutMark := false
		if u, ok := expr.(*ast.UnaryExpr); ok && u.Op == token.Amp && !isUnpack {
			target, mutMark = u.Operand, true
		}
		return &ast.AssignStmt{
			Op:             op,
			IsUnpack:       isUnpack,
			MutMark:        mutMark,
			Target:         target,
			UnpackTargets:  unpackTargets,
			Value:          val,
			FallbackUnwind: fbUnwind,
			Span:           diag.Span{Start: expr.GetSpan().Start, End: endPos},
		}
	}
	return nil
}

func (p *Parser) parseOneUnpackVar() ast.UnpackVar {
	isOpt := false
	var nameTok token.Token
	if p.cur().Kind == token.OptIdent {
		isOpt = true
		nameTok = p.advance()
	} else {
		nameTok = p.expect(token.Ident, "variable name")
	}
	endPos := nameTok.Span.End
	var ty ast.TypeExpr
	if _, ok := p.match(token.Colon); ok {
		ty = p.parseTypeExpr()
		if ty != nil {
			endPos = ty.GetSpan().End
		}
	}
	return ast.UnpackVar{
		Name:      nameTok.Text,
		IsOptName: isOpt,
		Type:      ty,
		Span:      diag.Span{Start: nameTok.Span.Start, End: endPos},
	}
}

// atScopedVar reports whether the parser is at the word `scoped` of `let scoped x = ...`, rather than
// at a variable with that name.
func (p *Parser) atScopedVar() bool {
	if t := p.cur(); t.Kind != token.Ident || t.Text != "scoped" {
		return false
	}
	next := p.peekAt(1).Kind
	return next == token.Ident || next == token.OptIdent
}

func (p *Parser) parseVarStmt() *ast.VarStmt {
	kw := p.advance()
	isBind := kw.Kind == token.KwBind
	isConst := kw.Kind == token.KwConst
	scoped := p.atScopedVar()
	if scoped {
		word := p.advance()
		if kw.Kind != token.KwLet {
			p.rep.ErrorWithHint(word.Span, "only `let` takes `scoped` in a variable declaration",
				"write `let scoped "+p.cur().Text+" = ...`; the variable can't be changed or reassigned either way")
		}
	}
	first := p.parseOneUnpackVar()

	isUnpack := false
	var unpackVars []ast.UnpackVar
	if p.cur().Kind == token.Comma {
		isUnpack = true
		unpackVars = append(unpackVars, first)
		for {
			if _, ok := p.match(token.Comma); !ok {
				break
			}
			unpackVars = append(unpackVars, p.parseOneUnpackVar())
		}
	}

	p.expect(token.Assign, "after variable name in declaration")
	if _, ok := p.match(token.KwUnpack); ok {
		if !isUnpack {
			isUnpack = true
			unpackVars = []ast.UnpackVar{first}
		}
	} else if isUnpack {
		p.rep.Errorf(p.cur().Span, "unpacking into multiple variables requires the 'unpack' keyword after '=' (e.g. 'let x, y = unpack ...')")
	}

	val, fbUnwind := p.parseExprWithOptionalTopFallbackUnwind(true)
	endPos := val.GetSpan().End
	if fbUnwind != nil {
		endPos = fbUnwind.Span.End
	}
	return &ast.VarStmt{
		IsBind:         isBind,
		Scoped:         scoped,
		IsConst:        isConst,
		IsUnpack:       isUnpack,
		Name:           first.Name,
		IsOptName:      first.IsOptName,
		Type:           first.Type,
		UnpackVars:     unpackVars,
		Value:          val,
		FallbackUnwind: fbUnwind,
		Span:           diag.Span{Start: kw.Span.Start, End: endPos},
	}
}

// parseExprWithOptionalTopFallbackUnwind parses `expr` and, if `allowUnwind` is true and
// the top-level `??` is followed by an unwind statement (`b? ?? func <- 0`), parses it into `*ast.UnwindStmt`.
func (p *Parser) parseExprWithOptionalTopFallbackUnwind(allowUnwind bool) (ast.Expr, *ast.UnwindStmt) {
	if !allowUnwind {
		return p.parseExpr(), nil
	}
	// Parse everything with precedence strictly higher than `??` (prec >= 2),
	// then recursively right-associate `??` chains so `a? ?? b? ?? c` produces `a? ?? (b? ?? c)`.
	left := p.parseBinaryExpr(2, true)
	if p.cur().Kind != token.QuestQuest {
		return left, nil
	}
	p.advance() // consume `??`
	if p.isUnwindStart() {
		uw := p.parseUnwindStmt()
		return left, uw
	}
	right, rightUW := p.parseExprWithOptionalTopFallbackUnwind(true)
	if rightUW != nil {
		right = &ast.BinaryExpr{
			Op:    token.QuestQuest,
			Left:  right,
			Right: &ast.StmtBodyExpr{Stmt: rightUW, Span: rightUW.Span},
			Span:  diag.Span{Start: right.GetSpan().Start, End: rightUW.Span.End},
		}
	}
	return &ast.BinaryExpr{
		Op:    token.QuestQuest,
		Left:  left,
		Right: right,
		Span:  diag.Span{Start: left.GetSpan().Start, End: right.GetSpan().End},
	}, nil
}

// parseActionBody parses the body of an `if` branch, `for` loop, or `match` arm,
// which may be a `{ ... }` block, any expression, OR a single braceless statement (`next <-`, `for <- val`, `x += 1`).
func (p *Parser) parseActionBody() ast.Expr {
	if p.isUnwindStart() {
		uw := p.parseUnwindStmt()
		return &ast.StmtBodyExpr{Stmt: uw, Span: uw.Span}
	}
	if p.cur().Kind == token.KwLet || p.cur().Kind == token.KwBind || p.cur().Kind == token.KwConst {
		vs := p.parseVarStmt()
		return &ast.StmtBodyExpr{Stmt: vs, Span: vs.Span}
	}
	expr := p.parseExpr()
	if as := p.tryParseAssignStmt(expr, false); as != nil {
		return &ast.StmtBodyExpr{Stmt: as, Span: as.Span}
	}
	return expr
}

// -----------------------------------------------------------------------------
// Pratt Expression Parser
// -----------------------------------------------------------------------------

func (p *Parser) parseBinaryWithLabelSuppression(minPrec int, allowRange, suppressLabel bool) ast.Expr {
	prev := p.suppressTopLabelColon
	p.suppressTopLabelColon = suppressLabel
	res := p.parseBinaryExpr(minPrec, allowRange)
	p.suppressTopLabelColon = prev
	return res
}

func (p *Parser) parseExpr() ast.Expr {
	return p.parseBinaryWithLabelSuppression(1, true, false)
}

func (p *Parser) parseExprNoRange() ast.Expr {
	return p.parseBinaryWithLabelSuppression(1, false, false)
}

func (p *Parser) parseExprNoTopLabelColon() ast.Expr {
	return p.parseBinaryWithLabelSuppression(1, true, true)
}

func binaryPrec(k token.Kind) (prec int, rightAssoc bool) {
	switch k {
	case token.QuestQuest:
		return 1, true
	case token.KwOr:
		return 2, false
	case token.KwAnd:
		return 3, false
	case token.Pipe:
		return 4, false
	case token.Caret:
		return 5, false
	case token.Amp:
		return 6, false
	case token.Eq, token.Neq:
		return 7, false
	case token.Lt, token.Lte, token.Gt, token.Gte:
		return 8, false
	case token.DotDot, token.DotDotEq:
		return 9, false
	case token.Shl, token.Shr:
		return 10, false
	case token.Plus, token.Minus:
		return 11, false
	case token.Star, token.Slash, token.Percent:
		return 12, false
	default:
		return 0, false
	}
}

func isNonAssocPrec(prec int) bool {
	// Equality (`==`, `!=` at 7), relational (`<`, `<=`, `>`, `>=` at 8), and range (`..`, `..=` at 9).
	return prec == 7 || prec == 8 || prec == 9
}

func (p *Parser) parseBinaryExpr(minPrec int, allowRange bool) ast.Expr {
	left := p.parseUnaryExpr()
	lastPrec := 0
	for {
		op := p.cur().Kind
		if !allowRange && (op == token.DotDot || op == token.DotDotEq) {
			break
		}
		prec, rightAssoc := binaryPrec(op)
		if prec < minPrec {
			break
		}
		opTok := p.advance()
		if op == token.QuestQuest && p.isUnwindStart() {
			p.rep.ErrorWithHint(
				opTok.Span,
				"unwind statement after `??` is only allowed at the top level of a `let`, `bind`, or `=` statement",
				"extract the `?? <target> <- ...` into a `let` or `bind` statement",
			)
			uw := p.parseUnwindStmt()
			right := &ast.StmtBodyExpr{Stmt: uw, Span: uw.Span}
			left = &ast.BinaryExpr{
				Op:    op,
				Left:  left,
				Right: right,
				Span:  diag.Span{Start: left.GetSpan().Start, End: right.GetSpan().End},
			}
			lastPrec = prec
			continue
		}
		if lastPrec == prec && isNonAssocPrec(prec) {
			switch prec {
			case 7:
				p.rep.Errorf(opTok.Span, "chained equality operators (`==` / `!=`) are not allowed; use parentheses or `and`/`or`")
			case 8:
				p.rep.Errorf(opTok.Span, "chained comparison operators (`<` / `<=` / `>` / `>=`) are not allowed; use parentheses or `and`")
			case 9:
				p.rep.Errorf(opTok.Span, "chained range operators (`..` / `..=`) are not allowed; use parentheses if intended")
			}
		}
		nextMin := prec + 1
		if rightAssoc {
			nextMin = prec
		}
		right := p.parseBinaryExpr(nextMin, allowRange)
		lastPrec = prec
		if op == token.DotDot || op == token.DotDotEq {
			left = &ast.RangeExpr{
				Low:       left,
				High:      right,
				Inclusive: op == token.DotDotEq,
				Span:      diag.Span{Start: left.GetSpan().Start, End: right.GetSpan().End},
			}
			continue
		}
		left = &ast.BinaryExpr{
			Op:    op,
			Left:  left,
			Right: right,
			Span:  diag.Span{Start: left.GetSpan().Start, End: right.GetSpan().End},
		}
	}
	return left
}

func (p *Parser) parseUnaryExpr() ast.Expr {
	start := p.cur().Span.Start
	defer p.leaveNest()
	if p.enterNest() {
		return &ast.IntLit{Raw: "0", Val: 0, Span: p.cur().Span}
	}
	switch p.cur().Kind {
	case token.KwComptime:
		if n := p.peekAt(1).Kind; n == token.KwIf || n == token.KwFor || n == token.KwMatch {
			return p.parsePostfixExpr()
		}
		kw := p.advance()
		operand := p.parseUnaryExpr()
		return &ast.ComptimeExpr{
			Expr: operand,
			Span: diag.Span{Start: kw.Span.Start, End: operand.GetSpan().End},
		}
	case token.KwUnsafe:
		kw := p.advance()
		operand := p.parseUnaryExpr()
		return &ast.UnsafeExpr{
			Expr: operand,
			Span: diag.Span{Start: kw.Span.Start, End: operand.GetSpan().End},
		}
	case token.Minus, token.KwNot, token.Tilde, token.Amp, token.KwOwn, token.Star:
		op := p.advance().Kind
		operand := p.parseUnaryExpr()
		return &ast.UnaryExpr{
			Op:      op,
			Operand: operand,
			Span:    diag.Span{Start: start, End: operand.GetSpan().End},
		}
	default:
		if p.isUnwindStart() {
			uw := p.parseUnwindStmt()
			p.rep.Errorf(uw.Span, "`<-` unwind is a statement and cannot be used inside a sub-expression or argument list")
			return &ast.StmtBodyExpr{Stmt: uw, Span: uw.Span}
		}
		return p.parsePostfixExpr()
	}
}

func (p *Parser) parsePostfixExpr() ast.Expr {
	left := p.parsePrimaryExpr()
	for {
		switch p.cur().Kind {
		case token.Dot, token.QuestDot:
			opTok := p.advance()
			isQuestDot := opTok.Kind == token.QuestDot
			var member string
			hasOpt := false
			if p.cur().Kind == token.OptIdent {
				hasOpt = true
				member = p.advance().Text
			} else if p.cur().Kind == token.IntLit {
				member = p.advance().Text
			} else if p.cur().Kind == token.FloatLit && strings.Contains(p.cur().Text, ".") && !strings.ContainsAny(p.cur().Text, "eE") {
				parts := strings.SplitN(p.cur().Text, ".", 2)
				flTok := p.advance()
				left = &ast.MemberExpr{
					Base:     left,
					Member:   parts[0],
					QuestDot: isQuestDot,
					Span:     diag.Span{Start: left.GetSpan().Start, End: flTok.Span.End},
				}
				left = &ast.MemberExpr{
					Base:     left,
					Member:   parts[1],
					QuestDot: false,
					Span:     diag.Span{Start: left.GetSpan().Start, End: flTok.Span.End},
				}
				continue
			} else if p.cur().Kind == token.Minus && (p.peekAt(1).Kind == token.IntLit || p.peekAt(1).Kind == token.FloatLit) {
				minusTok := p.advance()
				numTok := p.advance()
				p.rep.Errorf(diag.Span{Start: minusTok.Span.Start, End: numTok.Span.End}, "negative index is not allowed in dot access; expected non-negative canonical integer after `.`")
				member = "-" + numTok.Text
			} else {
				member = p.expect(token.Ident, "field or method name after `.`").Text
			}
			// `(&items).push(x)` / `(own tx).send(v)`: a unary operand here can only come from parentheses.
			// The mark marks a captured variable in a scoped closure as changed or taken (§7.7). `&xs[a..b]`
			// is a value instead.
			base := left
			var mark token.Kind
			if u, ok := left.(*ast.UnaryExpr); ok && (u.Op == token.Amp || u.Op == token.KwOwn) && !isQuestDot && !isSlice(u.Operand) {
				base, mark = u.Operand, u.Op
			}
			left = &ast.MemberExpr{
				Base:         base,
				Member:       member,
				MemberHasOpt: hasOpt,
				QuestDot:     isQuestDot,
				BaseMark:     mark,
				Span:         diag.Span{Start: left.GetSpan().Start, End: p.peekAt(-1).Span.End},
			}

		case token.LParen:
			args, endPos := p.parseArgList()
			left = &ast.CallExpr{
				Callee: left,
				Args:   args,
				Span:   diag.Span{Start: left.GetSpan().Start, End: endPos},
			}

		case token.LBracket:
			// Check 1: Struct literal `TypeName[field: expr, ...]`, `TypeName[]`, or `mod.Point[...]`
			if mod, tname, ok := extractStructLitTarget(left); ok && p.looksLikeStructLitFields() {
				fields, endPos := p.parseStructLitFields()
				left = &ast.StructLit{
					Module:   mod,
					TypeName: tname,
					Fields:   fields,
					Span:     diag.Span{Start: left.GetSpan().Start, End: endPos},
				}
				continue
			}

			// Check 2: Generic type arguments `foo[T1, T2](...)`, `Pair[int, string][first: 1, ...]`, `Pool[Node].new()`, or `Result[int, string].Ok(...)`
			if p.looksLikeGenericTypeArgs(left) {
				targs := p.parseTypeArgBracket()
				if p.cur().Kind == token.LBracket {
					if mod, tname, ok := extractStructLitTarget(left); ok && p.looksLikeStructLitFields() {
						fields, endPos := p.parseStructLitFields()
						left = &ast.StructLit{
							Module:   mod,
							TypeName: tname,
							TypeArgs: targs,
							Fields:   fields,
							Span:     diag.Span{Start: left.GetSpan().Start, End: endPos},
						}
						continue
					}
				}
				if p.cur().Kind == token.LParen {
					args, endPos := p.parseArgList()
					left = &ast.CallExpr{
						Callee:   left,
						TypeArgs: targs,
						Args:     args,
						Span:     diag.Span{Start: left.GetSpan().Start, End: endPos},
					}
					continue
				}
				if p.cur().Kind == token.Dot {
					p.advance()
					hasOpt := false
					var member string
					var endPos diag.Pos
					if p.cur().Kind == token.OptIdent {
						hasOpt = true
						tk := p.advance()
						member = tk.Text
						endPos = tk.Span.End
					} else {
						mTok := p.expect(token.Ident, "member or method name after `.`")
						member = mTok.Text
						endPos = mTok.Span.End
					}
					left = &ast.MemberExpr{
						Base:         left,
						BaseTypeArgs: targs,
						Member:       member,
						MemberHasOpt: hasOpt,
						Span:         diag.Span{Start: left.GetSpan().Start, End: endPos},
					}
					continue
				}
			}

			// Check 3: Indexing `base[idx]` or Slicing `base[lo..hi]` / `base[lo..=hi]` / `base[..hi]` / `base[lo..]` / `base[..]`
			p.advance() // consume `[`
			if p.cur().Kind == token.DotDot || p.cur().Kind == token.DotDotEq {
				incl := p.advance().Kind == token.DotDotEq
				var high ast.Expr
				if p.cur().Kind != token.RBracket {
					high = p.parseExprNoRange()
				}
				closeBr := p.expect(token.RBracket, "closing slice `]`")
				left = &ast.SliceExpr{
					Base:      left,
					Low:       nil,
					High:      high,
					Inclusive: incl,
					Span:      diag.Span{Start: left.GetSpan().Start, End: closeBr.Span.End},
				}
			} else {
				first := p.parseExprNoRange()
				if p.cur().Kind == token.DotDot || p.cur().Kind == token.DotDotEq {
					incl := p.advance().Kind == token.DotDotEq
					var high ast.Expr
					if p.cur().Kind != token.RBracket {
						high = p.parseExprNoRange()
					}
					closeBr := p.expect(token.RBracket, "closing slice `]`")
					left = &ast.SliceExpr{
						Base:      left,
						Low:       first,
						High:      high,
						Inclusive: incl,
						Span:      diag.Span{Start: left.GetSpan().Start, End: closeBr.Span.End},
					}
				} else {
					closeBr := p.expect(token.RBracket, "closing index `]`")
					left = &ast.IndexExpr{
						Base:  left,
						Index: first,
						Span:  diag.Span{Start: left.GetSpan().Start, End: closeBr.Span.End},
					}
				}
			}

		case token.Colon:
			if !p.isResultChainStart() {
				return left
			}
			return p.parseResultChain(left)
		default:
			return left
		}
	}
}

func extractStructLitTarget(e ast.Expr) (mod, name string, ok bool) {
	switch v := e.(type) {
	case *ast.IdentExpr:
		if !v.IsOpt && v.Name != "self" {
			return "", v.Name, true
		}
	case *ast.MemberExpr:
		if v.QuestDot || v.MemberHasOpt || len(v.BaseTypeArgs) > 0 {
			return "", "", false
		}
		if id, ok2 := v.Base.(*ast.IdentExpr); ok2 && !id.IsOpt && id.Name != "self" {
			// `mod.Point[...]`
			return id.Name, v.Member, true
		}
	}
	return "", "", false
}

// isTypeIdentName reports whether name follows Lowlight's type-name convention
// (PascalCase, optionally prefixed by `_` for package-private types).
func isTypeIdentName(name string) bool {
	name = strings.TrimLeft(name, "_")
	return len(name) > 0 && name[0] >= 'A' && name[0] <= 'Z'
}

func canTakeTypeArgsBeforeDot(left ast.Expr) bool {
	switch v := left.(type) {
	case *ast.IdentExpr:
		return !v.IsOpt && v.Name != "self" && isTypeIdentName(v.Name)
	case *ast.MemberExpr:
		return !v.QuestDot && !v.MemberHasOpt && len(v.BaseTypeArgs) == 0 && isTypeIdentName(v.Member)
	default:
		return false
	}
}

func (p *Parser) looksLikeStructLitFields() bool {
	if p.cur().Kind != token.LBracket {
		return false
	}
	k1 := p.peekAt(1).Kind
	k2 := p.peekAt(2).Kind
	if k1 == token.RBracket {
		return true
	}
	return (k1 == token.Ident || k1 == token.OptIdent) && k2 == token.Colon
}

func (p *Parser) parseStructLitFields() ([]ast.StructFieldInit, diag.Pos) {
	openBr := p.expect(token.LBracket, "opening struct literal `[`")
	var fields []ast.StructFieldInit
	var lastEnd diag.Pos
	hadComma := false
	for p.cur().Kind != token.RBracket && p.cur().Kind != token.EOF {
		fStart := p.cur().Span.Start
		isOpt := false
		var fname string
		if p.cur().Kind == token.OptIdent {
			isOpt = true
			fname = p.advance().Text
		} else {
			fname = p.expect(token.Ident, "field name in struct literal").Text
		}
		p.expect(token.Colon, "after field name in struct literal")
		val := p.parseExpr()
		fields = append(fields, ast.StructFieldInit{
			Name:  fname,
			IsOpt: isOpt,
			Value: val,
			Span:  diag.Span{Start: fStart, End: val.GetSpan().End},
		})
		lastEnd = val.GetSpan().End
		if _, ok := p.match(token.Comma); ok {
			hadComma = true
		} else {
			hadComma = false
			break
		}
	}
	closeBr := p.expect(token.RBracket, "closing struct literal `]`")
	if len(fields) > 0 {
		p.checkTrailingComma(openBr, closeBr, len(fields), lastEnd, hadComma, "struct literal")
	}
	return fields, closeBr.Span.End
}

// looksLikeGenericTypeArgs speculatively checks whether `[...]` parses cleanly as non-empty TypeExpr(s)
// followed immediately by `(`, `[` (struct lit), or `.` (`Pool[Node].new()`, `Result[int, string].Ok(...)`).
func (p *Parser) looksLikeGenericTypeArgs(left ast.Expr) bool {
	if p.cur().Kind != token.LBracket {
		return false
	}
	_, _, allowStructLit := extractStructLitTarget(left)
	return p.scanGenericBracketLookahead(p.pos, canTakeTypeArgsBeforeDot(left), allowStructLit)
}

func (p *Parser) scanGenericBracketLookahead(startIdx int, allowDot, allowStructLit bool) bool {
	savePos := p.pos
	realRep := p.rep
	tempRep := diag.NewReporter()
	p.rep = tempRep
	defer func() {
		p.pos = savePos
		p.rep = realRep
	}()

	p.pos = startIdx
	p.advance() // `[`
	if p.cur().Kind == token.RBracket {
		return false
	}
	count := 0
	for p.cur().Kind != token.RBracket && p.cur().Kind != token.EOF {
		_ = p.parseTypeOrConstArg()
		if tempRep.HasErrors() {
			return false
		}
		count++
		if p.cur().Kind == token.Comma {
			p.advance()
		} else {
			break
		}
	}
	if count == 0 || p.cur().Kind != token.RBracket {
		return false
	}
	p.advance() // `]`
	next := p.cur().Kind
	if next == token.LParen {
		return true
	}
	if allowStructLit && next == token.LBracket && p.looksLikeStructLitFields() {
		return true
	}
	if allowDot && next == token.Dot && (p.peekAt(1).Kind == token.Ident || p.peekAt(1).Kind == token.OptIdent) {
		return true
	}
	return false
}

func (p *Parser) canStartPureExprNotType() bool {
	switch p.cur().Kind {
	case token.IntLit, token.FloatLit, token.CharLit, token.StringLit, token.InterpStart,
		token.KwTrue, token.KwFalse, token.KwNone, token.KwComptime,
		token.Minus, token.Tilde, token.KwNot:
		return true
	default:
		return false
	}
}

func (p *Parser) parseTypeOrConstArg() ast.TypeExpr {
	if p.canStartPureExprNotType() {
		expr := p.parseExprNoRange()
		return &ast.ConstArgType{Expr: expr, Span: expr.GetSpan()}
	}
	savePos := p.pos
	realRep := p.rep
	tempRep := diag.NewReporter()
	p.rep = tempRep
	ta := p.parseTypeExpr()
	p.rep = realRep
	if !tempRep.HasErrors() && (p.cur().Kind == token.Comma || p.cur().Kind == token.RBracket) {
		return ta
	}
	p.pos = savePos
	expr := p.parseExprNoRange()
	return &ast.ConstArgType{Expr: expr, Span: expr.GetSpan()}
}

func (p *Parser) parseTypeArgBracket() []ast.TypeExpr {
	openBr := p.expect(token.LBracket, "opening type arguments `[`")
	var targs []ast.TypeExpr
	var lastEnd diag.Pos
	hadComma := false
	for p.cur().Kind != token.RBracket && p.cur().Kind != token.EOF {
		ta := p.parseTypeOrConstArg()
		targs = append(targs, ta)
		lastEnd = ta.GetSpan().End
		if _, ok := p.match(token.Comma); ok {
			hadComma = true
		} else {
			hadComma = false
			break
		}
	}
	closeBr := p.expect(token.RBracket, "closing type arguments `]`")
	if len(targs) > 0 {
		p.checkTrailingComma(openBr, closeBr, len(targs), lastEnd, hadComma, "type argument list")
	}
	return targs
}

func (p *Parser) parseArgList() ([]ast.Expr, diag.Pos) {
	openP := p.expect(token.LParen, "opening argument list `(`")
	var args []ast.Expr
	var lastEnd diag.Pos
	hadComma := false
	for p.cur().Kind != token.RParen && p.cur().Kind != token.EOF {
		arg := p.parseExpr()
		args = append(args, arg)
		lastEnd = arg.GetSpan().End
		if _, ok := p.match(token.Comma); ok {
			hadComma = true
		} else {
			hadComma = false
			break
		}
	}
	closeP := p.expect(token.RParen, "closing argument list `)`")
	if len(args) > 0 {
		p.checkTrailingComma(openP, closeP, len(args), lastEnd, hadComma, "argument list")
	}
	return args, closeP.Span.End
}

// -----------------------------------------------------------------------------
// Primary Expressions
// -----------------------------------------------------------------------------

func (p *Parser) parsePrimaryExpr() ast.Expr {
	tk := p.cur()
	switch tk.Kind {
	case token.IntLit:
		p.advance()
		val, err := lexer.ParseIntLiteral(tk.Text)
		if err != nil {
			p.rep.Errorf(tk.Span, "%v", err)
		}
		return &ast.IntLit{Raw: tk.Text, Val: val, Span: tk.Span}

	case token.FloatLit:
		p.advance()
		val, err := lexer.ParseFloatLiteral(tk.Text)
		if err != nil {
			p.rep.Errorf(tk.Span, "%v", err)
		}
		return &ast.FloatLit{Raw: tk.Text, Val: val, Span: tk.Span}

	case token.KwTrue:
		p.advance()
		return &ast.BoolLit{Val: true, Span: tk.Span}

	case token.KwFalse:
		p.advance()
		return &ast.BoolLit{Val: false, Span: tk.Span}

	case token.KwNone:
		p.advance()
		return &ast.NoneLit{Span: tk.Span}

	case token.CharLit:
		p.advance()
		r, _ := utf8.DecodeRuneInString(tk.Text)
		return &ast.CharLit{Val: r, Span: tk.Span}

	case token.StringLit:
		p.advance()
		return &ast.StringLit{Val: tk.Text, Span: tk.Span}

	case token.InterpStart:
		return p.parseInterpString()

	case token.KwSelf:
		p.advance()
		return &ast.IdentExpr{Name: "self", Span: tk.Span}

	case token.OptIdent:
		p.advance()
		return &ast.IdentExpr{Name: tk.Text, IsOpt: true, Span: tk.Span}

	case token.Ident:
		// Check for labeled loop or labeled block: `outer: for (...)`, `outer: comptime for (...)`, `outer: while (...)`, or `blk: { ... }`
		// Suppressed at top level of a `[...]`/`#[...]` head, map key, or `match` arm clause before `:`.
		if !p.suppressTopLabelColon && p.peekAt(1).Kind == token.Colon &&
			(p.peekAt(2).Kind == token.KwFor || (p.peekAt(2).Kind == token.KwComptime && p.peekAt(3).Kind == token.KwFor) || p.peekAt(2).Kind == token.KwWhile || p.peekAt(2).Kind == token.LBrace) {
			lblTok := p.advance()
			p.advance() // `:`
			if p.cur().Kind == token.KwComptime {
				p.advance() // `comptime`
				fe := p.parseForExpr(lblTok.Text, lblTok.Span.Start)
				fe.IsComptime = true
				return fe
			}
			if p.cur().Kind == token.KwFor {
				return p.parseForExpr(lblTok.Text, lblTok.Span.Start)
			}
			if p.cur().Kind == token.KwWhile {
				return p.parseWhileExpr(lblTok.Text, lblTok.Span.Start)
			}
			return p.parseBlockExpr(lblTok.Text, false, lblTok.Span.Start)
		}
		if p.looksLikeLockExpr() {
			return p.parseLockExpr()
		}
		p.advance()
		return &ast.IdentExpr{Name: tk.Text, Span: tk.Span}

	case token.KwFn:
		return p.parseFuncLit()

	case token.KwExtern:
		// `extern fn(params) Ret: body`: a function with the C calling convention.
		if p.peekAt(1).Kind == token.KwFn {
			kw := p.advance()
			lit := p.parseFuncLit()
			lit.Extern = true
			lit.Span.Start = kw.Span.Start
			return lit
		}
		bad := p.advance()
		p.rep.Errorf(bad.Span, "`extern` in an expression starts a C-callable function literal: `extern fn(params) Ret: body`")
		return &ast.IntLit{Raw: "0", Val: 0, Span: bad.Span}

	case token.KwCl:
		// `cl(f)` converts a function to a closure; `cl(x: T) R: body` is a closure literal.
		if p.peekAt(1).Kind == token.LParen && !p.looksLikeFuncLitAt(1) {
			kw := p.advance()
			p.advance() // `(`
			arg := p.parseExpr()
			rp := p.expect(token.RParen, "closing `cl(...)` conversion")
			return &ast.CallExpr{
				Callee: &ast.IdentExpr{Name: "cl", Span: kw.Span},
				Args:   []ast.Expr{arg},
				Span:   diag.Span{Start: kw.Span.Start, End: rp.Span.End},
			}
		}
		return p.parseFuncLit()

	case token.LParen:
		if p.looksLikeFuncLit() {
			return p.parseFuncLit()
		}
		p.advance()
		inner := p.parseExpr()
		p.expect(token.RParen, "closing grouped expression `)`")
		return inner

	case token.LBracket:
		return p.parseVecOrRepeatArrayLit()

	case token.HashBrack:
		return p.parseHashLit()

	case token.PlusBrack:
		return p.parseTupleLit()

	case token.LBrace:
		return p.parseBlockExpr("", false, tk.Span.Start)

	case token.KwComptime:
		ctTok := p.advance()
		switch p.cur().Kind {
		case token.KwIf:
			ie := p.parseIfExprMode(true)
			ie.Span.Start = ctTok.Span.Start
			return ie
		case token.KwFor:
			fe := p.parseForExpr("", ctTok.Span.Start)
			fe.IsComptime = true
			return fe
		case token.KwMatch:
			me := p.parseMatchExpr()
			me.IsComptime = true
			me.Span.Start = ctTok.Span.Start
			return me
		default:
			p.rep.Errorf(p.cur().Span, "expected `if`, `for`, or `match` after `comptime`")
			return &ast.IntLit{Raw: "0", Val: 0, Span: ctTok.Span}
		}

	case token.KwIf:
		return p.parseIfExpr()

	case token.KwFor:
		return p.parseForExpr("", tk.Span.Start)

	case token.KwWhile:
		return p.parseWhileExpr("", tk.Span.Start)

	case token.KwMatch:
		return p.parseMatchExpr()

	default:
		bad := p.advance()
		p.rep.Errorf(bad.Span, "unexpected token %s (%q) in expression", bad.Kind.String(), bad.Text)
		return &ast.IntLit{Raw: "0", Val: 0, Span: bad.Span}
	}
}

func (p *Parser) parseInterpString() *ast.InterpStringExpr {
	first := p.expect(token.InterpStart, "interpolated string")
	segments := []string{first.Text}
	var exprs []ast.Expr

	for {
		expr := p.parseExpr()
		exprs = append(exprs, expr)
		if mid, ok := p.match(token.InterpMid); ok {
			segments = append(segments, mid.Text)
			continue
		}
		endTok := p.expect(token.InterpEnd, "end of interpolated string")
		segments = append(segments, endTok.Text)
		return &ast.InterpStringExpr{
			Segments: segments,
			Exprs:    exprs,
			Span:     diag.Span{Start: first.Span.Start, End: endTok.Span.End},
		}
	}
}

func (p *Parser) looksLikeFuncLit() bool {
	return p.looksLikeFuncLitAt(0)
}

// looksLikeFuncLitAt reports whether the `(` at offset off starts a function literal's parameter
// list rather than a parenthesized expression.
func (p *Parser) looksLikeFuncLitAt(off int) bool {
	if p.peekAt(off).Kind != token.LParen {
		return false
	}
	k1 := p.peekAt(off + 1).Kind
	k2 := p.peekAt(off + 2).Kind
	if k1 == token.RParen {
		return true // `(): int ...` or `() { ... }` or `() -> ...`
	}
	if (k1 == token.Ident || k1 == token.OptIdent) && k2 == token.Colon {
		k3 := p.peekAt(off + 3).Kind
		if k3 == token.LBrace || k3 == token.KwFor || k3 == token.KwWhile ||
			(k3 == token.KwComptime && p.peekAt(off+4).Kind == token.KwFor) {
			return false // `(blk: { ... })`, `(outer: for ...)`, `(outer: comptime for ...)`, `(outer: while ...)`
		}
		return true // `(a: int, ...)`
	}
	if k1 == token.KwSelf && (k2 == token.RParen || k2 == token.Comma || k2 == token.Colon) {
		return true
	}
	if (k1 == token.Amp || k1 == token.KwOwn) && k2 == token.KwSelf {
		k3 := p.peekAt(off + 3).Kind
		if k3 == token.RParen || k3 == token.Comma || k3 == token.Colon {
			return true
		}
	}
	if p.typeModifierAt(off+1, "pin") && (k2 == token.KwSelf || ((k2 == token.Amp || k2 == token.KwOwn) && p.peekAt(off+3).Kind == token.KwSelf)) {
		return true
	}
	return false
}

func (p *Parser) parseFuncLit() *ast.FuncLit {
	start := p.cur().Span.Start
	closure := p.funcKeyword("function literal")
	params, _ := p.parseParamList(true)
	var ret ast.TypeExpr
	if p.cur().Kind != token.Colon && p.canStartHeaderType() {
		ret = p.parseRetType()
	}
	p.expect(token.Colon, "before function body")
	body := p.parseExpr()
	return &ast.FuncLit{
		Params:  params,
		Ret:     ret,
		Body:    body,
		Closure: closure,
		Span:    diag.Span{Start: start, End: body.GetSpan().End},
	}
}

func (p *Parser) parseVecOrRepeatArrayLit() ast.Expr {
	openBr := p.expect(token.LBracket, "opening `[`")
	if closeBr, ok := p.match(token.RBracket); ok {
		return &ast.VecLit{
			Span: diag.Span{Start: openBr.Span.Start, End: closeBr.Span.End},
		}
	}
	first := p.parseExprNoTopLabelColon()
	if _, ok := p.match(token.Colon); ok {
		firstVal := p.parseExpr()
		elems := []ast.Expr{firstVal}
		lastEnd := firstVal.GetSpan().End
		hadComma := false
		if _, ok2 := p.match(token.Comma); ok2 {
			hadComma = true
			for p.cur().Kind != token.RBracket && p.cur().Kind != token.EOF {
				el := p.parseExpr()
				elems = append(elems, el)
				lastEnd = el.GetSpan().End
				if _, ok3 := p.match(token.Comma); ok3 {
					hadComma = true
				} else {
					hadComma = false
					break
				}
			}
		}
		closeBr := p.expect(token.RBracket, "closing `]`")
		p.checkTrailingComma(openBr, closeBr, len(elems), lastEnd, hadComma, "stack array literal")
		return &ast.ArrayLit{
			Count: first,
			Elems: elems,
			Span:  diag.Span{Start: openBr.Span.Start, End: closeBr.Span.End},
		}
	}

	elems := []ast.Expr{first}
	lastEnd := first.GetSpan().End
	hadComma := false
	if _, ok := p.match(token.Comma); ok {
		hadComma = true
		for p.cur().Kind != token.RBracket && p.cur().Kind != token.EOF {
			el := p.parseExpr()
			elems = append(elems, el)
			lastEnd = el.GetSpan().End
			if _, ok := p.match(token.Comma); ok {
				hadComma = true
			} else {
				hadComma = false
				break
			}
		}
	}
	closeBr := p.expect(token.RBracket, "closing `]`")
	p.checkTrailingComma(openBr, closeBr, len(elems), lastEnd, hadComma, "vector/array literal")
	return &ast.VecLit{
		Elems: elems,
		Span:  diag.Span{Start: openBr.Span.Start, End: closeBr.Span.End},
	}
}

func (p *Parser) parseHashLit() ast.Expr {
	openHb := p.expect(token.HashBrack, "opening `#[`")
	if closeBr, ok := p.match(token.RBracket); ok {
		return &ast.EmptyHashLit{
			Span: diag.Span{Start: openHb.Span.Start, End: closeBr.Span.End},
		}
	}
	first := p.parseExprNoTopLabelColon()
	if _, ok := p.match(token.Colon); ok {
		firstVal := p.parseExpr()
		entries := []ast.MapEntry{{
			Key:   first,
			Value: firstVal,
			Span:  diag.Span{Start: first.GetSpan().Start, End: firstVal.GetSpan().End},
		}}
		lastEnd := firstVal.GetSpan().End
		hadComma := false
		if _, ok := p.match(token.Comma); ok {
			hadComma = true
			for p.cur().Kind != token.RBracket && p.cur().Kind != token.EOF {
				k := p.parseExprNoTopLabelColon()
				p.expect(token.Colon, "between map key and value")
				v := p.parseExpr()
				entries = append(entries, ast.MapEntry{
					Key:   k,
					Value: v,
					Span:  diag.Span{Start: k.GetSpan().Start, End: v.GetSpan().End},
				})
				lastEnd = v.GetSpan().End
				if _, ok := p.match(token.Comma); ok {
					hadComma = true
				} else {
					hadComma = false
					break
				}
			}
		}
		closeBr := p.expect(token.RBracket, "closing map literal `]`")
		p.checkTrailingComma(openHb, closeBr, len(entries), lastEnd, hadComma, "map literal")
		return &ast.MapLit{
			Entries: entries,
			Span:    diag.Span{Start: openHb.Span.Start, End: closeBr.Span.End},
		}
	}

	elems := []ast.Expr{first}
	lastEnd := first.GetSpan().End
	hadComma := false
	if _, ok := p.match(token.Comma); ok {
		hadComma = true
		for p.cur().Kind != token.RBracket && p.cur().Kind != token.EOF {
			el := p.parseExpr()
			elems = append(elems, el)
			lastEnd = el.GetSpan().End
			if _, ok := p.match(token.Comma); ok {
				hadComma = true
			} else {
				hadComma = false
				break
			}
		}
	}
	closeBr := p.expect(token.RBracket, "closing set literal `]`")
	p.checkTrailingComma(openHb, closeBr, len(elems), lastEnd, hadComma, "set literal")
	return &ast.SetLit{
		Elems: elems,
		Span:  diag.Span{Start: openHb.Span.Start, End: closeBr.Span.End},
	}
}

func (p *Parser) parseTupleLit() *ast.TupleLit {
	openPb := p.expect(token.PlusBrack, "opening `+[`")
	if closeBr, ok := p.match(token.RBracket); ok {
		return &ast.TupleLit{
			Elems: nil,
			Span:  diag.Span{Start: openPb.Span.Start, End: closeBr.Span.End},
		}
	}
	var elems []ast.Expr
	var lastEnd diag.Pos
	hadComma := false
	for p.cur().Kind != token.RBracket && p.cur().Kind != token.EOF {
		el := p.parseExpr()
		elems = append(elems, el)
		lastEnd = el.GetSpan().End
		if _, ok := p.match(token.Comma); ok {
			hadComma = true
		} else {
			hadComma = false
			break
		}
	}
	closeBr := p.expect(token.RBracket, "closing tuple literal `]`")
	if len(elems) > 0 {
		p.checkTrailingComma(openPb, closeBr, len(elems), lastEnd, hadComma, "tuple literal")
	}
	return &ast.TupleLit{
		Elems: elems,
		Span:  diag.Span{Start: openPb.Span.Start, End: closeBr.Span.End},
	}
}

// -----------------------------------------------------------------------------
// Control Flow: `if`, `for`, `match`
// -----------------------------------------------------------------------------

func (p *Parser) parseIfExpr() *ast.IfExpr {
	return p.parseIfExprMode(false)
}

func (p *Parser) parseIfExprMode(isComptime bool) *ast.IfExpr {
	kw := p.expect(token.KwIf, "in `if`")
	p.expect(token.LParen, "after `if`")

	var condKind ast.IfCondKind
	mutUnwrap := false
	optVar := ""
	bindName := ""
	bindIsOpt := false
	var bindSpan diag.Span
	var condExpr ast.Expr

	if p.cur().Kind == token.OptIdent && p.peekAt(1).Kind == token.RParen {
		tok := p.advance()
		condKind = ast.IfCondOptVar
		optVar = tok.Text
		bindName = strings.TrimSuffix(tok.Text, "?")
	} else if p.cur().Kind == token.Amp && p.peekAt(1).Kind == token.OptIdent && p.peekAt(2).Kind == token.RParen {
		p.advance() // `&`
		tok := p.advance()
		condKind = ast.IfCondOptVar
		mutUnwrap = true
		optVar = tok.Text
		bindName = strings.TrimSuffix(tok.Text, "?")
	} else {
		condExpr = p.parseExpr()
		if _, ok := p.match(token.KwAs); ok {
			condKind = ast.IfCondOptBind
			if u, isU := condExpr.(*ast.UnaryExpr); isU && u.Op == token.Amp {
				mutUnwrap = true
				condExpr = u.Operand
			}
			if _, hasAmp := p.match(token.Amp); hasAmp {
				mutUnwrap = true
			}
			if p.cur().Kind == token.OptIdent {
				tok := p.advance()
				bindName = tok.Text
				bindIsOpt = true
				bindSpan = tok.Span
			} else {
				tok := p.expect(token.Ident, "unwrapped identifier after `as`")
				bindName = tok.Text
				bindSpan = tok.Span
			}
		} else {
			condKind = ast.IfCondBool
		}
	}

	p.expect(token.RParen, "closing `if (...)` condition")
	var evalType ast.TypeExpr
	if p.cur().Kind != token.Colon && p.canStartHeaderType() {
		evalType = p.parseTypeExpr()
	}
	p.expect(token.Colon, "before `if` body")
	thenBody := p.parseActionBody()
	endPos := thenBody.GetSpan().End

	var elseBody ast.Expr
	if p.cur().Kind == token.KwElse {
		p.advance() // consume `else`
		if p.cur().Kind == token.KwComptime && p.peekAt(1).Kind == token.KwIf {
			if !isComptime {
				p.rep.ErrorWithHint(
					p.cur().Span,
					"cannot attach `else comptime if` to a runtime `if`",
					"use `comptime if (...)` from the start of the chain, or `else if (...)` for runtime branches",
				)
			}
			ctTok := p.advance()
			elseIf := p.parseIfExprMode(true)
			elseIf.Span.Start = ctTok.Span.Start
			elseBody = elseIf
		} else if p.cur().Kind == token.KwIf {
			if isComptime {
				p.rep.ErrorWithHint(
					p.cur().Span,
					"expected `else comptime if` in compile-time conditional chain",
					"write `else comptime if (...)` to continue a `comptime if` chain",
				)
			}
			elseBody = p.parseIfExprMode(isComptime)
		} else {
			p.expect(token.Colon, "after `else`")
			elseBody = p.parseActionBody()
		}
		endPos = elseBody.GetSpan().End
	}

	return &ast.IfExpr{
		IsComptime: isComptime,
		CondKind:   condKind,
		MutUnwrap:  mutUnwrap,
		OptVar:     optVar,
		BindName:   bindName,
		BindIsOpt:  bindIsOpt,
		BindSpan:   bindSpan,
		Cond:       condExpr,
		EvalType:   evalType,
		Then:       thenBody,
		Else:       elseBody,
		Span:       diag.Span{Start: kw.Span.Start, End: endPos},
	}
}

func (p *Parser) currentMatchScrutCount() int {
	if len(p.matchStack) > 0 {
		return p.matchStack[len(p.matchStack)-1]
	}
	return 1
}

// skipShorthandMark returns the index after a `_.` or `!.` at i, or i. Patterns don't take one, but
// recognising the arm lets parsePattern say so.
func (p *Parser) skipShorthandMark(i int) int {
	if i+1 < len(p.toks) && p.toks[i].Kind == token.Ident && (p.toks[i].Text == "_" || p.toks[i].Text == "!") && p.toks[i+1].Kind == token.Dot {
		return i + 2
	}
	return i
}

// rejectShorthandMark reports and skips a `_.` or `!.` before a pattern's variant name.
func (p *Parser) rejectShorthandMark() {
	next := p.skipShorthandMark(p.pos)
	if next == p.pos {
		return
	}
	tk := p.cur()
	p.advance()
	p.advance()
	p.rep.ErrorWithHint(tk.Span, fmt.Sprintf("a pattern names its variant without `%s.`", tk.Text),
		fmt.Sprintf("write `%s`", p.cur().Text))
}

// isMatchDefaultAt reports whether toks[idx] starts a `match` closing arm:
// `default:` or `default <MatchClauses>:`. Keeping `default` contextual lets it
// remain a normal identifier outside `match` closing arms.
func (p *Parser) isMatchDefaultAt(idx int, scrutCount int) bool {
	if idx < 0 || idx >= len(p.toks) {
		return false
	}
	tk := p.toks[idx]
	if tk.Kind != token.Ident || tk.Text != "default" {
		return false
	}
	if idx+1 < len(p.toks) && p.toks[idx+1].Kind == token.Colon {
		return true
	}
	if scrutCount == resultChainScrutCount {
		return p.isChainDefaultAt(idx)
	}
	savePos := p.pos
	realRep := p.rep
	tempRep := diag.NewReporter()
	p.rep = tempRep
	defer func() {
		p.pos = savePos
		p.rep = realRep
	}()
	p.pos = p.skipShorthandMark(idx + 1)
	_ = p.parseMatchArmCases(scrutCount)
	if tempRep.HasErrors() {
		return false
	}
	return p.cur().Kind == token.Colon
}

func (p *Parser) parseForExpr(label string, startPos diag.Pos) *ast.ForExpr {
	kw := p.expect(token.KwFor, "in `for`")
	if startPos.Line == 0 {
		startPos = kw.Span.Start
	}
	p.expect(token.LParen, "after `for`")

	fe := &ast.ForExpr{Label: label}
	if p.looksLikeForInHeader() {
		// Parse `[&]var1 [, [&]var2] in ...`
		if _, ok := p.match(token.Amp); ok {
			fe.Var1Mut = true
		}
		fe.Var1, fe.Var1IsOpt = p.parseLoopVarName()
		if _, ok := p.match(token.Comma); ok {
			if fe.Var1Mut {
				p.rep.Errorf(kw.Span, "in two-variable `for (i, &item in ...)`, `&` goes on the second variable, not the index/key")
			}
			if _, ok2 := p.match(token.Amp); ok2 {
				fe.Var2Mut = true
			}
			fe.Var2, fe.Var2IsOpt = p.parseLoopVarName()
		}
		p.expect(token.KwIn, "in `for (... in ...)`")
		firstExpr := p.parseExpr()
		if re, ok := firstExpr.(*ast.RangeExpr); ok {
			fe.Kind = ast.ForRange
			fe.Inclusive = re.Inclusive
			fe.CondOrIter = re.Low
			fe.RangeEnd = re.High
		} else {
			fe.Kind = ast.ForIter
			fe.CondOrIter = firstExpr
		}
	} else {
		fe.Kind = ast.ForCond
		fe.CondOrIter = p.parseExpr()
	}

	p.expect(token.RParen, "closing `for (...)`")
	if p.cur().Kind != token.Colon && p.canStartHeaderType() {
		fe.EvalType = p.parseTypeExpr()
	}
	p.expect(token.Colon, "before `for` body")
	fe.Body = p.parseActionBody()
	endPos := fe.Body.GetSpan().End

	if p.cur().Kind == token.KwElse {
		p.advance()
		p.expect(token.Colon, "after `else`")
		fe.Else = p.parseActionBody()
		endPos = fe.Else.GetSpan().End
	}
	fe.Span = diag.Span{Start: startPos, End: endPos}
	return fe
}

func (p *Parser) parseWhileExpr(label string, startPos diag.Pos) *ast.WhileExpr {
	kw := p.expect(token.KwWhile, "in `while`")
	if label == "" {
		startPos = kw.Span.Start
	}
	p.expect(token.LParen, "after `while`")

	we := &ast.WhileExpr{Label: label}
	if p.looksLikeForInHeader() {
		// Parse `[&]var1 [, [&]var2] in ...`
		if _, ok := p.match(token.Amp); ok {
			we.Var1Mut = true
		}
		we.Var1, we.Var1IsOpt = p.parseLoopVarName()
		if _, ok := p.match(token.Comma); ok {
			if we.Var1Mut {
				p.rep.Errorf(kw.Span, "in two-variable `while (i, &item in ...)`, `&` goes on the second variable, not the index/key")
			}
			if _, ok2 := p.match(token.Amp); ok2 {
				we.Var2Mut = true
			}
			we.Var2, we.Var2IsOpt = p.parseLoopVarName()
		}
		p.expect(token.KwIn, "in `while (... in ...)`")
		firstExpr := p.parseExpr()
		if re, ok := firstExpr.(*ast.RangeExpr); ok {
			we.Kind = ast.ForRange
			we.Inclusive = re.Inclusive
			we.CondOrIter = re.Low
			we.RangeEnd = re.High
		} else {
			we.Kind = ast.ForIter
			we.CondOrIter = firstExpr
		}
	} else {
		we.Kind = ast.ForCond
		we.CondOrIter = p.parseExpr()
	}

	p.expect(token.RParen, "closing `while (...)`")
	if p.cur().Kind != token.Colon && p.canStartHeaderType() {
		we.EvalType = p.parseTypeExpr()
	}
	p.expect(token.Colon, "before `while` body")
	we.Body = p.parseActionBody()
	endPos := we.Body.GetSpan().End

	if p.cur().Kind == token.KwElse {
		p.advance()
		p.expect(token.Colon, "after `else`")
		we.Else = p.parseActionBody()
		endPos = we.Else.GetSpan().End
	}
	we.Span = diag.Span{Start: startPos, End: endPos}
	return we
}

func (p *Parser) parseLoopVarName() (string, bool) {
	if p.cur().Kind == token.OptIdent {
		tk := p.advance()
		return tk.Text, true
	}
	return p.expect(token.Ident, "loop variable name").Text, false
}

// looksLikeLockExpr reports whether the current token starts `lock([&]name in ...)`. `lock` is an
// ordinary name anywhere else.
func (p *Parser) looksLikeLockExpr() bool {
	if p.cur().Kind != token.Ident || p.cur().Text != "lock" || p.peekAt(1).Kind != token.LParen {
		return false
	}
	i := 2
	if p.peekAt(i).Kind == token.Amp {
		i++
	}
	k := p.peekAt(i).Kind
	return (k == token.Ident || k == token.OptIdent) && p.peekAt(i+1).Kind == token.KwIn
}

func (p *Parser) parseLockExpr() *ast.LockExpr {
	kw := p.advance() // `lock`
	p.advance()       // `(`
	le := &ast.LockExpr{}
	if _, ok := p.match(token.Amp); ok {
		le.VarMut = true
	}
	name := p.advance()
	le.Var, le.VarIsOpt, le.VarSpan = name.Text, name.Kind == token.OptIdent, name.Span
	p.expect(token.KwIn, "in `lock(name in value)`")
	le.Subject = p.parseExpr()
	p.expect(token.RParen, "closing `lock(...)`")
	isTimeout := func() bool { return p.cur().Kind == token.Ident && p.cur().Text == "timeout" }
	if _, ok := p.match(token.KwWhen); ok {
		p.expect(token.LParen, "after `when`")
		le.When = p.parseExpr()
		p.expect(token.RParen, "closing `when(...)`")
	} else if isTimeout() {
		p.rep.ErrorWithHint(p.cur().Span, "`timeout` needs a `when(...)` before it", "write `lock(&v in m) when(cond) timeout(d): ...`")
	}
	if isTimeout() {
		p.advance()
		p.expect(token.LParen, "after `timeout`")
		le.Timeout = p.parseExpr()
		p.expect(token.RParen, "closing `timeout(...)`")
	}
	p.expect(token.Colon, "before `lock` body")
	le.Body = p.parseActionBody()
	le.Span = diag.Span{Start: kw.Span.Start, End: le.Body.GetSpan().End}
	return le
}

func (p *Parser) looksLikeForInHeader() bool {
	i := p.pos
	if p.toks[i].Kind == token.Amp {
		i++
	}
	if i >= len(p.toks) || (p.toks[i].Kind != token.Ident && p.toks[i].Kind != token.OptIdent) {
		return false
	}
	i++
	if i < len(p.toks) && p.toks[i].Kind == token.KwIn {
		return true
	}
	if i < len(p.toks) && p.toks[i].Kind == token.Comma {
		i++
		if i < len(p.toks) && p.toks[i].Kind == token.Amp {
			i++
		}
		if i < len(p.toks) && (p.toks[i].Kind == token.Ident || p.toks[i].Kind == token.OptIdent) {
			i++
			return i < len(p.toks) && p.toks[i].Kind == token.KwIn
		}
	}
	return false
}

func (p *Parser) parenHasCommaAtDepthOne() bool {
	if p.cur().Kind != token.LParen {
		return false
	}
	depth := 0
	for i := p.pos; i < len(p.toks); i++ {
		switch p.toks[i].Kind {
		case token.LParen:
			depth++
		case token.RParen:
			depth--
			if depth == 0 {
				return false
			}
		case token.Comma:
			if depth == 1 {
				return true
			}
		case token.Colon, token.EOF, token.KwWhen, token.KwElse:
			if depth <= 0 {
				return false
			}
		}
	}
	return false
}

// resultChainScrutCount is pushed on matchStack while parsing a result chain's arms, so contextual
// `default` detection uses the chain's pattern grammar (and recognizes `default panic`).
const resultChainScrutCount = -1

// isResultChainStart reports whether the current `:` opens a result chain on the expression just
// parsed: `expr: when Failure(...): ...` or `expr: default ...` (`default:`, `default panic`,
// `default Failure(...):`).
func (p *Parser) isResultChainStart() bool {
	if p.cur().Kind != token.Colon || p.pos+1 >= len(p.toks) {
		return false
	}
	next := p.toks[p.pos+1]
	if next.Kind == token.KwWhen {
		return true
	}
	return next.Kind == token.Ident && next.Text == "default" && p.isChainDefaultAt(p.pos+1)
}

// isChainDefaultAt reports whether toks[idx] (a `default` word) starts a result chain's closing
// arm: `default:`, `default panic`, or `default Failure[(bindings)][, Failure...]:`.
func (p *Parser) isChainDefaultAt(idx int) bool {
	i := idx + 1
	if i >= len(p.toks) {
		return false
	}
	if p.toks[i].Kind == token.Colon {
		return true
	}
	if p.toks[i].Kind == token.Ident && p.toks[i].Text == "panic" {
		return i+1 >= len(p.toks) || p.toks[i+1].Kind != token.LParen
	}
	for {
		i = p.skipShorthandMark(i)
		if i >= len(p.toks) || p.toks[i].Kind != token.Ident {
			return false
		}
		i++
		if i < len(p.toks) && p.toks[i].Kind == token.LParen {
			depth := 0
			for ; i < len(p.toks); i++ {
				if p.toks[i].Kind == token.LParen {
					depth++
				} else if p.toks[i].Kind == token.RParen {
					depth--
					if depth == 0 {
						i++
						break
					}
				} else if p.toks[i].Kind == token.EOF || p.toks[i].Kind == token.Semi {
					return false
				}
			}
		}
		if i < len(p.toks) && p.toks[i].Kind == token.Comma {
			i++
			continue
		}
		return i < len(p.toks) && p.toks[i].Kind == token.Colon
	}
}

// parseResultChain parses `subject: when Failure(x): body ... default ...` into a MatchExpr with
// ResultChain set. The current token is the `:` after the subject.
func (p *Parser) parseResultChain(subject ast.Expr) ast.Expr {
	p.expect(token.Colon, "after result chain subject")
	p.matchStack = append(p.matchStack, resultChainScrutCount)
	defer func() {
		p.matchStack = p.matchStack[:len(p.matchStack)-1]
	}()
	me := &ast.MatchExpr{
		Scrutinees:  []ast.Expr{subject},
		ResultChain: true,
	}
	for p.cur().Kind == token.KwWhen {
		wTok := p.advance()
		cases := p.parseChainCases()
		p.expect(token.Colon, "after `when` pattern")
		p.inMatchArm++
		body := p.parseActionBody()
		p.inMatchArm--
		me.Arms = append(me.Arms, ast.MatchArm{
			Cases: cases,
			Body:  body,
			Span:  diag.Span{Start: wTok.Span.Start, End: body.GetSpan().End},
		})
	}
	if p.cur().Kind == token.Semi && p.cur().AutoSemi && p.isMatchDefaultAt(p.pos+1, resultChainScrutCount) {
		p.advance()
	}
	end := subject.GetSpan().End
	if len(me.Arms) > 0 {
		end = me.Arms[len(me.Arms)-1].Span.End
	}
	if p.isMatchDefaultAt(p.pos, resultChainScrutCount) {
		defTok := p.advance()
		if p.cur().Kind == token.Ident && p.cur().Text == "panic" {
			panicTok := p.advance()
			me.DefaultPanic = true
			me.DefaultPanicSpan = diag.Span{Start: defTok.Span.Start, End: panicTok.Span.End}
			end = panicTok.Span.End
		} else {
			var defCases []ast.MatchCase
			if p.cur().Kind != token.Colon {
				defCases = p.parseChainCases()
			}
			p.expect(token.Colon, "after `default` in result chain")
			p.inMatchArm++
			defBody := p.parseActionBody()
			p.inMatchArm--
			me.Arms = append(me.Arms, ast.MatchArm{
				Cases:     defCases,
				IsDefault: true,
				Body:      defBody,
				Span:      diag.Span{Start: defTok.Span.Start, End: defBody.GetSpan().End},
			})
			end = defBody.GetSpan().End
		}
	} else {
		p.rep.ErrorWithHint(p.cur().Span,
			"result chain must terminate with a `default` arm",
			"write `default <Failure>:` for the last failure case, `default:` for the rest, or `default panic` to panic on unhandled failures")
	}
	me.Span = diag.Span{Start: subject.GetSpan().Start, End: end}
	return me
}

// parseChainCases parses the comma-separated bare failure patterns of one result chain arm:
// `Missing(why)`, `Forbidden`, `Expired(_), Missing(_)`.
func (p *Parser) parseChainCases() []ast.MatchCase {
	var cases []ast.MatchCase
	for {
		p.rejectShorthandMark()
		nameTok := p.expect(token.Ident, "failure variant name in result chain")
		placeholder := &ast.IdentExpr{Span: diag.Span{Start: nameTok.Span.Start, End: nameTok.Span.Start}}
		vp := &ast.VariantPattern{
			Target:     &ast.MemberExpr{Base: placeholder, Member: nameTok.Text, Span: nameTok.Span},
			Contextual: true,
			Span:       nameTok.Span,
		}
		if p.cur().Kind == token.LParen {
			bindings, endPos := p.parseTupleVariantPatternBindings()
			vp.Bindings = bindings
			vp.Span.End = endPos
		}
		cases = append(cases, ast.MatchCase{Patterns: []ast.Pattern{vp}, Span: vp.Span})
		if _, ok := p.match(token.Comma); !ok {
			break
		}
	}
	return cases
}

func (p *Parser) parseMatchExpr() *ast.MatchExpr {
	kw := p.expect(token.KwMatch, "in `match`")
	var scruts []ast.Expr
	var evalType ast.TypeExpr
	if p.cur().Kind == token.LParen {
		openP := p.advance()
		if p.cur().Kind == token.RParen {
			// `match ()`
			p.advance()
		} else {
			var lastEnd diag.Pos
			hadComma := false
			for p.cur().Kind != token.RParen && p.cur().Kind != token.EOF {
				e := p.parseExpr()
				scruts = append(scruts, e)
				lastEnd = e.GetSpan().End
				if _, ok := p.match(token.Comma); ok {
					hadComma = true
				} else {
					hadComma = false
					break
				}
			}
			closeP := p.expect(token.RParen, "closing `match (...)`")
			if len(scruts) > 0 {
				p.checkTrailingComma(openP, closeP, len(scruts), lastEnd, hadComma, "match argument list")
			}
		}
		if p.cur().Kind != token.Colon && p.canStartHeaderType() {
			evalType = p.parseTypeExpr()
		}
		p.expect(token.Colon, "after `match (...)`")
	} else {
		p.expect(token.Colon, "after `match`")
	}
	numScrut := len(scruts)
	p.matchStack = append(p.matchStack, numScrut)
	defer func() {
		p.matchStack = p.matchStack[:len(p.matchStack)-1]
	}()

	var arms []ast.MatchArm
	for p.cur().Kind == token.KwWhen {
		wTok := p.advance()
		cases := p.parseMatchArmCases(numScrut)
		if p.cur().Kind == token.Comma && numScrut >= 2 {
			p.rep.ErrorWithHint(p.cur().Span,
				fmt.Sprintf("too many patterns for %d-argument match (got extra comma)", numScrut),
				"in multi-argument match, wrap multiple combinations in parentheses: `when (a, b), (c, d):`")
		}
		p.expect(token.Colon, "after `when` pattern")
		p.inMatchArm++
		body := p.parseActionBody()
		p.inMatchArm--
		arms = append(arms, ast.MatchArm{
			Cases:     cases,
			IsDefault: false,
			Body:      body,
			Span:      diag.Span{Start: wTok.Span.Start, End: body.GetSpan().End},
		})
	}

	if p.cur().Kind == token.Semi && p.cur().AutoSemi && p.isMatchDefaultAt(p.pos+1, numScrut) {
		p.advance()
	}
	if p.isMatchDefaultAt(p.pos, numScrut) {
		defTok := p.advance()
		var defCases []ast.MatchCase
		if p.cur().Kind != token.Colon {
			if numScrut == 0 {
				p.rep.ErrorWithHint(p.cur().Span,
					"0-argument `match` expression must terminate with a bare `default:` arm",
					"write `default:` for the catch-all fallback")
			}
			defCases = p.parseMatchArmCases(numScrut)
			for _, dc := range defCases {
				for _, pat := range dc.Patterns {
					if _, isCP := pat.(*ast.ContainsPattern); isCP {
						p.rep.Errorf(pat.GetSpan(), "cannot use `in` containment pattern in a `default` arm (`default` must be exhaustive)")
					}
				}
			}
		}
		p.expect(token.Colon, "after `default` in `match`")
		p.inMatchArm++
		defBody := p.parseActionBody()
		p.inMatchArm--

		arms = append(arms, ast.MatchArm{
			Cases:     defCases,
			IsDefault: true,
			Body:      defBody,
			Span:      diag.Span{Start: defTok.Span.Start, End: defBody.GetSpan().End},
		})
	} else if p.cur().Kind == token.KwElse && p.peekAt(1).Kind == token.Colon {
		p.rep.Report(diag.Diagnostic{
			Severity: diag.Error,
			Span:     p.cur().Span,
			Message:  "non-exhaustive 'match' expression: 'match' must terminate with a 'default' arm, not 'else'",
			Hint:     "write 'default <Pattern>:' if matching the final variant exhaustively, or 'default:' for a catch-all fallback",
			Data:     map[string]string{"kind": "else_to_default"},
		})
	} else {
		p.rep.ErrorWithHint(p.cur().Span,
			"non-exhaustive 'match' expression: must terminate with a 'default' arm",
			"write 'default <Pattern>:' if matching the final variant exhaustively, or 'default:' for a catch-all fallback")
	}

	endSpan := kw.Span.End
	if len(arms) > 0 {
		endSpan = arms[len(arms)-1].Span.End
	}

	return &ast.MatchExpr{
		Scrutinees: scruts,
		EvalType:   evalType,
		Arms:       arms,
		Span:       diag.Span{Start: kw.Span.Start, End: endSpan},
	}
}

func (p *Parser) parseMatchArmCases(numScrut int) []ast.MatchCase {
	var cases []ast.MatchCase
	if numScrut == 0 {
		for {
			if p.cur().Kind == token.KwIn {
				inTok := p.advance()
				p.rep.ErrorWithHint(inTok.Span,
					"cannot use `when in ...` in a 0-argument `match`",
					"provide a scrutinee (`match (x): when in ...:`) or write a boolean condition expression")
				container := p.parseExprNoTopLabelColon()
				cases = append(cases, ast.MatchCase{
					Patterns: []ast.Pattern{&ast.ContainsPattern{Container: container, Span: diag.Span{Start: inTok.Span.Start, End: container.GetSpan().End}}},
					Span:     diag.Span{Start: inTok.Span.Start, End: container.GetSpan().End},
				})
			} else {
				cond := p.parseExprNoTopLabelColon()
				cases = append(cases, ast.MatchCase{
					Patterns: []ast.Pattern{&ast.ExprPattern{Expr: cond, Span: cond.GetSpan()}},
					Span:     cond.GetSpan(),
				})
			}
			if _, ok := p.match(token.Comma); !ok {
				break
			}
		}
		return cases
	}

	if numScrut == 1 {
		for {
			pat := p.parseSinglePattern()
			cases = append(cases, ast.MatchCase{
				Patterns: []ast.Pattern{pat},
				Span:     pat.GetSpan(),
			})
			if _, ok := p.match(token.Comma); !ok {
				break
			}
		}
		return cases
	}

	// Multi-argument match (numScrut >= 2)
	if p.cur().Kind == token.LParen && p.parenHasCommaAtDepthOne() {
		for {
			openP := p.expect(token.LParen, "opening pattern tuple `(`")
			var pats []ast.Pattern
			for i := 0; i < numScrut; i++ {
				pat := p.parseSinglePattern()
				pats = append(pats, pat)
				if i < numScrut-1 {
					p.expect(token.Comma, "separating patterns in pattern tuple")
				}
			}
			if _, ok := p.match(token.Comma); ok {
				// optional trailing comma
			}
			closeP := p.expect(token.RParen, "closing pattern tuple `)`")
			cases = append(cases, ast.MatchCase{
				Patterns: pats,
				Span:     diag.Span{Start: openP.Span.Start, End: closeP.Span.End},
			})
			if _, ok := p.match(token.Comma); !ok {
				break
			}
			if p.cur().Kind != token.LParen {
				break
			}
		}
		return cases
	}

	// Single combination without outer parentheses
	var pats []ast.Pattern
	for i := 0; i < numScrut; i++ {
		pat := p.parseSinglePattern()
		pats = append(pats, pat)
		if i < numScrut-1 {
			p.expect(token.Comma, "separating patterns for match arguments")
		}
	}
	cases = append(cases, ast.MatchCase{
		Patterns: pats,
		Span:     diag.Span{Start: pats[0].GetSpan().Start, End: pats[len(pats)-1].GetSpan().End},
	})
	return cases
}

func (p *Parser) parseSinglePattern() ast.Pattern {
	defer p.leaveNest()
	if p.enterNest() {
		return &ast.WildcardPattern{Span: p.cur().Span}
	}
	if p.cur().Kind == token.KwIn {
		inTok := p.advance()
		container := p.parseExprNoTopLabelColon()
		return &ast.ContainsPattern{
			Container: container,
			Span:      diag.Span{Start: inTok.Span.Start, End: container.GetSpan().End},
		}
	}
	p.rejectShorthandMark()
	if p.cur().Kind == token.Ident && p.cur().Text == "_" {
		tk := p.advance()
		return &ast.WildcardPattern{Span: tk.Span}
	}
	first := p.parsePatternAtom()
	if id, isId := first.(*ast.IdentExpr); isId && !id.IsOpt && id.Name != "self" {
		if p.cur().Kind == token.LParen {
			args, endPos := p.parseArgList()
			return &ast.MethodPattern{
				Method:     id.Name,
				MethodSpan: id.Span,
				Args:       args,
				Span:       diag.Span{Start: id.Span.Start, End: endPos},
			}
		}
		if p.cur().Kind == token.LBracket && p.looksLikeGenericTypeArgs(first) && p.peekAfterBracketIs(token.LParen) {
			targs := p.parseTypeArgBracket()
			args, endPos := p.parseArgList()
			return &ast.MethodPattern{
				Method:     id.Name,
				MethodSpan: id.Span,
				TypeArgs:   targs,
				Args:       args,
				Span:       diag.Span{Start: id.Span.Start, End: endPos},
			}
		}
	}
	if _, isMem := first.(*ast.MemberExpr); isMem {
		if p.cur().Kind == token.LParen {
			bindings, endPos := p.parseTupleVariantPatternBindings()
			return &ast.VariantPattern{
				Target:   first,
				Bindings: bindings,
				Span:     diag.Span{Start: first.GetSpan().Start, End: endPos},
			}
		}
	}
	if p.cur().Kind == token.DotDot || p.cur().Kind == token.DotDotEq {
		incl := p.advance().Kind == token.DotDotEq
		high := p.parsePatternAtom()
		rng := &ast.RangeExpr{
			Low:       first,
			High:      high,
			Inclusive: incl,
			Span:      diag.Span{Start: first.GetSpan().Start, End: high.GetSpan().End},
		}
		return &ast.ExprPattern{
			Expr: rng,
			Span: rng.Span,
		}
	}
	return &ast.ExprPattern{
		Expr: first,
		Span: first.GetSpan(),
	}
}

func (p *Parser) parsePatternAtom() ast.Expr {
	prev := p.suppressTopLabelColon
	p.suppressTopLabelColon = true
	defer func() { p.suppressTopLabelColon = prev }()
	if p.cur().Kind == token.Minus {
		m := p.advance()
		operand := p.parsePrimaryExpr()
		return &ast.UnaryExpr{
			Op:      token.Minus,
			Operand: operand,
			Span:    diag.Span{Start: m.Span.Start, End: operand.GetSpan().End},
		}
	}
	base := p.parsePrimaryExpr()
	for {
		if p.cur().Kind == token.LBracket && p.scanGenericBracketLookahead(p.pos, canTakeTypeArgsBeforeDot(base), false) && p.peekAfterBracketIs(token.Dot) {
			targs := p.parseTypeArgBracket()
			p.expect(token.Dot, "after generic enum type arguments in pattern")
			mem := p.expect(token.Ident, "enum variant in pattern")
			base = &ast.MemberExpr{
				Base:         base,
				BaseTypeArgs: targs,
				Member:       mem.Text,
				Span:         diag.Span{Start: base.GetSpan().Start, End: mem.Span.End},
			}
			continue
		}
		if p.cur().Kind == token.Dot {
			p.advance()
			mem := p.expect(token.Ident, "enum variant in pattern")
			base = &ast.MemberExpr{
				Base:   base,
				Member: mem.Text,
				Span:   diag.Span{Start: base.GetSpan().Start, End: mem.Span.End},
			}
			continue
		}
		break
	}
	return base
}

func (p *Parser) peekAfterBracketIs(kind token.Kind) bool {
	depth := 0
	for i := p.pos; i < len(p.toks); i++ {
		switch p.toks[i].Kind {
		case token.LBracket, token.HashBrack:
			depth++
		case token.RBracket:
			depth--
			if depth == 0 {
				return i+1 < len(p.toks) && p.toks[i+1].Kind == kind
			}
		case token.EOF:
			return false
		}
	}
	return false
}

func (p *Parser) parsePatternBindAtom() ast.VariantPatternBinding {
	start := p.cur().Span.Start
	if p.cur().Kind == token.Ident && p.cur().Text == "_" {
		tk := p.advance()
		return ast.VariantPatternBinding{
			IsWildcard: true,
			Span:       tk.Span,
		}
	}
	mode := ast.PatternBindRead
	if _, ok := p.match(token.Amp); ok {
		mode = ast.PatternBindMut
	} else if _, ok := p.match(token.KwOwn); ok {
		mode = ast.PatternBindOwn
	}
	isOpt := false
	var bname string
	var endPos diag.Pos
	if p.cur().Kind == token.OptIdent {
		isOpt = true
		tk := p.advance()
		bname = tk.Text
		endPos = tk.Span.End
	} else {
		tk := p.expect(token.Ident, "pattern binding variable name")
		bname = tk.Text
		endPos = tk.Span.End
	}
	return ast.VariantPatternBinding{
		BindName:  bname,
		IsOptName: isOpt,
		Mode:      mode,
		Span:      diag.Span{Start: start, End: endPos},
	}
}

func (p *Parser) parseTupleVariantPatternBindings() ([]ast.VariantPatternBinding, diag.Pos) {
	openP := p.expect(token.LParen, "opening variant destructuring `(`")
	var bindings []ast.VariantPatternBinding
	var lastEnd diag.Pos
	hadComma := false
	for p.cur().Kind != token.RParen && p.cur().Kind != token.EOF {
		b := p.parsePatternBindAtom()
		bindings = append(bindings, b)
		lastEnd = b.Span.End
		if _, ok := p.match(token.Comma); ok {
			hadComma = true
		} else {
			hadComma = false
			break
		}
	}
	closeP := p.expect(token.RParen, "closing variant destructuring `)`")
	if len(bindings) > 0 {
		p.checkTrailingComma(openP, closeP, len(bindings), lastEnd, hadComma, "variant pattern")
	}
	return bindings, closeP.Span.End
}

func isSlice(e ast.Expr) bool {
	_, ok := e.(*ast.SliceExpr)
	return ok
}
