package ir

import (
	"fmt"
	"slices"

	"lowlight/internal/ast"
	"lowlight/internal/sema"
	"lowlight/internal/token"
	"lowlight/internal/types"
)

// -----------------------------------------------------------------------------
// Expression Entry Points: Void, Owned, Read-Only, & LValue Address
// -----------------------------------------------------------------------------

func (fl *funcLowerer) lowerVoidExpr(e ast.Expr) {
	if e == nil {
		return
	}
	switch v := e.(type) {
	case *ast.UnsafeExpr:
		fl.lowerVoidExpr(v.Expr)
	case *ast.ComptimeExpr:
		if fl.bm != nil && fl.bm.ComptimeVals[v] != nil {
			return
		}
		fl.lowerVoidExpr(v.Expr)
	case *ast.BlockExpr:
		_ = fl.lowerBlockExpr(v, false)
	case *ast.StmtBodyExpr:
		fl.lowerStmt(v.Stmt)
	case *ast.IfExpr:
		_ = fl.lowerIfExpr(v, false)
	case *ast.ForExpr:
		_ = fl.lowerForExpr(v, false)
	case *ast.WhileExpr:
		_ = fl.lowerWhileExpr(v, false)
	case *ast.LockExpr:
		_ = fl.lowerLockExpr(v, false)
	case *ast.MatchExpr:
		_ = fl.lowerMatchExpr(v, false)
	default:
		inf := fl.info(e)
		if inf.Type == nil || inf.Type.Equals(types.TypeVoid) || inf.Type.Equals(types.TypeNever) {
			raw := fl.lowerRawExpr(e, nil, false)
			if raw != nil {
				fl.emit(&InstrExpr{Expr: raw})
			}
			return
		}
		// Expression returns a value that is discarded in statement position:
		// lower via `lowerExprRead` so any fresh Resource rvalue is registered in `stmtTemps` and dropped!
		readExpr := fl.lowerExprRead(e)
		// Whatever was not materialized into a temp still has to run: a call that returns a Plain or
		// a lent value, or an operand with side effects (`names[next()]`).
		if _, done := readExpr.(*ExprLocal); readExpr != nil && !done {
			fl.emit(&InstrExpr{Expr: readExpr})
		}
	}
}

// lowerExprOwned lowers `e` producing an OWNED value of `targetTy` (moving out of
// any `MovedLocal`, wrapping `T -> ?T` if `WrapOptional`, or boxing `Concrete -> Interface` if `BoxInterface`).
func (fl *funcLowerer) lowerExprOwned(e ast.Expr, targetTy types.Type) Expr {
	if e == nil {
		return nil
	}
	inf := fl.info(e)
	if inf.Lent && !hasResults(fl.unwrapASTWrappers(e)) {
		val := fl.lowerExprRead(e)
		if opt, ok := targetTy.(*types.Optional); ok && !inf.WrapOptional && inf.BoxInterface == nil && inf.Type.Equals(opt.Elem) {
			return fl.wrapLent(val, opt) // `if <- x` out of an `if` without `else`
		}
		return val
	}
	if targetTy == nil {
		targetTy = inf.Type
	}
	fl.tc.visit(targetTy)

	// Unwrap explicit `own expr` marker: lower inner operand at its own natural type,
	// then apply outer target coercions (`T -> ?T` or `T -> Interface`) exactly once!
	if u, isU := e.(*ast.UnaryExpr); isU && u.Op == token.KwOwn {
		innerVal := fl.lowerExprOwned(u.Operand, fl.info(u.Operand).Type)
		return fl.applyOwnedCoercions(e, inf, innerVal, targetTy)
	}

	// Check if this expression moves out of an owned local variable
	if inf.MovedLocal != nil {
		if loc, ok := fl.symLocals[inf.MovedLocal]; ok {
			mvTmp := fl.allocSlot("_ll_mv", loc.Type)
			fl.assignLocal(mvTmp, NewLocalExpr(loc))
			fl.emit(&InstrZero{Var: loc, VarName: loc.CName, Type: loc.Type, MovedFlag: loc.MovedFlag})
			return fl.applyOwnedCoercions(e, inf, NewLocalExpr(mvTmp), targetTy)
		}
	}

	unwrapped := e
	for unwrapped != nil {
		if ue, isUE := unwrapped.(*ast.UnsafeExpr); isUE {
			unwrapped = ue.Expr
			continue
		}
		if cx, isCX := unwrapped.(*ast.ComptimeExpr); isCX && (fl.bm == nil || fl.bm.ComptimeVals[cx] == nil) {
			unwrapped = cx.Expr
			continue
		}
		break
	}
	if unwrapped != e {
		if uInf := fl.info(unwrapped); uInf != nil && uInf.MovedLocal != nil {
			if loc, ok := fl.symLocals[uInf.MovedLocal]; ok {
				mvTmp := fl.allocSlot("_ll_mv", loc.Type)
				fl.assignLocal(mvTmp, NewLocalExpr(loc))
				fl.emit(&InstrZero{Var: loc, VarName: loc.CName, Type: loc.Type, MovedFlag: loc.MovedFlag})
				return fl.applyOwnedCoercions(e, inf, NewLocalExpr(mvTmp), targetTy)
			}
		}
		if u, isU := unwrapped.(*ast.UnaryExpr); isU && u.Op == token.KwOwn {
			innerVal := fl.lowerExprOwned(u.Operand, fl.info(u.Operand).Type)
			return fl.applyOwnedCoercions(e, inf, innerVal, targetTy)
		}
	}

	// Field move out of an owned variable (`own x.field`, or `self.field` of an `own self`)
	if mem, isMem := unwrapped.(*ast.MemberExpr); isMem {
		memInf := fl.info(mem)
		if memInf != nil && !memInf.IsOptChain && memInf.EnumVariant == nil && memInf.Type != nil && !memInf.Type.IsPlain() {
			mBase := fl.resolvedMemberBase(mem)
			mName := fl.resolvedMemberName(mem)
			baseExpr := fl.unwrapASTWrappers(mBase)
			var baseLoc *Local
			if id, isId := baseExpr.(*ast.IdentExpr); isId {
				if sym := fl.info(id).Sym; (id.Name == "self" || memInf.MovesField) && sym != nil && sym.BindKind == sema.BindOwned {
					baseLoc = fl.symLocals[sym]
				}
			} else if _, isSt := types.UnwrapDistinct(fl.info(mBase).Type).(*types.Struct); isSt && memInf.MovesField {
				baseTy := fl.info(mBase).Type
				baseLoc = fl.allocStmtTemp(baseTy, fl.lowerExprOwned(mBase, baseTy))
			}
			if baseLoc != nil {
				if st, isSt := types.UnwrapDistinct(baseLoc.Type).(*types.Struct); isSt {
					if sf, fIdx := st.FieldByName(mName); sf != nil {
						fl.tc.visit(sf.Type)
						fieldLval := &ExprField{Base: NewLocalExpr(baseLoc), FieldName: sf.CName, FieldIdx: fIdx, Typ: sf.Type, IsPtr: baseLoc.IsMutPtr}
						mvTmp := fl.allocSlot("_ll_fmove", sf.Type)
						fl.assignLocal(mvTmp, fieldLval)
						fl.finishFieldOrElemMove(baseLoc, baseLoc.Type, fIdx, fieldLval, sf.Type)
						return fl.applyOwnedCoercions(e, inf, NewLocalExpr(mvTmp), targetTy)
					}
				}
			}
		}
	}

	// Check `own self` / `own v` / rvalue generic field/element/payload move (`v.field(f)`, `t.elem(e)`, `v.payload(vr)`)
	if call, isCall := unwrapped.(*ast.CallExpr); isCall {
		callInf := fl.info(call)
		if callInf != nil && !callInf.IsOptChain && callInf.Type != nil && !callInf.Type.IsPlain() &&
			(callInf.BuiltinName == "struct.field" || callInf.BuiltinName == "seq.elem" || callInf.BuiltinName == "enum.payload" || callInf.BuiltinName == "distinct.underlying") {
			if mem, isMem := fl.resolvedCallee(call).(*ast.MemberExpr); isMem {
				mBase := fl.resolvedMemberBase(mem)
				baseExpr := fl.unwrapASTWrappers(mBase)
				var baseLoc *Local
				var baseAddrExpr Expr
				var rawBaseType types.Type
				isPackedPlace := false
				if id, isId := baseExpr.(*ast.IdentExpr); isId {
					if baseSym := fl.info(id).Sym; baseSym != nil && baseSym.BindKind == sema.BindOwned {
						baseLoc = fl.symLocals[baseSym]
						if baseLoc != nil {
							rawBaseType = baseLoc.Type
						}
					}
				} else {
					bInf := fl.info(mBase)
					if bInf == nil {
						bInf = fl.info(baseExpr)
					}
					if bInf != nil && bInf.Type != nil && bInf.Type != types.TypeInvalid {
						rawBaseType = bInf.Type
						uBase := types.UnwrapDistinct(bInf.Type)
						_, isPtr := uBase.(*types.Ptr)
						if !isPtr {
							if fl.involvesPackedStruct(mBase) {
								if packedPlace, ok := fl.buildPackedDirectPlace(mBase); ok {
									baseAddrExpr = packedPlace
									isPackedPlace = true
								}
							} else if fl.isAddressable(mBase) {
								addr := fl.lowerLValueAddrMut(mBase)
								ptrSlot := fl.allocSlot("_ll_mbase", &types.Ptr{Elem: bInf.Type})
								fl.assignLocal(ptrSlot, EnsureExpr(addr, &types.Ptr{Elem: bInf.Type}))
								baseAddrExpr = NewLocalExpr(ptrSlot)
							} else {
								rawBase := fl.lowerExprOwned(mBase, bInf.Type)
								baseLoc = fl.allocStmtTemp(bInf.Type, rawBase)
							}
						}
					}
				}
				if baseLoc != nil || baseAddrExpr != nil {
					baseTy := types.UnwrapDistinct(rawBaseType)
					_, isPtr := baseTy.(*types.Ptr)
					if !isPtr {
						var basePlaceExpr Expr
						isPtrPlace := false
						if baseLoc != nil {
							basePlaceExpr = NewLocalExpr(baseLoc)
							isPtrPlace = baseLoc.IsMutPtr
						} else {
							basePlaceExpr = baseAddrExpr
							isPtrPlace = !isPackedPlace
						}
						if callInf.BuiltinName == "enum.payload" {
							if en, isEn := baseTy.(*types.Enum); isEn && callInf.EnumVariant != nil {
								baseValExpr := basePlaceExpr
								if isPtrPlace {
									baseValExpr = &ExprDeref{Ptr: basePlaceExpr, Typ: rawBaseType}
								}
								fl.emitEnumTagAssert(basePlaceExpr, en, callInf.EnumVariant, isPtrPlace, call)
								elemTy := callInf.EnumVariant.Payload
								elemLval := &ExprField{
									Base:      &ExprField{Base: basePlaceExpr, FieldName: "data", IsPtr: isPtrPlace},
									FieldName: callInf.EnumVariant.CName,
									Typ:       elemTy,
								}
								mvTmp := fl.allocSlot("_ll_pmove", elemTy)
								fl.assignLocal(mvTmp, elemLval)
								if baseLoc != nil && !baseLoc.IsMutPtr {
									fl.emit(&InstrZero{Var: baseLoc, VarName: baseLoc.CName, Type: baseLoc.Type, MovedFlag: baseLoc.MovedFlag})
								} else {
									fl.emit(&InstrAssign{Dst: baseValExpr, Expr: NewLitZero(rawBaseType)})
								}
								return fl.applyOwnedCoercions(e, inf, NewLocalExpr(mvTmp), targetTy)
							}
						}
						if callInf.BuiltinName == "distinct.underlying" {
							if dt, isDt := rawBaseType.(*types.Distinct); isDt {
								baseValExpr := basePlaceExpr
								if isPtrPlace {
									baseValExpr = &ExprDeref{Ptr: basePlaceExpr, Typ: rawBaseType}
								}
								mvTmp := fl.allocSlot("_ll_dmove", dt.Base)
								fl.assignLocal(mvTmp, &ExprCast{Val: baseValExpr, From: dt, To: dt.Base})
								if baseLoc != nil && !baseLoc.IsMutPtr {
									fl.emit(&InstrZero{Var: baseLoc, VarName: baseLoc.CName, Type: baseLoc.Type, MovedFlag: baseLoc.MovedFlag})
								} else {
									fl.emit(&InstrAssign{Dst: baseValExpr, Expr: NewLitZero(rawBaseType)})
								}
								return fl.applyOwnedCoercions(e, inf, NewLocalExpr(mvTmp), targetTy)
							}
						}
						var elemLval Expr
						var elemTy types.Type
						skipIdx := -1
						switch callInf.BuiltinName {
						case "struct.field":
							if st, isSt := baseTy.(*types.Struct); isSt {
								sf, fIdx := st.FieldByName(callInf.ResolvedField)
								if sf == nil && callInf.TupleFieldIdx >= 0 && callInf.TupleFieldIdx < len(st.Fields) {
									sf = &st.Fields[callInf.TupleFieldIdx]
									fIdx = callInf.TupleFieldIdx
								}
								if sf != nil {
									elemTy = sf.Type
									skipIdx = fIdx
									elemLval = &ExprField{Base: basePlaceExpr, FieldName: sf.CName, FieldIdx: fIdx, Typ: elemTy, IsPtr: isPtrPlace}
								}
							}
						case "seq.elem":
							if tup, isTup := baseTy.(*types.Tuple); isTup {
								fIdx := callInf.TupleFieldIdx
								if fIdx >= 0 && fIdx < len(tup.Elems) {
									elemTy = tup.Elems[fIdx]
									skipIdx = fIdx
									elemLval = &ExprField{Base: basePlaceExpr, FieldName: fmt.Sprintf("_%d", fIdx), FieldIdx: fIdx, Typ: elemTy, IsPtr: isPtrPlace}
								}
							} else if arr, isArr := baseTy.(*types.StackArray); isArr {
								fIdx := callInf.TupleFieldIdx
								if fIdx >= 0 && int64(fIdx) < arr.Size {
									elemTy = arr.Elem
									skipIdx = fIdx
									elemLval = &ExprIndex{
										Base:  &ExprField{Base: basePlaceExpr, FieldName: "data", Typ: &types.Ptr{Elem: elemTy}, IsPtr: isPtrPlace},
										Index: NewLitInt(uint64(fIdx), false, types.TypeInt),
										Typ:   elemTy,
									}
								}
							}
						}
						if elemLval != nil && elemTy != nil {
							fl.tc.visit(elemTy)
							mvTmp := fl.allocSlot("_ll_fmove", elemTy)
							fl.assignLocal(mvTmp, elemLval)
							fl.finishFieldOrElemMove(baseLoc, rawBaseType, skipIdx, elemLval, elemTy)
							return fl.applyOwnedCoercions(e, inf, NewLocalExpr(mvTmp), targetTy)
						}
					}
				}
			}
		}
	}

	raw := fl.lowerRawExpr(e, targetTy, true)
	return fl.applyOwnedCoercions(e, inf, raw, targetTy)
}

