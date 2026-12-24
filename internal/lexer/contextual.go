package lexer

import "lowlight/internal/token"

// ContextualKeyword is the kind of a word that is a keyword only where it stands, such as `scoped` before a
// type or `next` before `<-`. The lexer calls those identifiers. With a kind of their own, no tool
// takes one for a name, or a name for one.
const ContextualKeyword token.Kind = 1 << 16

// MarkContextualKeywords gives those words in toks, all the tokens of a file, that kind. It follows the
// parser, which decides by the tokens around the word.
func MarkContextualKeywords(toks []token.Token) []token.Token {
	// Whether a `match` or a result chain has begun in each open bracket, so that `default` can end it.
	arms := []bool{false}
	for i := range toks {
		switch tk := &toks[i]; tk.Kind {
		case token.LParen, token.LBracket, token.HashBrack, token.PlusBrack, token.LBrace:
			arms = append(arms, false)
		case token.RParen, token.RBracket, token.RBrace:
			if len(arms) > 1 {
				arms = arms[:len(arms)-1]
			}
		case token.KwMatch, token.KwWhen:
			arms[len(arms)-1] = true
		case token.Ident:
			if isContextualKeyword(toks, i, arms[len(arms)-1]) {
				tk.Kind = ContextualKeyword
			}
		}
	}
	return toks
}

func isContextualKeyword(toks []token.Token, i int, inArms bool) bool {
	at := func(i int) token.Token {
		if i < 0 || i >= len(toks) {
			return token.Token{}
		}
		return toks[i]
	}
	prev, next := at(i-1), at(i+1)
	if prev.Kind == token.Dot && prev.Span.End.Line == toks[i].Span.Start.Line {
		return false // a member
	}
	switch toks[i].Text {
	case "scoped":
		if prev.Kind == token.KwDefine {
			return false // the name of a type
		}
		switch next.Kind {
		case token.KwStruct, token.KwEnum, token.OptIdent:
			return true
		case token.LParen:
			if next.Span.Start.Offset == toks[i].Span.End.Offset {
				end := closing(toks, i+1)
				return startsType(toks, end+1) // `scoped(a, b) T`, not the call `scoped(a, b)`
			}
		}
		return startsType(toks, i+1)
	case "next":
		return next.Kind == token.Unwind || next.Kind == token.Ident && at(i+2).Kind == token.Unwind
	case "packed":
		return prev.Kind == token.KwDefine && next.Kind == token.Ident
	case "result":
		// Documentation shows a declaration without its members.
		if next.Kind != token.LBracket && !next.AutoSemi || prev.Kind == token.KwDefine {
			return false
		}
		for j := i - 1; j >= 0 && toks[j].Span.Start.Line == toks[i].Span.Start.Line; j-- {
			if toks[j].Kind == token.KwDefine {
				return true
			}
		}
	case "default":
		switch prev.Kind {
		case token.KwLet, token.KwBind, token.KwConst, token.Comma, token.LParen, token.LBracket:
			return false
		}
		return (inArms || prev.Kind == token.Colon) && (next.Kind == token.Colon || next.Kind == token.Ident)
	case "lock":
		v := i + 2
		if at(v).Kind == token.Amp {
			v++
		}
		return next.Kind == token.LParen && at(v+1).Kind == token.KwIn // `lock(&v in m):`
	case "timeout":
		return prev.Kind == token.RParen && next.Kind == token.LParen
	}
	return false
}

// startsType reports whether toks[i], which follows `scoped`, starts a type.
func startsType(toks []token.Token, i int) bool {
	if i >= len(toks) {
		return false
	}
	end := toks[i].Span.End.Offset
	switch toks[i].Kind {
	case token.Ident, token.KwSelfType, token.Question, token.HashBrack, token.PlusBrack, token.LParen, token.KwFn,
		token.KwCl, token.KwExtern, token.KwOwn:
		return true
	case token.Amp:
		return i+1 < len(toks) && toks[i+1].Span.Start.Offset == end // else it is an operator
	case token.LBracket:
		return i > 0 && toks[i].Span.Start.Offset != toks[i-1].Span.End.Offset // else it is an index
	}
	return false
}

// closing returns the index of the bracket that closes toks[i], or len(toks).
func closing(toks []token.Token, i int) int {
	depth := 0
	for ; i < len(toks); i++ {
		switch toks[i].Kind {
		case token.LParen, token.LBracket, token.HashBrack, token.PlusBrack, token.LBrace:
			depth++
		case token.RParen, token.RBracket, token.RBrace:
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return len(toks)
}
