package lsp

import (
	"fmt"
	"reflect"

	"lowlight/internal/ast"
	"lowlight/internal/diag"
	"lowlight/internal/token"
)

// signatureParam is a parameter of a function type or of a method that an interface requires. Its name can
// only be used in the `scoped(...)` lists of the same signature.
type signatureParam struct {
	param  ast.Param
	params []ast.Param
	ret    ast.TypeExpr
}

// signatureParamAt returns the parameter that tok, at offset, declares or names, or nil if it does neither.
func signatureParamAt(file *ast.File, offset int, tok token.Token) *signatureParam {
	if file == nil || tok.Kind != token.Ident && tok.Kind != token.OptIdent {
		return nil
	}
	var found *signatureParam
	look := func(params []ast.Param, ret ast.TypeExpr) {
		for _, p := range params {
			if atParam(p, params, ret, offset, tok) {
				found = &signatureParam{param: p, params: params, ret: ret}
			}
		}
	}
	walkAST(reflect.ValueOf(file), offset, func(node any) {
		switch v := node.(type) {
		case ast.FuncType:
			look(v.Params, v.Ret)
		case ast.InterfaceMethod:
			look(v.Params, v.Ret)
		}
	})
	return found
}

// spans returns where the parameter is named, its declaration first. toks are the tokens of the file.
func (p *signatureParam) spans(toks []token.Token) []diag.Span {
	var spans []diag.Span
	if tk, ok := findHeaderToken(toks, p.param.Span, p.param.Name); ok {
		spans = append(spans, tk.Span)
	}
	return append(spans, sourcesNamed(p.param.Name, p.params, p.ret)...)
}

func (p *signatureParam) hover() string {
	return fmt.Sprintf("```lowlight\n(%s: %s)\n```\nParameter", p.param.Name, formatTypeExpr(p.param.Type))
}

// walkAST calls visit for the nodes in v that contain offset, outer ones first.
func walkAST(v reflect.Value, offset int, visit func(node any)) {
	switch v.Kind() {
	case reflect.Interface, reflect.Pointer:
		if !v.IsNil() {
			walkAST(v.Elem(), offset, visit)
		}
	case reflect.Slice:
		for i := range v.Len() {
			walkAST(v.Index(i), offset, visit)
		}
	case reflect.Struct:
		if v.Type().PkgPath() != reflect.TypeFor[ast.File]().PkgPath() {
			return
		}
		if sp := v.FieldByName("Span"); sp.IsValid() {
			if sp, ok := sp.Interface().(diag.Span); ok && sp.End.Offset > 0 && !spanContainsOffset(sp, offset) {
				return
			}
		}
		visit(v.Interface())
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				walkAST(v.Field(i), offset, visit)
			}
		}
	}
}