func (fl *funcLowerer) finishFieldOrElemMove(baseLoc *Local, rawBaseType types.Type, skipIdx int, elemLval Expr, elemTy types.Type) {
	if baseLoc != nil && !baseLoc.IsMutPtr {
		dropSibling := func(valExpr Expr, ty types.Type) {
			if ty == nil || ty.IsPlain() {
				return
			}
			fl.tc.visit(ty)
			dropTmp := fl.allocSlot("_ll_fdrop", ty)
			fl.assignLocal(dropTmp, valExpr)
			fl.emit(&InstrDrop{Var: dropTmp, VarName: dropTmp.CName, Type: ty})
		}
		switch v := types.UnwrapDistinct(rawBaseType).(type) {
		case *types.Struct:
			for j := len(v.Fields) - 1; j >= 0; j-- {
				if j != skipIdx {
					sf := v.Fields[j]
					dropSibling(&ExprField{Base: NewLocalExpr(baseLoc), FieldName: sf.CName, FieldIdx: j, Typ: sf.Type}, sf.Type)
				}
			}
		case *types.Tuple:
			for j := len(v.Elems) - 1; j >= 0; j-- {
				if j != skipIdx {
					elTy := v.Elems[j]
					dropSibling(&ExprField{Base: NewLocalExpr(baseLoc), FieldName: fmt.Sprintf("_%d", j), FieldIdx: j, Typ: elTy}, elTy)
				}
			}
		case *types.StackArray:
			for j := int(v.Size) - 1; j >= 0; j-- {
				if j != skipIdx {
					dropSibling(&ExprIndex{
						Base:  &ExprField{Base: NewLocalExpr(baseLoc), FieldName: "data", Typ: &types.Ptr{Elem: v.Elem}},
						Index: NewLitInt(uint64(j), false, types.TypeInt),
						Typ:   v.Elem,
					}, v.Elem)
				}
			}
		}
		fl.emit(&InstrZero{Var: baseLoc, VarName: baseLoc.CName, Type: baseLoc.Type, MovedFlag: baseLoc.MovedFlag})
		return
	}
	fl.emit(&InstrAssign{Dst: elemLval, Expr: &ExprLitZero{Typ: elemTy}})
}

func (fl *funcLowerer) lowerStackArrayAddr(e ast.Expr, arrTy *types.StackArray) Expr {
	if fl.isAddressable(e) && !fl.involvesPackedStruct(e) {
		return fl.lowerLValueAddr(e)
	}
	tmp := fl.allocSlot("_ll_arrview", arrTy)
	fl.assignLocal(tmp, fl.lowerRawExpr(e, arrTy, false))
	fl.dropViewTempIfFresh(tmp, e)
	return &ExprAddrOf{Place: NewLocalExpr(tmp), Typ: &types.Ptr{Elem: arrTy}}
}

func (fl *funcLowerer) applyOwnedCoercions(_ ast.Expr, inf *sema.ExprInfo, valExpr Expr, targetTy types.Type) Expr {
	if inf.ToClosure != nil {
		fl.tc.visit(inf.ToClosure)
		return &ExprFnToClosure{Fn: EnsureExpr(valExpr, inf.Type), To: inf.ToClosure}
	}
	// Owned Interface boxing (`let s: Shape = my_circle` or `[Printable(x)]`)
	if inf.BoxInterface != nil && !inf.BorrowAsView && !inf.Type.Equals(inf.BoxInterface) {
		if inf.Lent {
			return fl.viewLent(valExpr, inf.Type, inf.BoxInterface)
		}
		return fl.boxConcreteIntoInterface(valExpr, inf.Type, inf.BoxInterface)
	}
	// Implicit `T -> ?T` wrapping (either via `inf.WrapOptional` or target `?T` expecting `Elem`)
	optTy, isOpt := targetTy.(*types.Optional)
	if !isOpt || inf.Type == nil || !inf.Type.Equals(optTy.Elem) {
		if !inf.WrapOptional {
			return valExpr
		}
		optTy = types.NewOptional(inf.Type)
	}
	if inf.Lent {
		return fl.wrapLent(valExpr, optTy)
	}
	return fl.wrapInOptionalExpr(valExpr, optTy)
}

