package acceptance

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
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

func TestSource_attorneyOnly(t *testing.T) {
	k := installed(t)
	w := k.world()
	fileID, versionID := k.uploadAttorneyOnlyFile(coretest.Attorney, w.Matter, "secret-depo.txt", []byte(depositionMD))
	k.SeedMarkdownRendition(k.Attorney, fileID, versionID, depositionMD)
	if r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/files/"+fileID+"/rebuild", w.Matter, nil); r.Code != http.StatusOK {
		t.Fatalf("rebuild: %d %s", r.Code, r.Body)
	}
	// Staff read firm-only (attorney-only) sources like attorneys; when the core hides a
	// file from a viewer, the module refuses the source page with 404.
	if r := k.do(coretest.Staff, http.MethodGet, "/api/matters/"+w.Matter+"/files/"+fileID+"/pages/1", w.Matter, nil); r.Code != http.StatusOK || !strings.Contains(r.Body, "intersection") {
		t.Fatalf("staff can't read a firm-only source: %d %s", r.Code, r.Body)
	}
	k.setHideFileGet(fileID)
	if r := k.do(coretest.Staff, http.MethodGet, "/api/matters/"+w.Matter+"/files/"+fileID+"/pages/1", w.Matter, nil); r.Code != http.StatusNotFound || strings.Contains(r.Body, "intersection") {
		k.setHideFileGet("")
		t.Fatalf("viewer read a source the core hides: %d %s", r.Code, r.Body)
	}
	k.setHideFileGet("")
	open, ov := k.uploadFile(coretest.Attorney, w.Matter, "avery-deposition.txt", []byte(depositionMD))
	k.SeedMarkdownRendition(k.Attorney, open, ov, depositionMD)
	if r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/files/"+open+"/rebuild", w.Matter, nil); r.Code != http.StatusOK {
		t.Fatalf("rebuild: %d %s", r.Code, r.Body)
	}
	// Staff read every file that isn't marked attorney-only.
	staffTok := k.ctx(coretest.Staff, w.Matter)
	for _, path := range []string{
		"/api/matters/" + w.Matter + "/files/" + open + "/pages/1",
		"/source?matter_id=" + w.Matter + "&file_id=" + open + "&page=1",
	} {
		if r := k.Staff.Do("GET", at(path, staffTok), nil); r.Code != http.StatusOK || !strings.Contains(r.Body, "intersection") {
			t.Fatalf("staff read %s: %d %s", path, r.Code, r.Body)
		}
	}
}

// statementMD is Doc Tender's Markdown copy of a two-page statement: each page starts
// with its "## Page N" marker.
const statementMD = "## Page 1\n\nI was driving north on Oak Street when the collision happened.\n\n## Page 2\n\nI saw the signal turn red before the other car entered the intersection.\n"

// twoDocuments builds a matter with Avery Sample's deposition (no exhibit number) and
// Riley Placeholder's two-page statement, numbered Ex. P-2 by discovery.
func twoDocuments(t *testing.T) (k *kit, w world, depo, stmt string) {
	t.Helper()
	k = newKit(t)
	k.installDiscovery()
	k.Install(k.signed)
	k.ApproveAll(matterwiki.ID)
	k.configureAI()
	w = k.world()
	depo, depoVer := k.uploadFile(coretest.Attorney, w.Matter, "avery-deposition.txt", []byte(depositionMD))
	k.SeedMarkdownRendition(k.Attorney, depo, depoVer, depositionMD)
	if r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/files/"+depo+"/rebuild", w.Matter, nil); r.Code != http.StatusOK {
		t.Fatalf("rebuild deposition: %d %s", r.Code, r.Body)
	}
	stmt, stmtVer := k.uploadFile(coretest.Attorney, w.Matter, "riley-statement.txt", []byte(statementMD))
	k.SeedMarkdownRendition(k.Attorney, stmt, stmtVer, statementMD)
	k.setExhibit(stmt, "P-2")
	k.setReply(matterwiki.TaskStructure, `{"sections":[{"title":"Witness statement","slug":"witness-statement","page":1}]}`)
	k.setReply(matterwiki.TaskAssertions, `{"assertions":[`+
		`{"page":1,"declarant":"Riley Placeholder","text":"I was driving north on Oak Street when the collision happened.","kind":"assertion"},`+
		`{"page":2,"declarant":"Riley Placeholder","text":"I saw the signal turn red before the other car entered the intersection.","kind":"assertion"}]}`)
	k.setReply(matterwiki.TaskReportedSpeech, `{"pairs":[]}`)
	if r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/files/"+stmt+"/rebuild", w.Matter, nil); r.Code != http.StatusOK {
		t.Fatalf("rebuild statement: %d %s", r.Code, r.Body)
	}
	return k, w, depo, stmt
}

