package acceptance

import (
	"encoding/json"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	matterwiki "github.com/CharitonMedia/togavsu-matter-wiki"
	"github.com/CharitonMedia/togavsu/pkg/modulekit"
	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

// markdownOf reads the newest Markdown rendition Doc Tender published for a file.
func (k *kit) markdownOf(fileID string) (renditionID, body string) {
	k.t.Helper()
	r := k.Attorney.Must(http.StatusOK, "GET", "/api/v1/files/"+fileID+"/renditions", nil)
	data, _ := r.JSON["data"].([]any)
	for _, raw := range data {
		m, _ := raw.(map[string]any)
		if m["kind"] == "markdown" {
			renditionID, _ = m["id"].(string)
		}
	}
	if renditionID == "" {
		k.t.Fatalf("no markdown rendition on %s: %s", fileID, r.Body)
	}
	dl := k.OpenMarkdownRendition(k.Attorney, fileID, renditionID)
	defer dl.Close()
	b, err := io.ReadAll(dl.Body)
	if err != nil {
		k.t.Fatal(err)
	}
	return renditionID, string(b)
}

// The whole path a firm sees: a file arrives, Doc Tender publishes its Markdown copy,
// the core delivers the event, and the wiki builds from that copy with every fact
// citing its document and page. No person presses Rebuild.
func TestFlow_docTenderPublishBuildsWiki(t *testing.T) {
	k := installed(t)
	w := k.world()
	fileID, _ := k.uploadFile(coretest.Attorney, w.Matter, "avery-deposition.txt", []byte(depositionMD))
	_ = k.DeliverEvents()
	k.srv.Wait()
	if n := k.RunDocTender(); n == 0 {
		t.Fatal("Doc Tender ran no job for the new file")
	}
	renditionID, md := k.markdownOf(fileID)
	k.clearAILog()
	_ = k.DeliverEvents()
	k.srv.Wait()

	db := k.ModuleDB(matterwiki.ID)
	var state, gotRendition, errMsg string
	if err := db.QueryRow(`SELECT state, rendition_id, error FROM documents_built WHERE file_id = $1`, fileID).Scan(&state, &gotRendition, &errMsg); err != nil {
		t.Fatalf("the published rendition queued no build: %v; log=%s", err, k.logs.String())
	}
	if gotRendition != renditionID {
		t.Fatalf("queued rendition %s, want the published %s", gotRendition, renditionID)
	}
	if !modulekit.RuntimeSupported(serviceAICriterion) {
		// Core gap: createAiCall answers not_found for the module's service principal on
		// a matter, so the background build waits, queued, for a person's Rebuild. It must
		// say so on the tab and not show as failed.
		if state != "queued" || !strings.Contains(errMsg, "waiting for Rebuild") {
			t.Fatalf("state=%s error=%q want queued and waiting for Rebuild; log=%s", state, errMsg, k.logs.String())
		}
		tab := k.Tab(coretest.Attorney, matterwiki.ID, "wiki", w.Matter)
		if tab.Code != http.StatusOK || !strings.Contains(tab.Body, "waiting for Rebuild") {
			t.Fatalf("wiki tab does not say the document waits: %d %s", tab.Code, tab.Body)
		}
		k.clearAILog()
		k.pressRebuild(tab.Body, fileID)
		if err := db.QueryRow(`SELECT state, error FROM documents_built WHERE file_id = $1`, fileID).Scan(&state, &errMsg); err != nil {
			t.Fatal(err)
		}
	}
	if state != "built" {
		t.Fatalf("state=%s want built (error %q); log=%s", state, errMsg, k.logs.String())
	}
	var layer string
	if err := db.QueryRow(`SELECT string_agg(text, '' ORDER BY page) FROM layer1_text WHERE file_id = $1`, fileID).Scan(&layer); err != nil {
		t.Fatal(err)
	}
	if layer != md {
		t.Fatalf("layer 1 is not the rendition byte for byte:\n got %q\nwant %q", layer, md)
	}
	calls := k.aiLog()
	if len(calls) != 4 {
		t.Fatalf("want 4 passes, got %d", len(calls))
	}
	for _, c := range calls {
		if !strings.HasPrefix(c.Prompt, md) {
			t.Fatalf("pass did not start with the rendition unchanged: %q", c.Prompt[:min(80, len(c.Prompt))])
		}
	}
	var bad int
	if err := db.QueryRow(`SELECT COUNT(*) FROM facts f WHERE f.file_id = $1 AND (f.declarant = '' OR NOT EXISTS (
SELECT 1 FROM layer1_text l WHERE l.file_id = f.file_id AND l.page = f.page))`, fileID).Scan(&bad); err != nil {
		t.Fatal(err)
	}
	if bad != 0 {
		t.Fatalf("%d facts lack a declarant or cite a page the document does not have", bad)
	}
	if n := k.Count(`SELECT COUNT(*) FROM core.events WHERE action = 'wiki.document_built' AND matter_id = $1`, w.Matter); n != 1 {
		t.Fatalf("want one wiki.document_built event, got %d; log=%s", n, k.logs.String())
	}
	// The wiki's pages file every fact.
	api := k.do(coretest.Attorney, http.MethodGet, "/api/matters/"+w.Matter+"/wiki", w.Matter, nil)
	var data struct {
		Pages []struct {
			Title   string   `json:"title"`
			FactIDs []string `json:"fact_ids"`
		} `json:"pages"`
		Facts []struct {
			ID string `json:"id"`
		} `json:"facts"`
	}
	if err := json.Unmarshal([]byte(api.Body), &data); err != nil {
		t.Fatal(err)
	}
	onPage := map[string]bool{}
	for _, p := range data.Pages {
		for _, id := range p.FactIDs {
			onPage[id] = true
		}
	}
	if len(data.Facts) == 0 || len(data.Pages) == 0 {
		t.Fatalf("wiki has no facts or pages: %s", api.Body)
	}
	for _, f := range data.Facts {
		if !onPage[f.ID] {
			t.Fatalf("fact %s is on no wiki page: %s", f.ID, api.Body)
		}
	}
	// The Wiki tab, opened the way the core frames it, shows the facts.
	page := k.Tab(coretest.Attorney, matterwiki.ID, "wiki", w.Matter)
	if page.Code != http.StatusOK || !strings.Contains(page.Body, "I was at the intersection") {
		t.Fatalf("wiki tab: %d %s", page.Code, page.Body)
	}
}

// serviceAICriterion is the runtime criterion package/pending.yaml holds the background
// build on: createAiCall on a matter for the module's service principal.
const serviceAICriterion = "ai.service_matter_calls"

var formRe = regexp.MustCompile(`(?s)<form\b[^>]*action="([^"]+)"[^>]*>(.*?)</form>`)
var fieldRe = regexp.MustCompile(`<input type="hidden" name="([^"]+)" value="([^"]*)">`)

// pressRebuild submits the Rebuild form for one document from a page the core framed,
// the way a person's browser does, and checks the answer goes back to the Wiki tab.
func (k *kit) pressRebuild(page, fileID string) {
	k.t.Helper()
	for _, m := range formRe.FindAllStringSubmatch(page, -1) {
		action := html.UnescapeString(m[1])
		if !strings.HasSuffix(action, "/files/"+fileID+"/rebuild") {
			continue
		}
		fields := url.Values{}
		for _, f := range fieldRe.FindAllStringSubmatch(m[2], -1) {
			fields.Set(f[1], html.UnescapeString(f[2]))
		}
		r := k.Attorney.Do(http.MethodPost, action, fields, "X-CSRF-Token", "")
		if r.Code != http.StatusSeeOther || !strings.HasPrefix(r.Loc, matterwiki.Prefix+"/matter?") {
			k.t.Fatalf("Rebuild form: %d %q %s", r.Code, r.Loc, r.Body)
		}
		back := k.Attorney.Do(http.MethodGet, r.Loc, nil)
		if back.Code != http.StatusOK || !strings.Contains(back.Body, "rebuilt from the documents") {
			k.t.Fatalf("back on the Wiki tab: %d %s", back.Code, back.Body)
		}
		return
	}
	k.t.Fatalf("no Rebuild form for %s in %s", fileID, page)
}

// A fact the passes return without a declarant, or on a page the document doesn't
// have, can't show its source, so it is left out and the run says how many. Every kept
// fact, reported speech included, sits on a wiki page.
func TestFacts_withoutSourceLeftOut(t *testing.T) {
	k := installed(t)
	w := k.world()
	fileID, versionID := k.uploadFile(coretest.Attorney, w.Matter, "avery-deposition.txt", []byte(depositionMD))
	k.SeedMarkdownRendition(k.Attorney, fileID, versionID, depositionMD)
	k.setReply(matterwiki.TaskAssertions, `{"assertions":[
{"page":1,"declarant":"Avery Sample","text":"I was at the intersection of Main and Oak.","kind":"assertion"},
{"page":9,"declarant":"Avery Sample","text":"A fact on a page the document lacks.","kind":"assertion"},
{"page":1,"declarant":"  ","text":"A fact nobody said.","kind":"assertion"}]}`)
	if r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/files/"+fileID+"/rebuild", w.Matter, nil); r.Code != http.StatusOK {
		t.Fatalf("rebuild: %d %s", r.Code, r.Body)
	}
	db := k.ModuleDB(matterwiki.ID)
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM facts WHERE file_id = $1`, fileID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 3 { // one assertion plus the reported-speech pair
		t.Fatalf("facts kept: %d want 3", n)
	}
	var note string
	if err := db.QueryRow(`SELECT error FROM runs WHERE file_id = $1 AND state = 'built'`, fileID).Scan(&note); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(note, "left out 2 facts") {
		t.Fatalf("run note: %q", note)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM facts f WHERE f.file_id = $1 AND NOT EXISTS (SELECT 1 FROM page_facts p WHERE p.fact_id = f.id)`, fileID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("%d facts sit on no wiki page", n)
	}
}