// lowerExprRead lowers `e` for read-only consumption.
// If `e` creates a fresh heap Resource rvalue (e.g. `"hi $x"`, `make_vec()`, `m["k"]`),
// it is stored in a statement temporary (`stmtTemps`) so `flushStmtTemps()` frees it cleanly!
func (fl *funcLowerer) lowerExprRead(e ast.Expr) Expr {
	if e == nil {
		return nil
	}
	if fl.exprOverrides != nil {
		if ov, ok := fl.exprOverrides[e]; ok {
			return ov
		}
	}
	inf := fl.info(e)
	fl.tc.visit(inf.Type)

	// Zero-allocation read-only views for call arguments, and for lent values:
	if inf.Lent && inf.BoxInterface != nil && !inf.Type.Equals(inf.BoxInterface) && !fl.isAddressable(e) {
		return fl.viewLent(fl.lowerRawExpr(e, inf.Type, false), inf.Type, inf.BoxInterface)
	}
	if inf.BorrowAsView || inf.Lent && inf.BoxInterface != nil {
		// 1. Concrete value passed to read-only `Interface` parameter -> zero-allocation stack fat pointer!
		if inf.BoxInterface != nil && !inf.Type.Equals(inf.BoxInterface) {
			var addr Expr
			if fl.isAddressable(e) && !fl.involvesPackedStruct(e) {
				addr = fl.lowerLValueAddr(e)
			} else if fl.isAddressable(e) && fl.involvesPackedStruct(e) {
				// Stage `@packed` lvalue into an aligned non-owned slot so we neither take an unaligned address nor double-drop it.
				baseVal := fl.lowerRawExpr(e, inf.Type, false)
				tmp := fl.allocSlot("_ll_pview", inf.Type)
				fl.assignLocal(tmp, baseVal)
				addr = &ExprAddrOf{Place: NewLocalExpr(tmp), Typ: &types.Ptr{Elem: inf.Type}}
			} else {
				// Materialize rvalue in a temp (dropped at statement end if Resource!)
				baseVal := fl.lowerRawExpr(e, inf.Type, false)
				tname := fl.allocStmtTemp(inf.Type, baseVal)
				addr = &ExprAddrOf{Place: NewLocalExpr(tname), Typ: &types.Ptr{Elem: inf.Type}}
			}
			return &ExprBoxInterface{
				IfcType:      inf.BoxInterface,
				ConcreteType: inf.Type,
				Value:        addr,
				Owned:        false,
			}
		}

		// 2. `[N: T]` stack array passed to read-only `[T]` or `List[T]` parameter!
		if arrTy, isArr := inf.Type.(*types.StackArray); isArr {
			vecTy := &types.Vector{Elem: arrTy.Elem}
			fl.tc.visit(vecTy)
			arrAddr := fl.lowerStackArrayAddr(e, arrTy)
			return &ExprSliceView{
				VecType: vecTy,
				DataPtr: &ExprField{Base: arrAddr, FieldName: "data", Typ: &types.Ptr{Elem: arrTy.Elem}, IsPtr: true},
				Len:     NewLitInt(uint64(arrTy.Size), false, types.TypeInt),
			}
		}

		// 2b. `Array[T]` view passed to read-only `[T]` or `List[T]` parameter!
		if arrSt, isArrSt := inf.Type.(*types.Struct); isArrSt &&
			fl.prog != nil && fl.prog.GenStructArray != nil &&
			fl.prog.StructMods[arrSt] == fl.prog.GenStructArray.Mod && len(arrSt.TypeArgs) == 1 {
			elemTy := arrSt.TypeArgs[0]
			vecTy := &types.Vector{Elem: elemTy}
			fl.tc.visit(vecTy)
			rawArr := fl.lowerRawExpr(e, arrSt, false)
			arrTmp := fl.allocSlot("_ll_arrview", arrSt)
			fl.assignLocal(arrTmp, rawArr)
			fl.dropViewTempIfFresh(arrTmp, e)
			tmpExpr := NewLocalExpr(arrTmp)
			return &ExprSliceView{
				VecType: vecTy,
				DataPtr: &ExprField{Base: tmpExpr, FieldName: "data", Typ: &types.Ptr{Elem: elemTy}, IsPtr: false},
				Len:     &ExprField{Base: tmpExpr, FieldName: "len", Typ: types.TypeInt, IsPtr: false},
			}
		}

		// 3. Owned `Interface` variable passed to read-only `Interface` parameter -> unowned fat pointer copy!
		if ifc, isIfc := inf.Type.(*types.Interface); isIfc {
			raw := fl.lowerRawExpr(e, inf.Type, false)
			tmp := fl.allocSlot("_ll_ifcb", ifc)
			fl.assignLocal(tmp, raw)
			fl.dropViewTempIfFresh(tmp, e)
			return &ExprBoxInterface{
				IfcType:      ifc,
				ConcreteType: ifc,
				Value:        NewLocalExpr(tmp),
				Owned:        false,
			}
		}
	}

	raw := fl.lowerRawExpr(e, nil, false)
	isFreshRes := inf.Type != nil && !inf.Type.IsPlain() && fl.isFreshResourceRValue(e, inf)

	if inf.WrapOptional && inf.ToClosure == nil {
		optTy := types.NewOptional(inf.Type)
		fl.tc.visit(optTy)
		if optTy.IsBoxed() {
			if isFreshRes {
				// Ownership of fresh rvalue moves into the heap box; register the boxed `?Struct` temp for statement-end cleanup.
				return NewLocalExpr(fl.allocStmtTemp(optTy, fl.wrapInOptionalExpr(raw, optTy)))
			}
			// Borrowed read-only view of a boxed `?Struct`: pass pointer to existing lvalue (or non-owning staged slot)
			// instead of heap-allocating and shallow-bitcopying Resource fields.
			valExpr := raw
			if !fl.isAddressable(e) || fl.involvesPackedStruct(e) || !isIRMemoryLValue(raw) {
				tmp := fl.allocSlot("_ll_optview", inf.Type)
				fl.assignLocal(tmp, raw)
				valExpr = NewLocalExpr(tmp)
			}
			return &ExprWrapOptional{OptType: optTy, Value: valExpr, Borrowed: true}
		}
	}

	// If `e` produced a fresh owned Resource rvalue, bind it into `stmtTemps` for automatic cleanup!
	if isFreshRes {
		raw = NewLocalExpr(fl.allocStmtTemp(inf.Type, raw))
	}

	if inf.ToClosure != nil {
		fl.tc.visit(inf.ToClosure)
		return &ExprFnToClosure{Fn: EnsureExpr(raw, inf.Type), To: inf.ToClosure}
	}
	if inf.WrapOptional {
		optTy := types.NewOptional(inf.Type)
		fl.tc.visit(optTy)
		return fl.wrapInOptionalExpr(raw, optTy)
	}
	return raw
}

// isIRMemoryLValue reports whether e is a lowered C11/LLVM memory place whose address can be taken directly.
func isIRMemoryLValue(e Expr) bool {
	switch v := e.(type) {
	case *ExprLocal, *ExprGlobal, *ExprDeref:
		return true
	case *ExprField:
		if v.IsPtr {
			return true
		}
		return isIRMemoryLValue(v.Base)
	default:
		return false
	}
}

// isFreshResourceRValue reports whether evaluating `e` in read-only mode produces a newly owned
// Resource value that is NOT already owned by an existing variable/place.
// dropViewTempIfFresh registers a borrowed-view staging slot for statement-end cleanup when
// its source is a fresh resource rvalue (a call result, a literal): nothing else owns it. A
// slot copied from an existing place is a non-owning bit copy and must not be dropped.
func (fl *funcLowerer) dropViewTempIfFresh(tmp *Local, e ast.Expr) {
	if tmp.Type.IsPlain() {
		return
	}
	if inf := fl.info(e); inf != nil && fl.isFreshResourceRValue(e, inf) {
		fl.stmtTemps = append(fl.stmtTemps, tmp)
	}
}

func (fl *funcLowerer) isFreshResourceRValue(e ast.Expr, inf *sema.ExprInfo) bool {
	if fl.bm != nil && fl.bm.ComptimeVals[e] != nil {
		return false
	}
	if inf.Pointer != nil && !inf.Pointer.Opt || inf.Loan || inf.Lent {
		return false
	}
	if inf.BorrowAsView {
		// Note: `SliceExpr` and `StringLit` with `BorrowAsView == true` have `cap = 0` (no heap alloc).
		switch e.(type) {
		case *ast.StringLit, *ast.SliceExpr:
			return false
		}
	}
	switch v := e.(type) {
	case *ast.StringLit, *ast.NoneLit, *ast.RangeExpr:
		// String literals have `cap = 0` (static storage); `none` has `has_value = false` / `NULL`; ranges are plain scalars.
		return false
	case *ast.IdentExpr:
		if inf.Sym != nil && inf.Sym.IsConstParam {
			return false
		}
		// Reading a variable or static function thunk does NOT allocate! A bare unit result
		// member (`Forbidden`) constructs a fresh value like `Lookup.Forbidden`.
		return inf.EnumVariant != nil && inf.EnumType != nil && inf.EnumType.IsTagged
	case *ast.MemberExpr:
		// Optional chaining `u?.city` clones `city` if Resource; tagged unit variant constructs a fresh enum;
		// plain `u.city` reads in-place!
		return inf.IsOptChain || (inf.EnumVariant != nil && inf.EnumType != nil && inf.EnumType.IsTagged)
	case *ast.IndexExpr:
		return inf.IndexCall != nil && !inf.IndexPlace // `must_get` gives a copy; `xs[i]` reads in place
	case *ast.UnaryExpr:
		if v.Op == token.Star {
			return false // `*p` dereferences in place
		}
		if v.Op == token.KwOwn {
			// `own x` where x is only read (a borrowed parameter) leaves x with its owner.
			return fl.isFreshResourceRValue(v.Operand, fl.info(v.Operand))
		}
		return true
	case *ast.UnsafeExpr:
		return fl.isFreshResourceRValue(v.Expr, fl.info(v.Expr))
	case *ast.ComptimeExpr:
		if fl.bm != nil && fl.bm.ComptimeVals[v] != nil {
			return false
		}
		return fl.isFreshResourceRValue(v.Expr, fl.info(v.Expr))
	case *ast.CallExpr:
		if isPartCall(inf) {
			return false
		}
		return true
	default:
		// `InterpStringExpr`, `BinaryExpr` (`s1 + s2`, `??`), `CallExpr`, `SliceExpr` (non-view),
		// `VecLit`, `SetLit`, `MapLit`, `StructLit`, `FuncLit`, `BlockExpr`, `IfExpr`, `ForExpr`, `MatchExpr`
		return true
	}
}