var (
	sourceLink   = regexp.MustCompile(`<a href="([^"]*?/source\?[^"]*)">([^<]*)</a>`)
	backLink     = regexp.MustCompile(`<a href="([^"]*)">Back to the wiki</a>`)
	contextField = regexp.MustCompile(`<input type="hidden" name="context" value="([^"]*)">`)
)

// citationTo finds the citation link with the given text on a Wiki tab.
func citationTo(t *testing.T, body, text string) string {
	t.Helper()
	for _, m := range sourceLink.FindAllStringSubmatch(body, -1) {
		if html.UnescapeString(m[2]) == text {
			return html.UnescapeString(m[1])
		}
	}
	t.Fatalf("no citation %q in %s", text, body)
	return ""
}

// citationAt finds a citation link to one page of a file on a Wiki tab, whatever its text.
func citationAt(t *testing.T, body, fileID string, page int) string {
	t.Helper()
	for _, m := range sourceLink.FindAllStringSubmatch(body, -1) {
		link := html.UnescapeString(m[1])
		if u, err := url.Parse(link); err == nil && u.Query().Get("file_id") == fileID && u.Query().Get("page") == fmt.Sprint(page) {
			return link
		}
	}
	t.Fatalf("no citation to %s page %d in %s", fileID, page, body)
	return ""
}

// The Document filter, the citations and the source page heading name a document the
// same way: exhibit number with file name when there is one, the file name otherwise.
func TestSource_documentLabelSameEverywhere(t *testing.T) {
	k, w, depo, stmt := twoDocuments(t)
	tab := k.Tab(coretest.Attorney, matterwiki.ID, "wiki", w.Matter)
	if tab.Code != http.StatusOK {
		t.Fatalf("tab: %d %s", tab.Code, tab.Body)
	}
	for _, want := range []string{
		`<option value="` + stmt + `">Ex. P-2 (riley-statement.txt)</option>`,
		`<option value="` + depo + `">avery-deposition.txt</option>`,
	} {
		if !strings.Contains(tab.Body, want) {
			t.Fatalf("document filter lacks %s: %s", want, tab.Body)
		}
	}
	link := citationTo(t, tab.Body, "Ex. P-2 (riley-statement.txt), p. 2")
	citationTo(t, tab.Body, "avery-deposition.txt, p. 1")
	src := k.Attorney.Do("GET", link, nil)
	if src.Code != http.StatusOK || !strings.Contains(src.Body, "<h1>Ex. P-2 (riley-statement.txt), p. 2</h1>") {
		t.Fatalf("source page heading: %d %s", src.Code, src.Body)
	}
	// The JSON endpoint keeps its fields.
	api := k.do(coretest.Attorney, http.MethodGet, "/api/matters/"+w.Matter+"/files/"+stmt+"/pages/2", w.Matter, nil)
	if api.Code != http.StatusOK || api.JSON["file_name"] != "riley-statement.txt" || api.JSON["exhibit_number"] != "P-2" {
		t.Fatalf("source endpoint: %d %s", api.Code, api.Body)
	}
}

