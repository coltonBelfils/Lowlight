package codegen

import (
	"fmt"
	"strings"

	"lowlight/internal/ir"
	"lowlight/internal/sema"
	"lowlight/internal/types"
)

// declareVars describes the parameters, locals and captured variables of fn: one dbg.declare per
// stack slot.
func (d *debugInfo) declareVars(fn *ir.Function) string {
	if !d.active() {
		return ""
	}
	var sb strings.Builder
	declare := func(slot string, variable int, loc int, ops ...string) {
		d.usesDeclare = true
		fmt.Fprintf(&sb, "    call void @llvm.dbg.declare(metadata ptr %s, metadata !%d, metadata !DIExpression(%s)), !dbg !%d\n",
			slot, variable, strings.Join(ops, ", "), loc)
	}
	variable := func(v *ir.DebugVar, t types.Type, arg int) (id, loc int) {
		typ := d.typeNode(t)
		if v.Moved {
			typ = d.movableType(t)
		}
		scope, file := d.scopeNode(v.Scope), d.file(d.scopeFile)
		if v.Pos.File != "" {
			file = d.file(v.Pos.File)
		}
		line := v.Pos.Line
		argField := ""
		if arg > 0 {
			argField = fmt.Sprintf("arg: %d, ", arg)
			line = d.scopeLine
		}
		id = d.node(`!DILocalVariable(name: "%s", %sscope: !%d, file: !%d, line: %d, type: !%d)`,
			escapeLLVMMetaString(v.Name), argField, scope, file, line, typ)
		return id, d.node("!DILocation(line: %d, column: %d, scope: !%d)", line, v.Pos.Col, scope)
	}
	local := func(loc *ir.Local, arg int) {
		if loc.Debug == nil {
			return
		}
		id, at := variable(loc.Debug, loc.Type, arg)
		if loc.Debug.Moved && !loc.IsMutPtr {
			slot, holder := d.g.localSlots[loc], fmt.Sprintf("%%%s.holder", loc.CName)
			d.holders[loc] = holder
			d.movedSize = max(d.movedSize, d.g.typeSize(loc.Type))
			fmt.Fprintf(&sb, "    %s = alloca ptr, align 8\n    store ptr %s, ptr %s, align 8\n", holder, slot, holder)
			declare(holder, id, at, "DW_OP_deref")
		} else if loc.IsMutPtr {
			declare(d.g.localSlots[loc], id, at, "DW_OP_deref")
		} else {
			declare(d.g.localSlots[loc], id, at)
		}
	}
	for i, p := range fn.Params {
		local(p, i+1)
	}
	for _, l := range fn.Locals {
		local(l, 0)
	}
	if fn.IsLambda && fn.LambdaInfo != nil {
		offset := 0
		for _, c := range fn.LambdaInfo.Captures {
			offset = alignUp(offset, d.g.typeAlign(c.Type))
			t, ops := c.Type, []string{"DW_OP_deref", "DW_OP_plus_uconst", fmt.Sprint(offset)}
			if c.Borrowed {
				t, ops = c.Elem, append(ops, "DW_OP_deref")
			}
			offset += d.g.typeSize(c.Type)
			v := &ir.DebugVar{Name: c.Name}
			v.Pos.Line = d.scopeLine
			id, at := variable(v, t, 0)
			declare("%_ll_env.slot", id, at, ops...)
		}
	}
	return sb.String()
}

// returnType returns the type `finish` shows. Aggregates are left out: they don't come back the
// way the C calling convention lldb expects returns them.
func (d *debugInfo) returnType(t types.Type) string {
	if p := types.UnderlyingPrimitive(t); p != nil && p.Kind != types.PrimString && d.g.typeSize(p) > 0 {
		return fmt.Sprintf("!%d", d.typeNode(t))
	}
	return "null"
}

// interfaceDrop describes the function that drops the value inside an interface. It is the first
// entry of the vtable, and its return type tells the debugger the type of that value: it claims to
// return a pointer to one. The results go before the `{` and after each call.
func (d *debugInfo) interfaceDrop(vt *sema.VTableImpl) (sub, at string) {
	if d == nil {
		return "", ""
	}
	sig := d.node("!DISubroutineType(types: !%d)", d.node("!{!%d}", d.pointerTo(vt.Concrete)))
	id := d.distinct(`!DISubprogram(name: "drop %s", file: !%d, type: !%d, flags: DIFlagArtificial, spFlags: DISPFlagDefinition, unit: !%d)`,
		escapeLLVMMetaString(vt.Concrete.String()), d.mainFile, sig, d.cu)
	return fmt.Sprintf(" !dbg !%d", id), fmt.Sprintf(", !dbg !%d", d.node("!DILocation(line: 0, scope: !%d)", id))
}

