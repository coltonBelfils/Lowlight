package types

import (
	"strings"
	"sync"
)

// Prop is a set of built-in structural type properties (§3.17).
type Prop uint8

const (
	PropSendable  Prop = 1 << iota // safe to move to another thread
	PropShareable                  // safe for several threads to read at once
	PropPlain                      // copied bitwise, no destructor
)

// PropNamed returns the type property called name, or 0.
func PropNamed(name string) Prop {
	switch name {
	case "Sendable":
		return PropSendable
	case "Shareable":
		return PropShareable
	case "Plain":
		return PropPlain
	}
	return 0
}

// Each calls f for every single property in p.
func (p Prop) Each(f func(Prop)) {
	for _, q := range [...]Prop{PropPlain, PropSendable, PropShareable} {
		if p&q != 0 {
			f(q)
		}
	}
}

func (p Prop) String() string {
	var names []string
	p.Each(func(q Prop) {
		switch q {
		case PropPlain:
			names = append(names, "Plain")
		case PropSendable:
			names = append(names, "Sendable")
		case PropShareable:
			names = append(names, "Shareable")
		}
	})
	return strings.Join(names, " + ")
}

// suffix is how p is written after a closure or interface type.
func (p Prop) suffix() string {
	if p == 0 {
		return ""
	}
	return " + " + p.String()
}

// mangle is the form of suffix used in mangled names. It ends the name's `cl`/interface part, so
// `cl() + Sendable` and `cl()` are different type arguments.
func (p Prop) mangle() string {
	out := ""
	if p&PropSendable != 0 {
		out += "_Psend"
	}
	if p&PropShareable != 0 {
		out += "_Pshare"
	}
	return out
}

// PropClaim is one `@unsafe_guarantee(Prop ...)` on a type declaration. It holds when every type
// argument has Prop or, with a `when T: Needs` condition, when type argument Arg has all of Needs.
type PropClaim struct {
	Prop  Prop
	Cond  bool
	Arg   int
	Needs Prop
}

func claimHolds(claims []PropClaim, args []Type, p Prop, seen *propSeen) bool {
	for _, c := range claims {
		if c.Prop != p {
			continue
		}
		ok := true
		if c.Cond {
			c.Needs.Each(func(q Prop) {
				ok = ok && c.Arg < len(args) && missingProp(args[c.Arg], q, seen) == nil
			})
		} else {
			for _, a := range args {
				ok = ok && missingProp(a, p, seen) == nil
			}
		}
		if ok {
			return true
		}
	}
	return false
}

// Missing says why a type lacks a property: the part Type, reached by Path ("" for the type itself).
type Missing struct {
	Type Type
	Path string
}

func (m *Missing) in(part string) *Missing {
	if m == nil {
		return nil
	}
	path := part
	if m.Path != "" {
		path = m.Path + " in " + part
	}
	return &Missing{Type: m.Type, Path: path}
}

type propQuery struct {
	t Type
	p Prop
}

// propSeen holds the types assumed to have a property: those being checked, and those found to
// have it under that assumption. If a type turns out not to, every assumption made since it was
// added is forgotten (fail), since it may have rested on that type.
type propSeen struct {
	in    map[propQuery]bool
	order []propQuery
	but   func(Type) bool // see MissingPropBut
}

func (s *propSeen) add(q propQuery) int {
	s.in[q] = true
	s.order = append(s.order, q)
	return len(s.order) - 1
}

func (s *propSeen) fail(mark int) {
	for _, q := range s.order[mark:] {
		delete(s.in, q)
	}
	s.order = s.order[:mark]
}

// HasProp reports whether t has every property in p.
func HasProp(t Type, p Prop) bool {
	ok := true
	p.Each(func(q Prop) { ok = ok && MissingProp(t, q) == nil })
	return ok
}

// MissingProp returns the part of t that keeps it from having the single property p, or nil if t
// has it.
func MissingProp(t Type, p Prop) *Missing {
	return missingProp(t, p, &propSeen{in: map[propQuery]bool{}})
}

// MissingPropBut is MissingProp, but takes the parts that satisfy but to have the property.
func MissingPropBut(t Type, p Prop, but func(Type) bool) *Missing {
	return missingProp(t, p, &propSeen{in: map[propQuery]bool{}, but: but})
}