// isPartCall reports whether a call reads a part of its receiver in place, like a field access.
func isPartCall(inf *sema.ExprInfo) bool {
	switch inf.BuiltinName {
	case "struct.field", "seq.elem", "enum.payload", "distinct.underlying":
		return !inf.IsOptChain
	}
	return false
}

func (fl *funcLowerer) isAddressable(e ast.Expr) bool {
	if p := fl.info(e).Pointer; p != nil && (!p.Opt || p.Copied) {
		return !p.Raw && !p.Opt
	}
	if fl.info(e).Loan {
		return true
	}
	switch v := e.(type) {
	case *ast.IdentExpr:
		inf := fl.info(v)
		if inf.EnumVariant != nil || (inf.Sym != nil && inf.Sym.IsConstParam) {
			return false
		}
		return inf.Sym == nil || inf.Sym.FuncInst == nil
	case *ast.MemberExpr:
		inf := fl.info(v)
		if v.QuestDot || inf.IsOptChain || inf.EnumVariant != nil || inf.Sym != nil {
			return false
		}
		mBase := fl.resolvedMemberBase(v)
		baseTy := fl.info(mBase).Type
		if _, ok := baseTy.(*types.Ptr); ok {
			return true
		}
		return fl.isAddressable(mBase)
	case *ast.IndexExpr:
		inf := fl.info(v)
		if inf.IndexPlace {
			return true
		}
		if inf.IndexCall != nil {
			return false
		}
		baseTy := fl.info(v.Base).Type
		switch bt := types.UnwrapDistinct(baseTy).(type) {
		case *types.Vector, *types.StackArray, *types.Ptr:
			return true
		case *types.Struct:
			if (bt.Lang == "list" && len(bt.TypeArgs) == 1) || (bt.Lang == "array" && len(bt.TypeArgs) >= 1) {
				return true
			}
			return bt.Lang == "slice_ref"
		case *types.Tuple:
			return fl.isAddressable(v.Base)
		default:
			// `map[k]` and `str[i]` return computed/cloned rvalues, NOT addressable places!
			return false
		}
	case *ast.UnaryExpr:
		return v.Op == token.Star || (v.Op == token.KwOwn && fl.isAddressable(v.Operand))
	case *ast.UnsafeExpr:
		return fl.isAddressable(v.Expr)
	case *ast.CallExpr:
		inf := fl.info(v)
		if isPartCall(inf) {
			if mem, isMem := fl.resolvedCallee(v).(*ast.MemberExpr); isMem {
				return fl.isAddressable(fl.resolvedMemberBase(mem))
			}
		}
		return false
	case *ast.ComptimeExpr:
		return fl.isAddressable(v.Expr)
	default:
		return false
	}
}

// lowerLValueAddr lowers an addressable place expression `e` to a typed pointer expression `T*`.
func (fl *funcLowerer) lowerLValueAddr(e ast.Expr) Expr {
	return fl.lowerLValueAddrMode(e, false)
}

// lowerLValueAddrMut lowers an addressable place expression for mutation (promoting any
// copy-on-write `.rodata`/view List/Vector containers along the lvalue chain).
func (fl *funcLowerer) lowerLValueAddrMut(e ast.Expr) Expr {
	return fl.lowerLValueAddrMode(e, true)
}

func (fl *funcLowerer) ensureVecCoWPtr(colTy types.Type, colPtr Expr) Expr {
	var vecTy *types.Vector
	if v, ok := colTy.(*types.Vector); ok {
		vecTy = v
	} else if st, ok := colTy.(*types.Struct); ok && st.Lang == "list" && len(st.TypeArgs) == 1 {
		vecTy = &types.Vector{Elem: st.TypeArgs[0]}
	}
	if vecTy != nil {
		fl.tc.visit(vecTy)
		ptrTy := &types.Ptr{Elem: colTy}
		vSlot := fl.allocSlot("_ll_vcow", ptrTy)
		fl.assignLocal(vSlot, EnsureExpr(colPtr, ptrTy))
		fl.emit(&InstrExpr{Expr: fl.callMethod(colTy, "_data_mut", NewLocalExpr(vSlot))})
		return NewLocalExpr(vSlot)
	}
	return colPtr
}