// Run history names its document, so it lists an attorney-only file's runs exactly when
// the core shows that file to the viewer.
func TestRuns_attorneyOnlyFileFollowsCore(t *testing.T) {
	k := installed(t)
	w := k.world()
	fileID, versionID := k.uploadAttorneyOnlyFile(coretest.Attorney, w.Matter, "secret-depo.txt", []byte(depositionMD))
	k.SeedMarkdownRendition(k.Attorney, fileID, versionID, depositionMD)
	if r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/files/"+fileID+"/rebuild", w.Matter, nil); r.Code != http.StatusOK {
		t.Fatalf("rebuild: %d %s", r.Code, r.Body)
	}
	att := k.do(coretest.Attorney, http.MethodGet, "/api/matters/"+w.Matter+"/runs", w.Matter, nil)
	if att.Code != http.StatusOK || !strings.Contains(att.Body, fileID) {
		t.Fatalf("attorney runs: %d %s", att.Code, att.Body)
	}
	staff := k.do(coretest.Staff, http.MethodGet, "/api/matters/"+w.Matter+"/runs", w.Matter, nil)
	if staff.Code != http.StatusOK || !strings.Contains(staff.Body, fileID) {
		t.Fatalf("staff miss runs of a firm-only file: %d %s", staff.Code, staff.Body)
	}
	k.setHideFileGet(fileID)
	defer k.setHideFileGet("")
	hidden := k.do(coretest.Staff, http.MethodGet, "/api/matters/"+w.Matter+"/runs", w.Matter, nil)
	if hidden.Code != http.StatusOK || strings.Contains(hidden.Body, fileID) {
		t.Fatalf("viewer saw runs of a file the core hides: %d %s", hidden.Code, hidden.Body)
	}
}

