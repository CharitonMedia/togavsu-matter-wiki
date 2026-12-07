package acceptance

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	matterwiki "github.com/CharitonMedia/togavsu-matter-wiki"
	"github.com/CharitonMedia/togavsu/pkg/modulekit/coretest"
)

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// MOD-WIK-01 A fixture deposition builds facts each with its document, page and
// declarant, and layer 1 text matches the rendition byte for byte.
func TestMOD_WIK_01_depositionFactsAndLayer1(t *testing.T) {
	k := installed(t)
	w := k.world()
	fileID, versionID := k.uploadFile(coretest.Attorney, w.Matter, "avery-deposition.txt", []byte(depositionMD))
	k.SeedMarkdownRendition(k.Attorney, fileID, versionID, depositionMD)

	r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/files/"+fileID+"/rebuild", w.Matter, nil)
	if r.Code != http.StatusOK {
		t.Fatalf("rebuild: %d %s", r.Code, r.Body)
	}

	wiki := k.do(coretest.Attorney, http.MethodGet, "/api/matters/"+w.Matter+"/wiki", w.Matter, nil)
	if wiki.Code != http.StatusOK {
		t.Fatalf("wiki: %d %s", wiki.Code, wiki.Body)
	}
	var data struct {
		Facts []struct {
			FileID    string `json:"file_id"`
			Page      int    `json:"page"`
			Declarant string `json:"declarant"`
			Text      string `json:"text"`
		} `json:"facts"`
	}
	if err := json.Unmarshal([]byte(wiki.Body), &data); err != nil {
		t.Fatal(err)
	}
	if len(data.Facts) < 2 {
		t.Fatalf("want facts, got %s", wiki.Body)
	}
	for _, f := range data.Facts {
		if f.FileID != fileID || f.Page < 1 || f.Declarant == "" || f.Text == "" {
			t.Fatalf("fact incomplete: %+v", f)
		}
	}

	db := k.ModuleDB(matterwiki.ID)
	var layer string
	if err := db.QueryRow(`SELECT string_agg(text, '' ORDER BY page) FROM layer1_text WHERE file_id = $1`, fileID).Scan(&layer); err != nil {
		t.Fatal(err)
	}
	if layer != depositionMD {
		t.Fatalf("layer1 not byte-identical:\n got %q\nwant %q", layer, depositionMD)
	}
}

// MOD-WIK-02 A fixture sentence of reported speech becomes two facts with a derivation.
func TestMOD_WIK_02_reportedSpeech(t *testing.T) {
	k := installed(t)
	w := k.world()
	fileID, versionID := k.uploadFile(coretest.Attorney, w.Matter, "avery-deposition.txt", []byte(depositionMD))
	k.SeedMarkdownRendition(k.Attorney, fileID, versionID, depositionMD)
	r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/files/"+fileID+"/rebuild", w.Matter, nil)
	if r.Code != http.StatusOK {
		t.Fatalf("rebuild: %d %s", r.Code, r.Body)
	}
	db := k.ModuleDB(matterwiki.ID)
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM facts WHERE file_id = $1 AND kind IN ('report','reported')`, fileID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n < 2 {
		t.Fatalf("want report+reported facts, got %d", n)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM derivations d
JOIN facts a ON a.id = d.from_fact_id JOIN facts b ON b.id = d.to_fact_id
WHERE d.kind = 'reported_speech' AND a.file_id = $1 AND b.file_id = $1`, fileID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n < 1 {
		t.Fatal("missing reported_speech derivation")
	}
}

// MOD-WIK-03 With discovery installed and the file numbered, the citation shows the
// exhibit number; without discovery, the document and page.
func TestMOD_WIK_03_citationsWithDiscovery(t *testing.T) {
	k := newKit(t)
	k.installDiscovery()
	k.Install(k.signed)
	k.ApproveAll(matterwiki.ID)
	k.configureAI()
	w := k.world()
	fileID, versionID := k.uploadFile(coretest.Attorney, w.Matter, "avery-deposition.txt", []byte(depositionMD))
	k.SeedMarkdownRendition(k.Attorney, fileID, versionID, depositionMD)
	k.setExhibit(fileID, "12")
	r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/files/"+fileID+"/rebuild", w.Matter, nil)
	if r.Code != http.StatusOK {
		t.Fatalf("rebuild: %d %s", r.Code, r.Body)
	}
	wiki := k.do(coretest.Attorney, http.MethodGet, "/api/matters/"+w.Matter+"/wiki", w.Matter, nil)
	if !strings.Contains(wiki.Body, `"exhibit_number":"12"`) {
		t.Fatalf("expected exhibit 12 in %s", wiki.Body)
	}
	page := k.do(coretest.Attorney, http.MethodGet, "/matter?matter_id="+w.Matter, w.Matter, nil)
	if page.Code != http.StatusOK {
		t.Fatalf("wiki page: %d %s", page.Code, page.Body)
	}
	if !strings.Contains(page.Body, "Ex. 12") {
		t.Fatalf("expected Ex. 12 in citation HTML, got %s", page.Body)
	}
}

