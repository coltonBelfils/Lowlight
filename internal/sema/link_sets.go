package sema

import (
	"cmp"
	"maps"
)

// Sets of links, the places they are in, and what those lead to (links.go).

func (l *linker) addTo(dst *links, src links) {
	for v := range src {
		if !(*dst)[v] {
			if *dst == nil {
				*dst = links{}
			}
			(*dst)[v] = true
			l.grew = true
		}
	}
}

func join(sets ...links) links {
	var out links
	fresh := false
	for _, s := range sets {
		if len(s) == 0 {
			continue
		}
		if out == nil {
			out = s
			continue
		}
		if !fresh {
			c := make(links, len(out)+len(s))
			for v := range out {
				c[v] = true
			}
			out, fresh = c, true
		}
		for v := range s {
			out[v] = true
		}
	}
	return out
}

func (p linkPlace) empty() bool { return len(p.vars) == 0 && len(p.in) == 0 }

// nowhere reports whether nothing is known of p, not even that it is in some top-level variable or shared.
func (p linkPlace) nowhere() bool { return p.empty() && !p.top && len(p.shared) == 0 }

// sameAs reports whether p, which was made by adding to q, is no more than that.
func (p linkPlace) sameAs(q linkPlace) bool {
	return len(p.vars) == len(q.vars) && len(p.in) == len(q.in) && p.top == q.top && len(p.shared) == len(q.shared)
}

func varPlace(s *Symbol) linkPlace { return linkPlace{vars: map[*Symbol]bool{s: true}} }

// joinKeys returns the keys of a and b, neither of which it changes.
func joinKeys(a, b map[linkType]bool) map[linkType]bool {
	if len(a) == 0 {
		return b
	}
	out := maps.Clone(a)
	maps.Copy(out, b)
	return out
}

func (p linkPlace) with(q linkPlace) linkPlace {
	p.top, p.shared = p.top || q.top, joinKeys(p.shared, q.shared)
	if p.empty() {
		q.top, q.shared = p.top, p.shared
		return q
	}
	if q.empty() {
		return p
	}
	vars := map[*Symbol]bool{}
	for s := range p.vars {
		vars[s] = true
	}
	for s := range q.vars {
		vars[s] = true
	}
	return linkPlace{vars: vars, in: join(p.in, q.in), held: p.held || q.held, top: p.top, shared: p.shared}
}

// standFor makes a borrowing variable stand for a place.
func (w *linkWalk) standFor(s *Symbol, p linkPlace) {
	if s == nil || p.nowhere() || len(p.vars) == 1 && p.vars[s] {
		return
	}
	old := w.st.alias[s]
	if sum := old.with(p); !sum.sameAs(old) || sum.held != old.held {
		w.st.alias[s] = sum
		w.grew = true
	}
}

// contents returns what the values of l hold.
func (w *linkWalk) contents(l link) links {
	switch {
	case l.kind == linkArena || l.dropped:
		return nil
	case l.sib != "" && l.typ == linkUnknown:
		return links{l: true}
	case l.sib != "":
		return w.siblingLinks(l, w.typs[l.typ])
	}
	out := w.st.values[l]
	if l.kind == linkCode {
		if l.code.state == w.st && l.code.lit != nil {
			for _, c := range l.code.lit.Captures {
				out = join(out, w.load(linkPlace{vars: map[*Symbol]bool{c.OuterSym: true}}))
			}
		}
		return out
	}
	if p, ok := w.st.inside[l]; ok && !w.loading[l] {
		w.loading[l] = true // a list node can be inside another one
		in := w.load(p)
		delete(w.loading, l)
		if l.typ != linkUnknown {
			in = w.fit(in, w.typs[l.typ])
		}
		out = join(out, in)
	}
	if l.home.kind == homeVar || l.home.kind == homeNowhere {
		return out
	}
	// A value the caller knows more about.
	from := links{}
	home := linkHome{kind: homeDeep, idx: l.home.idx}
	if l.kind == linkResult {
		home = l.home
	}
	if l.typ == linkUnknown {
		from[link{kind: l.kind, home: home}] = true
	} else {
		for _, k := range w.pointees(w.typs[l.typ]).keys() {
			from[link{kind: l.kind, home: home, typ: k, dropped: k == linkDrops}] = true
		}
	}
	return join(out, from)
}

