package manifest

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func withFetchLimits(t *testing.T, download, extracted int64, entries int) {
	t.Helper()
	oldD, oldE, oldN := maxDownloadBytes, maxExtractedBytes, maxArchiveEntries
	maxDownloadBytes, maxExtractedBytes, maxArchiveEntries = download, extracted, entries
	t.Cleanup(func() { maxDownloadBytes, maxExtractedBytes, maxArchiveEntries = oldD, oldE, oldN })
}

func limitTarGz(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func limitZip(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestFetchAndExtractSizeBounds(t *testing.T) {
	withFetchLimits(t, 1024, 4096, 8)

	t.Run("download", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/small":
				w.Write(bytes.Repeat([]byte("a"), 1024))
			case "/big":
				w.Write(bytes.Repeat([]byte("a"), 1025))
			case "/chunked":
				// No Content-Length: the limit must hold while streaming.
				f := w.(http.Flusher)
				for i := 0; i < 8; i++ {
					w.Write(bytes.Repeat([]byte("b"), 512))
					f.Flush()
				}
			}
		}))
		defer srv.Close()
		f := &Fetcher{Client: srv.Client()}
		if data, err := f.FetchBytes(srv.URL + "/small"); err != nil || len(data) != 1024 {
			t.Fatalf("download at the limit: len=%d err=%v", len(data), err)
		}
		for _, path := range []string{"/big", "/chunked"} {
			if _, err := f.FetchBytes(srv.URL + path); err == nil || !strings.Contains(err.Error(), "download limit") {
				t.Fatalf("%s: expected download limit error, got %v", path, err)
			}
		}
	})

	// A highly compressible file stands in for a decompression bomb: tiny archive, large output.
	bomb := map[string][]byte{"pkg/bomb.txt": bytes.Repeat([]byte{0}, 64<<10)}
	ok := map[string][]byte{"pkg/a.ll": bytes.Repeat([]byte("x"), 2000), "pkg/b.ll": bytes.Repeat([]byte("y"), 2000)}
	tooMany := map[string][]byte{}
	for i := 0; i < 9; i++ {
		tooMany[fmt.Sprintf("pkg/f%d.ll", i)] = []byte("z")
	}

	for _, format := range []struct {
		name string
		make func(*testing.T, map[string][]byte) []byte
	}{{"pkg.tar.gz", limitTarGz}, {"pkg.zip", limitZip}} {
		t.Run(format.name, func(t *testing.T) {
			archive := format.make(t, bomb)
			if len(archive) > 1024 {
				t.Fatalf("bomb archive should be small, got %d bytes", len(archive))
			}
			if err := ExtractArchiveSafe(format.name, archive, t.TempDir()); err == nil || !strings.Contains(err.Error(), "extraction limit") {
				t.Fatalf("expected extraction limit error, got %v", err)
			}
			if err := ExtractArchiveSafe(format.name, format.make(t, ok), t.TempDir()); err != nil {
				t.Fatalf("archive under the limit: %v", err)
			}
			if err := ExtractArchiveSafe(format.name, format.make(t, tooMany), t.TempDir()); err == nil || !strings.Contains(err.Error(), "entries") {
				t.Fatalf("expected entry limit error, got %v", err)
			}
		})
	}
}
