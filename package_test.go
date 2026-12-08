package matterwiki_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	matterwiki "github.com/CharitonMedia/togavsu-matter-wiki"
)

func TestPackageFiles(t *testing.T) {
	files, err := matterwiki.Files()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"togavsu-module.yaml", "pending.yaml", "migrations/0001_wiki.sql"} {
		if _, ok := files[want]; !ok {
			t.Errorf("missing %s", want)
		}
	}
}

func TestManifestShape(t *testing.T) {
	files, err := matterwiki.Files()
	if err != nil {
		t.Fatal(err)
	}
	m := string(files["togavsu-module.yaml"])
	for _, want := range []string{
		"id: matter-wiki\n", `version: "1.0.0"`, "author: Chariton Media", "license: Same as Togavsu",
		"price: Free", "scope: ai:use", "scope: doc_tender:read", "wiki_structure", "wiki_assertions",
		"wiki_reported_speech", "wiki_relevance", "file.created", "file.version_created", "file.trashed",
		"doc_tender.category_updated", "doc_tender.published", "views:discovery.exhibits:read", "views:discovery.privilege_log:read",
		"key: relevance_min_score", "key: export_filename_suffix", "scope: events:read",
	} {
		if !strings.Contains(m, want) {
			t.Errorf("manifest lacks %q", want)
		}
	}
	// SPEC §14.5 lists events:write in neither scope list but has the module write
	// wiki.document_built, which the core refuses without it. It is asked for as an
	// optional scope so the required list stays exactly SPEC's.
	if !strings.Contains(m, "scope: events:write\n    required: false\n") {
		t.Error("manifest must ask for events:write as optional only (SPEC required scopes omit it)")
	}
}

func TestRoutesWithoutContext(t *testing.T) {
	srv := matterwiki.New(matterwiki.Config{})
	h := srv.Handler()
	for _, path := range []string{"/matter", "/api/matters/x/wiki"} {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s: %d want 401", path, w.Code)
		}
	}
	r := httptest.NewRequest(http.MethodGet, "/api/openapi.json", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Matter wiki") {
		t.Fatalf("openapi: %d %s", w.Code, w.Body.String())
	}
}