func (fl *funcLowerer) lowerLValueAddrMode(e ast.Expr, mutable bool) Expr {
	inf := fl.info(e)
	if fl.follows(e) {
		return fl.followedAddr(e)
	}
	if inf.Loan {
		return fl.lentAddr(e)
	}
	if inf.RefCall != nil {
		return fl.lowerLValueAddrMode(inf.RefCall, mutable)
	}
	switch v := e.(type) {
	case *ast.UnsafeExpr:
		return fl.lowerLValueAddrMode(v.Expr, mutable)
	case *ast.ComptimeExpr:
		return fl.lowerLValueAddrMode(v.Expr, mutable)
	case *ast.IdentExpr:
		sym := inf.Sym
		if sym != nil {
			if capField, ok := fl.captureFields[sym]; ok {
				return &ExprAddrOf{Place: capField, Typ: &types.Ptr{Elem: sym.Type}}
			}
			if loc, ok := fl.symLocals[sym]; ok {
				if loc.IsMutPtr {
					return NewLocalExpr(loc)
				}
				return &ExprAddrOf{Place: NewLocalExpr(loc), Typ: &types.Ptr{Elem: loc.Type}}
			}
			return &ExprAddrOf{Place: &ExprGlobal{Global: &Global{Name: sym.CName, CName: sym.CName, Type: sym.Type}}, Typ: &types.Ptr{Elem: sym.Type}}
		}
		cName := types.SanitizeCIdent(v.Name)
		return &ExprAddrOf{Place: &ExprGlobal{Global: &Global{Name: cName, CName: cName, Type: inf.Type}}, Typ: &types.Ptr{Elem: inf.Type}}

	case *ast.UnaryExpr:
		if v.Op == token.Star {
			return EnsureExpr(fl.lowerExprRead(v.Operand), &types.Ptr{Elem: inf.Type})
		}
		if v.Op == token.Amp || v.Op == token.KwOwn {
			return fl.lowerLValueAddrMode(v.Operand, mutable)
		}

	case *ast.MemberExpr:
		mBase := fl.resolvedMemberBase(v)
		mName := fl.resolvedMemberName(v)
		baseTy := fl.info(mBase).Type
		if _, isVec := baseTy.(*types.Vector); isVec {
			basePtr := fl.lowerLValueAddrMode(mBase, mutable)
			return &ExprAddrOf{
				Place: &ExprField{Base: basePtr, FieldName: mName, Typ: inf.Type, IsPtr: true},
				Typ:   &types.Ptr{Elem: inf.Type},
			}
		}
		if _, isArr := baseTy.(*types.StackArray); isArr {
			basePtr := fl.lowerLValueAddrMode(mBase, mutable)
			return &ExprAddrOf{
				Place: &ExprField{Base: basePtr, FieldName: mName, Typ: inf.Type, IsPtr: true},
				Typ:   &types.Ptr{Elem: inf.Type},
			}
		}
		effectiveBase := baseTy
		if d, isDist := baseTy.(*types.Distinct); isDist {
			if dtTup, isTup := d.Base.(*types.Tuple); isTup {
				effectiveBase = dtTup
			}
		}
		if tup, isTup := effectiveBase.(*types.Tuple); isTup {
			fIdx := inf.TupleFieldIdx
			basePtr := fl.lowerLValueAddrMode(mBase, mutable)
			fName := fmt.Sprintf("_%d", fIdx)
			return &ExprAddrOf{
				Place: &ExprField{Base: basePtr, FieldName: fName, FieldIdx: fIdx, Typ: tup.Elems[fIdx], IsPtr: true},
				Typ:   &types.Ptr{Elem: tup.Elems[fIdx]},
			}
		}
		if p, isPtr := baseTy.(*types.Ptr); isPtr {
			pElem := p.Elem
			if d, isDist := pElem.(*types.Distinct); isDist {
				if dtTup, isTup := d.Base.(*types.Tuple); isTup {
					pElem = dtTup
				}
			}
			if tup, isTup := pElem.(*types.Tuple); isTup {
				fIdx := inf.TupleFieldIdx
				fName := fmt.Sprintf("_%d", fIdx)
				ptr := fl.lowerExprRead(mBase)
				return &ExprAddrOf{
					Place: &ExprField{Base: EnsureExpr(ptr, baseTy), FieldName: fName, FieldIdx: fIdx, Typ: tup.Elems[fIdx], IsPtr: true},
					Typ:   &types.Ptr{Elem: tup.Elems[fIdx]},
				}
			}
			if _, isVec := p.Elem.(*types.Vector); isVec {
				ptr := fl.lowerExprRead(mBase)
				return &ExprAddrOf{
					Place: &ExprField{Base: EnsureExpr(ptr, baseTy), FieldName: mName, Typ: inf.Type, IsPtr: true},
					Typ:   &types.Ptr{Elem: inf.Type},
				}
			}
			if _, isArr := p.Elem.(*types.StackArray); isArr {
				ptr := fl.lowerExprRead(mBase)
				return &ExprAddrOf{
					Place: &ExprField{Base: EnsureExpr(ptr, baseTy), FieldName: mName, Typ: inf.Type, IsPtr: true},
					Typ:   &types.Ptr{Elem: inf.Type},
				}
			}
			if st, ok := types.UnwrapDistinct(p.Elem).(*types.Struct); ok {
				sf, _ := st.FieldByName(mName)
				ptr := fl.lowerExprRead(mBase)
				return &ExprAddrOf{
					Place: &ExprField{Base: EnsureExpr(ptr, baseTy), FieldName: sf.CName, Typ: sf.Type, IsPtr: true},
					Typ:   &types.Ptr{Elem: sf.Type},
				}
			}
		}
		st := types.UnwrapDistinct(baseTy).(*types.Struct)
		sf, _ := st.FieldByName(mName)
		basePtr := fl.lowerLValueAddrMode(mBase, mutable)
		return &ExprAddrOf{
			Place: &ExprField{Base: basePtr, FieldName: sf.CName, Typ: sf.Type, IsPtr: true},
			Typ:   &types.Ptr{Elem: sf.Type},
		}

	case *ast.IndexExpr:
		if inf.IndexPlace {
			return fl.lowerLValueAddrMode(inf.IndexCall, mutable)
		}
		baseTy := fl.info(v.Base).Type
		if tup, isTup := types.UnwrapDistinct(baseTy).(*types.Tuple); isTup {
			fIdx := inf.TupleFieldIdx
			basePtr := fl.lowerLValueAddrMode(v.Base, mutable)
			fName := fmt.Sprintf("_%d", fIdx)
			return &ExprAddrOf{
				Place: &ExprField{Base: basePtr, FieldName: fName, FieldIdx: fIdx, Typ: tup.Elems[fIdx], IsPtr: true},
				Typ:   &types.Ptr{Elem: tup.Elems[fIdx]},
			}
		}
		file, line := formatSpanLoc(v)
		if _, isPtr := baseTy.(*types.Ptr); isPtr {
			ptr, idxExpr := fl.lowerIndexAfter(fl.lowerExprRead(v.Base), baseTy, v.Index)
			return &ExprBinary{Op: token.Plus, Left: EnsureExpr(ptr, baseTy), Right: EnsureExpr(idxExpr, types.TypeInt), Typ: baseTy}
		}
		basePtr, idxExpr := fl.lowerIndexAfter(fl.lowerLValueAddrMode(v.Base, mutable), &types.Ptr{Elem: baseTy}, v.Index)
		if mutable {
			basePtr = fl.ensureVecCoWPtr(baseTy, basePtr)
		}
		return fl.indexElementPtr(baseTy, basePtr, idxExpr, file, line)

	case *ast.CallExpr:
		if isPartCall(inf) {
			if mem, isMem := fl.resolvedCallee(v).(*ast.MemberExpr); isMem {
				mBase := fl.resolvedMemberBase(mem)
				baseTy := fl.info(mBase).Type
				basePtr := fl.lowerLValueAddrMode(mBase, mutable)
				switch {
				case inf.BuiltinName == "struct.field":
					st := types.UnwrapDistinct(baseTy).(*types.Struct)
					sf, _ := st.FieldByName(inf.ResolvedField)
					if sf == nil && inf.TupleFieldIdx >= 0 && inf.TupleFieldIdx < len(st.Fields) {
						sf = &st.Fields[inf.TupleFieldIdx]
					}
					return &ExprAddrOf{
						Place: &ExprField{Base: EnsureExpr(basePtr, &types.Ptr{Elem: baseTy}), FieldName: sf.CName, Typ: sf.Type, IsPtr: true},
						Typ:   &types.Ptr{Elem: sf.Type},
					}
				case inf.BuiltinName == "seq.elem":
					fIdx := inf.TupleFieldIdx
					if tup, isTup := baseTy.(*types.Tuple); isTup {
						return &ExprAddrOf{
							Place: &ExprField{Base: EnsureExpr(basePtr, &types.Ptr{Elem: baseTy}), FieldName: fmt.Sprintf("_%d", fIdx), FieldIdx: fIdx, Typ: tup.Elems[fIdx], IsPtr: true},
							Typ:   &types.Ptr{Elem: tup.Elems[fIdx]},
						}
					}
					if arr, isArr := baseTy.(*types.StackArray); isArr {
						dataPtr := &ExprField{Base: EnsureExpr(basePtr, &types.Ptr{Elem: baseTy}), FieldName: "data", Typ: &types.Ptr{Elem: arr.Elem}, IsPtr: true}
						return &ExprAddrOf{
							Place: &ExprIndex{Base: dataPtr, Index: NewLitInt(uint64(fIdx), false, types.TypeInt), Typ: arr.Elem},
							Typ:   &types.Ptr{Elem: arr.Elem},
						}
					}
				case inf.BuiltinName == "distinct.underlying":
					from := &types.Ptr{Elem: baseTy}
					to := &types.Ptr{Elem: baseTy.(*types.Distinct).Base}
					return &ExprCast{Val: EnsureExpr(basePtr, from), From: from, To: to}
				case inf.BuiltinName == "enum.payload":
					en := baseTy.(*types.Enum)
					ptrTmp := fl.allocSlot("_ll_epptr", &types.Ptr{Elem: en})
					fl.assignLocal(ptrTmp, EnsureExpr(basePtr, &types.Ptr{Elem: en}))
					fl.emitEnumTagAssert(NewLocalExpr(ptrTmp), en, inf.EnumVariant, true, v)
					return &ExprAddrOf{
						Place: &ExprField{
							Base:      &ExprField{Base: NewLocalExpr(ptrTmp), FieldName: "data", IsPtr: true},
							FieldName: inf.EnumVariant.CName,
							Typ:       inf.EnumVariant.Payload,
						},
						Typ: &types.Ptr{Elem: inf.EnumVariant.Payload},
					}
				}
			}
		}
	}
	// Fallback: materialize into a temporary slot and return its address
	tmp := fl.allocSlot("_ll_lval", inf.Type)
	fl.assignLocal(tmp, fl.lowerRawExpr(e, inf.Type, false))
	return &ExprAddrOf{Place: NewLocalExpr(tmp), Typ: &types.Ptr{Elem: inf.Type}}
}

// sliceRefFields returns the data pointer and length of the `SliceRef` that ptr points to.
func sliceRefFields(view *types.Struct, ptr Expr) (data, length Expr) {
	field := func(i int) Expr {
		return &ExprField{Base: EnsureExpr(ptr, &types.Ptr{Elem: view}), FieldName: view.Fields[i].CName, FieldIdx: i, Typ: view.Fields[i].Type, IsPtr: true}
	}
	return field(0), field(1)
}

func (fl *funcLowerer) indexElementPtr(colTy types.Type, colPtr, idxExpr Expr, file string, line int) Expr {
	saveColPtr := func(ptrTy types.Type) Expr {
		if _, isLoc := colPtr.(*ExprLocal); isLoc {
			return colPtr
		}
		slot := fl.allocSlot("_ll_colp", ptrTy)
		fl.assignLocal(slot, EnsureExpr(colPtr, ptrTy))
		return NewLocalExpr(slot)
	}
	switch c := colTy.(type) {
	case *types.Vector:
		ptrTy := &types.Ptr{Elem: c}
		cp := saveColPtr(ptrTy)
		lenExpr := &ExprField{Base: EnsureExpr(cp, ptrTy), FieldName: "len", Typ: types.TypeInt, IsPtr: true}
		checkedIdx := fl.checkedIndexExpr(idxExpr, lenExpr, file, line)
		dataPtr := &ExprField{Base: EnsureExpr(cp, ptrTy), FieldName: "data", Typ: &types.Ptr{Elem: c.Elem}, IsPtr: true}
		return &ExprAddrOf{
			Place: &ExprIndex{
				Base:  dataPtr,
				Index: checkedIdx,
				Typ:   c.Elem,
			},
			Typ: &types.Ptr{Elem: c.Elem},
		}
	case *types.StackArray:
		lenExpr := NewLitInt(uint64(c.Size), false, types.TypeInt)
		if runsCode(idxExpr) {
			colPtr = saveColPtr(&types.Ptr{Elem: c})
		}
		checkedIdx := fl.checkedIndexExpr(idxExpr, lenExpr, file, line)
		dataPtr := &ExprField{Base: EnsureExpr(colPtr, &types.Ptr{Elem: c}), FieldName: "data", Typ: &types.Ptr{Elem: c.Elem}, IsPtr: true}
		return &ExprAddrOf{
			Place: &ExprIndex{
				Base:  dataPtr,
				Index: checkedIdx,
				Typ:   c.Elem,
			},
			Typ: &types.Ptr{Elem: c.Elem},
		}
	case *types.Struct:
		if elem, ok := types.SliceRefElem(c); ok {
			cp := saveColPtr(&types.Ptr{Elem: c})
			data, length := sliceRefFields(c, cp)
			checkedIdx := fl.checkedIndexExpr(idxExpr, length, file, line)
			return &ExprAddrOf{Place: &ExprIndex{Base: data, Index: checkedIdx, Typ: elem}, Typ: &types.Ptr{Elem: elem}}
		}
		if c.Lang == "list" && len(c.TypeArgs) == 1 {
			elem := c.TypeArgs[0]
			ptrTy := &types.Ptr{Elem: c}
			cp := saveColPtr(ptrTy)
			lenExpr := &ExprField{Base: EnsureExpr(cp, ptrTy), FieldName: "len", Typ: types.TypeInt, IsPtr: true}
			checkedIdx := fl.checkedIndexExpr(idxExpr, lenExpr, file, line)
			dataPtr := &ExprField{Base: EnsureExpr(cp, ptrTy), FieldName: "data", Typ: &types.Ptr{Elem: elem}, IsPtr: true}
			return &ExprAddrOf{
				Place: &ExprIndex{
					Base:  dataPtr,
					Index: checkedIdx,
					Typ:   elem,
				},
				Typ: &types.Ptr{Elem: elem},
			}
		}
		if c.Lang == "array" && len(c.TypeArgs) >= 1 {
			elem := c.TypeArgs[len(c.TypeArgs)-1]
			ptrTy := &types.Ptr{Elem: c}
			cp := saveColPtr(ptrTy)
			lenExpr := &ExprField{Base: EnsureExpr(cp, ptrTy), FieldName: "len", Typ: types.TypeInt, IsPtr: true}
			checkedIdx := fl.checkedIndexExpr(idxExpr, lenExpr, file, line)
			dataPtr := &ExprField{Base: EnsureExpr(cp, ptrTy), FieldName: "data", Typ: &types.Ptr{Elem: elem}, IsPtr: true}
			return &ExprAddrOf{
				Place: &ExprIndex{
					Base:  dataPtr,
					Index: checkedIdx,
					Typ:   elem,
				},
				Typ: &types.Ptr{Elem: elem},
			}
		}
	}
	return EnsureExpr(colPtr, &types.Ptr{Elem: colTy})
}

