// Package lowlight holds repository-level assets for the Go toolchain. go:embed patterns
// cannot reach parent directories, so the standard library is embedded from here.
package lowlight

import "embed"

// StdFS is the standard library source tree (`std/`) the toolchain was built with. The
// compiler extracts it (internal/stdembed) when no std/ checkout can be found.
//
//go:embed std
var StdFS embed.FS