func missingProp(t Type, p Prop, seen *propSeen) *Missing {
	if t == nil || t == TypeInvalid || seen.but != nil && seen.but(t) {
		return nil
	}
	if p == PropPlain {
		if t.IsPlain() {
			return nil
		}
		return &Missing{Type: t}
	}
	switch v := t.(type) {
	case *Ptr:
		return &Missing{Type: t}
	case *Func:
		if v.Closure && v.Props&p == 0 {
			return &Missing{Type: t}
		}
		return nil
	case *Interface:
		if v.Props&p == 0 {
			return &Missing{Type: t}
		}
		return nil
	case *TypeParamVar:
		if v.Props&p == 0 {
			return &Missing{Type: t}
		}
		return nil
	case *Optional:
		return missingProp(v.Elem, p, seen)
	case *Vector:
		return missingProp(v.Elem, p, seen)
	case *StackArray:
		return missingProp(v.Elem, p, seen)
	case *Set:
		return missingProp(v.Elem, p, seen)
	case *Map:
		if m := missingProp(v.Key, p, seen); m != nil {
			return m
		}
		return missingProp(v.Value, p, seen)
	case *Tuple:
		for _, el := range v.Elems {
			if m := missingProp(el, p, seen); m != nil {
				return m
			}
		}
		return nil
	case *Distinct, *Struct, *Enum:
		// A type reached again through its own parts adds nothing new.
		q := propQuery{t, p}
		if seen.in[q] {
			return nil
		}
		mark := seen.add(q)
		m := missingInNominal(t, p, seen)
		if m != nil {
			seen.fail(mark)
		}
		return m
	}
	return nil // primitives and constant type arguments
}

func missingInNominal(t Type, p Prop, seen *propSeen) *Missing {
	switch v := t.(type) {
	case *Distinct:
		if claimHolds(v.Claims, nil, p, seen) {
			return nil
		}
		return missingProp(v.Base, p, seen)
	case *Struct:
		if claimHolds(v.Claims, v.TypeArgs, p, seen) {
			return nil
		}
		if len(v.Claims) > 0 {
			// The claim failed on a type argument: that explains more than the raw pointers inside.
			for _, a := range v.TypeArgs {
				if m := missingProp(a, p, seen); m != nil {
					return m
				}
			}
		}
		for _, f := range v.Fields {
			if m := missingProp(f.Type, p, seen); m != nil {
				return m.in("field `" + f.Name + "` of " + v.String())
			}
		}
	case *Enum:
		if claimHolds(v.Claims, v.TypeArgs, p, seen) {
			return nil
		}
		for _, vr := range v.Variants {
			if m := missingProp(vr.Payload, p, seen); m != nil {
				return m.in("variant `" + vr.Name + "` of " + v.String())
			}
		}
	}
	return nil
}

var ifaceVariantsMu sync.Mutex

// WithProps returns the interface value type `i + p`. Each property set has one *Interface, so
// interface types still compare by identity.
func (i *Interface) WithProps(p Prop) *Interface {
	base := i.BaseIface()
	p |= i.Props
	if p == 0 {
		return base
	}
	ifaceVariantsMu.Lock()
	defer ifaceVariantsMu.Unlock()
	if v := base.variants[p]; v != nil {
		return v
	}
	v := &Interface{}
	if base.variants == nil {
		base.variants = make(map[Prop]*Interface)
	}
	base.variants[p] = v
	base.fillVariant(v, p)
	return v
}

func (i *Interface) fillVariant(v *Interface, p Prop) {
	*v = *i
	v.variants = nil
	v.base = i
	v.Props = p
}

// SyncVariants updates every `i + P` type after i's declaration has been filled in.
func (i *Interface) SyncVariants() {
	ifaceVariantsMu.Lock()
	defer ifaceVariantsMu.Unlock()
	for p, v := range i.variants {
		i.fillVariant(v, p)
	}
}

// BaseIface returns the declared interface, without any `+` properties.
func (i *Interface) BaseIface() *Interface {
	if i.base != nil {
		return i.base
	}
	return i
}

// WithProps returns the closure type `f + p`.
func (f *Func) WithProps(p Prop) *Func {
	if f.Props|p == f.Props {
		return f
	}
	cp := *f
	cp.Props |= p
	return &cp
}

// Rep returns the type whose runtime representation t shares: t without its own `+` properties,
// which exist only at compile time.
func Rep(t Type) Type {
	switch v := t.(type) {
	case *Func:
		if v.Props != 0 {
			cp := *v
			cp.Props = 0
			return &cp
		}
	case *Interface:
		return v.BaseIface()
	}
	return t
}

// DropsProps reports whether got is expected plus extra `+` properties, which convert away
// implicitly with no work at run time.
func DropsProps(got, expected Type) bool {
	switch g := got.(type) {
	case *Func:
		e, ok := expected.(*Func)
		return ok && g.Closure && e.Closure && g.Props&e.Props == e.Props && g.SameSignature(e)
	case *Interface:
		e, ok := expected.(*Interface)
		return ok && g.BaseIface() == e.BaseIface() && g.Props&e.Props == e.Props
	}
	return false
}