// checkedIndexExpr checks an index against lenExpr. Computing the index may change that and what is indexed,
// so that is done first. The address of what is indexed must be in a slot by then.
func (fl *funcLowerer) checkedIndexExpr(idxExpr, lenExpr Expr, file string, line int) Expr {
	idxExpr = fl.settle(idxExpr, types.TypeInt)
	return &ExprCall{
		Callee: &ExprFuncRef{Name: "ll_check_bounds"},
		Args: []Expr{
			EnsureExpr(idxExpr, types.TypeInt),
			EnsureExpr(lenExpr, types.TypeInt),
			&ExprLitCString{Val: file},
			NewLitInt(uint64(line), false, types.TypeInt),
		},
		Typ: types.TypeInt,
	}
}

// settle computes e now if that can run code, so that what is read after it sees what that changed.
func (fl *funcLowerer) settle(e Expr, t types.Type) Expr {
	if !runsCode(e) {
		return e
	}
	slot := fl.allocSlot("_ll_index", t)
	fl.assignLocal(slot, EnsureExpr(e, t))
	return NewLocalExpr(slot)
}

// lowerIndexAfter lowers index, which runs after base, a value of type t. Neither result runs code that can
// change the other. A variable's address stays as it is, since nothing changes that.
func (fl *funcLowerer) lowerIndexAfter(base Expr, t types.Type, index ast.Expr) (Expr, Expr) {
	fl.pushInstrBuf()
	idx := fl.settle(fl.lowerExprRead(index), types.TypeInt)
	code := fl.popInstrBuf()
	if !isFixed(base) && (slices.ContainsFunc(code, runs) || len(code) > 0 && runsCode(base)) {
		slot := fl.allocSlot("_ll_base", t)
		fl.assignLocal(slot, EnsureExpr(base, t))
		base = NewLocalExpr(slot)
	}
	for _, ins := range code {
		fl.emit(ins)
	}
	return base, idx
}

// runsCode reports whether computing e can call a function that changes something.
func runsCode(e Expr) bool {
	switch v := e.(type) {
	case nil, *ExprLocal, *ExprLitInt, *ExprLitBool, *ExprLitChar, *ExprConst:
		return false
	case *ExprUnary:
		return runsCode(v.Operand)
	case *ExprBinary:
		return runsCode(v.Left) || runsCode(v.Right)
	case *ExprCast:
		return runsCode(v.Val)
	case *ExprField:
		return runsCode(v.Base)
	case *ExprDeref:
		return runsCode(v.Ptr)
	case *ExprAddrOf:
		return runsCode(v.Place)
	case *ExprIndex:
		return runsCode(v.Base) || runsCode(v.Index)
	case *ExprCall:
		f, ok := v.Callee.(*ExprFuncRef)
		return !ok || f.Name != "ll_check_bounds" || slices.ContainsFunc(v.Args[:2], runsCode)
	}
	return true
}

// -----------------------------------------------------------------------------
// Core Expression Dispatcher (`lowerRawExpr`)
// -----------------------------------------------------------------------------

func (fl *funcLowerer) lowerRawExpr(e ast.Expr, expected types.Type, forOwned bool) Expr {
	inf := fl.info(e)
	if p := inf.Pointer; p != nil && p.Opt && p.Copied {
		return fl.followedOpt(e)
	} else if p != nil && !p.Opt {
		if p.Raw {
			return fl.followedAddr(e)
		}
		return &ExprDeref{Ptr: fl.followedAddr(e), Typ: inf.Type}
	}
	if fl.bm != nil {
		if cv, ok := fl.bm.ComptimeVals[e]; ok && cv != nil {
			if _, isCe := e.(*ast.ComptimeExpr); !isCe {
				if sd := sema.ExportStaticData(cv, inf.Type); sd != nil {
					sv := lowerStaticData(sd, fl.tc, fl.registerThunk)
					return &ExprConst{Static: sv, Typ: inf.Type}
				}
			}
		}
	}

	switch v := e.(type) {
	case *ast.IntLit:
		return NewLitInt(v.Val, false, inf.Type)

	case *ast.FloatLit:
		return NewLitFloat(v.Val, inf.Type)

	case *ast.BoolLit:
		return NewLitBool(v.Val)

	case *ast.CharLit:
		return NewLitChar(v.Val)

	case *ast.StringLit:
		if d, isDist := inf.Type.(*types.Distinct); isDist {
			return &ExprCast{Val: &ExprLitString{Val: v.Val}, From: types.TypeString, To: d}
		}
		return &ExprLitString{Val: v.Val}

	case *ast.InterpStringExpr:
		return fl.lowerInterpString(v)

	case *ast.NoneLit:
		optTy := inf.Type.(*types.Optional)
		fl.tc.visit(optTy)
		return &ExprLitNone{OptType: optTy}

	case *ast.IdentExpr:
		return fl.lowerIdentExpr(v, inf)

	case *ast.UnaryExpr:
		return fl.lowerUnaryExpr(v, inf, forOwned)

	case *ast.BinaryExpr:
		return fl.lowerBinaryExpr(v, inf, forOwned)

	case *ast.MemberExpr:
		return fl.lowerMemberExpr(v, inf, forOwned)

	case *ast.CallExpr:
		res := fl.lowerCallExpr(v, inf)
		if c, ok := res.(*ExprCall); ok && fl.debugInfo() && c.Pos.Line == 0 {
			c.Pos = callPos(v)
		}
		return res

	case *ast.IndexExpr:
		return fl.lowerIndexExpr(v, inf, forOwned)

	case *ast.SliceExpr:
		return fl.lowerSliceExpr(v, inf)

	case *ast.RangeExpr:
		st := inf.Type.(*types.Struct)
		fl.tc.visit(st)
		bounds := fl.lowerReads([]ast.Expr{v.Low, v.High})
		elemTy := st.TypeArgs[0]
		return &ExprConstructStruct{
			StructType: st,
			Fields: []StructFieldInit{
				{Name: st.Fields[0].CName, Value: EnsureExpr(bounds[0], elemTy)},
				{Name: st.Fields[1].CName, Value: EnsureExpr(bounds[1], elemTy)},
				{Name: st.Fields[2].CName, Value: NewLitBool(v.Inclusive)},
			},
		}

	case *ast.VecLit:
		return fl.lowerVecOrArrayLit(v, inf)

	case *ast.ArrayLit:
		return fl.lowerArrayLit(v, inf)

	case *ast.SetLit:
		return fl.lowerSetLit(v, inf)

	case *ast.MapLit:
		return fl.lowerMapLit(v, inf)

	case *ast.EmptyHashLit:
		fl.tc.visit(inf.Type)
		return &ExprLitZero{Typ: inf.Type}

	case *ast.TupleLit:
		return fl.lowerTupleLit(v, inf)

	case *ast.StructLit:
		return fl.lowerStructLit(v, inf)

	case *ast.FuncLit:
		return fl.lowerFuncLitExpr(v, inf)

	case *ast.UnsafeExpr:
		return fl.lowerRawExpr(v.Expr, expected, forOwned)
	case *ast.ComptimeExpr:
		if fl.bm != nil {
			if cv, ok := fl.bm.ComptimeVals[v]; ok && cv != nil {
				if sd := sema.ExportStaticData(cv, inf.Type); sd != nil {
					sv := lowerStaticData(sd, fl.tc, fl.registerThunk)
					return &ExprConst{Static: sv, Typ: inf.Type}
				}
			}
		}
		return fl.lowerRawExpr(v.Expr, expected, forOwned)

	case *ast.BlockExpr:
		return fl.lowerBlockExpr(v, true)

	case *ast.StmtBodyExpr:
		fl.lowerStmt(v.Stmt)
		return nil

	case *ast.IfExpr:
		return fl.lowerIfExpr(v, true)

	case *ast.ForExpr:
		return fl.lowerForExpr(v, true)

	case *ast.WhileExpr:
		return fl.lowerWhileExpr(v, true)

	case *ast.LockExpr:
		return fl.lowerLockExpr(v, true)

	case *ast.MatchExpr:
		return fl.lowerMatchExpr(v, true)
	}

	_ = expected
	return nil
}