// Doc Tender makes a Markdown copy of the wiki's export like any file. The wiki must
// never build from its own export, or every fact would come back as a fact of a new
// document.
func TestExport_neverBuiltFrom(t *testing.T) {
	k := installed(t)
	w := k.world()
	fileID, versionID := k.uploadFile(coretest.Attorney, w.Matter, "avery-deposition.txt", []byte(depositionMD))
	k.SeedMarkdownRendition(k.Attorney, fileID, versionID, depositionMD)
	if r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/files/"+fileID+"/rebuild", w.Matter, nil); r.Code != http.StatusOK {
		t.Fatalf("rebuild: %d %s", r.Code, r.Body)
	}
	exp := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/export", w.Matter, nil)
	if exp.Code != http.StatusCreated {
		t.Fatalf("export: %d %s", exp.Code, exp.Body)
	}
	exportID, _ := exp.JSON["file_id"].(string)
	_ = k.DeliverEvents()
	k.srv.Wait()
	k.RunDocTender()
	_ = k.DeliverEvents()
	k.srv.Wait()
	if r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/rebuild", w.Matter, nil); r.Code != http.StatusOK {
		t.Fatalf("rebuild all: %d %s", r.Code, r.Body)
	}
	if r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/files/"+exportID+"/rebuild", w.Matter, nil); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("rebuild of the export: %d %s", r.Code, r.Body)
	}
	db := k.ModuleDB(matterwiki.ID)
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM documents_built WHERE file_id = $1`, exportID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("the export was queued for the build")
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM facts WHERE file_id = $1`, exportID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("the wiki built %d facts from its own export", n)
	}
}