// movableType returns the type of a variable that a move can empty. A struct or tuple gets an alias
// with its own name, which is how the debugger's formatters recognize one that may read as moved;
// other movable types always have a formatter.
func (d *debugInfo) movableType(t types.Type) int {
	id := d.typeNode(t)
	if strings.Contains(d.nodes[id-d.first], "DW_TAG_structure_type") {
		return d.node(`!DIDerivedType(tag: DW_TAG_typedef, name: "%s", baseType: !%d)`, escapeLLVMMetaString(t.String()), id)
	}
	return id
}

type debugField struct {
	name   string
	typ    int
	offset int
	size   int
}

// typeNode returns the metadata node describing t. Its layout matches llvmType, and its name is
// how Lowlight writes the type.
func (d *debugInfo) typeNode(t types.Type) int {
	if st, ok := t.(*types.Struct); ok && st.Lang == "list" && len(st.TypeArgs) == 1 {
		t = &types.Vector{Elem: st.TypeArgs[0]}
	}
	key := fmt.Sprintf("%T ", t) + t.Mangled()
	if id, ok := d.types[key]; ok {
		return id
	}
	name, size := escapeLLVMMetaString(t.String()), d.g.typeSize(t)
	ptr := func(elem string) int {
		return d.node("!DIDerivedType(tag: DW_TAG_pointer_type, baseType: %s, size: 64)", elem)
	}
	voidPtr := func() int { return ptr("null") }
	integer := func() int { return d.typeNode(types.TypeInt) }

	// A type can contain itself through a pointer, so its number is fixed before its parts are built.
	id := d.add("")
	d.types[key] = id
	define := func(format string, args ...any) int {
		d.nodes[id-d.first] = "distinct " + fmt.Sprintf(format, args...)
		return id
	}
	alias := func(base int) int {
		return define(`!DIDerivedType(tag: DW_TAG_typedef, name: "%s", baseType: !%d)`, name, base)
	}
	composite := func(tag, name string, size int, fields []debugField) string {
		var refs []string
		for _, f := range fields {
			refs = append(refs, fmt.Sprintf("!%d", d.node(`!DIDerivedType(tag: DW_TAG_member, name: "%s", baseType: !%d, size: %d, offset: %d)`,
				escapeLLVMMetaString(f.name), f.typ, f.size*8, f.offset*8)))
		}
		return fmt.Sprintf(`!DICompositeType(tag: %s, name: "%s", size: %d, elements: !%d)`,
			tag, name, size*8, d.node("!{%s}", strings.Join(refs, ", ")))
	}
	structure := func(fields ...debugField) int {
		return define("%s", composite("DW_TAG_structure_type", name, size, fields))
	}
	// layout places the fields one after another, as LLVM does.
	layout := func(packed bool, names []string, elems []types.Type) []debugField {
		var fields []debugField
		offset := 0
		for i, e := range elems {
			if !packed {
				offset = alignUp(offset, d.g.typeAlign(e))
			}
			sz := d.g.typeSize(e)
			fields = append(fields, debugField{names[i], d.typeNode(e), offset, sz})
			offset += sz
		}
		return fields
	}

	switch v := t.(type) {
	case *types.Primitive:
		if v.Kind == types.PrimString {
			return structure(debugField{"data", ptr(fmt.Sprintf("!%d", d.typeNode(types.TypeU8))), 0, 8},
				debugField{"len", integer(), 8, 8}, debugField{"cap", integer(), 16, 8})
		}
		encoding := "DW_ATE_signed"
		switch {
		case v.Kind == types.PrimBool:
			encoding = "DW_ATE_boolean"
		case v.Kind == types.PrimChar:
			encoding = "DW_ATE_UTF"
		case v.Kind == types.PrimF32 || v.Kind == types.PrimF64:
			encoding = "DW_ATE_float"
		case v.IsUnsignedInt():
			encoding = "DW_ATE_unsigned"
		}
		// lldb shows the C type it picks for a basic type, such as `long`, so the name is an alias.
		return alias(d.node(`!DIBasicType(name: "%s", size: %d, encoding: %s)`, name, size*8, encoding))

	case *types.Distinct:
		return alias(d.typeNode(v.Base))

	case *types.Ptr:
		return alias(d.pointerTo(v.Elem))

	case *types.View:
		return alias(d.pointerTo(v.Elem))

	case *types.Optional:
		if v.IsBoxed() {
			// lldb shows every null pointer as NULL, which a formatter can't change to `none`.
			return structure(debugField{"value", d.pointerTo(v.Elem), 0, 8})
		}
		at := max(1, d.g.typeAlign(v.Elem))
		return structure(debugField{"has_value", d.typeNode(types.TypeBool), 0, 1},
			debugField{"value", d.typeNode(v.Elem), at, d.g.typeSize(v.Elem)})

	case *types.Vector:
		return structure(debugField{"data", d.pointerTo(v.Elem), 0, 8},
			debugField{"len", integer(), 8, 8}, debugField{"cap", integer(), 16, 8})

	case *types.StackArray:
		return define("!DICompositeType(tag: DW_TAG_array_type, baseType: !%d, size: %d, elements: !%d)",
			d.typeNode(v.Elem), size*8, d.node("!{!%d}", d.node("!DISubrange(count: %d)", v.Size)))

	case *types.Tuple:
		names := make([]string, len(v.Elems))
		for i := range names {
			names[i] = fmt.Sprint(i)
		}
		return structure(layout(false, names, v.Elems)...)

	case *types.Struct:
		st := v
		if real, ok := d.g.structMap[v.CName]; ok && len(v.Fields) == 0 {
			st = real
		}
		names, elems := make([]string, len(st.Fields)), make([]types.Type, len(st.Fields))
		for i, f := range st.Fields {
			names[i], elems[i] = f.Name, f.Type
		}
		return structure(layout(st.Packed, names, elems)...)

	case *types.Enum:
		if !v.IsTagged {
			under := types.Type(types.TypeInt)
			if v.Underlying != nil {
				under = v.Underlying
			}
			return define("%s", d.enumeration(name, under, v.Variants, false))
		}
		payloadAlign, payloadSize := d.g.taggedEnumPayloadLayout(v)
		var payloads []debugField
		for _, vr := range v.Variants {
			if vr.Kind == types.VariantTuple && vr.Payload != nil && d.g.typeSize(vr.Payload) > 0 {
				payloads = append(payloads, debugField{vr.Name, d.typeNode(vr.Payload), 0, d.g.typeSize(vr.Payload)})
			}
		}
		fields := []debugField{{"tag", d.add("distinct " + d.enumeration(name+".tag", types.TypeI32, v.Variants, true)), 0, 4}}
		if len(payloads) > 0 {
			union := d.add("distinct " + composite("DW_TAG_union_type", name+".data", payloadSize, payloads))
			fields = append(fields, debugField{"data", union, alignUp(4, payloadAlign), payloadSize})
		}
		return structure(fields...)

	case *types.Func:
		if !v.Closure {
			return alias(d.node("!DIDerivedType(tag: DW_TAG_pointer_type, baseType: !%d, size: 64)", d.node("!DISubroutineType(types: !%d)", d.node("!{null}"))))
		}
		return structure(debugField{"fn", voidPtr(), 0, 8}, debugField{"env", voidPtr(), 8, 8},
			debugField{"copy_env", voidPtr(), 16, 8}, debugField{"drop_env", voidPtr(), 24, 8})

	case *types.Interface:
		size = 24
		return structure(debugField{"data", voidPtr(), 0, 8}, debugField{"vtable", voidPtr(), 8, 8},
			debugField{"owned", d.typeNode(types.TypeBool), 16, 1})
	}
	return alias(integer())
}

// pointerTo returns a plain pointer type; one to a type without a size is a void pointer.
func (d *debugInfo) pointerTo(elem types.Type) int {
	base := "null"
	if elem != nil && d.g.typeSize(elem) > 0 {
		base = fmt.Sprintf("!%d", d.typeNode(elem))
	}
	return d.node("!DIDerivedType(tag: DW_TAG_pointer_type, baseType: %s, size: 64)", base)
}

func (d *debugInfo) enumeration(name string, under types.Type, variants []types.EnumVariant, tagged bool) string {
	var refs []string
	add := func(name string, value int64) {
		refs = append(refs, fmt.Sprintf("!%d", d.node(`!DIEnumerator(name: "%s", value: %d)`, escapeLLVMMetaString(name), value)))
	}
	if tagged {
		add("moved", 0)
	}
	for _, vr := range variants {
		add(vr.Name, vr.Value)
	}
	return fmt.Sprintf(`!DICompositeType(tag: DW_TAG_enumeration_type, name: "%s", baseType: !%d, size: %d, elements: !%d)`,
		name, d.typeNode(under), d.g.typeSize(under)*8, d.node("!{%s}", strings.Join(refs, ", ")))
}
