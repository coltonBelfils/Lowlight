package codegen

import (
	"fmt"

	"lowlight/internal/types"
)

// unhandledVTableMethod is the internal compiler error both backends raise when an interface
// method has no implementation to dispatch to, instead of emitting a stub (LOW-45).
func unhandledVTableMethod(concrete types.Type, ifc *types.Interface, method string) string {
	return fmt.Sprintf("ICE: no vtable implementation of %s.%s for %s", ifc.String(), method, concrete.String())
}