// -----------------------------------------------------------------------------
// Control-Flow Expressions: Block, If, For, Match
// -----------------------------------------------------------------------------

func (fl *funcLowerer) lowerBlockExpr(b *ast.BlockExpr, needValue bool) Expr {
	// The enclosing expression's temporaries outlive this construct (see holdOuterTemps).
	_, restoreOuterTemps := fl.holdOuterTemps()
	defer restoreOuterTemps()

	if outer := fl.pos; fl.debugInfo() {
		endScope := fl.openScope(b)
		defer func() {
			endScope()
			fl.emitLine(outer, true)
		}()
	}

	inf := fl.info(b)
	exitLbl := fmt.Sprintf("_ll_exit_%d", inf.TargetID)

	var resSlot *Local
	if needValue && inf.Type != nil && !inf.Type.Equals(types.TypeVoid) && !inf.Type.Equals(types.TypeNever) {
		resSlot = fl.allocSlot("_ll_blk", inf.Type)
	}

	fl.pushScope(inf.TargetID, exitLbl, "", resSlot, nil, false)
	fl.pushInstrBuf()

	for _, st := range b.Stmts {
		fl.lowerStmt(st)
		if endsWithTerm(fl.curInstrs()) {
			break
		}
	}

	if b.Tail != nil && !endsWithTerm(fl.curInstrs()) {
		fl.markExpr(b.Tail)
		if !needValue || resSlot == nil {
			fl.lowerVoidExpr(b.Tail)
			fl.flushStmtTemps()
		} else {
			tailTy := fl.info(b.Tail).Type
			if tailTy == types.TypeNever {
				fl.lowerVoidExpr(b.Tail)
				fl.flushStmtTemps()
			} else {
				tval := fl.lowerExprOwned(b.Tail, resSlot.Type)
				fl.assignLocal(resSlot, tval)
				fl.flushStmtTemps()
			}
		}
	}

	if !endsWithTerm(fl.curInstrs()) {
		if len(fl.scopes[len(fl.scopes)-1].ownedLocals) > 0 {
			fl.markEnd(b)
		}
		fl.popScopeEmitDrops()
	} else {
		fl.scopes = fl.scopes[:len(fl.scopes)-1]
	}

	blkBody := fl.popInstrBuf()
	fl.emit(&InstrBlock{Body: blkBody})
	fl.emit(&InstrLabel{Name: exitLbl})

	if resSlot != nil {
		return NewLocalExpr(resSlot)
	}
	return nil
}

func (fl *funcLowerer) lowerIfExpr(ie *ast.IfExpr, needValue bool) Expr {
	// The enclosing expression's temporaries outlive this construct (see holdOuterTemps).
	_, restoreOuterTemps := fl.holdOuterTemps()
	defer restoreOuterTemps()

	header, leave := fl.enterConstruct(ie)
	defer leave()

	inf := fl.info(ie)
	exitLbl := fmt.Sprintf("_ll_exit_%d", inf.TargetID)
	// Set when the condition borrows from a statement temporary (`if(make().opt as s)`):
	// that temporary then lives until the whole `if` is done.
	condBorrowsTemp := false
	finishCondTemps := func() {}
	defer func() { finishCondTemps() }()

	if fl.bm != nil {
		if branch, ok := fl.bm.ComptimeIfBranch[ie]; ok {
			if branch == 3 {
				return nil
			}
			chosen := ie.Then
			if branch == 2 {
				chosen = ie.Else
			}
			var resSlot *Local
			if needValue && inf.Type != nil && !inf.Type.Equals(types.TypeVoid) && !inf.Type.Equals(types.TypeNever) {
				resSlot = fl.allocSlot("_ll_if", inf.Type)
			}
			fl.pushScope(inf.TargetID, exitLbl, "", resSlot, nil, false)
			fl.pushInstrBuf()
			fl.pushScope(0, "", "", nil, nil, false)
			fl.markExpr(chosen)
			if !needValue || resSlot == nil {
				fl.lowerVoidExpr(chosen)
				fl.flushStmtTemps()
			} else if cTy := fl.info(chosen).Type; cTy == types.TypeNever {
				fl.lowerVoidExpr(chosen)
				fl.flushStmtTemps()
			} else {
				cVal := fl.lowerExprOwned(chosen, resSlot.Type)
				fl.assignLocal(resSlot, cVal)
				fl.flushStmtTemps()
			}
			if !endsWithTerm(fl.curInstrs()) {
				fl.popScopeEmitDrops()
			} else {
				fl.scopes = fl.scopes[:len(fl.scopes)-1]
			}
			chosenBody := fl.popInstrBuf()
			fl.emit(&InstrBlock{Body: chosenBody})
			header()
			fl.popScopeEmitDrops()
			fl.emit(&InstrLabel{Name: exitLbl})
			if resSlot != nil {
				return NewLocalExpr(resSlot)
			}
			return nil
		}
	}

	var resSlot *Local
	if needValue && inf.Type != nil && !inf.Type.Equals(types.TypeVoid) && !inf.Type.Equals(types.TypeNever) {
		resSlot = fl.allocSlot("_ll_if", inf.Type)
	}

	// Determine branch target type (note: for `else`-less `if`, `inf.Type` is `?T` while branch yields `T`!)
	var branchTy types.Type
	isOptWithoutElse := false
	if resSlot != nil {
		branchTy = resSlot.Type
		if ie.Else == nil {
			if opt, ok := resSlot.Type.(*types.Optional); ok {
				branchTy = opt.Elem
				isOptWithoutElse = true
				fl.assignLocal(resSlot, optNoneExpr(opt))
			}
		}
	}

	var condExpr Expr
	var bindHoldSlot *Local
	unwrapSym := fl.bm.IfUnwrapSyms[ie]
	var unwrapInitInstr Instr

	switch ie.CondKind {
	case ast.IfCondBool:
		rawCond := fl.lowerExprRead(ie.Cond)
		condSlot := fl.allocSlot("_ll_ifcond", types.TypeBool)
		fl.assignLocal(condSlot, rawCond)
		condExpr = NewLocalExpr(condSlot)

	case ast.IfCondOptVar:
		origSym := fl.bm.IfOriginSyms[ie]
		optTy := origSym.Type.(*types.Optional)
		origAddr := fl.symbolAddr(origSym)
		derefVal := &ExprDeref{Ptr: origAddr, Typ: optTy}
		condExpr = optHasValueExpr(derefVal, optTy)

		if unwrapSym != nil {
			uLoc := &Local{
				CName:    unwrapSym.CName,
				Type:     unwrapSym.Type,
				IsMutPtr: ie.MutUnwrap,
			}
			fl.locals = append(fl.locals, uLoc)
			fl.bindLocal(unwrapSym, uLoc)
			if ie.MutUnwrap {
				unwrapInitInstr = &InstrAssign{Dst: NewLocalExpr(uLoc), Expr: EnsureExpr(optUnwrapPtrExpr(origAddr, optTy), uLoc.Type)}
			} else {
				unwrapInitInstr = &InstrAssign{Dst: NewLocalExpr(uLoc), Expr: EnsureExpr(optUnwrapValExpr(derefVal, optTy), uLoc.Type)}
			}
		}

	case ast.IfCondOptBind:
		unwrappedCond := ie.Cond
		for unwrappedCond != nil {
			if ue, isUE := unwrappedCond.(*ast.UnsafeExpr); isUE {
				unwrappedCond = ue.Expr
				continue
			}
			if cx, isCX := unwrappedCond.(*ast.ComptimeExpr); isCX {
				unwrappedCond = cx.Expr
				continue
			}
			break
		}
		if condCall, isCall := unwrappedCond.(*ast.CallExpr); isCall {
			if cInf := fl.info(condCall); cInf != nil && !cInf.IsOptChain && cInf.BuiltinName == "enum.as_variant" {
				condExpr, bindHoldSlot, unwrapInitInstr = fl.lowerEnumVariantCondBind(ie, cInf.EnumType, cInf.EnumVariant, cInf.MethodRecv, unwrapSym)
				break
			}
		}
		if resEn := types.AsResult(fl.info(ie.Cond).Type); resEn != nil {
			vv, _ := resEn.ResultValue()
			condExpr, bindHoldSlot, unwrapInitInstr = fl.lowerEnumVariantCondBind(ie, resEn, vv, ie.Cond, unwrapSym)
			break
		}
		optTy := fl.info(ie.Cond).Type.(*types.Optional)
		fl.tc.visit(optTy)
		if ie.MutUnwrap {
			condPtr := fl.lowerLValueAddrMut(ie.Cond)
			ptrTmp := fl.allocSlot("_ll_ifoptp", &types.Ptr{Elem: optTy})
			fl.assignLocal(ptrTmp, condPtr)
			condExpr = optHasValueExpr(&ExprDeref{Ptr: NewLocalExpr(ptrTmp), Typ: optTy}, optTy)
			if unwrapSym != nil {
				uLoc := &Local{CName: unwrapSym.CName, Type: unwrapSym.Type, IsMutPtr: true}
				fl.locals = append(fl.locals, uLoc)
				fl.bindLocal(unwrapSym, uLoc)
				unwrapInitInstr = &InstrAssign{Dst: NewLocalExpr(uLoc), Expr: EnsureExpr(optUnwrapPtrExpr(NewLocalExpr(ptrTmp), optTy), uLoc.Type)}
			}
		} else {
			// Evaluate `ie.Cond` into a dedicated slot kept alive across the `then` branch!
			// Note: if `ie.Cond` is an lvalue (`user?`), borrow it without copying; if rvalue (`m["k"]`), own & drop after `if`!
			if fl.isAddressable(ie.Cond) && !fl.involvesPackedStruct(ie.Cond) {
				condPtr := fl.lowerLValueAddr(ie.Cond)
				ptrTmp := fl.allocSlot("_ll_ifoptp", &types.Ptr{Elem: optTy})
				fl.assignLocal(ptrTmp, condPtr)
				condExpr = optHasValueExpr(&ExprDeref{Ptr: NewLocalExpr(ptrTmp), Typ: optTy}, optTy)
				if unwrapSym != nil {
					uLoc := &Local{CName: unwrapSym.CName, Type: unwrapSym.Type}
					fl.locals = append(fl.locals, uLoc)
					fl.bindLocal(unwrapSym, uLoc)
					unwrapInitInstr = &InstrAssign{Dst: NewLocalExpr(uLoc), Expr: EnsureExpr(optUnwrapValExpr(&ExprDeref{Ptr: NewLocalExpr(ptrTmp), Typ: optTy}, optTy), uLoc.Type)}
				}
			} else {
				isBorrowedPacked := fl.isAddressable(ie.Cond) && fl.involvesPackedStruct(ie.Cond)
				condBorrowsTemp = !isBorrowedPacked && fl.isTempProjection(ie.Cond)
				slot := fl.allocSlot("_ll_ifbind", optTy)
				valStr := fl.lowerRawExpr(ie.Cond, optTy, !isBorrowedPacked)
				fl.assignLocal(slot, valStr)
				if !isBorrowedPacked && fl.isFreshResourceRValue(ie.Cond, fl.info(ie.Cond)) {
					bindHoldSlot = slot
				}
				condExpr = optHasValueExpr(NewLocalExpr(slot), optTy)
				if unwrapSym != nil {
					uLoc := &Local{CName: unwrapSym.CName, Type: unwrapSym.Type}
					fl.locals = append(fl.locals, uLoc)
					fl.bindLocal(unwrapSym, uLoc)
					unwrapInitInstr = &InstrAssign{Dst: NewLocalExpr(uLoc), Expr: EnsureExpr(optUnwrapValExpr(NewLocalExpr(slot), optTy), uLoc.Type)}
				}
			}
		}
	}
	if condBorrowsTemp || ie.CondKind != ast.IfCondBool && fl.goesThroughPointer(ie.Cond) {
		finishCondTemps = fl.keepStmtTempsAlive()
	} else {
		fl.flushStmtTemps()
	}

	fl.pushScope(inf.TargetID, exitLbl, "", resSlot, nil, false)
	if bindHoldSlot != nil && !bindHoldSlot.Type.IsPlain() {
		// Ensure `bindHoldSlot` is dropped even if `then` unwinds out of `if`!
		fl.scopes[len(fl.scopes)-1].ownedLocals = append(fl.scopes[len(fl.scopes)-1].ownedLocals, bindHoldSlot)
	}

	// Lower `Then` branch
	fl.pushInstrBuf()
	if unwrapInitInstr != nil {
		fl.emit(unwrapInitInstr)
	}
	fl.pushScope(0, "", "", nil, nil, false)
	endThen := fl.openScope(ie.Then, unwrapSym)
	fl.markExpr(ie.Then)
	if !needValue || resSlot == nil {
		fl.lowerVoidExpr(ie.Then)
		fl.flushStmtTemps()
	} else {
		tInf := fl.info(ie.Then)
		tTy := tInf.Type
		if tTy == types.TypeNever {
			fl.lowerVoidExpr(ie.Then)
			fl.flushStmtTemps()
		} else {
			if isOptWithoutElse && ((tTy != nil && tTy.Equals(resSlot.Type)) || tInf.WrapOptional) {
				tVal := fl.lowerExprOwned(ie.Then, resSlot.Type)
				fl.assignLocal(resSlot, tVal)
			} else {
				tVal := fl.lowerExprOwned(ie.Then, branchTy)
				if isOptWithoutElse && inf.Lent {
					fl.assignLocal(resSlot, fl.wrapLent(tVal, resSlot.Type.(*types.Optional)))
				} else if isOptWithoutElse {
					fl.assignLocal(resSlot, fl.wrapInOptionalExpr(tVal, resSlot.Type.(*types.Optional)))
				} else {
					fl.assignLocal(resSlot, tVal)
				}
			}
			fl.flushStmtTemps()
		}
	}
	if !endsWithTerm(fl.curInstrs()) {
		fl.popScopeEmitDrops()
	} else {
		fl.scopes = fl.scopes[:len(fl.scopes)-1]
	}
	endThen()
	thenBody := fl.popInstrBuf()

	// Lower `Else` branch (if present)
	var elseBody []Instr
	if ie.Else != nil {
		fl.pushInstrBuf()
		fl.pushScope(0, "", "", nil, nil, false)
		fl.markExpr(ie.Else)
		if !needValue || resSlot == nil {
			fl.lowerVoidExpr(ie.Else)
			fl.flushStmtTemps()
		} else {
			eTy := fl.info(ie.Else).Type
			if eTy == types.TypeNever {
				fl.lowerVoidExpr(ie.Else)
				fl.flushStmtTemps()
			} else {
				eVal := fl.lowerExprOwned(ie.Else, branchTy)
				fl.assignLocal(resSlot, eVal)
				fl.flushStmtTemps()
			}
		}
		if !endsWithTerm(fl.curInstrs()) {
			fl.popScopeEmitDrops()
		} else {
			fl.scopes = fl.scopes[:len(fl.scopes)-1]
		}
		elseBody = fl.popInstrBuf()
	}

	fl.emit(&InstrIf{Cond: EnsureExpr(condExpr, types.TypeBool), Then: thenBody, Else: elseBody})
	header()

	// Pop outer `if` scope (dropping `bindHoldSlot` if not already unwound)
	fl.popScopeEmitDrops()
	fl.emit(&InstrLabel{Name: exitLbl})

	if resSlot != nil {
		return NewLocalExpr(resSlot)
	}
	return nil
}

