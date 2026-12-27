package sema

import (
	"lowlight/internal/types"
)

// What the types of values say about the links in them (links.go).

// typ returns the number of t.
func (l *linker) typ(t types.Type) linkType {
	if t == nil {
		return linkUnknown
	}
	n, ok := l.known[t]
	if !ok {
		key := typeKey(t)
		if n, ok = l.numbers[key]; !ok {
			n = linkType(len(l.typs))
			l.numbers[key], l.typs = n, append(l.typs, t)
		}
		l.known[t] = n
	}
	return n
}

// pointees says what the references in a value refer to.
type pointees struct {
	types  map[linkType]bool
	any    bool // a closure or interface value, which hides what it holds
	code   bool
	hidden map[linkType]bool // what the fields scoped to a sibling refer to (sibling_fields.go)
	drops  bool              // it destroys values that its type doesn't show, like an arena
}

func (p *pointees) keys() []linkType {
	ks := make([]linkType, 0, len(p.types)+1)
	for k := range p.types {
		ks = append(ks, k)
	}
	if p.any {
		ks = append(ks, linkUnknown)
	} else if p.drops {
		ks = append(ks, linkDrops)
	}
	return ks
}

func (p *pointees) fits(l link) bool {
	if l.dropped {
		return p.any || p.drops
	}
	if l.kind == linkCode {
		return p.any || p.code
	}
	return p.any || l.typ == linkUnknown && len(p.types) > 0 || p.types[l.typ]
}

func (l *linker) pointees(t types.Type) *pointees {
	if t == nil {
		return &pointees{}
	}
	key := l.typ(t)
	if p := l.direct[key]; p != nil {
		return p
	}
	p := &pointees{types: map[linkType]bool{}}
	l.direct[key] = p
	l.directParts(t, p, map[linkType]bool{})
	return p
}

// leads reports whether a t can refer to something.
func (l *linker) leads(t types.Type) bool {
	p := l.pointees(t)
	return p.any || len(p.types) > 1 || len(p.types) == 1 && !p.types[linkFn]
}

// hasCode reports whether a function can be called through a t.
func (l *linker) hasCode(t types.Type) bool {
	p := l.pointees(t)
	return p.any || p.code
}

func (l *linker) directParts(t types.Type, p *pointees, seen map[linkType]bool) {
	if t == nil {
		return
	}
	if el, ok := l.a.pointee(t); ok && !ownsPointee(t) {
		p.types[l.typ(el)] = true
		return
	}
	each := func(t types.Type) bool { l.directParts(t, p, seen); return false }
	switch v := types.CollView(t).(type) {
	case *types.Interface, *types.TypeParamVar:
		p.any = true
	case *types.Func:
		p.code = true
		if v.Closure {
			p.any = true
		} else {
			p.types[linkFn] = true
			p.drops = p.drops || destroysAny(v)
		}
	case *types.Enum:
		if k := l.typ(t); !seen[k] {
			seen[k] = true
			eachPart(t, each)
		}
	case *types.Struct:
		if k := l.typ(t); !seen[k] {
			seen[k] = true
			for _, f := range v.Fields {
				if f.ScopedTo == "" {
					each(f.Type)
					continue
				}
				h := &pointees{types: map[linkType]bool{}}
				l.directParts(f.Type, h, map[linkType]bool{})
				if p.hidden == nil {
					p.hidden = map[linkType]bool{}
				}
				for _, ks := range []map[linkType]bool{h.types, h.hidden} {
					for k := range ks {
						if k != linkFn {
							p.hidden[k] = true
						}
					}
				}
			}
		}
	default:
		eachPart(t, each)
	}
}

func (l *linker) fit(vals links, t types.Type) links {
	p := l.pointees(t)
	var out links
	for v := range vals {
		if p.fits(v) {
			if out == nil {
				out = links{}
			}
			out[v] = true
		}
	}
	return out
}
