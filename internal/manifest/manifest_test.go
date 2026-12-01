package manifest_test

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lowlight/internal/format"
	"lowlight/internal/manifest"
)

type memTransport map[string][]byte

func (m memTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	body, ok := m[req.URL.String()]
	if !ok {
		return &http.Response{
			StatusCode: 404,
			Body:       io.NopCloser(strings.NewReader("not found")),
			Header:     make(http.Header),
		}, nil
	}
	return &http.Response{
		StatusCode: 200,
		Body:       io.NopCloser(bytes.NewReader(body)),
		Header:     make(http.Header),
	}, nil
}

func makeTarGz(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, content := range files {
		hdr := &tar.Header{
			Name: name,
			Mode: 0o644,
			Size: int64(len(content)),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("tar header %s: %v", name, err)
		}
		if _, err := tw.Write([]byte(content)); err != nil {
			t.Fatalf("tar write %s: %v", name, err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("tar close: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buf.Bytes()
}

func makeZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func TestTOMLAndManifestParsing(t *testing.T) {
	raw := `
# Top comment
[package]
name = "my-app"
version = "0.2.0"
edition = "2026"
description = "Demo service"
license = "MIT"
authors = ["Alice", "Bob"]

[dependencies]
local_utils = { path = "../local_utils" }
jsonx = { url = "https://example.org/jsonx-1.2.0.tar.gz", hash = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef" }

[dependencies.http_ext]
index = "https://acme.dev/pkgs/http_ext.toml"
version = "^0.3"

[dev-dependencies]
bench = { path = "../bench" }

[overrides]
jsonx = { path = "../my_jsonx_fork" }

[build]
backend = "llvm"
release = true
c_flags = ["-O2"]
c_libs = ["m"]

[format]
indent_style = "spaces"
tab_width = 2
line_width = 88

[target.linux]
c_libs = ["ssl", "crypto"]

[target."aarch64-unknown-linux-gnu"]
c_flags = ["-march=armv8-a"]
`
	m, err := manifest.ParseManifest("/tmp/myapp/lowlight.toml", raw)
	if err != nil {
		t.Fatalf("ParseManifest failed: %v", err)
	}
	if m.Package.Name != "my-app" || manifest.NormalizeQualifier(m.Package.Name) != "my_app" {
		t.Fatalf("unexpected package name: %+v", m.Package)
	}
	if len(m.Dependencies) != 3 {
		t.Fatalf("expected 3 dependencies (inline + sub-table), got %d", len(m.Dependencies))
	}
	if m.Dependencies["http_ext"].Kind != manifest.DepIndex || m.Dependencies["http_ext"].Version != "^0.3" {
		t.Fatalf("unexpected sub-table dep http_ext: %+v", m.Dependencies["http_ext"])
	}
	if m.Overrides["jsonx"].Kind != manifest.DepPath {
		t.Fatalf("unexpected override: %+v", m.Overrides["jsonx"])
	}
	if m.Build.Backend != "llvm" || m.Build.Release == nil || !*m.Build.Release {
		t.Fatalf("unexpected build config: %+v", m.Build)
	}
	if !m.Format.HasSection || m.Format.IndentStyle != "spaces" || m.Format.TabWidth != 2 || m.Format.LineWidth != 88 {
		t.Fatalf("unexpected format config: %+v", m.Format)
	}
	linuxArm := manifest.ParseTarget("aarch64-unknown-linux-gnu")
	cflags, clibs := m.EffectiveTargetFlags(linuxArm)
	if len(cflags) != 2 || len(clibs) != 3 {
		t.Fatalf("unexpected target flags/libs for linux-arm64: cflags=%v clibs=%v", cflags, clibs)
	}
}

func TestSurgicalManifestEditsPreserveComments(t *testing.T) {
	orig := `# Header comment
[package]
name = "demo"
version = "0.1.0"

[dependencies]
# Keep this note!
zebra = { path = "../zebra" } # inline note
alpha = { path = "../alpha" }
`
	updated := manifest.UpsertTableEntry(orig, "dependencies", "zebra", `{ path = "../zebra2" }`)
	if !strings.Contains(updated, "# Header comment") || !strings.Contains(updated, "# Keep this note!") || !strings.Contains(updated, "# inline note") {
		t.Fatalf("UpsertTableEntry lost comments:\n%s", updated)
	}
	if !strings.Contains(updated, `zebra = { path = "../zebra2" } # inline note`) {
		t.Fatalf("UpsertTableEntry failed to update entry:\n%s", updated)
	}

	added := manifest.UpsertTableEntry(updated, "dev-dependencies", "helper", `{ path = "../helper" }`)
	if !strings.Contains(added, "[dev-dependencies]\nhelper = { path = \"../helper\" }") {
		t.Fatalf("UpsertTableEntry failed to append section:\n%s", added)
	}

	removed, ok := manifest.RemoveTableEntry(added, "dependencies", "alpha")
	if !ok || strings.Contains(removed, "alpha =") {
		t.Fatalf("RemoveTableEntry failed:\n%s", removed)
	}

	formatted, err := manifest.FormatManifestSource(orig)
	if err != nil {
		t.Fatalf("FormatManifestSource failed: %v", err)
	}
	if strings.Index(formatted, "alpha =") > strings.Index(formatted, "zebra =") {
		t.Fatalf("expected FormatManifestSource to sort dependency keys:\n%s", formatted)
	}
}

func TestSemVerAndMVS(t *testing.T) {
	c1, err := manifest.ParseVersionConstraint("^0.3.1")
	if err != nil {
		t.Fatalf("parse ^0.3.1: %v", err)
	}
	c2, err := manifest.ParseVersionConstraint(">=0.3.3, <0.4.0")
	if err != nil {
		t.Fatalf("parse range: %v", err)
	}
	idxRaw := `
[package]
name = "http_ext"

[versions."0.3.2"]
url = "https://example.org/0.3.2.tar.gz"
hash = "sha256:0000000000000000000000000000000000000000000000000000000000000001"

[versions."0.3.3"]
url = "https://example.org/0.3.3.tar.gz"
hash = "sha256:0000000000000000000000000000000000000000000000000000000000000002"
yanked = true

[versions."0.3.4"]
url = "https://example.org/0.3.4.tar.gz"
hash = "sha256:0000000000000000000000000000000000000000000000000000000000000003"

[versions."0.3.5"]
url = "https://example.org/0.3.5.tar.gz"
hash = "sha256:0000000000000000000000000000000000000000000000000000000000000004"
`
	idx, err := manifest.ParseStaticIndex("test", idxRaw)
	if err != nil {
		t.Fatalf("ParseStaticIndex: %v", err)
	}
	// MVS picks smallest non-yanked version satisfying both ^0.3.1 and >=0.3.3 (<0.4.0) => 0.3.4 (skipping yanked 0.3.3, not jumping to 0.3.5).
	sel, ok := idx.SelectMinimalVersion([]manifest.VersionConstraint{c1, c2}, "")
	if !ok || sel.Version.String() != "0.3.4" {
		t.Fatalf("expected MVS selection 0.3.4, got ok=%v ver=%s", ok, sel.Version.String())
	}
	// If already locked to yanked 0.3.3, allowYanked preserves reproducibility.
	selYanked, ok := idx.SelectMinimalVersion([]manifest.VersionConstraint{c1, c2}, "0.3.3")
	if !ok || selYanked.Version.String() != "0.3.3" {
		t.Fatalf("expected locked yanked 0.3.3 to remain selectable, got ok=%v ver=%s", ok, selYanked.Version.String())
	}
}

func TestTargetSuffixMatching(t *testing.T) {
	linuxAmd := manifest.ParseTarget("x86_64-unknown-linux-gnu")
	darwinArm := manifest.ParseTarget("aarch64-apple-darwin")
	winAmd := manifest.ParseTarget("x86_64-pc-windows-msvc")

	cases := []struct {
		file   string
		target manifest.TargetInfo
		want   bool
	}{
		{"fs.ll", linuxAmd, true},
		{"fs_unix.ll", linuxAmd, true},
		{"fs_unix.ll", darwinArm, true},
		{"fs_unix.ll", winAmd, false},
		{"fs_windows.ll", winAmd, true},
		{"fs_windows.ll", linuxAmd, false},
		{"asm_arm64.ll", darwinArm, true},
		{"asm_arm64.ll", linuxAmd, false},
		{"sys_linux_amd64.ll", linuxAmd, true},
		{"sys_linux_amd64.ll", darwinArm, false},
		{"fs_unix_test.ll", darwinArm, true},
		{"fs_unix_test.ll", winAmd, false},
	}
	for _, tc := range cases {
		if got := manifest.MatchesTargetSuffix(tc.file, tc.target); got != tc.want {
			t.Errorf("MatchesTargetSuffix(%q, %+v) = %v, want %v", tc.file, tc.target, got, tc.want)
		}
	}
	if !manifest.IsTestFile("foo_test.ll") || manifest.IsTestFile("foo.ll") {
		t.Fatalf("IsTestFile mismatch")
	}

	// Extended Phase 4 TargetInfo fields (Endian, PtrSize, PtrBits, Triple)
	host := manifest.ParseTarget("")
	if host.Triple == "" || (host.PtrSize != 4 && host.PtrSize != 8) || host.PtrBits != host.PtrSize*8 || host.Endian != "little" {
		t.Fatalf("unexpected host TargetInfo: %+v", host)
	}
	if linuxAmd.Endian != "little" || linuxAmd.PtrSize != 8 || linuxAmd.PtrBits != 64 {
		t.Fatalf("unexpected linuxAmd TargetInfo: %+v", linuxAmd)
	}
	winX86 := manifest.ParseTarget("i686-pc-windows-gnu")
	if winX86.OS != "windows" || winX86.Arch != "x86" || winX86.IsUnix || winX86.PtrSize != 4 || winX86.PtrBits != 32 || winX86.Endian != "little" {
		t.Fatalf("unexpected winX86 TargetInfo: %+v", winX86)
	}
	wasm := manifest.ParseTarget("wasm32-unknown-unknown")
	if wasm.OS != "wasm" || wasm.Arch != "wasm32" || wasm.IsUnix || wasm.PtrSize != 4 || wasm.PtrBits != 32 {
		t.Fatalf("unexpected wasm TargetInfo: %+v", wasm)
	}
	s390 := manifest.ParseTarget("s390x-unknown-linux-gnu")
	if s390.OS != "linux" || s390.Endian != "big" || s390.PtrSize != 8 {
		t.Fatalf("unexpected s390x TargetInfo: %+v", s390)
	}
}

func TestArchiveExtractionTraversalRejected(t *testing.T) {
	badTar := makeTarGz(t, map[string]string{
		"../evil.txt": "pwned",
	})
	if err := manifest.ExtractArchiveSafe("evil.tar.gz", badTar, t.TempDir()); err == nil {
		t.Fatal("expected traversal tar.gz to be rejected")
	}

	goodZip := makeZip(t, map[string]string{
		"pkg-1.0.0/lib.ll": "bind answer = fn() int: 42\n",
	})
	dest := t.TempDir()
	if err := manifest.ExtractArchiveSafe("pkg.zip", goodZip, dest); err != nil {
		t.Fatalf("ExtractArchiveSafe zip failed: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dest, "lib.ll"))
	if err != nil || !strings.Contains(string(data), "42") {
		t.Fatalf("expected unwrapped lib.ll from zip, got err=%v data=%q", err, string(data))
	}
}

func TestDecentralizedIndexMVSFetchLockVendorAndOverride(t *testing.T) {
	// Build tarballs for jsonx@1.2.0, jsonx@1.3.0, and http_ext@0.3.4 (which depends on jsonx ^1.2.0).
	jsonx120 := makeTarGz(t, map[string]string{
		"jsonx-1.2.0/lowlight.toml": "[package]\nname = \"jsonx\"\nversion = \"1.2.0\"\n",
		"jsonx-1.2.0/jsonx.ll":      "bind ver = fn() string: \"1.2.0\"\n",
	})
	jsonx120Hash := manifest.ComputeSHA256(jsonx120)

	jsonx130 := makeTarGz(t, map[string]string{
		"jsonx-1.3.0/lowlight.toml": "[package]\nname = \"jsonx\"\nversion = \"1.3.0\"\n",
		"jsonx-1.3.0/jsonx.ll":      "bind ver = fn() string: \"1.3.0\"\n",
	})
	jsonx130Hash := manifest.ComputeSHA256(jsonx130)

	srvURL := "https://pkgs.test"
	httpExt034 := makeTarGz(t, map[string]string{
		"http_ext-0.3.4/router.ll": "bind route = fn() int: 7\n",
	})
	httpExt034Hash := manifest.ComputeSHA256(httpExt034)

	jsonxIdx := fmt.Sprintf(`
[package]
name = "jsonx"

[versions."1.2.0"]
url = "%s/tarballs/jsonx-1.2.0.tar.gz"
hash = "%s"

[versions."1.3.0"]
url = "%s/tarballs/jsonx-1.3.0.tar.gz"
hash = "%s"
`, srvURL, jsonx120Hash, srvURL, jsonx130Hash)

	httpExtIdx := fmt.Sprintf(`
[package]
name = "http_ext"

[versions."0.3.4"]
url = "%s/tarballs/http_ext-0.3.4.tar.gz"
hash = "%s"

[versions."0.3.4".dependencies]
jsonx = { index = "%s/pkgs/jsonx.toml", version = "^1.3.0" }
`, srvURL, httpExt034Hash, srvURL)

	routes := map[string][]byte{
		srvURL + "/tarballs/jsonx-1.2.0.tar.gz":    jsonx120,
		srvURL + "/tarballs/jsonx-1.3.0.tar.gz":    jsonx130,
		srvURL + "/tarballs/http_ext-0.3.4.tar.gz": httpExt034,
		srvURL + "/pkgs/jsonx.toml":                []byte(jsonxIdx),
		srvURL + "/pkgs/http_ext.toml":             []byte(httpExtIdx),
	}
	client := &http.Client{Transport: memTransport(routes)}

	projDir := t.TempDir()
	cacheDir := t.TempDir()
	fetcher := &manifest.Fetcher{Client: client, CacheRoot: cacheDir}
	manifestSrc := fmt.Sprintf(`
[package]
name = "myapp"
version = "0.1.0"

[dependencies]
jsonx = { index = "%s/pkgs/jsonx.toml", version = "^1.2.0" }
http_ext = { index = "%s/pkgs/http_ext.toml", version = "^0.3.0" }
`, srvURL, srvURL)
	if err := os.WriteFile(filepath.Join(projDir, manifest.ManifestFilename), []byte(manifestSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	ctx, err := manifest.DiscoverProject(projDir)
	if err != nil {
		t.Fatalf("DiscoverProject: %v", err)
	}

	// 1. Offline build before fetch must fail loudly without network access.
	if _, err := manifest.Resolve(ctx, manifest.ResolveOptions{AllowNetwork: false, CacheRoot: cacheDir}); err == nil {
		t.Fatal("expected uncached Resolve with AllowNetwork=false to fail")
	}

	// 2. Explicit SyncLockfile (`lowlight fetch`) resolves diamond via MVS: jsonx ^1.2.0 + ^1.3.0 -> 1.3.0!
	graph, err := manifest.SyncLockfile(ctx, manifest.ResolveOptions{CacheRoot: cacheDir, Fetcher: fetcher})
	if err != nil {
		t.Fatalf("SyncLockfile: %v", err)
	}
	if graph.Packages["jsonx"].Version != "1.3.0" {
		t.Fatalf("expected MVS diamond version 1.3.0 for jsonx, got %s", graph.Packages["jsonx"].Version)
	}
	if graph.Packages["http_ext"].Version != "0.3.4" {
		t.Fatalf("expected http_ext 0.3.4, got %s", graph.Packages["http_ext"].Version)
	}

	// 3. Subsequent Resolve with AllowNetwork=false + Locked=true succeeds purely from lockfile + local cache!
	offlineGraph, err := manifest.Resolve(ctx, manifest.ResolveOptions{AllowNetwork: false, Locked: true, CacheRoot: cacheDir})
	if err != nil {
		t.Fatalf("locked offline resolve failed: %v", err)
	}
	if offlineGraph.Packages["jsonx"].Dir == "" {
		t.Fatal("expected cached dir for jsonx")
	}

	// 4. VendorDependencies populates ./vendor/ and makes ./vendor/ authoritative even with empty cache!
	if _, err := manifest.VendorDependencies(ctx, manifest.ResolveOptions{CacheRoot: cacheDir, Fetcher: fetcher}); err != nil {
		t.Fatalf("VendorDependencies: %v", err)
	}
	emptyCache := t.TempDir()
	vendoredGraph, err := manifest.Resolve(ctx, manifest.ResolveOptions{AllowNetwork: false, Offline: true, CacheRoot: emptyCache})
	if err != nil {
		t.Fatalf("vendored offline resolve failed: %v", err)
	}
	if vendoredGraph.Packages["jsonx"].Source != "vendor" {
		t.Fatalf("expected source 'vendor', got %q", vendoredGraph.Packages["jsonx"].Source)
	}

	// 5. Root [overrides] supersedes even ./vendor/!
	forkDir := filepath.Join(t.TempDir(), "my_jsonx_fork")
	if err := os.MkdirAll(forkDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(forkDir, "jsonx.ll"), []byte("bind ver = fn() string: \"fork\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	overridden := manifest.UpsertTableEntry(manifestSrc, "overrides", "jsonx", fmt.Sprintf(`{ path = %q }`, forkDir))
	if err := os.WriteFile(filepath.Join(projDir, manifest.ManifestFilename), []byte(overridden), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx2, err := manifest.DiscoverProject(projDir)
	if err != nil {
		t.Fatal(err)
	}
	ovGraph, err := manifest.Resolve(ctx2, manifest.ResolveOptions{AllowNetwork: false, Offline: true, CacheRoot: emptyCache})
	if err != nil {
		t.Fatalf("override resolve failed: %v", err)
	}
	if ovGraph.Packages["jsonx"].Source != "override" || ovGraph.Packages["jsonx"].Dir != forkDir {
		t.Fatalf("expected jsonx override to %q, got %+v", forkDir, ovGraph.Packages["jsonx"])
	}
}

func TestWorkspaceDiscoveryAndFormatConfigFallback(t *testing.T) {
	wsDir := t.TempDir()
	sharedDir := filepath.Join(wsDir, "libs", "shared")
	appDir := filepath.Join(wsDir, "apps", "api")
	if err := os.MkdirAll(sharedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(appDir, 0o755); err != nil {
		t.Fatal(err)
	}

	wsToml := `
[workspace]
members = ["libs/*", "apps/api"]

[format]
indent_style = "spaces"
tab_width = 2
line_width = 80
`
	if err := os.WriteFile(filepath.Join(wsDir, manifest.ManifestFilename), []byte(wsToml), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sharedDir, manifest.ManifestFilename), []byte("[package]\nname = \"shared\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir, manifest.ManifestFilename), []byte("[package]\nname = \"api\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ctx, err := manifest.DiscoverProject(appDir)
	if err != nil {
		t.Fatalf("DiscoverProject workspace member: %v", err)
	}
	if ctx.ActiveManifest.Package.Name != "api" || ctx.WorkspaceManifest == nil || ctx.WorkspaceMembers["shared"] == nil {
		t.Fatalf("unexpected workspace context: %+v", ctx)
	}

	// [format] from workspace lowlight.toml applies to member directory.
	fmtOpts, found := format.LoadConfigFound(appDir)
	if !found || fmtOpts.IndentStyle != "spaces" || fmtOpts.TabWidth != 2 || fmtOpts.LineWidth != 80 {
		t.Fatalf("expected [format] from workspace lowlight.toml, got found=%v opts=%+v", found, fmtOpts)
	}

	// Local .lowlightfmt in subdirectory overrides workspace [format].
	if err := os.WriteFile(filepath.Join(appDir, ".lowlightfmt"), []byte("indent_style = tabs\ntab_width = 4\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fmtOpts2, found2 := format.LoadConfigFound(appDir)
	if !found2 || fmtOpts2.IndentStyle != "tabs" || fmtOpts2.TabWidth != 4 {
		t.Fatalf("expected local .lowlightfmt override, got found=%v opts=%+v", found2, fmtOpts2)
	}
}

func TestTargetSelectorSpecificityOrdering(t *testing.T) {
	// Alphabetically, "aarch64-unknown-linux-gnu" < "arm64" < "linux" < "unix".
	// Specificity order must win so full triple overrides OS, arch, and unix.
	tomlSrc := `[package]
name = "spec_pkg"
version = "0.1.0"

[target.unix.dependencies]
a = { path = "./unix_a" }
b = { path = "./unix_b" }

[target.arm64.dependencies]
b = { path = "./arm64_b" }

[target.linux.dependencies]
b = { path = "./linux_b" }
c = { path = "./linux_c" }

[target."aarch64-unknown-linux-gnu".dependencies]
c = { path = "./triple_c" }

[target.unix]
c_flags = ["-DUNIX"]

[target.linux]
c_flags = ["-DLINUX"]

[target."aarch64-unknown-linux-gnu"]
c_flags = ["-DTRIPLE"]
`
	tmp := t.TempDir()
	path := filepath.Join(tmp, manifest.ManifestFilename)
	if err := os.WriteFile(path, []byte(tomlSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := manifest.LoadManifest(path)
	if err != nil {
		t.Fatalf("LoadManifest: %v", err)
	}
	target := manifest.ParseTarget("aarch64-unknown-linux-gnu")
	deps, _ := m.EffectiveDeps(target, false)
	if deps["a"].Path != "./unix_a" || deps["b"].Path != "./linux_b" || deps["c"].Path != "./triple_c" {
		t.Fatalf("unexpected selector override order in EffectiveDeps: %#v", deps)
	}
	flags, _ := m.EffectiveTargetFlags(target)
	gotFlags := strings.Join(flags, ",")
	if gotFlags != "-DUNIX,-DLINUX,-DTRIPLE" {
		t.Fatalf("expected specificity order [-DUNIX,-DLINUX,-DTRIPLE], got %q", gotFlags)
	}
}

func TestPhase8TargetParsingSelectorsAndResolveBuildTarget(t *testing.T) {
	// H16(1): wasm32-web-wasi must be little-endian, mips-unknown-linux-gnu big-endian.
	wasm := manifest.ParseTarget("wasm32-web-wasi")
	if wasm.Endian != "little" || wasm.PtrSize != 4 {
		t.Fatalf("H16: wasm32-web-wasi = %+v, want little-endian PtrSize=4", wasm)
	}
	mips := manifest.ParseTarget("mips-unknown-linux-gnu")
	if mips.Endian != "big" || mips.PtrSize != 4 {
		t.Fatalf("H16: mips-unknown-linux-gnu = %+v, want big-endian PtrSize=4", mips)
	}
	arm32 := manifest.ParseTarget("arm-unknown-linux-gnueabihf")
	if arm32.PtrSize != 4 || arm32.Endian != "little" {
		t.Fatalf("H16: arm-unknown-linux-gnueabihf = %+v, want little-endian PtrSize=4", arm32)
	}
	rv32 := manifest.ParseTarget("riscv32-unknown-none")
	if rv32.PtrSize != 4 {
		t.Fatalf("H16: riscv32 PtrSize = %d, want 4", rv32.PtrSize)
	}

	// H16(3) & L8: MatchesSelector aliases, underscore pairs, unix-amd64, and unknown rejection.
	linAmd64 := manifest.ParseTarget("x86_64-unknown-linux-gnu")
	macArm64 := manifest.ParseTarget("aarch64-apple-darwin")
	unk := manifest.ParseTarget("mystery-custom-os")

	for _, sel := range []string{"x86_64", "amd64", "linux_amd64", "linux-x86_64", "unix-amd64", "unix_x86_64"} {
		if !linAmd64.MatchesSelector(sel) {
			t.Fatalf("H16: expected %s to match %q", linAmd64.Triple, sel)
		}
	}
	for _, sel := range []string{"aarch64", "arm64", "macos", "macos-aarch64", "darwin_arm64", "unix-arm64"} {
		if !macArm64.MatchesSelector(sel) {
			t.Fatalf("H16: expected %s to match %q", macArm64.Triple, sel)
		}
	}
	if unk.MatchesSelector("unknown") || unk.MatchesSelector("unknown-unknown") {
		t.Fatalf("H16: unknown target must not match unknown selector")
	}

	// H14: manifest.Resolve honors [build].target when opts.Target is unset.
	tmp := t.TempDir()
	winDep := filepath.Join(tmp, "win_dep")
	if err := os.MkdirAll(winDep, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(winDep, manifest.ManifestFilename), []byte("[package]\nname = \"win_dep\"\nversion = \"0.1.0\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(winDep, "win_dep.ll"), []byte("const X = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	appToml := `[package]
name = "app"
version = "0.1.0"

[build]
target = "x86_64-pc-windows-msvc"

[target.windows.dependencies]
win_dep = { path = "./win_dep" }
`
	if err := os.WriteFile(filepath.Join(tmp, manifest.ManifestFilename), []byte(appToml), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "main.ll"), []byte("bind main = fn(): {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, err := manifest.DiscoverProject(tmp)
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	res, err := manifest.Resolve(ctx, manifest.ResolveOptions{Offline: true})
	if err != nil {
		t.Fatalf("H14 Resolve: %v", err)
	}
	if _, ok := res.Packages["win_dep"]; !ok {
		t.Fatalf("H14: expected [build].target windows dependency win_dep to be resolved, got: %#v", res.Packages)
	}
}

func TestCaretZeroConstraint(t *testing.T) {
	cases := []struct {
		constraint string
		accept     []string
		reject     []string
	}{
		{
			constraint: "^0",
			accept:     []string{"0.0.0", "0.0.1", "0.5.0", "0.9.9"},
			reject:     []string{"1.0.0", "1.0.1"},
		},
		{
			constraint: "^0.0",
			accept:     []string{"0.0.0", "0.0.1", "0.0.9"},
			reject:     []string{"0.1.0", "1.0.0"},
		},
		{
			constraint: "^0.0.0",
			accept:     []string{"0.0.0"},
			reject:     []string{"0.0.1", "0.1.0", "1.0.0"},
		},
	}
	for _, tc := range cases {
		vc, err := manifest.ParseVersionConstraint(tc.constraint)
		if err != nil {
			t.Fatalf("ParseVersionConstraint(%q): %v", tc.constraint, err)
		}
		for _, vStr := range tc.accept {
			v, err := manifest.ParseSemVer(vStr)
			if err != nil {
				t.Fatalf("ParseSemVer(%q): %v", vStr, err)
			}
			if !vc.Matches(v) {
				t.Errorf("%q should match %s", tc.constraint, vStr)
			}
		}
		for _, vStr := range tc.reject {
			v, err := manifest.ParseSemVer(vStr)
			if err != nil {
				t.Fatalf("ParseSemVer(%q): %v", vStr, err)
			}
			if vc.Matches(v) {
				t.Errorf("%q should reject %s", tc.constraint, vStr)
			}
		}
	}
}

func TestLockfileTransitiveFallback(t *testing.T) {
	ws := t.TempDir()
	appDir := filepath.Join(ws, "app")
	libDir := filepath.Join(ws, "lib")
	oldDepDir := filepath.Join(ws, "olddep")
	for _, d := range []string{appDir, libDir, oldDepDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// App depends on local path ../lib.
	appToml := "[package]\nname = \"app\"\nversion = \"0.1.0\"\n\n[dependencies]\nlib = { path = \"../lib\" }\n"
	if err := os.WriteFile(filepath.Join(appDir, "lowlight.toml"), []byte(appToml), 0o644); err != nil {
		t.Fatal(err)
	}
	// lib previously depended on olddep, but now removed all dependencies!
	libToml := "[package]\nname = \"lib\"\nversion = \"0.1.0\"\n"
	if err := os.WriteFile(filepath.Join(libDir, "lowlight.toml"), []byte(libToml), 0o644); err != nil {
		t.Fatal(err)
	}
	oldDepToml := "[package]\nname = \"olddep\"\nversion = \"0.1.0\"\n"
	if err := os.WriteFile(filepath.Join(oldDepDir, "lowlight.toml"), []byte(oldDepToml), 0o644); err != nil {
		t.Fatal(err)
	}

	// Stale lockfile still lists lib -> olddep.
	staleLock := `version = 1

[[package]]
name = "lib"
version = "0.1.0"
path = "../lib"
dependencies = ["olddep"]

[[package]]
name = "olddep"
version = "0.1.0"
path = "../olddep"
`
	if err := os.WriteFile(filepath.Join(appDir, "lowlight.lock"), []byte(staleLock), 0o644); err != nil {
		t.Fatal(err)
	}

	ctx, err := manifest.DiscoverProject(appDir)
	if err != nil {
		t.Fatal(err)
	}
	graph, err := manifest.Resolve(ctx, manifest.ResolveOptions{Offline: true})
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	if _, hasOld := graph.Lockfile.FindByName("olddep"); hasOld {
		t.Fatalf("expected removed transitive dep `olddep` not to be resurrected from stale lockfile when lib manifest exists cleanly")
	}
}

func TestUnifiedTargetConventions(t *testing.T) {
	osCases := map[string]string{
		"darwin":               "darwin",
		"macOS":                "darwin",
		"macosx15.0.0":         "darwin",
		"linux":                "linux",
		"linux-gnu":            "linux",
		"windows":              "windows",
		"mingw32":              "windows",
		"wasi":                 "wasm",
		"wasm":                 "wasm",
		"freebsd14":            "freebsd",
		"mystery-custom-os":    "",
	}
	for in, want := range osCases {
		if got := manifest.NormalizeOS(in); got != want {
			t.Errorf("NormalizeOS(%q) = %q, want %q", in, got, want)
		}
	}

	archCases := map[string]string{
		"amd64":   "amd64",
		"x86_64":  "amd64",
		"x64":     "amd64",
		"arm64":   "arm64",
		"aarch64": "arm64",
		"riscv64": "riscv64",
		"x86":     "x86",
		"386":     "x86",
		"i386":    "x86",
		"i486":    "x86",
		"i586":    "x86",
		"i686":    "x86",
		"wasm32":  "wasm32",
		"wasm64":  "wasm64",
		"mips64":  "",
	}
	for in, want := range archCases {
		if got := manifest.NormalizeArch(in); got != want {
			t.Errorf("NormalizeArch(%q) = %q, want %q", in, got, want)
		}
	}

	cases := []struct {
		spec      string
		osArch    string
		cPrefix   string
		canon     string
		llvmTri   string
		hasLayout string
	}{
		{"darwin-arm64", "darwin/arm64", "_", "aarch64-apple-darwin", "aarch64-apple-darwin", "e-m:o-i64:64"},
		{"macos-aarch64", "darwin/arm64", "_", "aarch64-apple-darwin", "aarch64-apple-darwin", "e-m:o-i64:64"},
		{"arm64-apple-darwin", "darwin/arm64", "_", "aarch64-apple-darwin", "arm64-apple-darwin", "e-m:o-i64:64"},
		{"linux-amd64", "linux/amd64", "", "x86_64-unknown-linux-gnu", "x86_64-unknown-linux-gnu", "e-m:e-p270:32:32"},
		{"windows-arm64", "windows/arm64", "", "aarch64-pc-windows-msvc", "aarch64-pc-windows-msvc", "e-m:w-p:64:64"},
		{"riscv64-unknown-linux-gnu", "linux/riscv64", "", "riscv64-unknown-linux-gnu", "riscv64-unknown-linux-gnu", "e-m:e-p:64:64-i64:64"},
		{"i686-pc-windows-msvc", "windows/x86", "", "i686-pc-windows-msvc", "i686-pc-windows-msvc", "e-m:x-p:32:32"},
		{"wasm32-unknown-unknown", "wasm/wasm32", "", "wasm32-unknown-wasi", "wasm32-unknown-unknown", "e-m:e-p:32:32-p10:8:8"},
	}
	for _, tc := range cases {
		ti := manifest.ParseTarget(tc.spec)
		if got := ti.OSArch(); got != tc.osArch {
			t.Errorf("ParseTarget(%q).OSArch() = %q, want %q", tc.spec, got, tc.osArch)
		}
		if got := ti.CSymbolPrefix(); got != tc.cPrefix {
			t.Errorf("ParseTarget(%q).CSymbolPrefix() = %q, want %q", tc.spec, got, tc.cPrefix)
		}
		if got := ti.CanonicalTriple(); got != tc.canon {
			t.Errorf("ParseTarget(%q).CanonicalTriple() = %q, want %q", tc.spec, got, tc.canon)
		}
		if got := ti.LLVMTriple(); got != tc.llvmTri {
			t.Errorf("ParseTarget(%q).LLVMTriple() = %q, want %q", tc.spec, got, tc.llvmTri)
		}
		if got := ti.LLVMDataLayout(); !strings.Contains(got, tc.hasLayout) {
			t.Errorf("ParseTarget(%q).LLVMDataLayout() = %q, want substring %q", tc.spec, got, tc.hasLayout)
		}
	}
}
