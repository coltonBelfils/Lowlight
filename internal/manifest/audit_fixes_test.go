package manifest_test

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lowlight/internal/manifest"
)

// LOW-404: a crafted lockfile must not smuggle path components into vendoring.
func TestLockfileRejectsInvalidPackageNames(t *testing.T) {
	for _, tc := range []struct{ name, src string }{
		{"traversal name", "lock_version = 1\n\n[[package]]\nname = \"../../target\"\nversion = \"1.0.0\"\n"},
		{"reserved std", "lock_version = 1\n\n[[package]]\nname = \"std\"\nversion = \"1.0.0\"\n"},
		{"slash in dependency", "lock_version = 1\n\n[[package]]\nname = \"ok\"\nversion = \"1.0.0\"\ndependencies = [\"a/b\"]\n"},
	} {
		if _, err := manifest.ParseLockfile("lowlight.lock", tc.src); err == nil {
			t.Errorf("%s: expected ParseLockfile to fail", tc.name)
		}
	}
	if _, err := manifest.ParseLockfile("lowlight.lock", "lock_version = 1\n\n[[package]]\nname = \"good-pkg_1\"\nversion = \"1.0.0\"\ndependencies = [\"dep\"]\n"); err != nil {
		t.Fatalf("valid lockfile rejected: %v", err)
	}
}

// redirectTransport answers every URL in routes with 200, and every URL in redirects with a
// 302 to the mapped location.
type redirectTransport struct {
	routes    map[string]string
	redirects map[string]string
}

