package sema

import "lowlight/internal/types"

// Which functions a call of an interface method can reach. Every pass that follows calls asks here.

// calledInterface returns the interface type of the value that a call of an interface method is made on, or
// nil. That value may be optional, and behind any number of pointers.
func (a *Analyzer) calledInterface(bm *BodyMaps, inf *ExprInfo) *types.Interface {
	recv := bm.ExprInfos[inf.MethodRecv]
	if recv == nil || recv.Type == nil {
		return nil
	}
	t := a.followed(recv.Type)
	if o, ok := t.(*types.Optional); ok {
		t = a.followed(o.Elem)
	}
	ifc, _ := t.(*types.Interface)
	return ifc
}

// methodsBehind returns the methods called name of the types that a value of type ifc can have.
func (a *Analyzer) methodsBehind(ifc *types.Interface, name string) []*FuncInstance {
	return methodsOf(a.behind(ifc), name)
}

// methodsOf returns the methods called name in vts.
func methodsOf(vts []*VTableImpl, name string) []*FuncInstance {
	var out []*FuncInstance
	for _, vt := range vts {
		for _, fi := range vt.Methods {
			if fi != nil && fi.IsMethod && baseName(fi.Name) == name {
				out = append(out, fi)
			}
		}
	}
	return out
}