func TestMOD_WIK_03_citationsWithoutDiscovery(t *testing.T) {
	k := installed(t)
	w := k.world()
	fileID, versionID := k.uploadFile(coretest.Attorney, w.Matter, "avery-deposition.txt", []byte(depositionMD))
	k.SeedMarkdownRendition(k.Attorney, fileID, versionID, depositionMD)
	r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/files/"+fileID+"/rebuild", w.Matter, nil)
	if r.Code != http.StatusOK {
		t.Fatalf("rebuild without discovery: %d %s", r.Code, r.Body)
	}
	wiki := k.do(coretest.Attorney, http.MethodGet, "/api/matters/"+w.Matter+"/wiki", w.Matter, nil)
	if strings.Contains(wiki.Body, `"exhibit_number"`) {
		t.Fatalf("unexpected exhibit without discovery: %s", wiki.Body)
	}
	if !strings.Contains(wiki.Body, `"page":1`) || !strings.Contains(wiki.Body, `"file_name"`) {
		t.Fatalf("want document and page citation: %s", wiki.Body)
	}
	page := k.do(coretest.Attorney, http.MethodGet, "/matter?matter_id="+w.Matter, w.Matter, nil)
	if !strings.Contains(page.Body, "p. 1") || strings.Contains(page.Body, "Ex. ") {
		t.Fatalf("want document/page HTML citation without exhibit: %s", page.Body)
	}
}

// MOD-WIK-04 Each pass's request starts with the document unchanged.
func TestMOD_WIK_04_documentFirstUnchanged(t *testing.T) {
	k := installed(t)
	w := k.world()
	fileID, versionID := k.uploadFile(coretest.Attorney, w.Matter, "avery-deposition.txt", []byte(depositionMD))
	k.SeedMarkdownRendition(k.Attorney, fileID, versionID, depositionMD)
	k.clearAILog()
	r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/files/"+fileID+"/rebuild", w.Matter, nil)
	if r.Code != http.StatusOK {
		t.Fatalf("rebuild: %d %s", r.Code, r.Body)
	}
	calls := k.aiLog()
	if len(calls) < 4 {
		t.Fatalf("want 4 AI passes, got %d", len(calls))
	}
	seen := map[string]bool{}
	for _, c := range calls {
		if !strings.HasPrefix(c.Prompt, depositionMD) {
			t.Fatalf("prompt did not start with document unchanged:\n%q", c.Prompt[:min(80, len(c.Prompt))])
		}
		for _, task := range []string{
			matterwiki.TaskStructure, matterwiki.TaskAssertions,
			matterwiki.TaskReportedSpeech, matterwiki.TaskRelevance,
		} {
			if strings.Contains(c.System, "TASK: "+task) {
				seen[task] = true
			}
		}
	}
	for _, task := range []string{
		matterwiki.TaskStructure, matterwiki.TaskAssertions,
		matterwiki.TaskReportedSpeech, matterwiki.TaskRelevance,
	} {
		if !seen[task] {
			t.Fatalf("missing AI pass %s", task)
		}
	}
}

