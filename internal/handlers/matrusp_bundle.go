package handlers

import (
	"bytes"
	"crypto/md5"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"github.com/sirupsen/logrus"
)

// MatrUSP bundles
//
// MatrUSP is written as many small source files. Serving each one separately
// made a page load cost about 40 requests, more than the general rate limit
// allows in a burst, so the server joins them and the page loads one script,
// one stylesheet and one script per worker. A source file must be listed here
// to reach the browser: index.html and the workers only load bundles.
//
// A bundle is the concatenation, in order, of the files listed below. It is
// served next to its sources (so relative URLs inside CSS keep working) and is
// rebuilt whenever one of the sources changes on disk.

// matruspDir is the directory the MatrUSP client is served from.
const matruspDir = "matrusp"

type matruspBundle struct {
	contentType string
	// separator is written after each file. Scripts need a semicolon: a file
	// may end without one, and the next would continue its last statement.
	separator string
	files     []string // paths relative to the MatrUSP directory
}

const (
	matruspScriptType      = "text/javascript; charset=utf-8"
	matruspScriptSeparator = "\n;\n"
	matruspStyleType       = "text/css; charset=utf-8"
	matruspStyleSeparator  = "\n"
)

// matruspBundles maps the path of each bundle, relative to /matrusp/, to its
// sources. The order of the files is the order they are executed in.
var matruspBundles = map[string]matruspBundle{
	// The page. index.html loads only this script.
	"js/app.bundle.js": {
		contentType: matruspScriptType,
		separator:   matruspScriptSeparator,
		files: []string{
			// Libraries
			"js/libs/dexie.min.js",
			"js/libs/jspdf.min.js",
			"js/libs/jspdf.plugin.autotable.min.js",
			"js/libs/slip.js",
			"js/libs/date-pt-BR.js",
			"js/libs/tinycolor-min.js",
			"js/libs/html2canvas.min.js",
			// Application
			"js/dbhelpers.js",
			"js/custom_lib.js",
			"js/ui.js",
			"js/search_box.js",
			"js/googlecalendar.js",
			"js/share.js",
			"js/courses.js",
			"js/schedule.js",
			"js/classroom.js",
			"js/lecture.js",
			"js/combination.js",
			"js/plan.js",
			"js/state.js",
			"js/save.js",
			"js/pdf.js",
			"js/icalendar.js",
			"js/file.js",
			"js/contact.js",
			"js/main.js", // starts the application: must come last
		},
	},
	// Worker that keeps the local search index up to date
	"js/dbupdate.bundle.js": {
		contentType: matruspScriptType,
		separator:   matruspScriptSeparator,
		files:       []string{"js/libs/dexie.min.js", "js/dbhelpers.js", "js/dbupdate.js"},
	},
	// Worker that runs the searches
	"js/dbsearch.bundle.js": {
		contentType: matruspScriptType,
		separator:   matruspScriptSeparator,
		files:       []string{"js/libs/dexie.min.js", "js/dbhelpers.js", "js/dbsearch.js"},
	},
	"styles/css/app.bundle.css": {
		contentType: matruspStyleType,
		separator:   matruspStyleSeparator,
		files: []string{
			"styles/css/roboto.css",
			"styles/css/icons.css",
			"styles/css/application.css",
		},
	},
}

// matruspBundleCache holds the bundles already built.
type matruspBundleCache struct {
	mu      sync.Mutex
	entries map[string]*matruspBundleEntry
}

type matruspBundleEntry struct {
	signature string // identifies the state of the sources the bundle was built from
	etag      string
	body      []byte
	gzip      []byte
}

// handleMatruspBundle returns the handler that serves the bundle at name.
func (s *Server) handleMatruspBundle(name string) http.HandlerFunc {
	bundle := matruspBundles[name]

	return func(w http.ResponseWriter, r *http.Request) {
		entry, err := s.matruspBundles.get(s.matruspDirectory(), name, bundle)
		if err != nil {
			logrus.WithError(err).WithField("bundle", name).Error("Failed to build MatrUSP bundle")
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}

		if matruspNotModified(w, r, entry.etag) {
			return
		}
		writeMatruspResponse(w, r, bundle.contentType, entry.etag, entry.body, entry.gzip)
	}
}

// matruspDirectory returns the directory the MatrUSP client is read from.
func (s *Server) matruspDirectory() string {
	if s.matruspDir != "" {
		return s.matruspDir
	}
	return matruspDir
}

// get returns the bundle, building it if it was never built or if any of its
// sources changed since.
func (c *matruspBundleCache) get(dir, name string, bundle matruspBundle) (*matruspBundleEntry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	signature, err := matruspBundleSignature(dir, bundle)
	if err != nil {
		return nil, err
	}
	if entry := c.entries[name]; entry != nil && entry.signature == signature {
		return entry, nil
	}

	var body bytes.Buffer
	for _, file := range bundle.files {
		content, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(file)))
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(&body, "/* %s */\n", file)
		body.Write(content)
		body.WriteString(bundle.separator)
	}

	entry := &matruspBundleEntry{
		signature: signature,
		etag:      fmt.Sprintf(`"%x"`, md5.Sum(body.Bytes())),
		body:      body.Bytes(),
		gzip:      gzipBytes(body.Bytes()),
	}
	if c.entries == nil {
		c.entries = make(map[string]*matruspBundleEntry)
	}
	c.entries[name] = entry
	return entry, nil
}

// matruspBundleSignature describes the current state of a bundle's sources:
// it changes when any of them is modified.
func matruspBundleSignature(dir string, bundle matruspBundle) (string, error) {
	var signature bytes.Buffer
	for _, file := range bundle.files {
		info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(file)))
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&signature, "%s:%d:%d;", file, info.Size(), info.ModTime().UnixNano())
	}
	return signature.String(), nil
}
