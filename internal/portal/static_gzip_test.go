package portal

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStaticAssetsUsePrecompressedVariantOnlyWhenAccepted(t *testing.T) {
	f := newFixture(t)
	dir := t.TempDir()
	_ = os.Mkdir(filepath.Join(dir, "assets"), 0700)
	original := []byte("export const message = 'synthetic demo';")
	_ = os.WriteFile(filepath.Join(dir, "assets", "app.js"), original, 0600)
	var encoded bytes.Buffer
	writer := gzip.NewWriter(&encoded)
	_, _ = writer.Write(original)
	_ = writer.Close()
	_ = os.WriteFile(filepath.Join(dir, "assets", "app.js.gz"), encoded.Bytes(), 0600)
	f.s.opts.WebDir = dir
	for _, accept := range []string{"gzip", "gzip;q=1, br;q=0.5"} {
		r := httptest.NewRequest("GET", "/assets/app.js", nil)
		r.Header.Set("Accept-Encoding", accept)
		w := httptest.NewRecorder()
		f.s.Handler().ServeHTTP(w, r)
		if w.Code != 200 || w.Header().Get("Content-Encoding") != "gzip" || !strings.Contains(w.Header().Get("Content-Type"), "javascript") {
			t.Fatal("compressed JS not served correctly")
		}
		reader, err := gzip.NewReader(w.Body)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := io.ReadAll(reader)
		reader.Close()
		if !bytes.Equal(got, original) {
			t.Fatal("asset corrupted")
		}
	}
	for _, accept := range []string{"", "br", "gzip;q=0", "gzip;q=invalid"} {
		r := httptest.NewRequest("GET", "/assets/app.js", nil)
		r.Header.Set("Accept-Encoding", accept)
		w := httptest.NewRecorder()
		f.s.Handler().ServeHTTP(w, r)
		if w.Header().Get("Content-Encoding") != "" || !bytes.Equal(w.Body.Bytes(), original) {
			t.Fatal("ignored client encoding preference")
		}
	}
	_ = os.Remove(filepath.Join(dir, "assets", "app.js.gz"))
	r := httptest.NewRequest("GET", "/assets/app.js", nil)
	r.Header.Set("Accept-Encoding", "gzip")
	w := httptest.NewRecorder()
	f.s.Handler().ServeHTTP(w, r)
	if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), original) {
		t.Fatal("missing precompressed asset broke fallback")
	}
}