// MOD-WIK-05 Rebuilding one document leaves every other document's facts untouched.
func TestMOD_WIK_05_rebuildOneLeavesOthers(t *testing.T) {
	k := installed(t)
	w := k.world()
	docA := depositionMD
	docB := "STATEMENT OF RILEY PLACEHOLDER\n\nI saw Avery Sample run the light.\n"
	fileA, verA := k.uploadFile(coretest.Attorney, w.Matter, "avery-deposition.txt", []byte(docA))
	fileB, verB := k.uploadFile(coretest.Attorney, w.Matter, "riley-statement.txt", []byte(docB))
	k.SeedMarkdownRendition(k.Attorney, fileA, verA, docA)
	k.SeedMarkdownRendition(k.Attorney, fileB, verB, docB)

	if r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/rebuild", w.Matter, nil); r.Code != http.StatusOK {
		t.Fatalf("rebuild all: %d %s", r.Code, r.Body)
	}
	db := k.ModuleDB(matterwiki.ID)
	var beforeB int
	if err := db.QueryRow(`SELECT COUNT(*) FROM facts WHERE file_id = $1`, fileB).Scan(&beforeB); err != nil {
		t.Fatal(err)
	}
	var factsB []string
	rows, err := db.Query(`SELECT id, text FROM facts WHERE file_id = $1 ORDER BY id`, fileB)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id, text string
		_ = rows.Scan(&id, &text)
		factsB = append(factsB, id+"|"+text)
	}
	rows.Close()

	if r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/files/"+fileA+"/rebuild", w.Matter, nil); r.Code != http.StatusOK {
		t.Fatalf("rebuild one: %d %s", r.Code, r.Body)
	}
	var afterB int
	if err := db.QueryRow(`SELECT COUNT(*) FROM facts WHERE file_id = $1`, fileB).Scan(&afterB); err != nil {
		t.Fatal(err)
	}
	if afterB != beforeB {
		t.Fatalf("file B fact count changed %d -> %d", beforeB, afterB)
	}
	rows, err = db.Query(`SELECT id, text FROM facts WHERE file_id = $1 ORDER BY id`, fileB)
	if err != nil {
		t.Fatal(err)
	}
	var after []string
	for rows.Next() {
		var id, text string
		_ = rows.Scan(&id, &text)
		after = append(after, id+"|"+text)
	}
	rows.Close()
	if strings.Join(after, ";") != strings.Join(factsB, ";") {
		t.Fatalf("file B facts changed:\nbefore %v\nafter %v", factsB, after)
	}
	var runsA int
	if err := db.QueryRow(`SELECT COUNT(*) FROM runs WHERE file_id = $1`, fileA).Scan(&runsA); err != nil {
		t.Fatal(err)
	}
	if runsA < 2 {
		t.Fatalf("want run history kept for A, got %d runs", runsA)
	}
}

// MOD-WIK-06 Export is an attorney-only file marked work product, with privileged facts flagged.
func TestMOD_WIK_06_exportWorkProduct(t *testing.T) {
	k := newKit(t)
	k.installDiscovery()
	k.Install(k.signed)
	k.ApproveAll(matterwiki.ID)
	k.configureAI()
	w := k.world()
	fileID, versionID := k.uploadFile(coretest.Attorney, w.Matter, "avery-deposition.txt", []byte(depositionMD))
	k.SeedMarkdownRendition(k.Attorney, fileID, versionID, depositionMD)
	k.setPrivilege(fileID, true)
	if r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/files/"+fileID+"/rebuild", w.Matter, nil); r.Code != http.StatusOK {
		t.Fatalf("rebuild: %d %s", r.Code, r.Body)
	}
	exp := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/export", w.Matter, nil)
	if exp.Code != http.StatusCreated {
		t.Fatalf("export: %d %s", exp.Code, exp.Body)
	}
	var out struct {
		FileID       string `json:"file_id"`
		WorkProduct  bool   `json:"work_product"`
		AttorneyOnly bool   `json:"attorney_only"`
	}
	if err := json.Unmarshal([]byte(exp.Body), &out); err != nil {
		t.Fatal(err)
	}
	if !out.WorkProduct || !out.AttorneyOnly || out.FileID == "" {
		t.Fatalf("export meta: %s", exp.Body)
	}
	got := k.Attorney.Must(http.StatusOK, "GET", "/api/v1/files/"+out.FileID, nil)
	if got.JSON["attorney_only"] != true {
		t.Fatalf("file not attorney-only: %s", got.Body)
	}
	versionID, _ = got.JSON["current_version_id"].(string)
	dl := k.Attorney.Do("GET", "/api/v1/files/"+out.FileID+"/versions/"+versionID+"/download", nil)
	if dl.Code != http.StatusOK {
		t.Fatalf("download export: %d %s", dl.Code, dl.Body)
	}
	if !strings.Contains(dl.Body, "Work product") {
		t.Fatalf("export missing Work product marker: %s", dl.Body)
	}
	if !strings.Contains(dl.Body, "[privileged]") {
		t.Fatalf("export missing [privileged] flags: %s", dl.Body)
	}
	denied := k.do(coretest.Staff, http.MethodPost, "/api/matters/"+w.Matter+"/export", w.Matter, nil)
	if denied.Code != http.StatusForbidden {
		t.Fatalf("staff export: %d %s", denied.Code, denied.Body)
	}
	adminDenied := k.do(coretest.Admin, http.MethodPost, "/api/matters/"+w.Matter+"/export", w.Matter, nil)
	if adminDenied.Code != http.StatusForbidden {
		t.Fatalf("admin export should be refused: %d %s", adminDenied.Code, adminDenied.Body)
	}
	var priv int
	if err := k.ModuleDB(matterwiki.ID).QueryRow(`SELECT COUNT(*) FROM facts WHERE file_id = $1 AND privileged`, fileID).Scan(&priv); err != nil {
		t.Fatal(err)
	}
	if priv < 1 {
		t.Fatal("expected privileged facts from discovery privilege view")
	}
}

