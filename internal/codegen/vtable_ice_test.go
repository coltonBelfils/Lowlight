package codegen_test

import (
	"strings"
	"testing"

	"lowlight/internal/codegen"
	"lowlight/internal/ir"
	"lowlight/internal/sema"
	"lowlight/internal/types"
)

// An interface method with no implementation must stop codegen with an ICE instead of
// emitting a stub that returns zero (LLVM) or calls an empty name (C) (LOW-45).
func TestVTableDispatchUnhandledMethodICE(t *testing.T) {
	ifc := &types.Interface{
		Name:    "Greeter",
		CName:   "ll_iface_Greeter",
		Methods: []types.InterfaceMethod{{Name: "greet", Ret: types.TypeInt}},
	}
	prog := &ir.Program{
		Checked:    &sema.CheckedProgram{},
		Interfaces: []*types.Interface{ifc},
		VTables: []*sema.VTableImpl{{
			Concrete: types.TypeInt,
			Iface:    ifc,
			Methods:  []*sema.FuncInstance{nil},
		}},
	}
	for name, emit := range map[string]func(*ir.Program) string{
		"llvm": codegen.EmitLLVM,
		"c11":  codegen.EmitC,
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				r := recover()
				msg, _ := r.(string)
				if !strings.Contains(msg, "ICE: no vtable implementation of Greeter.greet for int") {
					t.Fatalf("expected vtable ICE, got %v", r)
				}
			}()
			out := emit(prog)
			t.Fatalf("expected a panic, got output of %d bytes", len(out))
		})
	}
}