// reach returns vals and everything they lead to.
func (w *linkWalk) reach(vals links) links {
	if len(vals) == 0 {
		return nil
	}
	out := make(links, len(vals))
	var todo []link
	for v := range vals {
		out[v] = true
		todo = append(todo, v)
	}
	for len(todo) > 0 {
		v := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		next := w.contents(v)
		if v.kind == linkValue && v.typ != linkUnknown {
			next = join(next, w.hiddenLinks(linkPlace{in: links{v: true}}, w.typs[v.typ]))
		}
		for c := range next {
			if !out[c] {
				out[c] = true
				todo = append(todo, c)
			}
		}
	}
	return out
}

func (w *linkWalk) load(p linkPlace) links { return w.loadFrom(p, map[*Symbol]bool{}) }

func (w *linkWalk) loadFrom(p linkPlace, seen map[*Symbol]bool) links {
	var out links
	for s := range p.vars {
		if s == nil || seen[s] {
			continue
		}
		seen[s] = true
		out = join(out, w.st.vars[s], w.fit(w.loadFrom(w.st.alias[s], seen), s.Type))
	}
	for l := range p.in {
		out = join(out, w.contents(l))
	}
	return out
}

// madeLink is a link for references that are made from the part `part` of the variable in its home.
type madeLink struct {
	link
	part string
}

// homes returns the links for references of type typ that are made from the part `path` of the place p. For
// stays, see link. excl is set if nothing else may use p until the block ends; the references end with it then.
func (w *linkWalk) homes(p linkPlace, typ linkType, path string, stays, excl bool) []madeLink {
	var out []madeLink
	seen := map[*Symbol]bool{}
	var add func(p linkPlace, held bool, path string)
	add = func(p linkPlace, held bool, path string) {
		var within *linkScope
		if held = held || p.held; held {
			within = w.scope
		}
		for s := range p.vars {
			if s == nil || seen[s] || s.IsTopLevel {
				continue
			}
			seen[s] = true
			i, isParam := w.st.params[s]
			l := link{typ: typ, within: within}
			switch al, ok := w.st.alias[s]; {
			case s.BindKind == BindOwned:
				l.home = linkHome{sym: s}
			case ok:
				add(al, held, "") // some part of what the variable stands for
				continue
			case isParam:
				l.home = linkHome{kind: homeArg, idx: i}
			case w.settled:
				// A closure gets it from code that isn't known.
				l.home, l.within = linkHome{kind: homeNowhere}, w.scope
			default:
				continue
			}
			out = append(out, madeLink{l, path})
		}
		for l := range p.in {
			switch l.kind {
			case linkCode:
			case linkArena:
				m := l
				m.kind, m.typ = linkValue, typ
				if held {
					m.within = w.scope
				}
				out = append(out, madeLink{m, l.sibPart()})
			default:
				m := link{home: l.home, typ: typ, via: cmp.Or(l.via, l.typ, linkAny)}
				if stays && (l.via == linkUnknown || l.stays) {
					m.stays, m.within = true, l.within
				} else {
					// The by-field rule keeps what a reference leads to as it is until the block ends.
					m.within = w.scope
				}
				out = append(out, madeLink{m, ""})
			}
		}
	}
	add(p, excl, path)
	if p.empty() && w.settled {
		out = append(out, madeLink{link{home: linkHome{kind: homeNowhere}, typ: typ, within: noScope}, ""})
	}
	return out
}

// made is homes for references that the function being walked makes.
func (w *linkWalk) made(p linkPlace, typ linkType, path string, stays, excl bool) links {
	out := links{}
	for _, m := range w.homes(p, typ, path, stays, excl) {
		out[m.link] = true
		w.madeFrom(m.link, m.part)
	}
	// What is stored in a part is stored in the whole, and the other way around.
	at := w.known(p)
	for l := range out {
		if l.sib != "" {
			continue // there is only one thing it can hold
		}
		old := w.st.inside[l]
		if sum := old.with(at); !sum.sameAs(old) {
			w.st.inside[l] = sum
			w.grew = true
		}
	}
	return out
}
