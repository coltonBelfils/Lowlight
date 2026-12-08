package codegen

import (
	"lowlight/internal/ir"
	"lowlight/internal/manifest"
)

// targetInfoForProg resolves normalized target metadata shared by the C11 and LLVM backends.
func targetInfoForProg(prog *ir.Program) manifest.TargetInfo {
	if prog != nil {
		if prog.TargetTriple != "" {
			return manifest.ParseTarget(prog.TargetTriple)
		}
		if prog.Checked != nil && prog.Checked.Target.Triple != "" {
			return prog.Checked.Target
		}
	}
	return manifest.ParseTarget("")
}
