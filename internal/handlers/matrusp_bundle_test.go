package handlers

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// matruspSourceDir is the MatrUSP client, relative to this package.
const matruspSourceDir = "../../matrusp"

func TestMatruspBundlesAreBuiltFromTheirSources(t *testing.T) {
	s := &Server{matruspDir: matruspSourceDir}

	for name, bundle := range matruspBundles {
		rec := matruspGet(s.handleMatruspBundle(name), "/matrusp/"+name, nil)
		if rec.Code != http.StatusOK {
			t.Errorf("%s: status = %d, want 200", name, rec.Code)
			continue
		}
		if got := rec.Header().Get("Content-Type"); got != bundle.contentType {
			t.Errorf("%s: Content-Type = %q, want %q", name, got, bundle.contentType)
		}

		body := rec.Body.Bytes()
		position := 0
		for _, file := range bundle.files {
			content, err := os.ReadFile(filepath.Join(matruspSourceDir, file))
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			index := bytes.Index(body[position:], content)
			if index < 0 {
				t.Errorf("%s: %s is missing or out of order", name, file)
				break
			}
			position += index + len(content)
		}
	}
}

func TestMatruspBundleCachingAndRebuild(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string, modified time.Time) {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, modified, modified); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Now().Add(-time.Hour)
	write("a.js", "var a = 1", start) // no semicolon, no line break
	write("b.js", "(function() { window.b = a })()", start)

	const name = "test.bundle.js"
	matruspBundles[name] = matruspBundle{
		contentType: matruspScriptType,
		separator:   matruspScriptSeparator,
		files:       []string{"a.js", "b.js"},
	}
	defer delete(matruspBundles, name)

	s := &Server{matruspDir: dir}
	handler := s.handleMatruspBundle(name)

	first := matruspGet(handler, "/matrusp/"+name, nil)
	if first.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", first.Code)
	}
	// Without a separator the two files would read "var a = 1(function..."
	if body := first.Body.String(); !strings.Contains(body, "var a = 1\n;\n") {
		t.Errorf("files are not separated by a semicolon: %q", body)
	}
	if got := first.Header().Get("Cache-Control"); got != "no-cache" {
		t.Errorf("Cache-Control = %q, want no-cache", got)
	}

	etag := first.Header().Get("ETag")
	if etag == "" {
		t.Fatal("missing ETag header")
	}
	if rec := matruspGet(handler, "/matrusp/"+name, map[string]string{"If-None-Match": etag}); rec.Code != http.StatusNotModified {
		t.Errorf("status with matching ETag = %d, want 304", rec.Code)
	}

	// A changed source produces a new bundle and a new ETag
	write("b.js", "window.b = a + 1", start.Add(time.Minute))
	updated := matruspGet(handler, "/matrusp/"+name,
		map[string]string{"If-None-Match": etag, "Accept-Encoding": "gzip"})
	if updated.Code != http.StatusOK {
		t.Fatalf("status after a source changed = %d, want 200", updated.Code)
	}
	if updated.Header().Get("ETag") == etag {
		t.Error("ETag did not change after a source changed")
	}
	if got := updated.Header().Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", got)
	}
	reader, err := gzip.NewReader(updated.Body)
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	body, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read gzip body: %v", err)
	}
	if !strings.Contains(string(body), "window.b = a + 1") {
		t.Errorf("bundle was not rebuilt: %q", body)
	}

	// A missing source is an error, not an incomplete bundle
	if err := os.Remove(filepath.Join(dir, "a.js")); err != nil {
		t.Fatal(err)
	}
	if rec := matruspGet(handler, "/matrusp/"+name, nil); rec.Code != http.StatusInternalServerError {
		t.Errorf("status with a missing source = %d, want 500", rec.Code)
	}
}

// The page must load its scripts and stylesheets as bundles only: each
// separate file is one more request against the rate limit on every visit.
func TestMatruspPageLoadsOnlyBundles(t *testing.T) {
	page, err := os.ReadFile(filepath.Join(matruspSourceDir, "index.html"))
	if err != nil {
		t.Fatal(err)
	}

	references := regexp.MustCompile(`<script[^>]*\ssrc="([^"]+)"|<link[^>]*rel="stylesheet"[^>]*href="([^"]+)"`).
		FindAllSubmatch(page, -1)
	if len(references) == 0 {
		t.Fatal("found no scripts or stylesheets in index.html")
	}
	for _, reference := range references {
		path := string(reference[1]) + string(reference[2])
		if _, ok := matruspBundles[path]; !ok {
			t.Errorf("index.html loads %s, which is not a bundle", path)
		}
	}

	// Every script of the application must be part of a bundle, and none may
	// load other files by itself.
	bundled := map[string]bool{}
	for _, bundle := range matruspBundles {
		for _, file := range bundle.files {
			bundled[file] = true
		}
	}
	scripts, err := filepath.Glob(filepath.Join(matruspSourceDir, "js", "*.js"))
	if err != nil || len(scripts) == 0 {
		t.Fatalf("list scripts: %v (%d found)", err, len(scripts))
	}
	workers := regexp.MustCompile(`new Worker\("([^"]+)"\)`)
	for _, script := range scripts {
		name := "js/" + filepath.Base(script)
		if !bundled[name] {
			t.Errorf("%s is not part of any bundle", name)
		}

		content, err := os.ReadFile(script)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(content, []byte("importScripts(")) {
			t.Errorf("%s uses importScripts: add the file to the worker's bundle instead", name)
		}
		for _, worker := range workers.FindAllSubmatch(content, -1) {
			if _, ok := matruspBundles[string(worker[1])]; !ok {
				t.Errorf("%s starts the worker %s, which is not a bundle", name, worker[1])
			}
		}
	}
}
