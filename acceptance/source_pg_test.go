package acceptance

import (
	"html"
	"net/http"
	"regexp"
	"strings"
	"testing"

	matterwiki "github.com/CharitonMedia/togavsu-matter-wiki"
	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// Verification at the point of use: on the Wiki tab each fact sits under its wiki page
// and its citation opens the page it came from, verbatim. The source answers only a
// viewer who can read the file, on its own matter.
func TestSource_factCitationOpensVerbatimPage(t *testing.T) {
	k := installed(t)
	w := k.world()
	fileID, versionID := k.uploadFile(coretest.Attorney, w.Matter, "avery-deposition.txt", []byte(depositionMD))
	k.SeedMarkdownRendition(k.Attorney, fileID, versionID, depositionMD)
	if r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/files/"+fileID+"/rebuild", w.Matter, nil); r.Code != http.StatusOK {
		t.Fatalf("rebuild: %d %s", r.Code, r.Body)
	}
	tab := k.Tab(coretest.Attorney, matterwiki.ID, "wiki", w.Matter)
	if tab.Code != http.StatusOK {
		t.Fatalf("tab: %d %s", tab.Code, tab.Body)
	}
	page := regexp.MustCompile(`(?s)<section class="wiki-page" id="deposition"><h2>Deposition</h2>(.*?)</section>`).FindStringSubmatch(tab.Body)
	if len(page) != 2 || !strings.Contains(page[1], "I was at the intersection") || !strings.Contains(page[1], "the light was red") {
		t.Fatalf("facts not under their wiki page: %s", tab.Body)
	}
	if !strings.Contains(tab.Body, `<option value="`+fileID+`">avery-deposition.txt</option>`) {
		t.Fatalf("document filter does not list the document by name: %s", tab.Body)
	}
	link := regexp.MustCompile(`<a href="([^"]*?/source\?[^"]*)">avery-deposition.txt, p. 1</a>`).FindStringSubmatch(tab.Body)
	if len(link) != 2 {
		t.Fatalf("citation is not a source link: %s", tab.Body)
	}
	src := k.Attorney.Do("GET", html.UnescapeString(link[1]), nil)
	if src.Code != http.StatusOK || !strings.Contains(src.Body, html.EscapeString(depositionMD)) {
		t.Fatalf("source page: %d %s", src.Code, src.Body)
	}
	api := k.do(coretest.Attorney, http.MethodGet, "/api/matters/"+w.Matter+"/files/"+fileID+"/pages/1", w.Matter, nil)
	if api.Code != http.StatusOK || api.JSON["text"] != depositionMD {
		t.Fatalf("source endpoint: %d %s", api.Code, api.Body)
	}
	for _, bad := range []string{"/pages/2", "/pages/0"} {
		if r := k.do(coretest.Attorney, http.MethodGet, "/api/matters/"+w.Matter+"/files/"+fileID+bad, w.Matter, nil); r.Code == http.StatusOK {
			t.Fatalf("%s answered: %s", bad, r.Body)
		}
	}
	// Another matter's address does not open this file's page.
	other := k.world()
	if r := k.do(coretest.Attorney, http.MethodGet, "/api/matters/"+other.Matter+"/files/"+fileID+"/pages/1", other.Matter, nil); r.Code != http.StatusNotFound {
		t.Fatalf("cross-matter source: %d %s", r.Code, r.Body)
	}
}

func TestSource_attorneyOnlyAndWalled(t *testing.T) {
	k := installed(t)
	w := k.world()
	fileID, versionID := k.uploadAttorneyOnlyFile(coretest.Attorney, w.Matter, "secret-depo.txt", []byte(depositionMD))
	k.SeedMarkdownRendition(k.Attorney, fileID, versionID, depositionMD)
	if r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/files/"+fileID+"/rebuild", w.Matter, nil); r.Code != http.StatusOK {
		t.Fatalf("rebuild: %d %s", r.Code, r.Body)
	}
	if r := k.do(coretest.Staff, http.MethodGet, "/api/matters/"+w.Matter+"/files/"+fileID+"/pages/1", w.Matter, nil); r.Code != http.StatusNotFound || strings.Contains(r.Body, "intersection") {
		t.Fatalf("staff read an attorney-only source: %d %s", r.Code, r.Body)
	}
	walled := k.Walled
	wf, wv := k.uploadFile(coretest.Attorney, walled, "walled-depo.txt", []byte(depositionMD))
	k.SeedMarkdownRendition(k.Attorney, wf, wv, depositionMD)
	if r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+walled+"/files/"+wf+"/rebuild", walled, nil); r.Code != http.StatusOK {
		t.Fatalf("rebuild walled: %d %s", r.Code, r.Body)
	}
	staffTok := k.ctx(coretest.Staff, k.Open)
	for _, path := range []string{
		"/api/matters/" + walled + "/files/" + wf + "/pages/1",
		"/source?matter_id=" + walled + "&file_id=" + wf + "&page=1",
	} {
		if r := k.Staff.Do("GET", at(path, staffTok), nil); r.Code == http.StatusOK || strings.Contains(r.Body, "intersection") {
			t.Fatalf("staff outside the wall read %s: %d %s", path, r.Code, r.Body)
		}
	}
}
