package ir

import (
	"fmt"

	"lowlight/internal/ast"
	"lowlight/internal/sema"
	"lowlight/internal/token"
	"lowlight/internal/types"
)

// lowerLockExpr lowers `lock([&]v in m): body`: borrow m, acquire, bind v, run the body, release. The
// release is the lock scope's onExit, so every way out of the body runs it once, after the body's
// locals are dropped. With `when`, a wait loop runs before the body.
func (fl *funcLowerer) lowerLockExpr(le *ast.LockExpr, needValue bool) Expr {
	_, restoreOuterTemps := fl.holdOuterTemps()
	defer restoreOuterTemps()

	header, leave := fl.enterConstruct(le)
	defer leave()

	inf := fl.info(le)
	li := fl.bm.Locks[le]
	var resSlot *Local
	if needValue && inf.Type != nil && !inf.Type.Equals(types.TypeVoid) && !inf.Type.Equals(types.TypeNever) {
		resSlot = fl.allocSlot("_ll_lock", inf.Type)
	}

	subj := &Local{CName: li.Subject.CName, Type: li.Subject.Type}
	fl.locals = append(fl.locals, subj)
	fl.bindLocal(li.Subject, subj)
	fl.assignLocal(subj, EnsureExpr(fl.lowerExprRead(le.Subject), subj.Type))
	var deadline *Local
	if li.Timeout != nil {
		d := &Local{CName: li.Timeout.CName, Type: li.Timeout.Type}
		fl.locals = append(fl.locals, d)
		fl.bindLocal(li.Timeout, d)
		fl.assignLocal(d, EnsureExpr(fl.lowerExprRead(le.Timeout), d.Type))
		deadline = fl.allocSlot("_ll_deadline", types.TypeInt)
		fl.assignLocal(deadline, clockCall("ll_rt_deadline", fl.lowerExprRead(li.TimeoutNanos)))
	}
	// A temporary lock, or the temporary it is part of, lives until the whole expression is done.
	finishSubject := fl.keepStmtTempsAlive()

	fl.pushInstrBuf()
	ptrTy := &types.Ptr{Elem: li.Var.Type}
	ptr := fl.allocSlot("_ll_lockp", ptrTy)
	fl.assignLocal(ptr, EnsureExpr(fl.lowerExprRead(li.Acquire), ptrTy))
	fl.pushScope(0, "", "", nil, nil, false).onExit = func() { fl.lowerVoidExpr(li.Release) }

	v := &Local{CName: li.Var.CName, Type: li.Var.Type, IsMutPtr: le.VarMut}
	fl.locals = append(fl.locals, v)
	fl.bindLocal(li.Var, v)
	var bound Expr = NewLocalExpr(ptr)
	if !le.VarMut {
		bound = &ExprDeref{Ptr: bound, Typ: li.Var.Type}
	}
	bind := &InstrAssign{Dst: NewLocalExpr(v), Expr: bound}

	var ready *Local
	if le.When == nil {
		fl.emit(bind)
	} else {
		ready = fl.lowerLockWait(le, li, bind, deadline)
	}
	if deadline != nil {
		if resSlot != nil {
			fl.assignLocal(resSlot, optNoneExpr(resSlot.Type.(*types.Optional)))
		}
		fl.pushInstrBuf()
	}
	fl.pushScope(0, "", "", nil, nil, false)
	endBody := fl.openScope(le.Body, li.Var)
	fl.markExpr(le.Body)
	if bodyTy := fl.info(le.Body).Type; resSlot == nil || bodyTy == types.TypeNever {
		fl.lowerVoidExpr(le.Body)
	} else if opt, ok := resSlot.Type.(*types.Optional); ok && deadline != nil && !bodyTy.Equals(opt) && !fl.info(le.Body).WrapOptional {
		fl.assignLocal(resSlot, fl.wrapInOptionalExpr(fl.lowerExprOwned(le.Body, opt.Elem), opt))
	} else {
		fl.assignLocal(resSlot, fl.lowerExprOwned(le.Body, resSlot.Type))
	}
	fl.flushStmtTemps()
	endBody()
	header()
	ends := endsWithTerm(fl.curInstrs())
	if !ends {
		fl.popScopeEmitDrops()
	} else {
		fl.scopes = fl.scopes[:len(fl.scopes)-1]
	}
	if deadline != nil {
		fl.emit(NewInstrIf(NewLocalExpr(ready), fl.popInstrBuf(), nil))
		ends = false
	}
	if !ends {
		fl.popScopeEmitDrops()
	} else {
		fl.scopes = fl.scopes[:len(fl.scopes)-1]
	}
	fl.emit(&InstrBlock{Body: fl.popInstrBuf()})
	fl.emit(&InstrLabel{Name: fmt.Sprintf("_ll_exit_%s", subj.CName)})
	finishSubject()

	if resSlot != nil {
		return NewLocalExpr(resSlot)
	}
	return nil
}