// The source page shows the page's text without Doc Tender's "## Page N" marker; the
// heading names the page. Layer 1 keeps the marker, so the pages join back into the
// document byte for byte.
func TestSource_pageMarkerNotShown(t *testing.T) {
	k, w, _, stmt := twoDocuments(t)
	tab := k.Tab(coretest.Attorney, matterwiki.ID, "wiki", w.Matter)
	for page, want := range map[int]string{
		1: "I was driving north on Oak Street when the collision happened.\n\n",
		2: "I saw the signal turn red before the other car entered the intersection.\n",
	} {
		link := citationAt(t, tab.Body, stmt, page)
		src := k.Attorney.Do("GET", link, nil)
		if src.Code != http.StatusOK || strings.Contains(src.Body, "## Page") ||
			!strings.Contains(src.Body, `<pre class="source">`+html.EscapeString(want)+`</pre>`) {
			t.Fatalf("source page %d: %d %s", page, src.Code, src.Body)
		}
		api := k.do(coretest.Attorney, http.MethodGet, fmt.Sprintf("/api/matters/%s/files/%s/pages/%d", w.Matter, stmt, page), w.Matter, nil)
		if api.Code != http.StatusOK || api.JSON["text"] != want {
			t.Fatalf("source endpoint page %d: %d %s", page, api.Code, api.Body)
		}
	}
	var layer string
	if err := k.ModuleDB(matterwiki.ID).QueryRow(`SELECT string_agg(text, '' ORDER BY page) FROM layer1_text WHERE file_id = $1`, stmt).Scan(&layer); err != nil {
		t.Fatal(err)
	}
	if layer != statementMD {
		t.Fatalf("layer 1 does not join back into the document:\n%q\nwant\n%q", layer, statementMD)
	}
}

// A citation opened from a filtered Wiki tab carries the filter, and the source page's
// way back opens the tab with the same filter and the viewer's context token.
func TestSource_backLinkKeepsFilter(t *testing.T) {
	k, w, depo, stmt := twoDocuments(t)
	tab := k.Tab(coretest.Attorney, matterwiki.ID, "wiki", w.Matter)
	ctx := contextField.FindStringSubmatch(tab.Body)
	if len(ctx) != 2 {
		t.Fatalf("no context token on the tab: %s", tab.Body)
	}
	tok := html.UnescapeString(ctx[1])
	filtered := k.Attorney.Do("GET", "/m/"+matterwiki.ID+"/matter?"+url.Values{
		"matter_id": {w.Matter}, "context": {tok}, "file_id": {stmt}, "declarant": {"Riley Placeholder"}, "min_score": {"0"},
	}.Encode(), nil)
	if filtered.Code != http.StatusOK || strings.Contains(filtered.Body, "file_id="+depo) {
		t.Fatalf("filtered tab: %d %s", filtered.Code, filtered.Body)
	}
	src := k.Attorney.Do("GET", citationAt(t, filtered.Body, stmt, 1), nil)
	if src.Code != http.StatusOK {
		t.Fatalf("source: %d %s", src.Code, src.Body)
	}
	m := backLink.FindStringSubmatch(src.Body)
	if len(m) != 2 {
		t.Fatalf("no way back: %s", src.Body)
	}
	back, err := url.Parse(html.UnescapeString(m[1]))
	if err != nil {
		t.Fatal(err)
	}
	q := back.Query()
	if back.Path != "/m/"+matterwiki.ID+"/matter" || q.Get("matter_id") != w.Matter || q.Get("context") != tok ||
		q.Get("file_id") != stmt || q.Get("declarant") != "Riley Placeholder" || q.Get("min_score") != "0" {
		t.Fatalf("way back drops the filter: %s", m[1])
	}
	again := k.Attorney.Do("GET", back.String(), nil)
	if again.Code != http.StatusOK || !strings.Contains(again.Body, `<option value="`+stmt+`" selected>`) ||
		strings.Contains(again.Body, "file_id="+depo) {
		t.Fatalf("way back did not restore the filter: %d %s", again.Code, again.Body)
	}
	// Opened with no filter, the way back is the plain tab.
	plain := k.Attorney.Do("GET", citationAt(t, tab.Body, depo, 1), nil)
	if m := backLink.FindStringSubmatch(plain.Body); len(m) != 2 || strings.Contains(m[1], "file_id") || strings.Contains(m[1], "declarant") {
		t.Fatalf("unfiltered way back: %s", plain.Body)
	}
}