// lowerEnumVariantCondBind lowers `if (r! as v)` and `if (v.as_variant(vr) as p)`:
// the branch runs when `recv` holds variant `vr`, binding `unwrapSym` to (or `&` into) its payload.
func (fl *funcLowerer) lowerEnumVariantCondBind(ie *ast.IfExpr, en *types.Enum, vr *types.EnumVariant, recvExpr ast.Expr, unwrapSym *sema.Symbol) (Expr, *Local, Instr) {
	fl.tc.visit(en)
	var condExpr Expr
	var holdSlot *Local
	var initInstr Instr
	bindLocal := func(isPtr bool) *Local {
		if unwrapSym == nil {
			return nil
		}
		uLoc := &Local{CName: unwrapSym.CName, Type: unwrapSym.Type, IsMutPtr: isPtr}
		fl.locals = append(fl.locals, uLoc)
		fl.bindLocal(unwrapSym, uLoc)
		return uLoc
	}
	if ie.MutUnwrap || (fl.isAddressable(recvExpr) && !fl.involvesPackedStruct(recvExpr)) {
		ptrTmp := fl.allocSlot("_ll_ifvarp", &types.Ptr{Elem: en})
		addrExpr := fl.lowerLValueAddrMode(recvExpr, ie.MutUnwrap)
		fl.assignLocal(ptrTmp, EnsureExpr(addrExpr, &types.Ptr{Elem: en}))
		deref := &ExprDeref{Ptr: NewLocalExpr(ptrTmp), Typ: en}
		condExpr = enumVariantTagEqExpr(deref, en, vr)
		if uLoc := bindLocal(ie.MutUnwrap); uLoc != nil {
			if ie.MutUnwrap {
				place := &ExprField{Base: &ExprField{Base: NewLocalExpr(ptrTmp), FieldName: "data", IsPtr: true}, FieldName: vr.CName, Typ: vr.Payload}
				initInstr = &InstrAssign{Dst: NewLocalExpr(uLoc), Expr: &ExprAddrOf{Place: place, Typ: &types.Ptr{Elem: vr.Payload}}}
			} else {
				initInstr = &InstrAssign{Dst: NewLocalExpr(uLoc), Expr: EnsureExpr(&ExprField{Base: &ExprField{Base: deref, FieldName: "data"}, FieldName: vr.CName, Typ: vr.Payload}, uLoc.Type)}
			}
		}
		return condExpr, nil, initInstr
	}
	isBorrowedPacked := fl.isAddressable(recvExpr) && fl.involvesPackedStruct(recvExpr)
	slot := fl.allocSlot("_ll_ifbind", en)
	fl.assignLocal(slot, fl.lowerRawExpr(recvExpr, en, !isBorrowedPacked))
	condExpr = enumVariantTagEqExpr(NewLocalExpr(slot), en, vr)
	if uLoc := bindLocal(false); uLoc != nil {
		initInstr = &InstrAssign{Dst: NewLocalExpr(uLoc), Expr: EnsureExpr(&ExprField{Base: &ExprField{Base: NewLocalExpr(slot), FieldName: "data"}, FieldName: vr.CName, Typ: vr.Payload}, uLoc.Type)}
	}
	if !isBorrowedPacked && fl.isFreshResourceRValue(recvExpr, fl.info(recvExpr)) {
		holdSlot = slot
	}
	return condExpr, holdSlot, initInstr
}