func clockCall(name string, nanos Expr) Expr {
	return &ExprCall{Callee: &ExprFuncRef{Name: name}, Args: []Expr{EnsureExpr(nanos, types.TypeInt)}, Typ: types.TypeInt}
}

// lowerLockWait emits the loop that waits for le's condition with the lock held, and returns the
// slot saying whether it became true. It can end false only with a deadline; the condition is then
// checked once more after the last wait. bind refreshes the bound variable, which other threads may
// have changed during a wait.
//
//	for {
//	    bind v; ready = cond
//	    if ready || expired { break }
//	    nanos = time_left(deadline); if nanos == 0 { break }   // or nanos = -1
//	    expired = !wait(nanos)                                 // or wait(nanos)
//	}
func (fl *funcLowerer) lowerLockWait(le *ast.LockExpr, li *sema.LockInfo, bind Instr, deadline *Local) *Local {
	ready := fl.allocSlot("_ll_ready", types.TypeBool)
	expired := fl.allocSlot("_ll_expired", types.TypeBool)
	nanos := &Local{CName: li.WaitNanos.CName, Type: types.TypeInt}
	fl.locals = append(fl.locals, nanos)
	fl.bindLocal(li.WaitNanos, nanos)
	done := fmt.Sprintf("_ll_waited_%s", li.Subject.CName)
	fl.usedLabels[done] = true
	stopIf := func(cond Expr) { fl.emit(NewInstrIf(cond, []Instr{&InstrGoto{Label: done}}, nil)) }

	fl.assignLocal(expired, NewLitBool(false))
	fl.pushInstrBuf()
	fl.emit(bind)
	fl.pushScope(0, "", "", nil, nil, false)
	if fl.info(le.When).Type == types.TypeNever {
		fl.lowerVoidExpr(le.When)
	} else {
		fl.assignLocal(ready, fl.lowerExprRead(le.When))
	}
	fl.flushStmtTemps()
	if !endsWithTerm(fl.curInstrs()) {
		fl.popScopeEmitDrops()
	} else {
		fl.scopes = fl.scopes[:len(fl.scopes)-1]
	}
	stopIf(NewLocalExpr(ready))
	if deadline == nil {
		fl.assignLocal(nanos, NewLitInt64(-1))
		fl.lowerVoidExpr(li.Wait)
	} else {
		stopIf(NewLocalExpr(expired))
		fl.assignLocal(nanos, clockCall("ll_rt_time_left", NewLocalExpr(deadline)))
		stopIf(&ExprBinary{Op: token.Eq, Left: NewLocalExpr(nanos), Right: NewLitInt64(0), Typ: types.TypeBool})
		fl.assignLocal(expired, &ExprUnary{Op: token.KwNot, Operand: fl.lowerExprRead(li.Wait), Typ: types.TypeBool})
	}
	fl.flushStmtTemps()
	fl.emit(NewInstrWhile(NewLitBool(true), fl.popInstrBuf()))
	fl.emit(&InstrLabel{Name: done})
	return ready
}