// Attorneys, staff and admins all export. The file is attorney-only in the core, which
// keeps accountants out.
func TestExport_staffAndAdmins(t *testing.T) {
	k := installed(t)
	w := k.world()
	fileID, versionID := k.uploadFile(coretest.Attorney, w.Matter, "avery-deposition.txt", []byte(depositionMD))
	k.SeedMarkdownRendition(k.Attorney, fileID, versionID, depositionMD)
	if r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/files/"+fileID+"/rebuild", w.Matter, nil); r.Code != http.StatusOK {
		t.Fatalf("rebuild: %d %s", r.Code, r.Body)
	}
	for _, who := range []string{coretest.Attorney, coretest.Staff, coretest.Admin} {
		exp := k.do(who, http.MethodPost, "/api/matters/"+w.Matter+"/export", w.Matter, nil)
		if exp.Code != http.StatusCreated || exp.JSON["attorney_only"] != true || exp.JSON["work_product"] != true {
			t.Fatalf("%s export: %d %s", who, exp.Code, exp.Body)
		}
		id, _ := exp.JSON["file_id"].(string)
		if id == "" {
			t.Fatalf("%s export returned empty file_id: %s", who, exp.Body)
		}
		for _, reader := range []string{coretest.Attorney, coretest.Staff, coretest.Admin} {
			f := k.As(reader).Do("GET", "/api/v1/files/"+id, nil)
			if f.Code != http.StatusOK || f.JSON["attorney_only"] != true {
				t.Fatalf("%s reading %s's export file: %d %s", reader, who, f.Code, f.Body)
			}
		}
	}
	// An accountant is not on the firm's side: when the core gives one a context token,
	// export still refuses and writes nothing.
	if tok := k.ctx(coretest.Accountant, w.Matter); tok != "" {
		u := k.As(coretest.Accountant)
		r := u.Do(http.MethodPost, "/m/"+matterwiki.ID+"/api/matters/"+w.Matter+"/export", nil, coretest.ContextHeader, tok, "X-CSRF-Token", k.frameCSRF(u))
		if r.Code == http.StatusCreated {
			t.Fatalf("accountant exported: %d %s", r.Code, r.Body)
		}
	}
	// No token, or a forged one, is refused.
	csrf := k.frameCSRF(k.Staff)
	if r := k.Staff.Do(http.MethodPost, "/m/"+matterwiki.ID+"/api/matters/"+w.Matter+"/export", nil, "X-CSRF-Token", csrf); r.Code != http.StatusUnauthorized {
		t.Fatalf("export with no token: %d %s", r.Code, r.Body)
	}
	if r := k.Staff.Do(http.MethodPost, "/m/"+matterwiki.ID+"/api/matters/"+w.Matter+"/export", nil, coretest.ContextHeader, "forged", "X-CSRF-Token", csrf); r.Code != http.StatusUnauthorized {
		t.Fatalf("export with a forged token: %d %s", r.Code, r.Body)
	}
}