// MOD-WIK-07 A user outside the matter's wall gets nothing from the wiki.
func TestMOD_WIK_07_wall(t *testing.T) {
	k := installed(t)
	matter := k.Walled
	fileID, versionID := k.uploadFile(coretest.Attorney, matter, "walled-depo.txt", []byte(depositionMD))
	k.SeedMarkdownRendition(k.Attorney, fileID, versionID, depositionMD)
	if r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+matter+"/files/"+fileID+"/rebuild", matter, nil); r.Code != http.StatusOK {
		t.Fatalf("attorney rebuild: %d %s", r.Code, r.Body)
	}

	// Staff cannot get a context token for a walled matter.
	tokBody := k.Staff.Do("POST", "/api/v1/modules/"+matterwiki.ID+"/context-tokens", map[string]any{"matter_id": matter})
	if tokBody.Code == http.StatusCreated {
		t.Fatalf("staff got a context token for a walled matter: %s", tokBody.Body)
	}

	// Staff token for an open matter must not reach the walled matter's wiki, export, runs or rebuild.
	open := k.Open
	staffTok := k.ctx(coretest.Staff, open)
	if staffTok == "" {
		t.Fatal("staff could not get a context token for the open matter")
	}
	for _, path := range []string{
		"/api/matters/" + matter + "/wiki",
		"/api/matters/" + matter + "/runs",
	} {
		r := k.Staff.Do("GET", at(path, staffTok), nil)
		if r.Code == http.StatusOK && strings.Contains(r.Body, fileID) {
			t.Fatalf("staff open-matter token saw walled %s: %d %s", path, r.Code, r.Body)
		}
		if r.Code != http.StatusNotFound && r.Code != http.StatusForbidden && r.Code != http.StatusUnauthorized {
			// Accept not_found from requireMatter when the wall hides the matter.
			if r.Code == http.StatusOK {
				t.Fatalf("staff open token must not succeed on walled %s: %s", path, r.Body)
			}
		}
	}
	exp := k.Staff.Do("POST", at("/api/matters/"+matter+"/export", staffTok), nil, coretest.ContextHeader, staffTok, "X-CSRF-Token", k.frameCSRF(k.Staff))
	if exp.Code == http.StatusCreated {
		t.Fatalf("staff exported walled wiki: %s", exp.Body)
	}
	rebuild := k.Staff.Do("POST", at("/api/matters/"+matter+"/files/"+fileID+"/rebuild", staffTok), nil, coretest.ContextHeader, staffTok, "X-CSRF-Token", k.frameCSRF(k.Staff))
	if rebuild.Code == http.StatusOK {
		t.Fatalf("staff rebuilt walled file: %s", rebuild.Body)
	}
	page := k.Staff.Do("GET", at("/matter?matter_id="+matter, staffTok), nil)
	if page.Code == http.StatusOK && strings.Contains(page.Body, "I was at the intersection") {
		t.Fatalf("staff saw walled wiki page")
	}
}

func TestPageFormsUseModulePrefix(t *testing.T) {
	k := installed(t)
	w := k.world()
	fileID, versionID := k.uploadFile(coretest.Attorney, w.Matter, "avery-deposition.txt", []byte(depositionMD))
	k.SeedMarkdownRendition(k.Attorney, fileID, versionID, depositionMD)
	if r := k.do(coretest.Attorney, http.MethodPost, "/api/matters/"+w.Matter+"/files/"+fileID+"/rebuild", w.Matter, nil); r.Code != http.StatusOK {
		t.Fatalf("rebuild: %d %s", r.Code, r.Body)
	}
	page := k.do(coretest.Attorney, http.MethodGet, "/matter?matter_id="+w.Matter, w.Matter, nil)
	if !strings.Contains(page.Body, `action="`+matterwiki.Prefix+`/api/matters/`) {
		t.Fatalf("forms missing module prefix: %s", page.Body)
	}
	if strings.Contains(page.Body, `action="/api/matters/`) {
		t.Fatalf("forms still hit bare /api: %s", page.Body)
	}
	if !strings.Contains(page.Body, "Rebuild") {
		t.Fatalf("expected Rebuild button: %s", page.Body)
	}
	if strings.Contains(page.Body, "/rebuild?context=") || strings.Contains(page.Body, "/export?context=") {
		t.Fatalf("context token still in action URL: %s", page.Body)
	}
}
