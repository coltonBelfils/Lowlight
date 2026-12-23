package sema

import (
	"fmt"

	"lowlight/internal/ast"
)

// The target of an assignment is checked before the value, whose type depends on it, but runs after it. So
// what the target uses is noted, and compared with what the value turns out to move and borrow.

// laterUses are the uses of variables in a target, except for the store itself, and what was moved and lent
// before the value.
type laterUses struct {
	uses  []varUse
	moves map[*Symbol]MoveState
	lent  map[*Symbol][]lendState
}

// later calls check, which checks a target, and returns what that uses.
func (fc *funcChecker) later(check func()) laterUses {
	var l laterUses
	fc.watching = append(fc.watching, &l.uses)
	check()
	fc.watching = fc.watching[:len(fc.watching)-1]
	return l
}

// beforeValue notes what is moved and lent before the value of the assignment is checked.
func (l *laterUses) beforeValue(fc *funcChecker) {
	l.moves, l.lent = fc.cloneMoves(), fc.cloneLends()
}

// checkLater reports the uses of l that conflict with the value, which has been checked: it moved the
// variable, or still borrows it. With `borrowed` the value is only read, where it is.
func (fc *funcChecker) checkLater(l laterUses, value ast.Expr, borrowed bool) {
	var held []rootPlace
	if ty := fc.a.infoFor(value).Type; borrowed && ty != nil && !ty.IsPlain() {
		held = fc.places(value)
	}
	reported := map[*Symbol]bool{}
	for _, u := range l.uses {
		if reported[u.sym] {
			continue
		}
		if why := fc.laterConflict(l, u, held); why != "" {
			reported[u.sym] = true
			fc.a.Rep.ErrorWithHint(u.span,
				fmt.Sprintf("cannot %s %q here: the right side of an assignment runs first, and %s", u.action, placeName(u.sym, u.path), why),
				"compute this part of the target before the assignment and keep it in a variable")
		}
	}
}

func (fc *funcChecker) laterConflict(l laterUses, u varUse, held []rootPlace) string {
	if l.moves[u.sym] == MoveAlive {
		switch fc.moves[u.sym] {
		case MoveMoved:
			return "moves it"
		case MoveMaybeMoved:
			return "may move it"
		}
	}
	if u.lends == lendsAny {
		for _, p := range held {
			if p.root == u.sym && pathsOverlap(p.path, u.path) {
				return "borrows it"
			}
		}
	}
	if _, ok := fc.newLend(l.lent, u); ok {
		return "borrows it"
	}
	return ""
}