func (rt redirectTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	u := req.URL.String()
	if loc, ok := rt.redirects[u]; ok {
		h := make(http.Header)
		h.Set("Location", loc)
		return &http.Response{StatusCode: 302, Header: h, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
	}
	if body, ok := rt.routes[u]; ok {
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	}
	return &http.Response{StatusCode: 404, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
}

// LOW-405: every redirect hop goes through ValidateRemoteURL.
func TestFetchBytesValidatesRedirects(t *testing.T) {
	rt := redirectTransport{
		routes: map[string]string{
			"https://mirror.test/pkg.toml": "ok",
			"http://evil.test/pkg.toml":    "plaintext",
		},
		redirects: map[string]string{
			"https://pkgs.test/good.toml": "https://mirror.test/pkg.toml",
			"https://pkgs.test/bad.toml":  "http://evil.test/pkg.toml",
			"https://pkgs.test/ftp.toml":  "ftp://evil.test/pkg.toml",
		},
	}
	f := &manifest.Fetcher{Client: &http.Client{Transport: rt}}
	if data, err := f.FetchBytes("https://pkgs.test/good.toml"); err != nil || string(data) != "ok" {
		t.Fatalf("https -> https redirect: data=%q err=%v", data, err)
	}
	for _, u := range []string{"https://pkgs.test/bad.toml", "https://pkgs.test/ftp.toml"} {
		if _, err := f.FetchBytes(u); err == nil || !strings.Contains(err.Error(), "redirect") {
			t.Errorf("%s: expected a refused redirect, got %v", u, err)
		}
	}
}

// LOW-408: a prerelease comparator only admits prereleases of the same major.minor.patch.
func TestSemVerPrereleaseComparatorScope(t *testing.T) {
	c, err := manifest.ParseVersionConstraint("^1.2.3-alpha.1")
	if err != nil {
		t.Fatal(err)
	}
	for v, want := range map[string]bool{
		"1.2.3-alpha.2": true,
		"1.2.3":         true,
		"1.4.0":         true,
		"1.3.0-alpha.1": false,
		"2.0.0-alpha.1": false,
		"1.2.3-alpha.0": false,
	} {
		sv, err := manifest.ParseSemVer(v)
		if err != nil {
			t.Fatal(err)
		}
		if got := c.Matches(sv); got != want {
			t.Errorf("^1.2.3-alpha.1 matches %s = %v, want %v", v, got, want)
		}
	}
}

// LOW-407: when MVS bumps a package, the requirements its old version added go away, and so
// do dependencies nothing reaches anymore.
func TestMVSBumpDropsStaleRequirements(t *testing.T) {
	srv := "https://pkgs.test"
	type ver struct {
		pkg, version, deps string
	}
	tarballs := map[string][]byte{}
	hashes := map[string]string{}
	add := func(v ver) {
		files := map[string]string{
			v.pkg + "-" + v.version + "/lowlight.toml":    fmt.Sprintf("[package]\nname = %q\nversion = %q\n\n[dependencies]\n%s", v.pkg, v.version, v.deps),
			v.pkg + "-" + v.version + "/" + v.pkg + ".ll": "bind x = fn() int: 1\n",
		}
		data := makeTarGz(t, files)
		key := v.pkg + "-" + v.version
		tarballs[srv+"/tarballs/"+key+".tar.gz"] = data
		hashes[key] = manifest.ComputeSHA256(data)
	}
	dep := func(pkg, constraint string) string {
		return fmt.Sprintf("%s = { index = \"%s/pkgs/%s.toml\", version = %q }\n", pkg, srv, pkg, constraint)
	}
	// a 1.0.0 needs old and c ^1; a 1.1.0 needs c ^2 only. b needs a ^1.1.0, forcing the bump.
	add(ver{"a", "1.0.0", dep("old", "^1.0.0") + dep("c", "^1.0.0")})
	add(ver{"a", "1.1.0", dep("c", "^2.0.0")})
	add(ver{"b", "1.0.0", dep("a", "^1.1.0")})
	add(ver{"c", "1.0.0", ""})
	add(ver{"c", "2.0.0", ""})
	add(ver{"old", "1.0.0", ""})
	index := func(pkg string, versions ...string) string {
		var sb strings.Builder
		fmt.Fprintf(&sb, "[package]\nname = %q\n", pkg)
		for _, v := range versions {
			fmt.Fprintf(&sb, "\n[versions.%q]\nurl = \"%s/tarballs/%s-%s.tar.gz\"\nhash = %q\n", v, srv, pkg, v, hashes[pkg+"-"+v])
		}
		return sb.String()
	}
	routes := map[string][]byte{}
	for k, v := range tarballs {
		routes[k] = v
	}
	routes[srv+"/pkgs/a.toml"] = []byte(index("a", "1.0.0", "1.1.0"))
	routes[srv+"/pkgs/b.toml"] = []byte(index("b", "1.0.0"))
	routes[srv+"/pkgs/c.toml"] = []byte(index("c", "1.0.0", "2.0.0"))
	routes[srv+"/pkgs/old.toml"] = []byte(index("old", "1.0.0"))

	projDir := t.TempDir()
	cacheDir := t.TempDir()
	src := "[package]\nname = \"app\"\nversion = \"0.1.0\"\n\n[dependencies]\n" + dep("a", "^1.0.0") + dep("b", "^1.0.0")
	if err := os.WriteFile(filepath.Join(projDir, manifest.ManifestFilename), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, err := manifest.DiscoverProject(projDir)
	if err != nil {
		t.Fatal(err)
	}
	fetcher := &manifest.Fetcher{Client: &http.Client{Transport: memTransport(routes)}, CacheRoot: cacheDir}
	graph, err := manifest.SyncLockfile(ctx, manifest.ResolveOptions{CacheRoot: cacheDir, Fetcher: fetcher})
	if err != nil {
		t.Fatalf("SyncLockfile: %v", err)
	}
	if got := graph.Packages["a"].Version; got != "1.1.0" {
		t.Fatalf("a resolved to %s, want 1.1.0", got)
	}
	if got := graph.Packages["c"].Version; got != "2.0.0" {
		t.Fatalf("c resolved to %s, want 2.0.0", got)
	}
	if _, ok := graph.Packages["old"]; ok {
		t.Fatalf("old is only required by a 1.0.0 and should be pruned; graph: %v", graph.Packages)
	}
	if strings.Contains(graph.Lockfile.Format(), "\"old\"") {
		t.Fatalf("lockfile still lists old:\n%s", graph.Lockfile.Format())
	}
}
